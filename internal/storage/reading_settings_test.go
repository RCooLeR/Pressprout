package storage

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/password"
)

func TestReadingSettingsContract(t *testing.T) {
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
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	site, host, otherHost, kind := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "core", Key: "page", Label: "Page"}))
	actor, err := store.CreateSiteUser(ctx, site, "reading-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	draft := func(locale string) uuid.UUID {
		t.Helper()
		item := seedLegacyDraft(t, ctx, store, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor,
			EditorID: actor, Locale: locale, Title: "Home", Body: []byte("[]")})
		return item.ContentID
	}
	change := func(id uuid.UUID) (PublicationChange, int64) {
		t.Helper()
		current, err := store.ContentStatus(ctx, site, id)
		must(err)
		return PublicationChange{SiteID: site, ContentID: id, ActorID: actor, ExpectedVersion: current.Version}, current.DraftRevision
	}
	publish := func(id, host uuid.UUID, path, visibility string) {
		t.Helper()
		input, revision := change(id)
		_, err := store.Publish(ctx, PublishInput{PublicationChange: input, HostID: host, Path: path, Revision: revision, Visibility: visibility})
		must(err)
	}
	check := func(site, host uuid.UUID, locale string, paths map[string]string) {
		t.Helper()
		def, actual, err := store.PublicHomepages(ctx, site, host)
		must(err)
		if def != locale || !maps.Equal(actual, paths) {
			t.Fatalf("reading scope got %q %v, want %q %v", def, actual, locale, paths)
		}
	}

	migrateUpgradeFixture(t, ctx, engine, dsn, 163)
	uk, en, unsaved, remote := draft("uk"), draft("en"), draft("uk"), draft("uk")
	legacy := func(id, host uuid.UUID, path string) {
		t.Helper()
		input, revision := change(id)
		seedPreFeedPublication(t, ctx, store, PublishInput{PublicationChange: input, HostID: host, Path: path, Revision: revision, Visibility: "public"})
	}
	legacy(uk, host, "/uk/%D0%93%D0%BE%D0%BB%D0%BE%D0%B2%D0%BD%D0%B0")
	legacy(en, host, "/en/home")
	legacy(remote, otherHost, "/uk/remote-home")
	must(Migrate(ctx, engine, dsn))
	defaults, err := store.ReadingSettings(ctx, site, host)
	must(err)
	if defaults.Version != 0 || !defaults.sameSelection(defaultReadingSettings()) {
		t.Fatal("legacy host did not read as an unsaved English archive")
	}
	check(site, host, "en", map[string]string{"en": ""})

	input := defaultReadingSettings()
	input.DefaultLocale = "uk"
	ukBrand := SiteProfile{SiteTitle: "Книги & новини", Tagline: "Щодня"}
	enBrand := SiteProfile{SiteTitle: "Books & news"}
	input.Locales = []HomepageLocale{{Locale: "uk", ContentID: &uk, SiteProfile: ukBrand}, {Locale: "en", SiteProfile: enBrand}}
	for _, invalid := range []ReadingSettings{
		{DefaultLocale: "uk", Locales: []HomepageLocale{{Locale: "en"}}},
		{DefaultLocale: "uk", Locales: []HomepageLocale{{Locale: "uk"}, {Locale: "uk"}}},
		{DefaultLocale: "EN", Locales: []HomepageLocale{{Locale: "EN"}}},
		{DefaultLocale: "uk", Locales: []HomepageLocale{{Locale: "uk", ContentID: &en}}},
		{DefaultLocale: "uk", Locales: []HomepageLocale{{Locale: "uk", ContentID: &unsaved}}},
		{DefaultLocale: "uk", Locales: []HomepageLocale{{Locale: "uk", ContentID: &remote}}},
	} {
		_, err := store.SetReadingSettings(ctx, site, host, 0, invalid)
		want(err, ErrInvalid)
	}
	_, err = store.SetReadingSettings(ctx, uuid.New(), host, 0, input)
	want(err, ErrInvalid)

	path := "/uk/%D0%93%D0%BE%D0%BB%D0%BE%D0%B2%D0%BD%D0%B0"
	beforeBranding, err := store.PublicGate(ctx, site, host, path)
	must(err)
	saved, err := store.SetReadingSettings(ctx, site, host, 0, input)
	must(err)
	if saved.Version != 1 || !saved.sameSelection(input) {
		t.Fatal("initial settings not saved")
	}
	_, err = store.SetReadingSettings(ctx, site, host, 0, input)
	want(err, ErrConflict)
	again, err := store.SetReadingSettings(ctx, site, host, 1, input)
	must(err)
	if again.Version != 1 {
		t.Fatal("unchanged reading selection advanced the version")
	}
	found, err := store.ReadingSettings(ctx, site, host)
	must(err)
	if !found.sameSelection(input) {
		t.Fatalf("reading settings did not round-trip profiles: %+v", found)
	}
	gate, public, err := store.ReadPublicRender(ctx, site, host, path)
	must(err)
	if gate == beforeBranding || gate.SiteProfile != ukBrand || public.SiteProfile != ukBrand {
		t.Fatalf("public render did not pick up the scoped profile: %+v %+v", gate.SiteProfile, public.SiteProfile)
	}
	for _, scope := range []struct {
		site, host uuid.UUID
		locale     string
		want       SiteProfile
	}{
		{site, host, "en", enBrand},
		{site, host, "uk", ukBrand},
		{site, host, "uk-UA", SiteProfile{}},
		{site, otherHost, "uk", SiteProfile{}},
		{uuid.New(), host, "uk", SiteProfile{}},
	} {
		size, profile, err := store.ArchivePresentation(ctx, scope.site, scope.host, scope.locale)
		must(err)
		if size != defaultPostsPerPage || profile != scope.want {
			t.Fatalf("archive settings leaked across scope %+v: %d %+v", scope, size, profile)
		}
	}
	must(store.VerifyReadingSettings(ctx))
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE reading_site_profiles SET locale='fr' WHERE site_id=? AND host_id=? AND locale='en'"),
		store.id(site), store.id(host))
	must(err)
	if err := store.VerifyReadingSettings(ctx); err == nil || !strings.Contains(err.Error(), "stored site profile locale is invalid") {
		t.Fatalf("restore verification admitted a profile outside the configured locales: %v", err)
	}
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE reading_site_profiles SET locale='en' WHERE site_id=? AND host_id=? AND locale='fr'"),
		store.id(site), store.id(host))
	must(err)
	check(site, host, "uk", map[string]string{"en": "", "uk": "/uk/Головна"})
	check(site, otherHost, "en", map[string]string{"en": ""})
	check(uuid.New(), host, "en", map[string]string{"en": ""})

	publish(uk, host, "/uk/new-home", "public")
	check(site, host, "uk", map[string]string{"en": "", "uk": "/uk/new-home"})
	publish(uk, otherHost, "/uk/moved-home", "public")
	check(site, host, "uk", map[string]string{"en": "", "uk": ""})
	publish(uk, host, "/uk/private-home", "private")
	check(site, host, "uk", map[string]string{"en": "", "uk": ""})
	verifier, err := password.NewVerifier("fixture homepage password")
	must(err)
	private, _ := change(uk)
	must(store.SetArticlePassword(ctx, private, verifier))
	check(site, host, "uk", map[string]string{"en": "", "uk": ""})
	_, err = store.SetReadingSettings(ctx, site, host, 1, ReadingSettings{
		DefaultLocale: "en", Locales: []HomepageLocale{{Locale: "en", ContentID: &en}, {Locale: "uk", ContentID: &uk, SiteProfile: ukBrand}},
	})
	must(err)
	profile, err := store.PublicSiteProfile(ctx, site, host, "en")
	must(err)
	if profile != (SiteProfile{}) {
		t.Fatalf("cleared profile remained visible: %+v", profile)
	}
	check(site, host, "en", map[string]string{"en": "/en/home", "uk": ""})
	publish(uk, host, "/uk/reopened-home", "public")
	check(site, host, "en", map[string]string{"en": "/en/home", "uk": "/uk/reopened-home"})
	withdrawn, _ := change(uk)
	must(store.Unpublish(ctx, withdrawn))
	check(site, host, "en", map[string]string{"en": "/en/home", "uk": ""})
	_, err = store.SetReadingSettings(ctx, site, host, 2, ReadingSettings{
		DefaultLocale: "en", Locales: []HomepageLocale{{Locale: "en", ContentID: &en}},
	})
	must(err)
	profile, err = store.PublicSiteProfile(ctx, site, host, "uk")
	must(err)
	if profile != (SiteProfile{}) {
		t.Fatalf("removed locale retained a profile: %+v", profile)
	}
	must(store.VerifyReadingSettings(ctx))

	errs := make(chan error, 2)
	start := make(chan struct{})
	for _, locale := range []string{"en", "uk"} {
		go func() {
			<-start
			_, err := store.SetReadingSettings(ctx, site, otherHost, 0, ReadingSettings{
				DefaultLocale: locale, Locales: []HomepageLocale{{Locale: locale, SiteProfile: SiteProfile{Tagline: locale}}},
			})
			errs <- err
		}()
	}
	close(start)
	one, two := <-errs, <-errs
	if one == nil {
		want(two, ErrConflict)
	} else {
		want(one, ErrConflict)
		must(two)
	}
	current, err := store.ReadingSettings(ctx, site, otherHost)
	must(err)
	if current.Version != 1 || current.Locales[0].Tagline != current.DefaultLocale {
		t.Fatal("first reading settings write did not have exactly one winner")
	}
	if err := store.VerifyReadingSettings(ctx); err != nil {
		t.Fatalf("concurrent write retained an inconsistent profile: %v", err)
	}

	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	}
	for _, down := range []struct{ file, reason string }{
		{"000189_reading_site_profiles", "saved site profiles"},
		{"000164_reading_settings", "saved reading settings"},
	} {
		statement, err := coreMigrations.ReadFile("migrations/" + family + "/" + down.file + ".down.sql")
		must(err)
		if engine == PostgreSQL {
			_, err = store.db.ExecContext(ctx, string(statement))
		} else {
			err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
		}
		if err == nil || !strings.Contains(err.Error(), down.reason+" require a verified pre-update backup") {
			t.Fatalf("populated downgrade %s returned %v", down.file, err)
		}
	}
	must(store.VerifyReadingSettings(ctx))
}
