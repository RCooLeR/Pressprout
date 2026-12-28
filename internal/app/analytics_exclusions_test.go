package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestAnalyticsAndConsentExclusionsPublicContract(t *testing.T) {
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
	actor, err := store.CreateSiteUser(ctx, site, "excl-owner", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "excl", Key: "post", Label: "Post"}))
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Exclusion check", Slug: "exclusion-check", Body: []byte("[]"),
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
		HostID:            host, Path: "/en/exclusion-check", Revision: draft.Revision, Visibility: "public",
	})
	must(err)
	_, err = store.SetMeasurementSetting(ctx, site, 0, true, "G-EXCL123")
	must(err)
	_, err = store.SetAnalyticsSetting(ctx, site, 0, storage.AnalyticsSetting{
		NotFoundMonitor: true,
		ExcludedIPs:     "203.0.113.7",
	})
	must(err)

	exclusions, err := analytics.NewExclusionFilter("198.51.100.0/24", func(ctx context.Context) (string, error) {
		setting, err := store.GetAnalyticsSetting(ctx, site)
		if err != nil {
			return "", err
		}
		return setting.ExcludedIPs, nil
	})
	must(err)
	must(exclusions.Refresh(ctx))

	resolveAddr := func(r *http.Request) netip.Addr {
		if raw := r.Header.Get("X-Test-Client-IP"); raw != "" {
			if addr, err := netip.ParseAddr(raw); err == nil {
				return addr
			}
		}
		return netip.MustParseAddr("93.184.216.34")
	}

	recorder := analytics.NewRecorder(store)
	recorder.SetExclusions(exclusions, resolveAddr)
	notFound := httpserver.NewNotFoundRecorder(store)
	var cacheCtrl httpserver.CacheController

	h, err := siteHandler(ctx, site, host, store, siteConfig{
		public:              readerFixtureOrigin,
		themesDir:           t.TempDir(),
		cacheEpoch:          uuid.NewString(),
		clientAddr:          resolveAddr,
		analytics:           recorder,
		analyticsExclusions: exclusions,
		notFoundRecorder:    notFound,
		onCacheController:   func(cc httpserver.CacheController) { cacheCtrl = cc },
	})
	must(err)

	visit := func(path, clientIP string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, readerFixtureOrigin+path, nil)
		r.Header.Set("Accept", "text/html")
		r.Header.Set("User-Agent", "Mozilla/5.0 Firefox/140.0")
		if clientIP != "" {
			r.Header.Set("X-Test-Client-IP", clientIP)
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	consentCfg := func(clientIP string, cookies ...*http.Cookie) consent.Config {
		t.Helper()
		q := url.Values{"path": {"/en/exclusion-check"}, "lang": {"en"}}
		w := visit(consentPrefix+"config?"+q.Encode(), clientIP, cookies...)
		if w.Code != http.StatusOK {
			t.Fatalf("consent config HTTP %d", w.Code)
		}
		var cfg consent.Config
		must(json.Unmarshal(w.Body.Bytes(), &cfg))
		return cfg
	}

	// 1. Normal visitor populates cache, receives consent runtime, increments views and 404s.
	normalPage := visit("/en/exclusion-check", "93.184.216.34")
	if normalPage.Code != http.StatusOK || !strings.Contains(normalPage.Body.String(), consentPrefix) {
		t.Fatalf("normal visitor should see consent runtime (status=%d)", normalPage.Code)
	}
	if cfg := consentCfg("93.184.216.34"); len(cfg.AllowedServices) != 1 || cfg.AllowedServices[0] != "ga4" {
		t.Fatalf("normal visitor consent services = %v, want [ga4]", cfg.AllowedServices)
	}
	// Second normal request hits the HTML cache.
	normalCached := visit("/en/exclusion-check", "93.184.216.34")
	if normalCached.Code != http.StatusOK {
		t.Fatalf("cached normal page HTTP %d", normalCached.Code)
	}
	if cacheCtrl != nil && cacheCtrl.CacheStats().Hits == 0 {
		t.Fatalf("expected anonymous HTML cache hit for second normal visitor: %+v", cacheCtrl.CacheStats())
	}
	visit("/en/missing-by-visitor", "93.184.216.34")

	// 2. Staff cookie: excluded from views, 404s, and consent.
	staffCookie := &http.Cookie{Name: "__Host-pressprout", Value: "staff-session"}
	staffPage := visit("/en/exclusion-check", "93.184.216.34", staffCookie)
	if staffPage.Code != http.StatusOK || strings.Contains(staffPage.Body.String(), consentPrefix) {
		t.Fatalf("staff visitor should not receive consent runtime")
	}
	if cfg := consentCfg("93.184.216.34", staffCookie); len(cfg.AllowedServices) != 0 {
		t.Fatalf("staff consent services = %v, want empty", cfg.AllowedServices)
	}
	visit("/en/missing-by-staff", "93.184.216.34", staffCookie)

	// 3. Browser exclusion cookie (no staff session): excluded from views, 404s, and consent.
	noTrackCookie := &http.Cookie{Name: analytics.NoTrackCookieName, Value: "1"}
	noTrackPage := visit("/en/exclusion-check", "93.184.216.34", noTrackCookie)
	if noTrackPage.Code != http.StatusOK || strings.Contains(noTrackPage.Body.String(), consentPrefix) {
		t.Fatalf("browser-excluded visitor should not receive consent runtime")
	}
	if cfg := consentCfg("93.184.216.34", noTrackCookie); len(cfg.AllowedServices) != 0 {
		t.Fatalf("browser-excluded consent services = %v, want empty", cfg.AllowedServices)
	}
	visit("/en/missing-by-notrack", "93.184.216.34", noTrackCookie)

	// 4. Env CIDR excluded IP and Site excluded IP (no cookies at all!):
	// must bypass the warm anonymous HTML cache, omit consent, and record 0 views & 0 404s.
	for _, excludedIP := range []string{"198.51.100.42", "203.0.113.7"} {
		ipPage := visit("/en/exclusion-check", excludedIP)
		if ipPage.Code != http.StatusOK || strings.Contains(ipPage.Body.String(), consentPrefix) {
			t.Fatalf("excluded IP %s should bypass cache and omit consent runtime", excludedIP)
		}
		if cfg := consentCfg(excludedIP); len(cfg.AllowedServices) != 0 {
			t.Fatalf("excluded IP %s consent services = %v, want empty", excludedIP, cfg.AllowedServices)
		}
		visit("/en/missing-by-"+excludedIP, excludedIP)
	}

	// Verify live recorder metrics & flushed counts.
	m := recorder.Metrics()
	if m.ArticleViews != 2 {
		t.Fatalf("article views = %d, want 2 (only the two normal visits)", m.ArticleViews)
	}
	if m.ExcludedStaff != 1 || m.ExcludedBrowserCookie != 1 || m.ExcludedIP != 2 {
		t.Fatalf("excluded metrics = %+v, want staff=1 browser_cookie=1 ip=2", m)
	}
	if got := notFound.RecordedTotal(); got != 1 {
		t.Fatalf("notFound.RecordedTotal() = %d, want 1", got)
	}
}
