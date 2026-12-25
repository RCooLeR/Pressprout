package storage

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestValidateSiteGeneralSettings(t *testing.T) {
	valid := SiteGeneralSettings{TimeZone: "Europe/Kyiv", DateFormat: `j F Y \р.`, TimeFormat: "H:i", WeekStart: 1, AdminEmail: "owner@example.com"}
	if err := ValidateSiteGeneralSettings(valid); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSiteGeneralSettings(DefaultSiteGeneralSettings()); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*SiteGeneralSettings){
		"empty zone":        func(s *SiteGeneralSettings) { s.TimeZone = "" },
		"local zone":        func(s *SiteGeneralSettings) { s.TimeZone = "Local" },
		"unknown zone":      func(s *SiteGeneralSettings) { s.TimeZone = "Europe/Atlantis" },
		"path zone":         func(s *SiteGeneralSettings) { s.TimeZone = "../etc/passwd" },
		"no format letter":  func(s *SiteGeneralSettings) { s.DateFormat = "--" },
		"escaped only":      func(s *SiteGeneralSettings) { s.TimeFormat = `\H` },
		"long format":       func(s *SiteGeneralSettings) { s.DateFormat = strings.Repeat("Y", 65) },
		"format line break": func(s *SiteGeneralSettings) { s.DateFormat = "Y\nm" },
		"week start":        func(s *SiteGeneralSettings) { s.WeekStart = 7 },
		"named email":       func(s *SiteGeneralSettings) { s.AdminEmail = "Owner <owner@example.com>" },
	} {
		settings := valid
		change(&settings)
		if err := ValidateSiteGeneralSettings(settings); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestLibraryMonthBounds(t *testing.T) {
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	from, until, err := libraryMonthBounds("2026-11", kyiv)
	if err != nil || !from.Equal(time.Date(2026, time.October, 31, 22, 0, 0, 0, time.UTC)) ||
		!until.Equal(time.Date(2026, time.November, 30, 22, 0, 0, 0, time.UTC)) {
		t.Fatalf("Kyiv November: %v %v %v", from, until, err)
	}
	if _, _, err := libraryMonthBounds("2026-1", kyiv); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short month: %v", err)
	}
}

// TestSiteGeneralContract saves the General settings and lists the content
// library's months in the site's time zone.
func TestSiteGeneralContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	saved, err := store.SiteGeneral(ctx, contractSite)
	if err != nil || saved != DefaultSiteGeneralSettings() {
		t.Fatalf("defaults: %+v %v", saved, err)
	}
	settings := SiteGeneralSettings{TimeZone: "Europe/Kyiv", DateFormat: "j F Y", TimeFormat: "H:i", WeekStart: 1, AdminEmail: "owner@example.com"}
	if _, err := store.SaveSiteGeneral(ctx, contractSite, 1, settings); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale first save: %v", err)
	}
	generation := func() int64 {
		t.Helper()
		var value int64
		err := store.db.QueryRowContext(ctx, store.bind(`SELECT COALESCE(MAX(generation),0) FROM dependency_generations
			WHERE site_id=? AND scope='settings' AND scope_key=''`), store.id(contractSite)).Scan(&value)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := generation()

	// Fixtures: one item late on 31 October UTC, which is already 1 November in Kyiv.
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "post", Label: "Post"}); err != nil {
		t.Fatal(err)
	}
	owner, err := store.CreateSiteUser(ctx, contractSite, "general-owner", "general-fixture", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{
		time.Date(2026, time.September, 10, 9, 0, 0, 0, time.UTC),
		time.Date(2026, time.October, 31, 22, 30, 0, 0, time.UTC),
		time.Date(2026, time.November, 15, 12, 0, 0, 0, time.UTC),
	} {
		store.now = func() time.Time { return at }
		if _, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: owner, EditorID: owner,
			Locale: "en", Title: "Draft " + at.Format(time.DateOnly), Slug: "draft-" + uuid.NewString(), Body: []byte(`[]`)}); err != nil {
			t.Fatal(err)
		}
	}
	store.now = time.Now
	scope := EditorialScope{SiteID: contractSite, Reach: EverythingReach()}
	months := func() []string {
		t.Helper()
		filters, err := store.ContentLibraryFilters(ctx, scope, owner, false)
		if err != nil {
			t.Fatal(err)
		}
		return filters.Months
	}
	count := func(month string) int64 {
		t.Helper()
		page, err := store.ContentLibrary(ctx, ContentLibraryQuery{Scope: scope, Month: month, Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		return page.Total
	}
	if got := months(); !slices.Equal(got, []string{"2026-11", "2026-10", "2026-09"}) || count("2026-10") != 1 || count("2026-11") != 1 {
		t.Fatalf("UTC months %q", got)
	}

	saved, err = store.SaveSiteGeneral(ctx, contractSite, 0, settings)
	if err != nil || saved.Version != 1 || saved.TimeZone != "Europe/Kyiv" || generation() != before+1 {
		t.Fatalf("first save: %+v %v generation %d", saved, err, generation())
	}
	if same, err := store.SaveSiteGeneral(ctx, contractSite, 1, settings); err != nil || same.Version != 1 || generation() != before+1 {
		t.Fatalf("unchanged save: %+v %v", same, err)
	}
	if got := months(); !slices.Equal(got, []string{"2026-11", "2026-09"}) || count("2026-10") != 0 || count("2026-11") != 2 {
		t.Fatalf("Kyiv months %q", got)
	}
	// Tied drafts on the same UTC date as the November draft still contribute October.
	store.now = func() time.Time { return time.Date(2026, time.October, 31, 21, 59, 59, 0, time.UTC) }
	for range 2 {
		if _, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: owner, EditorID: owner,
			Locale: "en", Title: "Before midnight", Slug: "draft-" + uuid.NewString(), Body: []byte(`[]`)}); err != nil {
			t.Fatal(err)
		}
	}
	store.now = time.Now
	if got := months(); !slices.Equal(got, []string{"2026-11", "2026-10", "2026-09"}) || count("2026-10") != 2 || count("2026-11") != 2 {
		t.Fatalf("Kyiv boundary months %q", got)
	}
	dates, err := store.SiteDates(ctx, contractSite)
	if err != nil || dates.ForLocale("uk").Date(time.Date(2026, time.October, 31, 22, 30, 0, 0, time.UTC)) != "1 листопада 2026" {
		t.Fatalf("site dates: %+v %v", dates, err)
	}

	settings.WeekStart, settings.AdminEmail = 0, ""
	if _, err := store.SaveSiteGeneral(ctx, contractSite, 0, settings); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save: %v", err)
	}
	saved, err = store.SaveSiteGeneral(ctx, contractSite, 1, settings)
	if err != nil || saved.Version != 2 || saved.WeekStart != 0 || saved.AdminEmail != "" || generation() != before+2 {
		t.Fatalf("second save: %+v %v", saved, err)
	}
	if other, err := store.SiteGeneral(ctx, uuid.New()); err != nil || other.Version != 0 {
		t.Fatalf("other site: %+v %v", other, err)
	}
}
