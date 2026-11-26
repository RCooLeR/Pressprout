package storage

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestNormalizeSEOFocus(t *testing.T) {
	for _, pair := range []struct{ locale, a, b string }{
		{"uk", "  ПʼЯТЬ\u00a0слів  ", "п’ять слів"},
		{"uk", "Украі\u0308на", "УКРАЇНА"},
		{"tr", "IRMAK", "ırmak"},
	} {
		if _, err := normalizeSEOFocus(pair.locale, []string{pair.a, pair.b}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s duplicate returned %v", pair.locale, err)
		}
	}
	for _, phrases := range [][]string{
		{"."}, {"ʼ"}, {"word\n"}, {"word" + string([]byte{0xff})},
		{strings.Repeat("і", 128) + "x"}, {"a", "b", "c", "d", "e", "f", "g"},
	} {
		if _, err := normalizeSEOFocus("uk", phrases); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid focus %q returned %v", phrases, err)
		}
	}
	want := []string{"ПʼЯТЬ\u00a0  слів", "2026", strings.Repeat("і", 85) + "x", strings.Repeat("і", 128)}
	input := slices.Clone(want)
	input[0] = "  " + input[0] + " "
	got, err := normalizeSEOFocus("uk", input)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("authored display changed: %q (%v)", got, err)
	}
}

func TestNormalizeSEOFocusGroups(t *testing.T) {
	for _, groups := range []SEOFocusGroups{
		{Related: [][]string{{"orphan"}}},
		{Phrases: []string{"IRMAK"}, Related: [][]string{{"ırmak"}}},
		{Phrases: []string{"primary"}, Related: [][]string{{"Related", "related"}}},
		{Phrases: []string{"primary"}, Related: [][]string{{}}},
	} {
		if _, err := NormalizeSEOFocusGroups("tr", groups); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid related groups %+v returned %v", groups, err)
		}
	}
	want := SEOFocusGroups{Phrases: []string{"Primary", "synonym"}, Related: [][]string{{"Related", "synonym"}, {"Other"}}}
	got, err := NormalizeSEOFocusGroups("en", SEOFocusGroups{Phrases: []string{" Primary ", "synonym"}, Related: [][]string{{" Related ", "synonym"}, {"Other"}}})
	if err != nil || !equalSEOFocusGroups(got, want) {
		t.Fatalf("normalized focus = %+v, %v", got, err)
	}
	for i := len(want.Related); i < MaxSEORelatedTargets; i++ {
		want.Related = append(want.Related, []string{fmt.Sprintf("Related target %d", i)})
	}
	if got, err := NormalizeSEOFocusGroups("en", want); err != nil || !equalSEOFocusGroups(got, want) {
		t.Fatalf("valid limit of %d related targets returned %d, %v", MaxSEORelatedTargets, len(got.Related), err)
	}
	want.Related = append(want.Related, []string{"Excess target"})
	if _, err := NormalizeSEOFocusGroups("en", want); !errors.Is(err, ErrInvalid) {
		t.Fatalf("%d related targets returned %v", len(want.Related), err)
	}
}

func TestArticleSEOFocusContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func(got SEOFocus, version int64, phrases []string) {
		t.Helper()
		if got.Version != version || got.Phrases == nil || !slices.Equal(got.Phrases, phrases) {
			t.Fatalf("focus = %+v, want version %d and %q", got, version, phrases)
		}
	}
	site, kind, host := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "focus", Key: "article", Label: "Article"}))
	owner, err := store.CreateSiteUser(ctx, site, "focus-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	ukEditor, err := store.CreateSiteUser(ctx, site, "focus-editor", "fixture-verifier", UserGrant{Role: "editor", Locale: "uk"}, false)
	must(err)
	reader, err := store.CreateSiteUser(ctx, site, "focus-reader", "fixture-verifier", UserGrant{Role: "publisher", Locale: "uk"}, false)
	must(err)
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: owner,
		EditorID: owner, Locale: "uk", Title: "Стаття", Slug: "focus", Body: []byte("[]")})
	must(err)
	translation, err := store.CreateTranslationDraft(ctx, TranslationDraftInput{
		SiteID: site, SourceContentID: draft.ContentID, SourceRevision: draft.Revision, ExpectedSourceVersion: draft.Version,
		OwnerID: owner, EditorID: owner, Locale: "en", Title: "Article", Body: []byte("[]"),
	})
	must(err)
	migrateUpgradeFixture(t, ctx, engine, dsn, 161)
	seedPreFeedPublication(t, ctx, store, PublishInput{PublicationChange: PublicationChange{
		SiteID: site, ContentID: draft.ContentID, ActorID: owner, ExpectedVersion: draft.Version,
	}, HostID: host, Path: "/uk/focus", Revision: draft.Revision, Visibility: "public"})
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	stamp := func() [3]int64 {
		t.Helper()
		var versions [3]int64
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT concurrency_version,draft_revision,publication_generation
			FROM content_items WHERE site_id=? AND content_id=?`), store.id(site), store.id(draft.ContentID)).
			Scan(&versions[0], &versions[1], &versions[2]))
		return versions
	}
	before := stamp()
	focus, err := store.ArticleSEOFocus(ctx, site, draft.ContentID, reader)
	must(err)
	check(focus, 0, nil)
	focus, err = store.SetArticleSEOFocus(ctx, site, draft.ContentID, ukEditor, 0, nil)
	must(err)
	check(focus, 0, nil)
	phrases := []string{"ПʼЯТЬ слів", "Міські дерева"}
	focus, err = store.SetArticleSEOFocus(ctx, site, draft.ContentID, ukEditor, 0, phrases)
	must(err)
	check(focus, 1, phrases)
	focus, err = store.ArticleSEOFocus(ctx, site, draft.ContentID, reader)
	must(err)
	check(focus, 1, phrases)
	focus, err = store.ArticleSEOFocus(ctx, site, translation.ContentID, owner)
	must(err)
	check(focus, 0, nil)
	if _, err := store.ArticleSEOFocus(ctx, site, translation.ContentID, ukEditor); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong-locale read returned %v", err)
	}
	if _, err := store.SetArticleSEOFocus(ctx, site, draft.ContentID, reader, 0, nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only actor wrote focus: %v", err)
	}
	if _, err := store.ArticleSEOFocus(ctx, uuid.New(), draft.ContentID, owner); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-site read returned %v", err)
	}
	focus, err = store.SetArticleSEOFocus(ctx, site, draft.ContentID, owner, 0, phrases)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("stale write returned %v", err)
	}
	check(focus, 1, phrases)
	focus, err = store.SetArticleSEOFocus(ctx, site, draft.ContentID, owner, 1, phrases)
	must(err)
	check(focus, 1, phrases)
	focus, err = store.SetArticleSEOFocus(ctx, site, draft.ContentID, owner, 1, []string{})
	must(err)
	check(focus, 2, nil)
	focus, err = store.ArticleSEOFocus(ctx, site, draft.ContentID, reader)
	must(err)
	check(focus, 2, nil)
	if after := stamp(); after != before {
		t.Fatalf("private changes moved the article version, revision or generation: %v -> %v", before, after)
	}
	var audits int
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM audit_entries
		WHERE site_id=? AND content_id=? AND action='article.seo_focus.updated'`),
		store.id(site), store.id(draft.ContentID)).Scan(&audits))
	if audits != 2 {
		t.Fatalf("wanted one audit per change, got %d", audits)
	}
	groups := SEOFocusGroups{Phrases: []string{"Нова ціль"}, Related: [][]string{{"Дерева", strings.Repeat("і", 128)}}}
	for i := 1; i < MaxSEORelatedTargets; i++ {
		groups.Related = append(groups.Related, []string{fmt.Sprintf("Related target %d", i)})
	}
	focus, err = store.SetArticleSEOFocusGroups(ctx, site, draft.ContentID, ukEditor, 2, groups)
	must(err)
	if focus.Version != 3 || !equalSEOFocusGroups(focus.groups(), groups) {
		t.Fatalf("group write = %+v", focus)
	}
	checkDown := func() {
		t.Helper()
		family := "mysql"
		if engine == PostgreSQL {
			family = "postgres"
		}
		down, err := coreMigrations.ReadFile("migrations/" + family + "/000180_article_seo_focus_groups.down.sql")
		must(err)
		if engine == PostgreSQL {
			_, err = store.db.ExecContext(ctx, string(down))
		} else {
			err = (mysqlMigrationDriver{db: store.db, ctx: ctx, engine: engine}).Run(strings.NewReader(string(down)))
		}
		if err == nil || !strings.Contains(err.Error(), "retained SEO focus groups or long phrases") {
			t.Fatalf("downgrade permitted incompatible private focus: %v", err)
		}
	}
	checkDown()
	focus, err = store.SetArticleSEOFocus(ctx, site, draft.ContentID, ukEditor, 3, []string{"Оновлена ціль"})
	must(err)
	if focus.Version != 4 || !slices.EqualFunc(focus.Related, groups.Related, slices.Equal[[]string, string]) {
		t.Fatalf("legacy write lost the related groups: %+v", focus)
	}
	if _, err := store.SetArticleSEOFocus(ctx, site, draft.ContentID, ukEditor, 4, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("legacy write orphaned the related groups: %v", err)
	}
	focus, err = store.SetArticleSEOFocusGroups(ctx, site, draft.ContentID, ukEditor, 4, SEOFocusGroups{})
	must(err)
	check(focus, 5, nil)
	if len(focus.Related) != 0 || stamp() != before {
		t.Fatalf("clearing groups changed the article or retained related focus: %+v", focus)
	}
	longPhrases := []string{strings.Repeat("і", 85) + "x", strings.Repeat("і", 128)}
	focus, err = store.SetArticleSEOFocus(ctx, site, draft.ContentID, ukEditor, 5, longPhrases)
	must(err)
	check(focus, 6, longPhrases)
	checkDown()
	must(store.VerifyWordPressSEOFocusCheckpoints(ctx))
}
