package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func runDocumentationImportTest(t *testing.T, engine, dsnFile string, args ...string) ([]byte, error) {
	t.Helper()
	var out bytes.Buffer
	params := []string{"pressprout", "--engine", engine, "--dsn-file", dsnFile, "docs"}
	err := Run(t.Context(), append(params, args...), &out)
	return out.Bytes(), err
}

func TestDocumentationImportCLIInput(t *testing.T) {
	source := documentationFixture(t, false)
	actor, kind := uuid.NewString(), uuid.NewString()
	base := []string{"apply", "--file", source, "--actor-id", actor, "--type-id", kind, "--topic", "get-started.first-article", "--request-id", uuid.NewString(), "--plan-sha256", "invalid"}
	_, err := runDocumentationImportTest(t, "unavailable", "absent-private-config", base...)
	if err == nil || !strings.Contains(err.Error(), "plan-sha256") {
		t.Fatalf("invalid apply precondition reached deployment configuration: %v", err)
	}
	choices := filepath.Join(t.TempDir(), "choices.json")
	if err := os.WriteFile(choices, []byte(`{"en":{"title":"source","title":"local"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"plan", "--file", source, "--actor-id", actor, "--type-id", kind, "--topic", "get-started.first-article", "--choices-file", choices}
	_, err = runDocumentationImportTest(t, "unavailable", "absent-private-config", args...)
	if err == nil || !strings.Contains(err.Error(), "choices-file") {
		t.Fatalf("ambiguous merge choices reached deployment configuration: %v", err)
	}
}

func TestDocumentationImportCLIContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	dsnFile, passwordFile := filepath.Join(dir, "database.dsn"), filepath.Join(dir, "password")
	password := uuid.NewString()
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	must(os.WriteFile(passwordFile, []byte(password), 0600))
	var setup bytes.Buffer
	must(Run(ctx, []string{"pressprout", "--engine", string(engine), "--dsn-file", dsnFile, "site", "init", "--username", "docs-owner", "--password-file", passwordFile}, &setup))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	identity, err := store.InstalledSite(ctx)
	must(err)
	actor, err := store.CreateSiteUser(ctx, identity.SiteID, "documentation-import-operator", "fixture-verifier", storage.UserGrant{Role: "admin"}, false)
	must(err)
	source := documentationFixture(t, false)
	flags := []string{"--file", source, "--actor-id", actor.String(), "--type-id", identity.PageTypeID.String(), "--topic", "get-started.first-article"}
	run := func(name string, extra ...string) ([]byte, error) {
		t.Helper()
		args := append([]string{name}, flags...)
		args = append(args, extra...)
		raw, err := runDocumentationImportTest(t, string(engine), dsnFile, args...)
		for _, secret := range []string{dsn, password} {
			if bytes.Contains(raw, []byte(secret)) || err != nil && strings.Contains(err.Error(), secret) {
				t.Fatal("documentation CLI exposed a private deployment credential")
			}
		}
		return raw, err
	}
	preview, err := run("plan")
	must(err)
	var plan storage.DocumentationImportPlan
	must(json.Unmarshal(preview, &plan))
	if len(plan.Entries) != 1 || plan.Entries[0].Action != "create" || len(plan.PlanSHA256) != 64 {
		t.Fatalf("invalid native draft preview: %+v", plan)
	}
	_, err = store.ContentStatus(ctx, identity.SiteID, plan.Entries[0].ContentID)
	if !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("CLI preview created content")
	}
	request := uuid.NewString()
	applied, err := run("apply", "--plan-sha256", plan.PlanSHA256, "--request-id", request)
	must(err)
	var receipt storage.DocumentationImportReceipt
	must(json.Unmarshal(applied, &receipt))
	replay, err := run("apply", "--plan-sha256", plan.PlanSHA256, "--request-id", request)
	must(err)
	if !bytes.Equal(applied, replay) {
		t.Fatal("CLI retry changed the committed receipt")
	}
	status, err := store.ContentStatus(ctx, identity.SiteID, receipt.Entries[0].ContentID)
	must(err)
	if status.PublishedRevision != nil || status.DraftRevision != 1 {
		t.Fatal("CLI import changed publication state")
	}
	preview, err = run("plan")
	must(err)
	must(json.Unmarshal(preview, &plan))
	if plan.Entries[0].Action != "unchanged" {
		t.Fatal("identical CLI import was not idempotent")
	}
	current, err := store.GetRevision(ctx, status.ContentID, identity.PageTypeID, status.DraftRevision)
	must(err)
	_, err = store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: status.ContentID, TypeID: identity.PageTypeID, EditorID: actor, ExpectedVersion: status.Version,
		Title: "Desk-edited title", Slug: current.Slug, Body: current.Body, Values: current.Values})
	must(err)
	_, err = run("apply", "--plan-sha256", plan.PlanSHA256, "--request-id", uuid.NewString())
	if !errors.Is(err, storage.ErrDocumentationImportPrecondition) {
		t.Fatalf("CLI accepted a stale review: %v", err)
	}
	must(store.ChangeSiteUserGrant(ctx, identity.SiteID, "documentation-import-operator", storage.UserGrant{Role: "editor"}))
	_, err = run("plan")
	if !errors.Is(err, storage.ErrDocumentationImportForbidden) {
		t.Fatalf("CLI reused revoked operator authority: %v", err)
	}
	must(store.ChangeSiteUserGrant(ctx, identity.SiteID, "documentation-import-operator", storage.UserGrant{Role: "admin"}))
	if err := store.VerifyDocumentationImports(ctx); err != nil {
		t.Fatal(err)
	}
}
