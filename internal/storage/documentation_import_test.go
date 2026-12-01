package storage

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/docbundle"
)

const documentationTopic = "get-started.first-article"
const documentationOtherTopic = "get-started.backup"

var documentationFirstRequest = uuid.MustParse("019ab080-0000-7000-8000-000000000091")

func documentationTestBody(intro, detail string) json.RawMessage {
	return rawPromotionValue(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{
		map[string]any{"id": "00000000-0000-4000-8000-000000000001", "type": "core.paragraph", "version": 1, "attrs": map[string]string{"text": intro}},
		map[string]any{"id": "00000000-0000-4000-8000-000000000002", "type": "core.paragraph", "version": 1, "attrs": map[string]string{"text": detail}},
	}})
}

func documentationTestBundle(revision int64) docbundle.Bundle {
	facts := strings.Repeat("a", 64)
	bundle := docbundle.Bundle{Format: docbundle.Format, Version: docbundle.Version, SoftwareRelease: "v0.1.0", DocsRevision: revision,
		SourceCommit: strings.Repeat("b", 40), RequiredLocales: docbundle.SupportedLocales(),
		Topics: []docbundle.Topic{{ID: documentationTopic, FactsSHA256: facts}, {ID: documentationOtherTopic, FactsSHA256: facts}}, Editions: []docbundle.Edition{}}
	for _, topic := range bundle.Topics {
		for _, locale := range bundle.RequiredLocales {
			title, intro, detail := "Source article", "Source intro 1", "Source detail 1"
			if topic.ID == documentationOtherTopic {
				title, intro = "Deleted documentation source", "PURGED-DOCUMENTATION-PAYLOAD"
			}
			if topic.ID == documentationTopic && locale == "en" {
				if revision >= 2 {
					detail = "Source detail 2"
				}
				if revision >= 3 {
					title, intro = "Source article 3", "Source intro 3"
				}
				if revision >= 4 {
					title = "Source article 4"
				}
				if revision >= 5 {
					title = "Source article 5"
				}
			}
			body := documentationTestBody(intro, detail)
			if locale == "uk" {
				title = "Перший допис"
				body = json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"00000000-0000-4000-8000-000000000003","type":"core.heading","version":2,"attrs":{"level":2,"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Незалежний текст","marks":[{"type":"bold"}]}]}]}}}]}`)
			}
			bundle.Editions = append(bundle.Editions, docbundle.Edition{TopicID: topic.ID, Locale: locale, Title: title, Body: body, FactsSHA256: facts, Status: docbundle.Approved})
		}
	}
	return bundle
}

func TestDocumentationImportInputAndMerge(t *testing.T) {
	in := DocumentationImportInput{SiteID: uuid.New(), ActorID: uuid.New(), TypeID: uuid.New(), Bundle: documentationTestBundle(1), TopicID: documentationTopic}
	prepared, err := prepareDocumentationInput(in)
	if err != nil || len(prepared.editions) != 30 || prepared.editions[0].Locale != "en" {
		t.Fatalf("full native-language batch: %v", err)
	}
	for _, invalid := range []DocumentationImportInput{
		{SiteID: in.SiteID, ActorID: in.ActorID, TypeID: in.TypeID, Bundle: in.Bundle, TopicID: "missing"},
		{SiteID: in.SiteID, ActorID: in.ActorID, TypeID: in.TypeID, Bundle: in.Bundle, TopicID: in.TopicID, Locales: []string{"en", "en"}},
		{SiteID: in.SiteID, ActorID: in.ActorID, TypeID: in.TypeID, Bundle: in.Bundle, TopicID: in.TopicID, Locales: []string{"eo"}},
		{SiteID: in.SiteID, ActorID: in.ActorID, TypeID: in.TypeID, Bundle: in.Bundle, TopicID: in.TopicID, InitialLayoutKey: "../layout"},
		{SiteID: in.SiteID, ActorID: in.ActorID, TypeID: in.TypeID, Bundle: in.Bundle, TopicID: in.TopicID, Choices: map[string]map[string]string{"en": {"title": "overwrite"}}},
	} {
		if _, err := prepareDocumentationInput(invalid); err == nil {
			t.Fatal("accepted invalid import selection")
		}
	}
	base := documentationSourceDocument{Title: "Source", Body: documentationTestBody("before", "detail")}
	current := Snapshot{Title: "Desk", Body: documentationTestBody("local", "detail")}
	work := documentationImportWork{baseline: base, current: current, state: documentationEditionState{Source: rawPromotionValue(base), Overrides: []byte("null")}, entry: DocumentationImportEntry{Action: "update"}}
	if err := new(Store).mergeDocumentationImport(&work, map[string]string{"title": "source", "body": "source"}); err != nil || len(work.entry.Conflicts) > 0 || work.merged.Title != base.Title || !reflect.DeepEqual(work.merged.Body, base.Body) {
		t.Fatalf("explicit unchanged-source reset failed: %v %+v", err, work.entry)
	}
	// The established content-promotion policy does not change for docs resets.
	merge := contentPromotionMerge{choices: map[string]string{"title": "source"}, used: map[string]bool{}, inherited: map[string]bool{}}
	_, err = merge.documents(ContentPromotionDocument{Title: "Source", Body: base.Body}, ContentPromotionDocument{Title: "Source", Body: base.Body}, ContentPromotionDocument{Title: "Desk", Body: base.Body}, nil)
	if err != nil || !slices.Contains(merge.conflicts, "unknown_or_unchanged_choice:title") {
		t.Fatal("documentation reset changed existing promotion semantics")
	}
}

func TestDocumentationImportBaselineBound(t *testing.T) {
	body := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"00000000-0000-4000-8000-000000000001","type":"core.paragraph","version":1,"attrs":{"text":"`)
	body = append(body, strings.Repeat("<>&", (docbundle.MaxBodyBytes-len(body)-20)/3)...)
	body = append(body, []byte(`"}}]}`)...)
	source := documentationSourceDocument{Title: strings.Repeat(`"\`, 512), Body: body}
	bundle := documentationTestBundle(1)
	bundle.Editions[0].Title, bundle.Editions[0].Body = source.Title, source.Body
	if err := docbundle.Validate(bundle, docbundle.Draft); err != nil {
		t.Fatal(err)
	}
	var err error
	source.Body, err = validatedJSON(source.Body)
	if err != nil {
		t.Fatal(err)
	}
	raw := documentationSourceJSON(source)
	if len(raw) > docbundle.MaxEditionBytes {
		t.Fatal("valid body and escaped title exceeded the retained baseline envelope")
	}
	var restored documentationSourceDocument
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	normalized, err := validatedJSON(restored.Body)
	if err != nil || len(restored.Body) > docbundle.MaxBodyBytes || restored.Title != source.Title || string(normalized) != string(source.Body) {
		t.Fatal("baseline encoding expanded or changed the native body")
	}
}

func TestDocumentationImportContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v want %v", err, expected)
		}
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, 263)
	for boundary := uint(264); boundary <= 266; boundary++ {
		migrateUpgradeFixture(t, ctx, engine, dsn, boundary)
		if boundary < 266 && store.CheckSchema(ctx) == nil {
			t.Fatal("incomplete documentation migration exposed a ready installation")
		}
	}
	must(Migrate(ctx, engine, dsn))
	actor, err := store.CreateSiteUser(ctx, contractSite, "documentation-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	fieldID, occurrenceID := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "documentation", Key: "article", Label: "Documentation", Fields: []FieldDefinition{{ID: fieldID, Key: "desk-note", Kind: "text"}}}))
	in := DocumentationImportInput{SiteID: contractSite, ActorID: actor, TypeID: contractType, Bundle: documentationTestBundle(1), TopicID: documentationTopic, InitialLayoutKey: "doc"}
	plan := func(input DocumentationImportInput) DocumentationImportPlan {
		t.Helper()
		p, err := store.PlanDocumentationImport(ctx, input)
		must(err)
		return p
	}
	apply := func(input DocumentationImportInput, request uuid.UUID, p DocumentationImportPlan) DocumentationImportReceipt {
		t.Helper()
		r, err := store.ApplyDocumentationImport(ctx, input, request, p.PlanSHA256)
		must(err)
		return r
	}
	entry := func(receipt DocumentationImportReceipt, locale string) DocumentationImportDraft {
		t.Helper()
		for _, e := range receipt.Entries {
			if e.Locale == locale {
				return e
			}
		}
		t.Fatal("missing receipt locale")
		return DocumentationImportDraft{}
	}
	initialPlan := plan(in)
	var count int
	must(store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM documentation_import_releases").Scan(&count))
	if count != 0 {
		t.Fatal("preview reserved release state")
	}
	// Unsupported translation semantics and required values are preview conflicts,
	// rather than partially initialized content or a schema mutation.
	for index, policy := range []string{TranslationShared, TranslationCopyOnce, TranslationExcluded, "required"} {
		typ := uuid.New()
		field := FieldDefinition{ID: uuid.New(), Key: "fixture", Kind: "text", TranslationPolicy: policy}
		if policy == "required" {
			field.TranslationPolicy, field.Required = "", true
		}
		must(store.ProvisionType(ctx, TypeDefinition{SiteID: in.SiteID, TypeID: typ, Namespace: "documentation", Key: "policy-" + string(rune('a'+index)), Label: "Policy fixture", Fields: []FieldDefinition{field}}))
		unsupported := in
		unsupported.TypeID, unsupported.Bundle, unsupported.Locales = typ, documentationTestBundle(1), []string{"en"}
		unsupported.Bundle.SoftwareRelease = "v0.3.0"
		p := plan(unsupported)
		if policy == "required" {
			if len(p.Entries) != 1 || !slices.Contains(p.Entries[0].Conflicts, "schema_requires_values") {
				t.Fatal("required schema values were not checked before writes")
			}
		} else if !slices.Contains(p.Conflicts, "unsupported_translation_field_policy") {
			t.Fatal("special translation policy was silently adopted")
		}
		_, err := store.ApplyDocumentationImport(ctx, unsupported, uuid.New(), p.PlanSHA256)
		want(err, ErrDocumentationImportConflict)
	}
	first := apply(in, documentationFirstRequest, initialPlan)
	if len(first.Entries) != 30 {
		t.Fatal("one-topic import did not cover all 30 supplied editions")
	}
	// A separately installed site receives distinct native identities from the
	// same portable logical release/topic/locale, without exporting live UUIDs.
	otherSite, otherType := uuid.New(), uuid.New()
	otherActor, err := store.CreateSiteUser(ctx, otherSite, "documentation-other", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: otherSite, TypeID: otherType, Namespace: "documentation", Key: "article", Label: "Other installation"}))
	otherInput := in
	otherInput.SiteID, otherInput.TypeID, otherInput.ActorID, otherInput.Locales = otherSite, otherType, otherActor, []string{"en"}
	otherReceipt := apply(otherInput, uuid.New(), plan(otherInput))
	if otherReceipt.Entries[0].ContentID == first.Entries[0].ContentID {
		t.Fatal("documentation identity crossed installations")
	}
	reserved := in
	reserved.Bundle, reserved.Locales = documentationTestBundle(1), []string{"en"}
	reserved.Bundle.SoftwareRelease = "v0.4.0"
	reservedID := documentationContentID(in.SiteID, "v0.4.0", in.TopicID, "en")
	_, err = store.CreateDraft(ctx, CreateDraftInput{SiteID: in.SiteID, TypeID: in.TypeID, ContentID: reservedID, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Unrelated native draft", Body: documentationTestBody("unrelated", "retained")})
	must(err)
	rp := plan(reserved)
	if !slices.Contains(rp.Entries[0].Conflicts, "unowned_destination_article") {
		t.Fatal("unrelated article identity was adopted")
	}
	_, err = store.ApplyDocumentationImport(ctx, reserved, uuid.New(), rp.PlanSHA256)
	want(err, ErrDocumentationImportConflict)
	group := first.Entries[0].TranslationGroupID
	for _, draft := range first.Entries {
		if draft.TranslationGroupID != group || draft.Revision != 1 {
			t.Fatal("native translations split or gained unexpected revisions")
		}
		status, err := store.ContentStatus(ctx, in.SiteID, draft.ContentID)
		must(err)
		if status.PublishedRevision != nil {
			t.Fatal("draft import published an edition")
		}
	}
	if replay := apply(in, documentationFirstRequest, initialPlan); !reflect.DeepEqual(first, replay) {
		t.Fatal("request replay changed the committed receipt")
	}
	unchanged := apply(in, uuid.New(), plan(in))
	if !reflect.DeepEqual(first.Entries, unchanged.Entries) {
		t.Fatal("identical import created new revisions")
	}
	_, err = store.ApplyDocumentationImport(ctx, in, documentationFirstRequest, strings.Repeat("a", 64))
	want(err, ErrConflict)
	en := entry(first, "en")
	pub, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: in.SiteID, ContentID: en.ContentID, ActorID: actor, ExpectedVersion: en.Version}, HostID: contractHost, Revision: 1, Path: "/en/documentation-original", Visibility: "public"})
	must(err)
	menu, err := store.SaveNavigationMenu(ctx, in.SiteID, actor, "en", "documentation-fixture", 0, []NavigationEntry{{Label: "Existing editorial menu", ContentID: &en.ContentID}})
	must(err)
	save := func(title, intro, detail string) Snapshot {
		t.Helper()
		status, err := store.ContentStatus(ctx, in.SiteID, en.ContentID)
		must(err)
		layout := "desk-layout"
		note := "Desk-only field value"
		snapshot, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: en.ContentID, TypeID: in.TypeID, EditorID: actor, ExpectedVersion: status.Version, Title: title, Slug: "desk-slug", LayoutKey: &layout, Body: documentationTestBody(intro, detail), Values: []FieldValue{{ID: occurrenceID, FieldID: fieldID, Kind: "text", State: "scalar", Text: &note}}})
		must(err)
		return snapshot
	}
	local := save("Desk title", "Desk intro", "Source detail 1")
	in.Bundle = documentationTestBundle(2)
	in.Locales = []string{"en", "uk"}
	stale := plan(in)
	local = save("Desk title changed again", "Desk intro", "Source detail 1")
	_, err = store.ApplyDocumentationImport(ctx, in, uuid.New(), stale.PlanSHA256)
	want(err, ErrDocumentationImportPrecondition)
	merged := apply(in, uuid.New(), plan(in))
	en = entry(merged, "en")
	latest, err := store.GetRevision(ctx, en.ContentID, in.TypeID, en.Revision)
	must(err)
	if latest.Title != local.Title || !strings.Contains(string(latest.Body), "Desk intro") || !strings.Contains(string(latest.Body), "Source detail 2") || latest.Slug != "desk-slug" || latest.LayoutKey != "desk-layout" || !reflect.DeepEqual(latest.Values, local.Values) {
		t.Fatal("three-way import replaced unrelated Desk work")
	}
	stillPublic, _, err := store.ResolvePublic(ctx, in.SiteID, contractHost, "/en/documentation-original")
	must(err)
	if stillPublic.Revision != pub.Revision {
		t.Fatal("correction changed the published selection")
	}
	afterMenu, err := store.NavigationMenu(ctx, in.SiteID, "en", "documentation-fixture")
	must(err)
	if !reflect.DeepEqual(menu, afterMenu) {
		t.Fatal("import rewrote an unrelated native menu")
	}
	regressed := in
	regressed.Bundle = documentationTestBundle(1)
	p := plan(regressed)
	if !slices.Contains(p.Conflicts, "correction_revision_regression") {
		t.Fatal("correction regression was accepted")
	}
	_, err = store.ApplyDocumentationImport(ctx, regressed, uuid.New(), p.PlanSHA256)
	want(err, ErrDocumentationImportConflict)
	reused := in
	reused.Bundle = documentationTestBundle(2)
	reused.Bundle.Editions[0].Title = "Different artifact at the same correction"
	p = plan(reused)
	if !slices.Contains(p.Conflicts, "correction_revision_reused") {
		t.Fatal("correction revision was not immutable")
	}
	in.Choices = map[string]map[string]string{"en": {"title": "source", "body": "source"}}
	reset := apply(in, uuid.New(), plan(in))
	en = entry(reset, "en")
	latest, err = store.GetRevision(ctx, en.ContentID, in.TypeID, en.Revision)
	must(err)
	if latest.Title != "Source article" || strings.Contains(string(latest.Body), "Desk intro") {
		t.Fatal("explicit source reset did not remove local overrides")
	}
	save("Conflicting Desk title", "Source intro 1", "Source detail 2")
	in.Bundle = documentationTestBundle(3)
	in.Choices = nil
	p = plan(in)
	if !slices.ContainsFunc(p.Entries, func(e DocumentationImportEntry) bool { return slices.Contains(e.Conflicts, "concurrent_change:title") }) {
		t.Fatal("conflicting title did not require a reviewed choice")
	}
	_, err = store.ApplyDocumentationImport(ctx, in, uuid.New(), p.PlanSHA256)
	want(err, ErrDocumentationImportConflict)
	in.Choices = map[string]map[string]string{"en": {"title": "local"}}
	apply(in, uuid.New(), plan(in))
	in.Bundle = documentationTestBundle(4)
	in.Choices = nil
	p = plan(in)
	if len(p.Conflicts) != 0 || slices.ContainsFunc(p.Entries, func(e DocumentationImportEntry) bool { return len(e.Conflicts) > 0 }) {
		t.Fatal("accepted local override was not retained")
	}
	apply(in, uuid.New(), p)
	// Corpus progress is bounded per topic and can resume with the same artifact.
	backup := in
	backup.TopicID = documentationOtherTopic
	backup.Locales = nil
	backupReceipt := apply(backup, uuid.New(), plan(backup))
	if backupReceipt.Entries[0].TranslationGroupID == group {
		t.Fatal("different topics shared a native translation group")
	}
	// Failure after one edition rolls back drafts, group, baseline and receipt.
	interrupted := in
	interrupted.Bundle = documentationTestBundle(5)
	interrupted.Bundle.SoftwareRelease = "v0.2.0"
	interrupted.Locales = []string{"en", "uk"}
	ip := plan(interrupted)
	failure := errors.New("fixture interrupted inside atomic topic batch")
	store.provisionHook = func(stage string) error {
		if stage == "documentation-import:after-edition" {
			return failure
		}
		return nil
	}
	request := uuid.New()
	_, err = store.ApplyDocumentationImport(ctx, interrupted, request, ip.PlanSHA256)
	want(err, failure)
	store.provisionHook = nil
	must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM documentation_import_releases WHERE site_id=? AND software_release=?"), store.id(in.SiteID), "v0.2.0").Scan(&count))
	if count != 0 {
		t.Fatal("failed topic batch retained a release journal")
	}
	for _, e := range ip.Entries {
		_, err := store.ContentStatus(ctx, in.SiteID, e.ContentID)
		want(err, ErrNotFound)
	}
	apply(interrupted, request, ip)
	// Live operator grants are rechecked, including idempotent replay.
	must(store.ChangeSiteUserGrant(ctx, in.SiteID, "documentation-operator", UserGrant{Role: "editor"}))
	_, err = store.PlanDocumentationImport(ctx, in)
	want(err, ErrDocumentationImportForbidden)
	_, err = store.ApplyDocumentationImport(ctx, DocumentationImportInput{SiteID: in.SiteID, ActorID: actor, TypeID: in.TypeID, Bundle: documentationTestBundle(1), TopicID: documentationTopic, InitialLayoutKey: "doc"}, documentationFirstRequest, initialPlan.PlanSHA256)
	want(err, ErrDocumentationImportForbidden)
	must(store.ChangeSiteUserGrant(ctx, in.SiteID, "documentation-operator", UserGrant{Role: "admin"}))
	// Native purge scrubs source payload while retaining an identity tombstone.
	deleted := entry(backupReceipt, "en")
	status, err := store.ContentStatus(ctx, in.SiteID, deleted.ContentID)
	must(err)
	trashed, err := store.Trash(ctx, PublicationChange{SiteID: in.SiteID, ContentID: deleted.ContentID, ActorID: actor, ExpectedVersion: status.Version})
	must(err)
	_, err = store.PurgeTrashedContent(ctx, PurgeContentInput{SiteID: in.SiteID, ContentID: deleted.ContentID, ActorID: actor, ExpectedVersion: trashed.Version})
	must(err)
	var source, overrides []byte
	var purged bool
	must(store.db.QueryRowContext(ctx, store.bind("SELECT source_document,override_paths,purged FROM documentation_import_editions WHERE site_id=? AND content_id=?"), store.id(in.SiteID), store.id(deleted.ContentID)).Scan(&source, &overrides, &purged))
	if !purged || source != nil || overrides != nil {
		t.Fatal("purge retained a documentation title/body/override payload")
	}
	// A tombstone pointing at a newly live identity must also fail recovery
	// validation, even when its retained content columns are correctly empty.
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE documentation_import_editions SET content_id=? WHERE site_id=? AND content_id=?"), store.id(reservedID), store.id(in.SiteID), store.id(deleted.ContentID))
	must(err)
	if err := store.VerifyDocumentationImports(ctx); err == nil {
		t.Fatal("restore verifier accepted a live/resurrected tombstone identity")
	}
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE documentation_import_editions SET content_id=? WHERE site_id=? AND content_id=?"), store.id(deleted.ContentID), store.id(in.SiteID), store.id(reservedID))
	must(err)
	backup.Locales = []string{"en"}
	p = plan(backup)
	if len(p.Entries) != 1 || !slices.Contains(p.Entries[0].Conflicts, "destination_purged") {
		t.Fatal("purged source identity was silently recreated")
	}
	_, err = store.ApplyDocumentationImport(ctx, backup, uuid.New(), p.PlanSHA256)
	want(err, ErrDocumentationImportConflict)
	must(store.VerifyDocumentationImports(ctx))
	// Historical receipt shape cannot smuggle a retained title/body payload.
	must(store.db.QueryRowContext(ctx, store.bind("SELECT receipt FROM documentation_import_receipts WHERE site_id=? AND request_id=?"), store.id(in.SiteID), store.id(documentationFirstRequest)).Scan(&source))
	malformed := strings.TrimSuffix(string(source), "}") + `,"body":"retained"}`
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE documentation_import_receipts SET receipt=? WHERE site_id=? AND request_id=?"), malformed, store.id(in.SiteID), store.id(documentationFirstRequest))
	must(err)
	if err := store.VerifyDocumentationImports(ctx); err == nil {
		t.Fatal("restore verifier accepted hidden retained receipt payload")
	}
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE documentation_import_receipts SET receipt=? WHERE site_id=? AND request_id=?"), string(source), store.id(in.SiteID), store.id(documentationFirstRequest))
	must(err)
	// Two serving instances cannot both apply a stale reviewed correction.
	other, err := Open(ctx, engine, dsn)
	must(err)
	defer other.Close()
	race := in
	race.Bundle = documentationTestBundle(5)
	rp = plan(race)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, instance := range []*Store{store, other} {
		wg.Go(func() {
			_, err := instance.ApplyDocumentationImport(ctx, race, uuid.New(), rp.PlanSHA256)
			results <- err
		})
	}
	wg.Wait()
	close(results)
	wins, conflicts := 0, 0
	for err := range results {
		if err == nil {
			wins++
		} else if errors.Is(err, ErrDocumentationImportPrecondition) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("race wins=%d conflicts=%d", wins, conflicts)
	}
	// Concurrent delivery of one request returns one exact committed receipt,
	// including the first import when no release row exists to lock yet.
	race.Bundle.SoftwareRelease = "v0.5.0"
	race.Locales = []string{"en", "uk"}
	rp = plan(race)
	sameRequest := uuid.New()
	receipts := make(chan DocumentationImportReceipt, 2)
	errors := make(chan error, 2)
	for _, instance := range []*Store{store, other} {
		wg.Go(func() {
			r, err := instance.ApplyDocumentationImport(ctx, race, sameRequest, rp.PlanSHA256)
			receipts <- r
			errors <- err
		})
	}
	wg.Wait()
	for range 2 {
		must(<-errors)
	}
	if !reflect.DeepEqual(<-receipts, <-receipts) {
		t.Fatal("concurrent request replay produced different receipts")
	}
	must(store.VerifyDocumentationImports(ctx))
	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	}
	for _, file := range []string{"000266_documentation_import_receipts", "000265_documentation_import_editions", "000264_documentation_imports"} {
		statement, err := coreMigrations.ReadFile("migrations/" + family + "/" + file + ".down.sql")
		must(err)
		if engine == PostgreSQL {
			_, err = store.db.ExecContext(ctx, string(statement))
		} else {
			err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
		}
		if err == nil || !strings.Contains(err.Error(), "retained documentation imports require a verified pre-update backup") {
			t.Fatalf("populated downgrade %s was not guarded: %v", file, err)
		}
	}
	must(store.VerifyDocumentationImports(ctx))
}

func TestDocumentationImportRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	if err := store.VerifyDocumentationImports(ctx); err != nil {
		t.Fatal(err)
	}
	var actor uuid.UUID
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT user_id FROM site_users WHERE site_id=? AND username=?"), store.id(contractSite), "documentation-operator").Scan(&actor); err != nil {
		t.Fatal(err)
	}
	var original DocumentationImportReceipt
	var raw []byte
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT receipt FROM documentation_import_receipts WHERE site_id=? AND request_id=?"), store.id(contractSite), store.id(documentationFirstRequest)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &original); err != nil {
		t.Fatal(err)
	}
	in := DocumentationImportInput{SiteID: contractSite, ActorID: actor, TypeID: contractType, Bundle: documentationTestBundle(1), TopicID: documentationTopic, InitialLayoutKey: "doc"}
	replayed, err := store.ApplyDocumentationImport(ctx, in, documentationFirstRequest, original.PlanSHA256)
	if err != nil || !reflect.DeepEqual(original, replayed) {
		t.Fatalf("native restore lost retry identity: %v", err)
	}
	in.Bundle = documentationTestBundle(6)
	in.Locales = []string{"en", "uk"}
	plan, err := store.PlanDocumentationImport(ctx, in)
	if err != nil || len(plan.Conflicts) != 0 || slices.ContainsFunc(plan.Entries, func(e DocumentationImportEntry) bool { return len(e.Conflicts) > 0 }) {
		t.Fatalf("native restore lost source/base/current history: %+v %v", plan, err)
	}
	if _, err := store.ApplyDocumentationImport(ctx, in, uuid.New(), plan.PlanSHA256); err != nil {
		t.Fatal(err)
	}
	id := documentationContentID(contractSite, "v0.1.0", documentationOtherTopic, "en")
	var source, overrides []byte
	var purged bool
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT source_document,override_paths,purged FROM documentation_import_editions WHERE site_id=? AND content_id=?"), store.id(contractSite), store.id(id)).Scan(&source, &overrides, &purged); err != nil || !purged || source != nil || overrides != nil {
		t.Fatal("native restore lost the scrubbed purge tombstone", err)
	}
}
