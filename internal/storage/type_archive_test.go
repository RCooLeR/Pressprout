package storage

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPathTemplates(t *testing.T) {
	at := time.Date(2026, time.November, 1, 0, 30, 0, 0, time.FixedZone("EET", 2*3600))
	for template, want := range map[string]string{
		"":                                       "/uk/sample",
		"/{locale}/{slug}":                       "/uk/sample",
		"/{locale}/{base}/{slug}":                "/uk/library/books/sample",
		"/{locale}/{year}/{month}/{day}/{slug}":  "/uk/2026/11/01/sample",
		"/{locale}/{type}/{year}-{month}/{slug}": "/uk/book/2026-11/sample",
		"/{locale}/news/{slug}":                  "/uk/news/sample",
	} {
		if err := ValidatePathTemplate(template); err != nil {
			t.Errorf("%q rejected: %v", template, err)
		}
		got, err := ExpandPathTemplate(template, PathTemplateValues{Locale: "uk", Base: "library/books", TypeKey: "book", Slug: "sample", Time: at})
		if err != nil || got != want {
			t.Errorf("%q = %q, %v; want %q", template, got, err, want)
		}
	}
	for _, template := range []string{"/{slug}", "/{locale}/news", "/{locale}/{slug}/{slug}", "/{locale}/{author}/{slug}", "/{locale}/{slug}/",
		"/{locale}/../{slug}", "/{locale}/{slug}}", "{locale}/{slug}", "/{locale}/a?b/{slug}", "/" + strings.Repeat("x", 200) + "/{locale}/{slug}"} {
		if err := ValidatePathTemplate(template); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q accepted", template)
		}
	}
	if path, err := ExpandPathTemplate("/{locale}/{base}/{slug}", PathTemplateValues{Locale: "en", TypeKey: "book", Slug: "x", Time: at}); err != nil || path != "/en/book/x" {
		t.Fatalf("expanded a non-default locale: %q %v", path, err)
	}
	if path, err := ExpandPathTemplate("/{locale}/{base}/{slug}", PathTemplateValues{Locale: "en", Default: "en", TypeKey: "book", Slug: "x", Time: at}); err != nil || path != "/book/x" {
		t.Errorf("base falls back to the key: %q %v", path, err)
	}
	for _, values := range []PathTemplateValues{{Locale: "en"}, {Slug: "x"}, {Locale: "en", Slug: "a/b"}} {
		if _, err := ExpandPathTemplate("", values); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v expanded", values)
		}
	}
	for _, slug := range []string{"books", "library/books", "книги"} {
		if err := validateArchiveSlug(slug); err != nil {
			t.Errorf("slug %q: %v", slug, err)
		}
	}
	for _, slug := range []string{"/books", "books/", "a//b", "_pressprout", "a?b", "%2F", strings.Repeat("b", 201)} {
		if err := validateArchiveSlug(slug); err == nil {
			t.Errorf("slug %q accepted", slug)
		}
	}
	if err := ValidateTypeSettings(TypeSettings{ArchiveDisabled: true, ArchiveSlug: "books"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("disabled archive with a slug: %v", err)
	}
}

