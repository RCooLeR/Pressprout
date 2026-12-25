package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/docbundle"
	"github.com/RCooLeR/Pressprout/internal/docpackages"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestDocsContentPackagesNative exercises actual schema and package commands on
// one disposable native database; generated bundles stay in the test directory.
func TestDocsContentPackagesNative(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	site, typ := uuid.New(), uuid.New()
	actor, err := access.New(store).CreateUser(ctx, site, "docs-package-owner", "fixture-password", access.Admin, "", true)
	must(err)
	dir := t.TempDir()
	dsnFile := filepath.Join(dir, "database.dsn")
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	cli := func(args ...string) ([]byte, error) {
		t.Helper()
		var output bytes.Buffer
		prefix := []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile}
		err := Run(ctx, append(prefix, args...), &output)
		return output.Bytes(), err
	}
	schemaFile := filepath.Join("..", "..", "examples", "content-types", "documentation", "schema.json")
	_, err = cli("schema", "import", "--site-id", site.String(), "--file", schemaFile, "--target-type-id", typ.String(), "--expected-version", "0")
	must(err)
	exported, err := cli("schema", "export", "--site-id", site.String(), "--type-id", typ.String())
	must(err)
	var schema storage.SchemaEnvelope
	must(json.Unmarshal(exported, &schema))
	// Exercise a full translation group independently of the release catalog.
	raw, err := os.ReadFile(documentationFixture(t, true))
	must(err)
	bundle, err := docbundle.Decode(raw)
	must(err)
	source := uuid.New()
	options := docpackages.Options{SourceID: source, Schema: schema, Bundle: bundle, Topic: bundle.Topics[0].ID, AnchorLocale: "en", Phase: "anchor"}
	anchor, err := docpackages.Build(options)
	must(err)
	write := func(name string, built docpackages.Output) (string, string) {
		t.Helper()
		pkg, targets, e := docpackages.Encode(built)
		must(e)
		packageFile, targetFile := filepath.Join(dir, name+"-package.json"), filepath.Join(dir, name+"-targets.json")
		must(os.WriteFile(packageFile, pkg, 0600))
		must(os.WriteFile(targetFile, targets, 0600))
		return packageFile, targetFile
	}
	preview := func(name string, built docpackages.Output) (storage.ContentPromotionPlan, string, string) {
		t.Helper()
		pkg, targets := write(name, built)
		raw, e := cli("content", "package", "preview", "--site-id", site.String(), "--actor-id", actor.String(), "--file", pkg, "--targets", targets)
		must(e)
		var plan storage.ContentPromotionPlan
		must(json.Unmarshal(raw, &plan))
		return plan, pkg, targets
	}
	apply := func(pkg, targets string, plan storage.ContentPromotionPlan) (storage.ContentPromotionReceipt, error) {
		t.Helper()
		raw, e := cli("content", "package", "apply", "--site-id", site.String(), "--actor-id", actor.String(), "--file", pkg, "--targets", targets, "--expected-plan", plan.Fingerprint, "--request-id", uuid.NewString())
		var receipt storage.ContentPromotionReceipt
		if e == nil {
			must(json.Unmarshal(raw, &receipt))
		}
		return receipt, e
	}
	assertReady := func(plan storage.ContentPromotionPlan, want int) {
		t.Helper()
		if len(plan.Entries) != want {
			t.Fatalf("expected %d entries, got %d", want, len(plan.Entries))
		}
		for _, entry := range plan.Entries {
			if len(entry.Conflicts) != 0 {
				t.Fatalf("unexpected plan conflicts: %v", entry.Conflicts)
			}
		}
	}
	plan, pkg, targets := preview("anchor", anchor)
	assertReady(plan, 1)
	anchorReceipt, err := apply(pkg, targets, plan)
	must(err)
	if len(anchorReceipt.Entries) != 1 {
		t.Fatal("missing anchor receipt")
	}
	options.Phase = "editions"
	options.AnchorReceipt = &anchorReceipt
	editions, err := docpackages.Build(options)
	must(err)
	if len(editions.Package.Entries) != 29 {
		t.Fatalf("expected 29 editions, got %d", len(editions.Package.Entries))
	}
	plan, pkg, targets = preview("editions", editions)
	assertReady(plan, 29)
	receipt, err := apply(pkg, targets, plan)
	must(err)
	if len(receipt.Entries) != 29 {
		t.Fatal("edition receipt incomplete")
	}
	anchorID := anchorReceipt.Entries[0].ContentID
	related, err := store.EditorialTranslations(ctx, storage.EditorialScope{SiteID: site, Reach: storage.EverythingReach()}, anchorID, uuid.Nil, 101)
	must(err)
	if len(related) != 29 {
		t.Fatalf("expected 29 actual language siblings, got %d", len(related))
	}
	expected := make(map[string]json.RawMessage)
	for _, e := range bundle.Editions {
		if e.TopicID == options.Topic {
			expected[e.Locale] = e.Body
		}
	}
	var uk storage.ContentPromotionDraft
	for _, row := range receipt.Entries {
		var locale string
		for _, entry := range editions.Package.Entries {
			if entry.ContentID == row.SourceContentID {
				locale = entry.Locale
				break
			}
		}
		snap, e := store.GetRevision(ctx, row.ContentID, typ, row.Revision)
		must(e)
		var actual, authored any
		must(json.Unmarshal(snap.Body, &actual))
		must(json.Unmarshal(expected[locale], &authored))
		if !reflect.DeepEqual(actual, authored) {
			t.Fatalf("authored body changed for %s", locale)
		}
		policy, e := store.ArticleQualityPolicy(ctx, site, row.ContentID, actor)
		must(e)
		if policy.SourceContentID == nil || *policy.SourceContentID != anchorID || policy.SourceRevision != anchorReceipt.Entries[0].Revision {
			t.Fatalf("wrong anchor policy for %s", locale)
		}
		if locale == "uk" {
			uk = row
		}
	}
	if uk.ContentID == uuid.Nil {
		t.Fatal("Ukrainian edition missing")
	}
	current, err := store.GetRevision(ctx, uk.ContentID, typ, uk.Revision)
	must(err)
	local, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: uk.ContentID, TypeID: typ, EditorID: actor, ExpectedVersion: uk.Version, Title: "Local editorial title", Slug: current.Slug, Body: current.Body, Values: current.Values})
	must(err)
	options.Bundle.DocsRevision++
	for i := range options.Bundle.Editions {
		if options.Bundle.Editions[i].TopicID == options.Topic && options.Bundle.Editions[i].Locale == "uk" {
			options.Bundle.Editions[i].Title = "Source correction"
		}
	}
	options.Locales = []string{"uk"}
	corrected, err := docpackages.Build(options)
	must(err)
	plan, _, _ = preview("correction-conflict", corrected)
	if len(plan.Entries) != 1 || !slices.Contains(plan.Entries[0].Conflicts, "concurrent_change:title") {
		t.Fatalf("local edit not protected: %+v", plan.Entries)
	}
	corrected.Targets[0].Choices = map[string]string{"title": "local"}
	plan, pkg, targets = preview("correction-reviewed", corrected)
	assertReady(plan, 1)
	correctedReceipt, err := apply(pkg, targets, plan)
	must(err)
	saved, err := store.GetRevision(ctx, uk.ContentID, typ, correctedReceipt.Entries[0].Revision)
	must(err)
	if saved.Title != local.Title {
		t.Fatal("reviewed local edit not preserved")
	}
	anchorSnap, err := store.GetRevision(ctx, anchorID, typ, anchorReceipt.Entries[0].Revision)
	must(err)
	_, err = store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: anchorID, TypeID: typ, EditorID: actor, ExpectedVersion: anchorReceipt.Entries[0].Version, Title: "Changed anchor", Slug: anchorSnap.Slug, Body: anchorSnap.Body, Values: anchorSnap.Values})
	must(err)
	plan, _, _ = preview("stale-anchor", corrected)
	if len(plan.Entries) != 1 || !slices.Contains(plan.Entries[0].Conflicts, "translation_source_unavailable_or_changed") {
		t.Fatalf("stale anchor accepted: %+v", plan.Entries)
	}
	bad := options.Schema
	bad.Definition.Fields = slices.Clone(bad.Definition.Fields)
	bad.Definition.Fields[2].Required = true
	options.Schema = bad
	if _, err = docpackages.Build(options); err == nil || !strings.Contains(err.Error(), "additional required") {
		t.Fatalf("required schema extension accepted: %v", err)
	}
}
