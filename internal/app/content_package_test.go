package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

func TestContentPackageFileBoundary(t *testing.T) {
	artifact := storage.ContentPackage{Format: "pressprout.content", Version: 2, SourceSiteID: uuid.New()}
	for range 2 {
		artifact.Entries = append(artifact.Entries, storage.ContentPackageEntry{
			ContentPackageSelection: storage.ContentPackageSelection{ContentID: uuid.New(), Revision: 1},
			Namespace:               "test", TypeKey: "post", Locale: "en", SchemaDigest: strings.Repeat("0", 64),
			Document: storage.ContentPromotionDocument{Body: json.RawMessage("[]"), Assignments: &storage.ContentPromotionAssignments{},
				Values: []storage.FieldValue{{ID: uuid.New(), FieldID: uuid.New(), State: "scalar", Kind: "text", Text: new("")}}},
		})
	}
	raw, err := artifact.Encode()
	if err != nil {
		t.Fatal(err)
	}
	spare := storage.MaxContentPackageBytes - len(raw)
	artifact.Entries[0].Document.Values[0].Text = new(strings.Repeat("a", spare/2))
	artifact.Entries[1].Document.Values[0].Text = new(strings.Repeat("b", spare-spare/2))
	raw, err = artifact.Encode()
	if err != nil || len(raw) != storage.MaxContentPackageBytes {
		t.Fatalf("exact size %d: %v", len(raw), err)
	}
	path := filepath.Join(t.TempDir(), "package.json")
	if err := saveTransferFile(path, raw); err != nil {
		t.Fatal(err)
	}
	var got storage.ContentPackage
	if err := readContentPackageFile(path, &got); err != nil || len(got.Entries) != 2 {
		t.Fatalf("package rejected at the cap: %v", err)
	}
	artifact.Entries[1].Document.Title = "x"
	if _, err := artifact.Encode(); err == nil {
		t.Fatal("oversized package accepted")
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if err := readContentPackageFile(path, &got); err == nil {
		t.Fatal("reader accepted an extra byte")
	}
}

func TestContentPackageCLIContract(t *testing.T) {
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	sourceDSN, destinationDSN := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DESTINATION_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || sourceDSN == "" || destinationDSN == "" || sourceDSN == destinationDSN {
		t.Skip("content package CLI requires two distinct disposable databases")
	}
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	type installation struct {
		site, kind, actor uuid.UUID
		store             *storage.Store
		credential        string
		password          string
	}
	root := t.TempDir()
	field := uuid.New()
	open := func(name, dsn string) installation {
		t.Helper()
		site, kind := uuid.New(), uuid.New()
		must(storage.Migrate(ctx, engine, dsn))
		store, err := storage.Open(ctx, engine, dsn)
		must(err)
		t.Cleanup(func() { _ = store.Close() })
		password := uuid.NewString()
		actor, err := access.New(store).CreateUser(ctx, site, "package-admin", password, access.Admin, "", true)
		must(err)
		must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Key: "product", Namespace: "package", Label: "Product",
			Fields: []storage.FieldDefinition{{ID: field, Key: "related", Kind: "reference", ReferenceEditor: "article"}}}))
		credential := filepath.Join(root, name+".dsn")
		must(os.WriteFile(credential, []byte(dsn), 0600))
		return installation{site: site, kind: kind, actor: actor, store: store, credential: credential, password: password}
	}
	source, dest := open("source", sourceDSN), open("destination", destinationDSN)
	related := func(db installation, locale string) uuid.UUID {
		draft, err := db.store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: db.site, TypeID: db.kind,
			OwnerID: db.actor, EditorID: db.actor, Locale: locale, Title: "Related article", Body: []byte("[]")})
		must(err)
		return draft.ContentID
	}
	sourceRelated, destRelated := related(source, "en"), related(dest, "uk")
	register := func(db installation, locale, kind string) (uuid.UUID, uuid.UUID) {
		term, err := db.store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: db.site, Kind: kind, Locale: locale, Label: "Topic", Slug: "topic"})
		must(err)
		image, err := db.store.RegisterPrivateFileVersion(ctx, db.site, storage.PrivateFileVersion{
			Checksum: strings.Repeat("1", 64), Size: 100, ContentType: "image/png", Name: "Cover",
		})
		must(err)
		return term.ID, image.ID
	}
	sourceTerm, sourceCover := register(source, "en", "category")
	destTerm, destCover := register(dest, "uk", "category")
	incompatibleTerm, _ := register(dest, "uk", "tag")
	wrongLocaleTerm, _ := register(dest, "en", "category")
	createSection := func(db installation, locale string) content.SectionPin {
		must(db.store.EnableReusableSections(ctx, db.site))
		section, err := db.store.CreateDraft(ctx, storage.CreateDraftInput{
			SiteID: db.site, TypeID: storage.SectionTypeID(db.site), OwnerID: db.actor, EditorID: db.actor,
			Locale: locale, Title: "Local section",
			Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"Local section body"}}]}`),
		})
		must(err)
		return content.SectionPin{SectionID: section.ContentID, Revision: section.Revision}
	}
	sourcePin, destPin := createSection(source, "en"), createSection(dest, "uk")
	sourcePinKey := fmt.Sprintf("%s@%d", sourcePin.SectionID, sourcePin.Revision)
	blockID := uuid.New()
	sectionBody := func(pin content.SectionPin) []byte {
		raw, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{map[string]any{
			"id": blockID, "type": "core.section", "version": 1, "attrs": pin,
		}}})
		must(err)
		return raw
	}
	sourceDraft, err := source.store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: source.site, TypeID: source.kind,
		OwnerID: source.actor, EditorID: source.actor, Locale: "en", Title: "Portable product", Body: sectionBody(sourcePin),
		FeaturedImageVersionID: &sourceCover, TermIDs: []uuid.UUID{sourceTerm},
		Values: []storage.FieldValue{{ID: uuid.New(), FieldID: field, State: "scalar", Kind: "reference", Reference: &sourceRelated}}})
	must(err)
	write := func(name string, data any) string {
		t.Helper()
		file := filepath.Join(root, name)
		raw, err := json.Marshal(data)
		must(err)
		must(os.WriteFile(file, raw, 0600))
		return file
	}
	run := func(db installation, mode string, args ...string) []byte {
		t.Helper()
		prefix := []string{"pressprout", "--engine", string(engine), "--dsn-file", db.credential, "content", "package", mode,
			"--site-id", db.site.String(), "--actor-id", db.actor.String()}
		var output bytes.Buffer
		must(Run(ctx, append(prefix, args...), &output))
		return output.Bytes()
	}
	selections := write("selections.json", []storage.ContentPackageSelection{{ContentID: sourceDraft.ContentID, Revision: sourceDraft.Revision}})
	artifact := filepath.Join(root, "package.json")
	run(source, "export", "--selections", selections, "--output", artifact)
	target := storage.ContentPromotionTarget{SourceContentID: sourceDraft.ContentID, TypeID: dest.kind, Locale: "uk"}
	unmapped := write("unmapped.json", []storage.ContentPromotionTarget{target})
	var blockers storage.ContentPromotionPlan
	must(json.Unmarshal(run(dest, "preview", "--file", artifact, "--targets", unmapped), &blockers))
	if len(blockers.Entries[0].Dependencies) != 4 || len(blockers.Entries[0].Conflicts) != 4 {
		t.Fatalf("missing picker mapping was not reported: %+v", blockers)
	}
	target.Mappings.Articles = map[uuid.UUID]uuid.UUID{sourceRelated: destRelated}
	target.Mappings.Media = map[uuid.UUID]uuid.UUID{sourceCover: destCover}
	target.Mappings.Sections = map[string]content.SectionPin{sourcePinKey: destPin}
	for index, term := range []uuid.UUID{incompatibleTerm, wrongLocaleTerm} {
		target.Mappings.Terms = map[uuid.UUID]uuid.UUID{sourceTerm: term}
		invalid := write(fmt.Sprintf("invalid-term-%d.json", index), []storage.ContentPromotionTarget{target})
		var invalidPlan storage.ContentPromotionPlan
		must(json.Unmarshal(run(dest, "preview", "--file", artifact, "--targets", invalid), &invalidPlan))
		if !slices.Contains(invalidPlan.Entries[0].Conflicts, "mapped_taxonomy_term_unavailable") {
			t.Fatalf("package accepted an incompatible term: %+v", invalidPlan)
		}
	}
	target.Mappings.Terms = map[uuid.UUID]uuid.UUID{sourceTerm: destTerm}
	target.Mappings.Sections[sourcePinKey] = sourcePin
	unavailableSection := write("unavailable-section.json", []storage.ContentPromotionTarget{target})
	var sectionPlan storage.ContentPromotionPlan
	must(json.Unmarshal(run(dest, "preview", "--file", artifact, "--targets", unavailableSection), &sectionPlan))
	if !slices.Contains(sectionPlan.Entries[0].Conflicts, "mapped_section_unavailable") {
		t.Fatalf("package preview accepted a foreign section pin: %+v", sectionPlan)
	}
	target.Mappings.Sections[sourcePinKey] = destPin
	targets := write("targets.json", []storage.ContentPromotionTarget{target})
	var preview storage.ContentPromotionPlan
	must(json.Unmarshal(run(dest, "preview", "--file", artifact, "--targets", targets), &preview))
	if len(preview.Entries) != 1 || preview.Entries[0].Action != "create" || len(preview.Entries[0].Conflicts) != 0 {
		t.Fatalf("unexpected independent destination preview: %+v", preview)
	}
	args := []string{"--file", artifact, "--targets", targets, "--request-id", uuid.NewString(), "--expected-plan", preview.Fingerprint}
	initial := run(dest, "apply", args...)
	if repeated := run(dest, "apply", args...); !bytes.Equal(initial, repeated) {
		t.Fatal("replayed CLI apply returned a different committed receipt")
	}
	var receipt storage.ContentPromotionReceipt
	must(json.Unmarshal(initial, &receipt))
	id := receipt.Entries[0].ContentID
	status, err := dest.store.ContentStatus(ctx, dest.site, id)
	must(err)
	if status.PublishedRevision != nil || status.Locale != "uk" || status.DraftRevision != 1 {
		t.Fatalf("portable create changed the destination publication or locale: %+v", status)
	}
	created, err := dest.store.GetRevision(ctx, id, dest.kind, status.DraftRevision)
	must(err)
	if len(created.Values) != 1 || created.Values[0].Reference == nil || *created.Values[0].Reference != destRelated {
		t.Fatal("package create did not use the mapped destination article")
	}
	if created.FeaturedImageVersionID == nil || *created.FeaturedImageVersionID != destCover ||
		len(created.TermIDs) != 1 || created.TermIDs[0] != destTerm {
		t.Fatalf("package create did not use destination cover and taxonomy: %+v", created)
	}
	pins, err := content.SectionPinBlocks(created.Body)
	must(err)
	if pins[blockID] != destPin {
		t.Fatalf("package create did not use the exact destination section pin: %+v", pins)
	}
	const desk = "https://package-desk.example"
	handler, err := siteHandler(ctx, dest.site, uuid.New(), dest.store, siteConfig{
		public: "https://package-public.example", admin: desk, preview: "https://package-preview.example", themesDir: t.TempDir()})
	must(err)
	session, err := access.New(dest.store).SignIn(ctx, dest.site, "package-admin", dest.password)
	must(err)
	endpoint := "/api/v1/content/" + id.String() + "/promotion-link"
	api := func(method, path string, payload any) []byte {
		t.Helper()
		var raw []byte
		if payload != nil {
			var err error
			raw, err = json.Marshal(payload)
			must(err)
		}
		req := httptest.NewRequest(method, desk+path, bytes.NewReader(raw))
		req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: session.Token})
		req.Header.Set("Origin", desk)
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != 200 {
			t.Fatalf("promotion link %s returned status %d", method, response.Code)
		}
		return response.Body.Bytes()
	}
	packageBytes, err := os.ReadFile(artifact)
	must(err)
	var portable storage.ContentPackage
	must(json.Unmarshal(packageBytes, &portable))
	transfer := map[string]any{"package": portable, "targets": []storage.ContentPromotionTarget{target}}
	must(json.Unmarshal(api(http.MethodPost, "/api/v1/content-packages/preview", transfer), &preview))
	if preview.Entries[0].Action != "unchanged" {
		t.Fatalf("HTTP did not detect the existing accepted source revision: %+v", preview)
	}
	transfer["request_id"], transfer["expected_plan"] = uuid.New(), preview.Fingerprint
	apply := api(http.MethodPost, "/api/v1/content-packages/apply", transfer)
	if !bytes.Equal(apply, api(http.MethodPost, "/api/v1/content-packages/apply", transfer)) {
		t.Fatal("authenticated apply did not recover the exact receipt")
	}
	var link, detached storage.ContentPromotionLink
	must(json.Unmarshal(api(http.MethodGet, endpoint, nil), &link))
	if link.SourceSiteID != source.site || link.SourceContentID != sourceDraft.ContentID || link.SourceRevision != sourceDraft.Revision || !link.CanDetach {
		t.Fatalf("wrong independent source link: %+v", link)
	}
	must(json.Unmarshal(api(http.MethodDelete, endpoint, map[string]int64{
		"expected_version": link.ContentVersion, "expected_source_revision": link.SourceRevision,
	}), &detached))
	if !detached.Detached || detached.CanDetach {
		t.Fatalf("authenticated detach did not disable source updates: %+v", detached)
	}
}
