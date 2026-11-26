package storage

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSearchExcerptContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "contract", Key: "story", Label: "Story"}))
	block := uuid.New()
	body := func(excerpt string) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":"visibleparagraph"}}],"excerpt":%q}`, block, excerpt)
	}
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Title: "Authored article", Locale: "en", Body: body("Відкриття authoredonly")})
	must(err)
	status := func() ContentStatus {
		t.Helper()
		state, err := s.ContentStatus(ctx, site, draft.ContentID)
		must(err)
		return state
	}
	publish := func(revision int64) {
		t.Helper()
		_, err := s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor,
			ExpectedVersion: status().Version}, HostID: host, Path: "/en/story", Revision: revision, Visibility: "public"})
		must(err)
	}
	edit := func(text string) Snapshot {
		t.Helper()
		snapshot, err := s.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor,
			ExpectedVersion: status().Version, Title: draft.Title, Body: body(text)})
		must(err)
		return snapshot
	}
	check := func(text string, wantDraft, wantPublic bool) {
		t.Helper()
		desk, err := s.SearchEditorial(ctx, EditorialScope{SiteID: site, ContentID: draft.ContentID, Locale: "en"}, uuid.Nil, 1, text)
		must(err)
		public, err := s.SearchPublished(ctx, ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 1}, text)
		must(err)
		if (len(desk) == 1) != wantDraft || (len(public) == 1) != wantPublic {
			t.Fatalf("search %q produced %d draft and %d public matches", text, len(desk), len(public))
		}
	}
	publish(draft.Revision)
	check("ВІДКРИТТЯ visibleparagraph article", true, true)
	current := edit("draftonly")
	check("authoredonly", false, true)
	check("draftonly", true, false)
	publish(current.Revision)
	check("authoredonly", false, false)
	check("draftonly", true, true)
	empty := edit("")
	publish(empty.Revision)
	check("draftonly", false, false)
	check("visibleparagraph", true, true)
	// An editor can publish an older reviewed revision while keeping a newer
	// draft. The index must fall back to the older body in this case.
	publish(draft.Revision)
	check("authoredonly", false, true)
	check("visibleparagraph", true, true)
	t.Run("definition_fallback", func(t *testing.T) {
		testPublicDefinitionSearch(t, ctx, s)
	})
}

func testPublicDefinitionSearch(t *testing.T, ctx context.Context, s *Store) {
	t.Helper()
	site, host, kind, actor, bucket := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	clock, originalNow := s.now().UTC(), s.now
	s.now = func() time.Time {
		clock = clock.Add(time.Second)
		return clock
	}
	defer func() { s.now = originalNow }()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "contract", Key: "definition", Label: "Definition",
		Fields: []FieldDefinition{{ID: bucket, Key: "bucket", Kind: "text", Filterable: true}}}))
	publish := func(locale, title, value, visibility string, targetHost uuid.UUID) PublishedItem {
		t.Helper()
		draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Title: title,
			Locale: locale, Body: []byte("[]"), Values: []FieldValue{{ID: uuid.New(), FieldID: bucket, Kind: "text", State: "scalar", Text: &value}}})
		must(err)
		item, err := s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID,
			ActorID: actor, ExpectedVersion: draft.Version}, HostID: targetHost, Path: "/" + locale + "/" + draft.ContentID.String(),
			Revision: draft.Revision, Visibility: visibility})
		must(err)
		return item
	}
	older := publish("en", "FieldBook desktop guide", "include", "public", host)
	newer := publish("en", "FieldBook desktop examples", "include", "public", host)
	publish("en", "FieldBook alone", "include", "public", host)
	publish("en", "What is FieldBook desktop", "include", "private", host)
	publish("en", "What is FieldBook desktop", "include", "public", uuid.New())
	publish("uk", "What is FieldBook desktop", "include", "public", host)
	seedone := publish("uk", "SeedOne посібник", "include", "public", host)
	publish("en", "SeedOne introduction", "include", "public", host)

	query := ArchiveQuery{SiteID: site, HostID: host, TypeID: kind, Locale: "en", Limit: 1}
	check := func(q ArchiveQuery, text string, subjectCursor, usedSubject bool, id uuid.UUID) {
		t.Helper()
		items, subject, err := s.SearchPublishedPage(ctx, q, text, subjectCursor)
		must(err)
		if subject != usedSubject || (id == uuid.Nil && len(items) != 0) ||
			(id != uuid.Nil && (len(items) != 1 || items[0].ContentID != id)) {
			t.Fatalf("query %q used subject=%t and returned %v, want subject=%t and %s", text, subject, items, usedSubject, id)
		}
	}
	const question = "What is FieldBook desktop?"
	check(query, question, false, true, newer.ContentID)
	check(query, "ordinary words FieldBook", false, false, uuid.Nil)
	uk := query
	uk.Locale = "uk"
	check(uk, "що таке seedone", false, true, seedone.ContentID)
	literalOnly, err := s.SearchPublishedLiteral(ctx, query, question)
	must(err)
	if len(literalOnly) != 0 {
		t.Fatal("healthy lexical candidates used the optional definition fallback")
	}

	literal := publish("en", "What is FieldBook desktop", "exclude", "public", host)
	check(query, question, false, false, literal.ContentID)
	filtered := query
	filtered.Filter = &FilterExpr{Op: "eq", FieldID: bucket, Value: "include"}
	check(filtered, question, false, true, newer.ContentID)
	relaxedPage := query
	relaxedPage.After = &ArchiveCursor{ContentID: newer.ContentID, PublishedAt: newer.PublishedAt}
	check(relaxedPage, question, true, true, older.ContentID)
	relaxedPage.After = &ArchiveCursor{ContentID: older.ContentID, PublishedAt: older.PublishedAt}
	check(relaxedPage, question, true, true, uuid.Nil)
	literalPage := query
	literalPage.After = &ArchiveCursor{ContentID: literal.ContentID, PublishedAt: literal.PublishedAt}
	check(literalPage, question, false, false, uuid.Nil)
	_, err = s.Trash(ctx, PublicationChange{SiteID: site, ContentID: literal.ContentID, ActorID: actor, ExpectedVersion: 2})
	must(err)
	check(literalPage, question, false, false, uuid.Nil)
	if _, _, err := s.SearchPublishedPage(ctx, query, question, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted a subject continuation without a cursor: %v", err)
	}
	if _, _, err := s.SearchPublishedPage(ctx, literalPage, "FieldBook", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted a subject continuation for a non-definition query: %v", err)
	}
}

