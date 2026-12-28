package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/consent"
	"github.com/google/uuid"
)

func TestConsentPublicContract(t *testing.T) {
	dsn, db := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || dsn == "" {
		t.Skip("requires a disposable database")
	}
	if !regexp.MustCompile(`^ps_[a-f0-9]{32}$`).MatchString(db) {
		t.Fatal("expected isolated fixture")
	}
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	checkBackupTestDSN(t, engine, dsn, db)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, store, site)
	actor, err := store.CreateSiteUser(ctx, site, "consent-owner", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "consent", Key: "article", Label: "Article"}))
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Public consent", Slug: "public-consent", Body: []byte("[]")})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Path: "/en/public-consent", Revision: draft.Revision, Visibility: "public"})
	must(err)
	_, err = store.SetMeasurementSetting(ctx, site, 0, true, "G-TEST123")
	must(err)
	h, err := siteHandler(ctx, site, host, store, siteConfig{public: readerFixtureOrigin, themesDir: t.TempDir(), cacheEpoch: uuid.NewString()})
	must(err)
	get := func(path string, cookie bool) consent.Config {
		t.Helper()
		query := url.Values{"path": {path}, "lang": {"en"}}
		r := httptest.NewRequest("GET", readerFixtureOrigin+consentPrefix+"config?"+query.Encode(), nil)
		if cookie {
			r.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: "fixture"})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("config status/cache: %d", w.Code)
		}
		var out consent.Config
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	legacy := readerRequest(t, h, http.MethodGet, measurementPrefix+"config?lang=en&path=%2Fen%2Fpublic-consent", "", "", "", nil, http.StatusOK)
	var legacyConfig struct {
		Enabled bool   `json:"enabled"`
		ID      string `json:"id"`
	}
	must(json.Unmarshal(legacy.Body.Bytes(), &legacyConfig))
	if legacyConfig.Enabled || legacyConfig.ID != "G-TEST123" {
		t.Fatal("legacy runtime can bypass durable consent")
	}
	config := get("/en/public-consent", false)
	if config.ReceiptVersion != 2 || len(config.AllowedServices) != 1 || config.AllowedServices[0] != "ga4" {
		t.Fatal("public article not eligible")
	}
	settings, err := store.GetConsentSetting(ctx, site)
	must(err)
	settings.Services = []consent.Service{{ID: "video", Name: "Video", Description: "Loads a video after marketing permission.", Provider: "Example", Category: "marketing", Kind: "iframe", Destination: "https://media.example/embed", PolicyURL: "https://media.example/privacy", Storage: []consent.Storage{}}}
	settings, err = store.SetConsentSetting(ctx, site, settings.Version, settings)
	must(err)
	if c := get("/en/public-consent", false); len(c.AllowedServices) != 1 || c.AllowedServices[0] != "ga4" {
		t.Fatal("service without a processing declaration is eligible")
	}
	settings.Services[0].Processing = &consent.Processing{TargetedAdvertising: true}
	settings.Regional.BlockedServices = map[string][]string{"us": {"video"}, "us-ca": {"ga4"}}
	_, err = store.SetConsentSetting(ctx, site, settings.Version, settings)
	must(err)
	config = get("/en/public-consent", false)
	if len(config.AllowedServices) != 2 || config.AllowedServices[0] != "video" || config.AllowedServices[1] != "ga4" {
		t.Fatal("declared article service is never eligible")
	}
	for _, path := range []string{"/en/missing", "/en/public-consent?token=private", "/_pressprout/search/en"} {
		if c := get(path, false); len(c.AllowedServices) != 0 {
			t.Fatal("non-article/query eligible")
		}
	}
	if c := get("/en/public-consent", true); len(c.AllowedServices) != 0 {
		t.Fatal("authenticated request eligible")
	}
	now := time.Now().UTC()
	submission := consent.Submission{EventID: uuid.NewString(), Site: config.Policy.Site, Epoch: config.Policy.Epoch, PolicyVersion: config.Policy.Version, Locale: "en", DecidedAt: now, Sequence: 1, Choices: consent.Choices{Analytics: true}, Region: config.Region, PrivacySignals: config.PrivacySignals, Restrictions: &consent.Processing{}}
	encoded, err := json.Marshal(submission)
	must(err)
	post := func(origin string, want int) {
		r := httptest.NewRequest("POST", readerFixtureOrigin+consentPrefix+"receipts", bytes.NewReader(encoded))
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("receipt status %d, want %d", w.Code, want)
		}
	}
	post("", 403)
	post("https://other.example", 403)
	post(readerFixtureOrigin, 200)
	post(readerFixtureOrigin, 200)
	receipts, err := store.ConsentReceipts(ctx, site)
	must(err)
	if len(receipts) != 1 {
		t.Fatal("idempotent receipt duplicated")
	}
	setting, err := store.GetMeasurementSetting(ctx, site)
	must(err)
	_, err = store.SetMeasurementSetting(ctx, site, setting.Version, false, setting.ID)
	must(err)
	post(readerFixtureOrigin, 409)
	if c := get("/en/public-consent", false); len(c.AllowedServices) != 1 || c.AllowedServices[0] != "video" {
		t.Fatal("disabled GA4 eligible")
	}
	// An archive attached to a CMS Page still has an article publication row;
	// its selected layout must keep GA4 ineligible while generic services work.
	pageType := uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: pageType, Namespace: "core", Key: "page", Label: "Page"}))
	page, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: pageType, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Catalog", Slug: "catalog", LayoutKey: "catalog", Body: []byte("[]")})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: page.ContentID, ActorID: actor, ExpectedVersion: page.Version}, HostID: host, Path: "/en/catalog", Revision: page.Revision, Visibility: "public"})
	must(err)
	setting, err = store.GetMeasurementSetting(ctx, site)
	must(err)
	_, err = store.SetMeasurementSetting(ctx, site, setting.Version, true, setting.ID)
	must(err)
	theme, err := rendering.LoadLocalizedTheme(map[string]string{"layout-catalog.html": "{{.Content.Title}}"}, nil, nil, "", nil, rendering.ThemeOptions{Layouts: map[string]string{"catalog": "Catalog"}, ArchivePages: map[string]rendering.ArchivePageBinding{"catalog": {Namespace: "consent", Type: "article"}}})
	must(err)
	origin, _ := url.Parse(readerFixtureOrigin)
	h, err = consentHandler(site, host, origin, store, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil })
	must(err)
	archive := get("/en/catalog", false)
	if len(archive.AllowedServices) != 1 || archive.AllowedServices[0] != "video" {
		t.Fatal("attached archive broadened GA4 eligibility")
	}
	// Only the immediate explicitly trusted proxy may supply coarse location.
	trusted, err := newConsentRegionResolver([]string{"192.0.2.0/24"})
	must(err)
	h, err = consentHandler(site, host, origin, store, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil }, trusted)
	must(err)
	regionalGet := func(peer, country, subdivision, gpc string) consent.Config {
		r := httptest.NewRequest("GET", readerFixtureOrigin+consentPrefix+"config?lang=en&path=%2Fen%2Fpublic-consent", nil)
		r.RemoteAddr = peer
		r.Header.Set("X-Pressprout-Country", country)
		r.Header.Set("X-Pressprout-Subdivision", subdivision)
		if gpc != "" {
			r.Header.Set("Sec-GPC", gpc)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("regional config %d", w.Code)
		}
		var out consent.Config
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	if c := regionalGet("192.0.2.5:1234", "US", "US-CA", ""); len(c.AllowedServices) != 0 {
		t.Fatal("parent and subdivision service exclusions did not apply")
	}
	if c := regionalGet("192.0.2.5:1234", "US", "US-NY", ""); len(c.AllowedServices) != 1 || c.AllowedServices[0] != "ga4" {
		t.Fatal("sibling subdivision inherited a local service exclusion")
	}
	regional := regionalGet("192.0.2.5:1234", "DE", "", "1")
	if len(regional.AllowedServices) != 0 {
		t.Fatal("GPC allowed a sharing or marketing service")
	}
	regional = regionalGet("192.0.2.5:1234", "US", "US-CA", "1")
	if regional.Region == nil || regional.Region.ProfileID != "us-ca" {
		t.Fatal("trusted regional selection not enforced")
	}
	if regional.PrivacySignals == nil || !regional.PrivacySignals.GPC {
		t.Fatal("GPC signal not propagated")
	}
	if len(regional.AllowedServices) != 0 {
		t.Fatalf("GPC left %d unknown or marketing services eligible", len(regional.AllowedServices))
	}
	forged := regionalGet("203.0.113.5:1234", "US", "US-CA", "")
	if forged.Region == nil || forged.Region.ProfileID != "global-strict" || forged.Region.Country != "" {
		t.Fatal("untrusted region header accepted")
	}
	regionalSubmission := consent.Submission{EventID: uuid.NewString(), Site: regional.Policy.Site, Epoch: regional.Policy.Epoch, PolicyVersion: regional.Policy.Version, Locale: "en", DecidedAt: time.Now().UTC(), Sequence: 1, Choices: consent.Choices{Analytics: true, Marketing: true}, Region: regional.Region, PrivacySignals: regional.PrivacySignals, Restrictions: &consent.Processing{Sale: true, Sharing: true, TargetedAdvertising: true}}
	regionalPost := func(country string, signals *consent.PrivacySignals, want int) {
		regionalSubmission.PrivacySignals = signals
		body, err := json.Marshal(regionalSubmission)
		must(err)
		r := httptest.NewRequest("POST", readerFixtureOrigin+consentPrefix+"receipts", bytes.NewReader(body))
		r.RemoteAddr = "192.0.2.5:1234"
		r.Header.Set("Origin", readerFixtureOrigin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Sec-GPC", "1")
		r.Header.Set("X-Pressprout-Country", country)
		if country == "US" {
			r.Header.Set("X-Pressprout-Subdivision", "US-CA")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("regional receipt status %d, want %d", w.Code, want)
		}
	}
	regionalPost("US", &consent.PrivacySignals{GPC: true}, 200)
	regionalPost("US", &consent.PrivacySignals{GPC: false}, 409)
	regionalPost("DE", &consent.PrivacySignals{GPC: true}, 409)
	changedTrust, err := newConsentRegionResolver([]string{"192.0.2.5/32"})
	must(err)
	h, err = consentHandler(site, host, origin, store, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil }, changedTrust)
	must(err)
	regionalPost("US", &consent.PrivacySignals{GPC: true}, 409)
	must(store.VerifyConsent(ctx))
}