// TestTypeArchiveContract moves a type's archive: slug claims, redirects from former slugs,
// collisions with articles and other types, and the generations that refresh cached pages.
func TestTypeArchiveContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	mainGarden(t, store, contractSite, contractHost)
	admin, err := store.CreateSiteUser(ctx, contractSite, "archive-admin", "archive-fixture", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	book := TypeDefinition{SiteID: contractSite, TypeID: uuid.New(), Namespace: "library", Key: "book", Label: "Book"}
	event := TypeDefinition{SiteID: contractSite, TypeID: uuid.New(), Namespace: "site", Key: "event", Label: "Event"}
	for _, def := range []TypeDefinition{book, event} {
		if err := store.ProvisionType(ctx, def); err != nil {
			t.Fatal(err)
		}
	}
	publish := func(typeID uuid.UUID, path string) error {
		t.Helper()
		snap, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typeID, OwnerID: admin, EditorID: admin,
			Locale: "en", Title: "Article " + path, Slug: "slug-" + uuid.NewString(), Body: []byte(`[]`)})
		if err != nil {
			t.Fatal(err)
		}
		_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: snap.ContentID,
			ActorID: admin, ExpectedVersion: 1}, HostID: contractHost, Revision: snap.Revision, Path: path, Visibility: "public"})
		return err
	}
	if err := publish(event.TypeID, "/news"); err != nil {
		t.Fatal(err)
	}
	generations := func() (settings, content int64) {
		t.Helper()
		err := store.db.QueryRowContext(ctx, store.bind(`SELECT
			COALESCE(SUM(CASE WHEN scope='settings' THEN generation ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN scope='content' THEN generation ELSE 0 END),0)
			FROM dependency_generations WHERE site_id=?`), store.id(contractSite)).Scan(&settings, &content)
		if err != nil {
			t.Fatal(err)
		}
		return settings, content
	}

	archive, err := store.TypeArchiveByKey(ctx, contractSite, "library", "book")
	if err != nil || !archive.Enabled || archive.Slug != "" || archive.TypeID != book.TypeID {
		t.Fatalf("default archive: %+v %v", archive, err)
	}
	if _, err := store.SaveTypeSettings(ctx, contractSite, book.TypeID, 0, TypeSettings{ArchiveSlug: "news"}); !errors.Is(err, ErrInvalid) ||
		!strings.Contains(err.Error(), "/news") {
		t.Fatalf("slug over an article: %v", err)
	}
	settingsBefore, contentBefore := generations()
	labels, err := store.SaveTypeSettings(ctx, contractSite, book.TypeID, 0, TypeSettings{PluralLabel: "Books", PathTemplate: "/{locale}/{base}/{slug}"})
	if err != nil || labels.Version != 1 {
		t.Fatalf("labels and template: %+v %v", labels, err)
	}
	if settingsAfter, contentAfter := generations(); settingsAfter != settingsBefore || contentAfter != contentBefore {
		t.Fatal("a template change moved public generations")
	}
	saved, err := store.SaveTypeSettings(ctx, contractSite, book.TypeID, 1, TypeSettings{PluralLabel: "Books", PathTemplate: "/{locale}/{base}/{slug}", ArchiveSlug: "books"})
	if err != nil || saved.Version != 2 {
		t.Fatalf("archive slug: %+v %v", saved, err)
	}
	if settingsAfter, contentAfter := generations(); settingsAfter <= settingsBefore || contentAfter <= contentBefore {
		t.Fatalf("archive move kept generations: settings %d→%d content %d→%d", settingsBefore, settingsAfter, contentBefore, contentAfter)
	}
	if archive, err = store.TypeArchiveBySlug(ctx, contractSite, "books"); err != nil || archive.Redirect || archive.TypeID != book.TypeID {
		t.Fatalf("slug lookup: %+v %v", archive, err)
	}
	if err := publish(event.TypeID, "/books"); !errors.Is(err, ErrConflict) {
		t.Fatalf("article over an archive: %v", err)
	}
	if err := publish(book.TypeID, "/books/first"); err != nil {
		t.Fatalf("article below the archive: %v", err)
	}
	if _, err := store.SaveTypeSettings(ctx, contractSite, event.TypeID, 0, TypeSettings{ArchiveSlug: "books"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("another type's slug: %v", err)
	}

	saved, err = store.SaveTypeSettings(ctx, contractSite, book.TypeID, 2, TypeSettings{PluralLabel: "Books", ArchiveSlug: "library/books"})
	if err != nil || saved.Version != 3 {
		t.Fatalf("second move: %+v %v", saved, err)
	}
	if archive, err = store.TypeArchiveBySlug(ctx, contractSite, "books"); err != nil || !archive.Redirect || archive.Slug != "library/books" {
		t.Fatalf("former slug: %+v %v", archive, err)
	}
	// Another type may claim a former slug; the redirect ends.
	if _, err := store.SaveTypeSettings(ctx, contractSite, event.TypeID, 0, TypeSettings{ArchiveSlug: "books", PathTemplate: "/{locale}/{base}/{year}/{slug}"}); err != nil {
		t.Fatalf("claim a former slug: %v", err)
	}
	// English is the host's default language, so its suggestion has no language prefix.
	suggest := store.PathSuggester(ctx, contractSite, contractHost)
	if path, err := suggest(event.TypeID, "en", "fair", time.Date(2026, time.December, 31, 23, 30, 0, 0, time.UTC)); err != nil || path != "/books/2026/fair" {
		t.Fatalf("suggested path: %q %v", path, err)
	}
	if path, err := suggest(book.TypeID, "uk", "дюна", time.Now()); err != nil || path != "/uk/дюна" {
		t.Fatalf("default suggestion: %q %v", path, err)
	}
	if archive, err = store.TypeArchiveBySlug(ctx, contractSite, "books"); err != nil || archive.Redirect || archive.TypeID != event.TypeID {
		t.Fatalf("claimed slug: %+v %v", archive, err)
	}

	if _, err = store.SaveTypeSettings(ctx, contractSite, book.TypeID, 3, TypeSettings{PluralLabel: "Books", ArchiveDisabled: true}); err != nil {
		t.Fatalf("archive off: %v", err)
	}
	if archive, err = store.TypeArchive(ctx, contractSite, book.TypeID); err != nil || archive.Enabled || archive.Slug != "" {
		t.Fatalf("disabled archive: %+v %v", archive, err)
	}
	if archive, err = store.TypeArchiveBySlug(ctx, contractSite, "library/books"); err != nil || !archive.Redirect || archive.Enabled {
		t.Fatalf("slug of a disabled archive: %+v %v", archive, err)
	}
	if err := publish(event.TypeID, "/library/books"); err != nil {
		t.Fatalf("a former slug stays free for articles: %v", err)
	}
	if _, err := store.TypeArchiveBySlug(ctx, contractSite, "unknown"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown slug: %v", err)
	}
	status, err := store.TypeSettings(ctx, contractSite, book.TypeID)
	if err != nil || !status.Settings.ArchiveDisabled || status.Settings.ArchiveSlug != "" || status.Version != 4 {
		t.Fatalf("stored settings: %+v %v", status, err)
	}
}

// mainGarden makes host the main garden of a site that was not installed.
func mainGarden(t *testing.T, s *Store, site, host uuid.UUID) {
	t.Helper()
	if err := s.runWrite(t.Context(), func(tx *sql.Tx) error {
		_, err := s.ensureMainGardenTx(t.Context(), tx, site, host)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
