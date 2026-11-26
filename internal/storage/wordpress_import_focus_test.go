package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestWordPressImportSEOFocusContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	t.Run("ownership", func(t *testing.T) {
		testWordPressImportSEOFocusOwnership(t, ctx, store, engine, dsn)
	})
	t.Run("concurrent_replacement", func(t *testing.T) {
		testWordPressImportSEOFocusRace(t, ctx, store)
	})
}

func testWordPressImportSEOFocusOwnership(t *testing.T, ctx context.Context, store *Store, engine Engine, dsn string) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, kind := uuid.New(), uuid.New()
	admin, err := store.CreateSiteUser(ctx, site, "import-focus", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "focus", Key: "article", Label: "Article"}))
	input := WordPressImportInput{SourceKey: "legacy-focus", ExternalID: 20,
		Fingerprint: sha256.Sum256([]byte("same document")),
		Draft: CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: admin, EditorID: admin,
			Locale: "en", Title: "Story", Body: []byte("[]")}}
	run := func(in WordPressImportInput) WordPressImportResult {
		t.Helper()
		result, err := store.ImportWordPressItem(ctx, in)
		must(err)
		return result
	}
	old := run(input)
	manual := SEOFocusGroups{Phrases: []string{"Manual private focus"}}
	_, err = store.SetArticleSEOFocusGroups(ctx, site, old.ContentID, admin, 0, manual)
	must(err)
	// A 179 import checkpoint has no ownership record. The primary focus
	// row and existing content checkpoint both survive the two migrations.
	migrateUpgradeFixture(t, ctx, engine, dsn, 180)
	migrateUpgradeFixture(t, ctx, engine, dsn, 179)
	must(Migrate(ctx, engine, dsn))
	check := func(id uuid.UUID, version int64, want SEOFocusGroups) {
		t.Helper()
		focus, err := store.ArticleSEOFocus(ctx, site, id, admin)
		must(err)
		if focus.Version != version || !equalSEOFocusGroups(focus.groups(), want) {
			t.Fatalf("focus = %+v, want private version %d and %+v", focus, version, want)
		}
	}
	check(old.ContentID, 1, manual)
	checkResult := func(got, original WordPressImportResult, updated bool) {
		t.Helper()
		if got.Action != "unchanged" || got.ContentID != original.ContentID || got.Revision != original.Revision ||
			got.Version != original.Version || got.SEOFocusUpdated != updated {
			t.Fatalf("focus-only import changed article state or reported the wrong update: %+v", got)
		}
	}
	checkResult(run(input), old, false)
	input.SEOFocus = &SEOFocusGroups{}
	checkResult(run(input), old, false)
	check(old.ContentID, 1, manual)
	input.SEOFocus = &manual
	checkResult(run(input), old, false)
	source := SEOFocusGroups{Phrases: []string{"Source focus"}, Related: [][]string{{"Related target", "Synonym"}}}
	input.SEOFocus = &source
	if _, err := store.ImportWordPressItem(ctx, input); !errors.Is(err, ErrImportEdited) {
		t.Fatalf("nonempty proposal overwrote a manual v179 focus: %v", err)
	}
	freshInput := input
	freshInput.ExternalID = 30
	fresh := run(freshInput)
	if fresh.Action != "created" || !fresh.SEOFocusUpdated {
		t.Fatalf("first import did not report its private focus write: %+v", fresh)
	}
	check(fresh.ContentID, 1, source)
	checkResult(run(freshInput), fresh, false)
	revised := SEOFocusGroups{Phrases: source.Phrases, Related: [][]string{{"New related target"}}}
	freshInput.SEOFocus = &revised
	checkResult(run(freshInput), fresh, true)
	check(fresh.ContentID, 2, revised)
	freshInput.SEOFocus = nil
	checkResult(run(freshInput), fresh, false)
	check(fresh.ContentID, 2, revised)
	freshInput.SEOFocus = &SEOFocusGroups{}
	checkResult(run(freshInput), fresh, true)
	check(fresh.ContentID, 3, SEOFocusGroups{})
	checkResult(run(freshInput), fresh, false)
	freshInput.SEOFocus = &source
	checkResult(run(freshInput), fresh, true)
	_, err = store.SetArticleSEOFocusGroups(ctx, site, fresh.ContentID, admin, 4, manual)
	must(err)
	freshInput.SEOFocus = &SEOFocusGroups{}
	checkResult(run(freshInput), fresh, false)
	check(fresh.ContentID, 5, manual)
	must(store.VerifyWordPressSEOFocusCheckpoints(ctx))

	// A conflict in a later member rolls back the earlier member's draft,
	// private focus and checkpoint. Nil versus explicit clear must also
	// remain bound to a streamed header even with identical body hashes.
	newInput := input
	newInput.ExternalID = 10
	if _, err := store.ImportWordPressGroup(ctx, []WordPressImportInput{newInput, input}); !errors.Is(err, ErrImportEdited) {
		t.Fatalf("atomic group accepted a focus conflict: %v", err)
	}
	newID := WordPressContentID(site, input.SourceKey, newInput.ExternalID)
	if _, err := store.ContentStatus(ctx, site, newID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed group left its earlier draft: %v", err)
	}
	header := newInput
	header.Draft.Body = nil
	header.SEOFocus = nil
	newInput.SEOFocus = &SEOFocusGroups{}
	if _, err := store.ImportWordPressGroupFrom(ctx, []WordPressImportInput{header},
		func(int) (WordPressImportInput, error) { return newInput, nil }); !errors.Is(err, ErrInvalid) {
		t.Fatalf("streamed group changed a nil focus proposal into a clear: %v", err)
	}
	if _, err := store.db.ExecContext(ctx, store.bind("UPDATE wordpress_import_items SET seo_focus_version=99 WHERE site_id=? AND content_id=?"),
		store.id(site), store.id(fresh.ContentID)); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyWordPressSEOFocusCheckpoints(ctx); err == nil {
		t.Fatal("invalid ownership version passed restore verification")
	}
	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	}
	down, err := coreMigrations.ReadFile("migrations/" + family + "/000181_wordpress_import_seo_focus.down.sql")
	must(err)
	if engine == PostgreSQL {
		_, err = store.db.ExecContext(ctx, string(down))
	} else {
		err = (mysqlMigrationDriver{db: store.db, ctx: ctx, engine: engine}).Run(strings.NewReader(string(down)))
	}
	if err == nil || !strings.Contains(err.Error(), "retained WordPress SEO focus checkpoints") {
		t.Fatalf("downgrade discarded import ownership: %v", err)
	}
}