func TestSearchExcerptUpgrade(t *testing.T) {
	ctx, s, engine, dsn := openUpgradeFixture(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(Migrate(ctx, engine, dsn))
	site, kind, actor, host := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "contract", Key: "story", Label: "Story"}))
	var first, last uuid.UUID
	for i := 1; i <= searchUpgradeBatch+1; i++ {
		id := uuid.UUID{0: 1, 15: byte(i)}
		body := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"excerpt":"backfilled"}`)
		if i > searchUpgradeBatch {
			last = id
			body = []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"\u0065xcerpt":"escapedexcerpt"}`)
		}
		d, err := s.CreateDraft(ctx, CreateDraftInput{ContentID: id, SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Title: "Ordinary title", Locale: "en", Body: body})
		must(err)
		if i == 1 {
			first = id
			_, err := s.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: site, ContentID: id, ActorID: actor,
				ExpectedVersion: d.Version}, HostID: host, Path: "/en/first", Revision: d.Revision, Visibility: "public"})
			must(err)
			state, err := s.ContentStatus(ctx, site, id)
			must(err)
			_, err = s.SaveDraft(ctx, SaveDraftInput{ContentID: id, TypeID: kind, EditorID: actor, ExpectedVersion: state.Version,
				Title: d.Title, Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"excerpt":"distinctdraft"}`)})
			must(err)
		}
	}
	unaffected, err := s.CreateDraft(ctx, CreateDraftInput{ContentID: uuid.UUID{0: 1, 15: 100}, SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Title: "Unaffected", Locale: "en", Body: []byte(`[{"type":"paragraph","text":"normal legacy","excerpt":"nesteddecoy"}]`)})
	must(err)
	checkDesk := func(id uuid.UUID, term string, want int) {
		t.Helper()
		rows, err := s.SearchEditorial(ctx, EditorialScope{SiteID: site, ContentID: id}, uuid.Nil, 1, term)
		must(err)
		if len(rows) != want {
			t.Fatalf("draft %s search %q matched %d items, want %d", id, term, len(rows), want)
		}
	}
	checkPublic := func(term string, want int, historical bool) {
		t.Helper()
		rows, err := s.SearchPublished(ctx, ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 1, omitExcerpt: historical}, term)
		must(err)
		if len(rows) != want {
			t.Fatalf("public search %q matched %d items, want %d", term, len(rows), want)
		}
	}
	downgrade := func() {
		t.Helper()
		migrateUpgradeFixture(t, ctx, engine, dsn, 178)
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM storage_upgrades WHERE upgrade_key='search-v1'", 0)
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_search_documents", 1)
		checkDesk(unaffected.ContentID, "normal legacy", 1)
		must(s.upgradeSearchLegacy(ctx))
		checkDesk(first, "ordinary title", 1)
		checkDesk(first, "distinctdraft", 0)
		checkPublic("backfilled", 0, true)
	}
	downgrade()
	migrateUpgradeFixture(t, ctx, engine, dsn, 179)
	if err := s.CheckSchema(ctx); err == nil {
		t.Fatal("search became ready before excerpt backfill")
	}
	stop := errors.New("stop after committed excerpt search batch")
	s.provisionHook = func(point string) error {
		if point == "search-excerpt-upgrade.batch" {
			return stop
		}
		return nil
	}
	err = s.UpgradeSearch(ctx)
	s.provisionHook = nil
	if !errors.Is(err, stop) {
		t.Fatalf("populated upgrade did not stop at checkpoint: %v", err)
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM content_search_documents WHERE excerpt_indexed", searchUpgradeBatch+1)
	checkpoint := searchExcerptCheckpointPrefix + (uuid.UUID{0: 1, 15: searchUpgradeBatch}).String()
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM storage_upgrades WHERE upgrade_key=? AND completed_at IS NULL", 1, checkpoint)
	if err := s.CheckSchema(ctx); err == nil {
		t.Fatal("interrupted search upgrade became ready")
	}
	checkDesk(last, "escapedexcerpt", 0)
	must(Migrate(ctx, engine, dsn))
	must(s.CheckSchema(ctx))
	checkDesk(first, "distinctdraft ordinary", 1)
	checkDesk(first, "backfilled", 0)
	checkPublic("backfilled ordinary", 1, false)
	checkPublic("distinctdraft", 0, false)
	checkDesk(last, "escapedexcerpt", 1)
	checkDesk(unaffected.ContentID, "nesteddecoy", 0)
	if engine != PostgreSQL {
		// Simulate interruption after the down migration commits its data
		// cleanup and before it drops the marker column.
		must((mysqlMigrationDriver{db: s.db, ctx: ctx}).discardExcerptSearchProjections())
		if err := s.CheckSchema(ctx); err == nil {
			t.Fatal("downgrade cleanup left incomplete search projections ready")
		}
	}
	downgrade()
}
