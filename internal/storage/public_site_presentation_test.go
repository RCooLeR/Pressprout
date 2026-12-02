package storage

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestPublicSitePresentationContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, otherHost := uuid.New(), uuid.New(), uuid.New()
	settings := defaultReadingSettings()
	settings.Locales = []HomepageLocale{
		{Locale: "en", SiteProfile: SiteProfile{SiteTitle: "Public edition", Tagline: "Local news"}},
		{Locale: "ar", SiteProfile: SiteProfile{SiteTitle: "أخبار المدينة"}},
		{Locale: "uk"},
	}
	saved, err := store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	other := defaultReadingSettings()
	other.Locales[0].SiteProfile = SiteProfile{SiteTitle: "Other host"}
	_, err = store.SetReadingSettings(ctx, site, otherHost, 0, other)
	must(err)
	general := DefaultSiteGeneralSettings()
	general.TimeZone, general.DateFormat, general.TimeFormat, general.WeekStart = "Europe/Kyiv", "j F Y", "H:i", 1
	general.AdminEmail = "private-administration@example.com"
	general, err = store.SaveSiteGeneral(ctx, site, 0, general)
	must(err)
	read := func(s, h uuid.UUID, locale string) PublicSitePresentation {
		t.Helper()
		value, err := store.ReadPublicSitePresentation(ctx, s, h, locale)
		must(err)
		return value
	}
	first := read(site, host, "en")
	if first.SiteTitle != "Public edition" || first.Tagline != "Local news" || first.TimeZone != "Europe/Kyiv" || first.DateFormat != "j F Y" || first.TimeFormat != "H:i" || first.WeekStart != 1 {
		t.Fatalf("wrong public presentation: %+v", first)
	}
	if got := read(site, host, "ar"); got.SiteTitle != "أخبار المدينة" || got.Tagline != "" {
		t.Fatal("wrong locale branding")
	}
	if got := read(site, host, "uk"); got.SiteTitle != "" || got.Tagline != "" {
		t.Fatal("empty profile fell back to another language")
	}
	if got := read(site, otherHost, "en"); got.SiteTitle != "Other host" {
		t.Fatal("profile crossed host boundary")
	}
	if got := read(uuid.New(), host, "en"); got.SiteTitle != "" || got.TimeZone != DefaultSiteGeneralSettings().TimeZone {
		t.Fatal("presentation crossed site boundary")
	}
	for _, locale := range []string{"", "EN", "not_a_locale"} {
		if _, err := store.ReadPublicSitePresentation(ctx, site, host, locale); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid locale %q: %v", locale, err)
		}
	}
	if _, err := store.ReadPublicSitePresentation(ctx, site, host, "fr"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unconfigured locale: %v", err)
	}
	general.AdminEmail = "changed-private-address@example.com"
	_, err = store.SaveSiteGeneral(ctx, site, general.Version, general)
	must(err)
	if got := read(site, host, "en"); got != first {
		t.Fatal("private settings changed public presentation")
	}
	saved.Locales = []HomepageLocale{saved.Locales[0], saved.Locales[2]}
	saved.Locales[0].SiteProfile.SiteTitle = "Updated edition"
	_, err = store.SetReadingSettings(ctx, site, host, saved.Version, saved)
	must(err)
	if got := read(site, host, "en"); got.SiteTitle != "Updated edition" {
		t.Fatal("public profile update was stale")
	}
	if _, err := store.ReadPublicSitePresentation(ctx, site, host, "ar"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed locale remained available: %v", err)
	}
}