func testWordPressImportSEOFocusRace(t *testing.T, ctx context.Context, store *Store) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, kind, host := uuid.New(), uuid.New(), uuid.New()
	admin, err := store.CreateSiteUser(ctx, site, "focus-racer", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "focus", Key: "article", Label: "Article"}))
	initial := SEOFocusGroups{Phrases: []string{"Owned target"}, Related: [][]string{{"Owned related"}}}
	manual := SEOFocusGroups{Phrases: []string{"Manual target"}, Related: [][]string{{"Manual related"}}}
	incoming := SEOFocusGroups{Phrases: []string{"Source target"}, Related: [][]string{{"Source related", "Source synonym"}}}
	for attempt := int64(1); attempt <= 4; attempt++ {
		input := WordPressImportInput{SourceKey: "focus-race", ExternalID: attempt, HostID: host, PublishPath: fmt.Sprintf("/en/focus-%d", attempt),
			Fingerprint: sha256.Sum256([]byte("stable public document")), SEOFocus: &initial,
			Draft: CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: admin, EditorID: admin, Locale: "en", Title: "Story", Body: []byte("[]")}}
		first, err := store.ImportWordPressItem(ctx, input)
		must(err)
		if !first.Published || !first.SEOFocusUpdated {
			t.Fatalf("race fixture did not publish its first edition and record focus: %+v", first)
		}
		input.SEOFocus = &incoming
		raceCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		ready, start := make(chan struct{}, 2), make(chan struct{})
		manualDone := make(chan error, 1)
		type importOutcome struct {
			result WordPressImportResult
			err    error
		}
		importDone := make(chan importOutcome, 1)
		go func() {
			ready <- struct{}{}
			<-start
			_, err := store.SetArticleSEOFocusGroups(raceCtx, site, first.ContentID, admin, 1, manual)
			manualDone <- err
		}()
		go func() {
			ready <- struct{}{}
			<-start
			result, err := store.ImportWordPressItem(raceCtx, input)
			importDone <- importOutcome{result, err}
		}()
		<-ready
		<-ready
		close(start)
		manualErr, imported := <-manualDone, <-importDone
		cancel()

		var winner SEOFocusGroups
		switch {
		case manualErr == nil && errors.Is(imported.err, ErrImportEdited):
			winner = manual
			t.Logf("attempt %d: manual write won", attempt)
		case imported.err == nil && errors.Is(manualErr, ErrConflict):
			winner = incoming
			t.Logf("attempt %d: import won", attempt)
			if !imported.result.SEOFocusUpdated || imported.result.Published || imported.result.Action != "unchanged" {
				t.Fatalf("focus-only import changed the publication: %+v", imported.result)
			}
		default:
			t.Fatalf("unexpected race outcomes: manual=%v, import=%v", manualErr, imported.err)
		}
		focus, err := store.ArticleSEOFocus(ctx, site, first.ContentID, admin)
		must(err)
		if focus.Version != 2 || !equalSEOFocusGroups(focus.groups(), winner) {
			t.Fatalf("race lost the winning focus: %+v, want %+v at version 2", focus, winner)
		}
		status, err := store.ContentStatus(ctx, site, first.ContentID)
		must(err)
		if status.Version != first.Version || status.DraftRevision != first.Revision || status.Generation != 1 ||
			status.PublishedRevision == nil || *status.PublishedRevision != first.Revision {
			t.Fatalf("focus race advanced the article: %+v", status)
		}
		restoredScaleCount(t, ctx, store, "SELECT COUNT(*) FROM article_revisions WHERE content_id=?", 1, store.id(first.ContentID))
		restoredScaleCount(t, ctx, store, "SELECT COUNT(*) FROM outbox WHERE site_id=? AND content_id=? AND event_name='content.published'",
			1, store.id(site), store.id(first.ContentID))
		restoredScaleCount(t, ctx, store, "SELECT COUNT(*) FROM audit_entries WHERE site_id=? AND content_id=? AND action='article.seo_focus.updated'",
			2, store.id(site), store.id(first.ContentID))
	}
}
