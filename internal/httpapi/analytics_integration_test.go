package httpapi

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/analyticsservice"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/provideranalytics"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestAnalyticsHTTPContract covers the desk's Analytics endpoints end to end:
// views and searches counted by the recorder, the reports, the CSV exports,
// the collection setting and who may read them.
func TestAnalyticsHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "desk", Key: "post", Label: "Posts"}))
	identity := access.New(store)
	login := func(name string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		password := uuid.NewString()
		id, err := identity.CreateUser(ctx, site, name, password, role, locale, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return id, session.Token
	}
	actor, operator := login("stats-admin", access.Admin, "")
	_, err := store.SetSiteRole(ctx, site, "custom:analyst", "Analyst", []string{"analytics"}, 0)
	must(err)
	_, analyst := login("stats-analyst", access.Role("custom:analyst"), "")
	_, editor := login("stats-editor", access.Editor, "")
	_, publisher := login("stats-publisher", access.Publisher, "")
	_, scoped := login("stats-scoped", access.Editor, "en")
	_, translator := login("stats-translator", access.Translator, "uk")
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	decodeBody := func(reply *httptest.ResponseRecorder, value any) {
		t.Helper()
		must(json.Unmarshal(reply.Body.Bytes(), value))
	}

	t.Run("PageSpeed request limits", func(t *testing.T) {
		const path = "/api/v1/analytics/integrations/google/pagespeed"
		var calls atomic.Int32
		provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			_, _ = w.Write([]byte(`{}`))
		}))
		defer provider.Close()
		previous := api.providerAnalytics
		defer func() { api.providerAnalytics = previous }()
		api.providerAnalytics = provideranalytics.NewService(store, nil).WithEndpoints(provider.Client(), provideranalytics.Endpoints{PageSpeedBase: provider.URL})
		for _, tc := range []struct {
			body string
			want string
		}{{"{}", origin.String()}, {`{"url":"https://example.org/article"}`, "https://example.org/article"}} {
			reply := request("POST", path, analyst, "", json.RawMessage(tc.body), 200)
			var report provideranalytics.PageSpeedReport
			decodeBody(reply, &report)
			if report.URL != tc.want {
				t.Fatalf("PageSpeed target = %q, want %q", report.URL, tc.want)
			}
		}
		for _, tc := range []struct {
			body   string
			status int
		}{
			{`{"url":"https://example.org/` + strings.Repeat("a", 8192) + `"}`, 413},
			{`{"url":"https://example.org","url":""}`, 400},
			{`{}{}`, 400},
			{`{"extra":true}`, 400},
			{`{"url":`, 400},
		} {
			r := httptest.NewRequest("POST", origin.String()+path, strings.NewReader(tc.body))
			r.ContentLength = -1
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", origin.String())
			r.AddCookie(&http.Cookie{Name: api.cookie, Value: analyst})
			w := httptest.NewRecorder()
			api.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Errorf("PageSpeed POST = %d, want %d", w.Code, tc.status)
			}
		}
		if calls.Load() != 4 {
			t.Errorf("provider calls = %d, want two strategies per valid request", calls.Load())
		}
	})

	published, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "en", Slug: "seed-guide", Title: "Seed guide", Body: json.RawMessage(`[]`)})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: published.ContentID,
		ActorID: actor, ExpectedVersion: published.Version}, HostID: host, Revision: published.Revision, Path: "/en/seed-guide", Visibility: "public"})
	must(err)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "uk", Slug: "chernetka", Title: "Чернетка", Body: json.RawMessage(`[]`)})
	must(err)

	recorder := analytics.NewRecorder(store)
	visit := func(content uuid.UUID, locale, referer string, headers ...string) {
		r := httptest.NewRequest(http.MethodGet, "https://www.example.test/page", nil)
		r.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) Gecko/20100101 Firefox/140.0")
		r.Header.Set("Accept", "text/html")
		if referer != "" {
			r.Header.Set("Referer", referer)
		}
		for i := 0; i+1 < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		recorder.View(r, site, host, "example.test", content, locale)
	}
	listing := func(kind, ref, referer string) {
		r := httptest.NewRequest(http.MethodGet, "https://example.test/", nil)
		r.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) Gecko/20100101 Firefox/140.0")
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Referer", referer)
		recorder.Listing(r, site, host, "example.test", kind, ref, "en")
	}
	search := func(query string, empty bool) {
		r := httptest.NewRequest(http.MethodGet, "https://example.test/_/en/search", nil)
		r.Header.Set("User-Agent", "Mozilla/5.0 Firefox/140.0")
		r.Header.Set("Accept", "text/html")
		recorder.Search(r, site, host, "en", query, empty)
	}

	t.Run("access", func(t *testing.T) {
		request("GET", "/api/v1/analytics/summary", "", "", nil, 401)
		for _, token := range []string{scoped, translator, editor, publisher} {
			request("GET", "/api/v1/analytics/summary", token, "", nil, 403)
			request("GET", "/api/v1/analytics/overview", token, "", nil, 403)
			request("GET", "/api/v1/analytics/export.csv?report=days", token, "", nil, 403)
		}
		for _, token := range []string{operator, analyst} {
			request("GET", "/api/v1/analytics/summary", token, "", nil, 200)
		}
		var session map[string]any
		decodeBody(request("GET", "/api/v1/session", analyst, "", nil, 200), &session)
		if !slices.Contains(sessionCapabilityList(session), "analytics") {
			t.Fatalf("analyst session = %v", session)
		}
		decodeBody(request("GET", "/api/v1/session", editor, "", nil, 200), &session)
		if slices.Contains(sessionCapabilityList(session), "analytics") {
			t.Fatalf("editor session = %v", session)
		}
	})

	t.Run("setting", func(t *testing.T) {
		const path = "/api/v1/analytics/settings"
		request("GET", path, editor, "", nil, 403)
		var setting storage.AnalyticsSetting
		initial := request("GET", path, operator, "", nil, 200)
		decodeBody(initial, &setting)
		if initial.Header().Get("ETag") != versionTag(0) || setting != (storage.AnalyticsSetting{NotFoundMonitor: true}) {
			t.Fatalf("default setting %+v", setting)
		}
		// Statistics follow the analytics module; the setting is the 404 monitor and excluded IPs.
		off := map[string]bool{"not_found_monitor": false}
		request("PUT", path, editor, versionTag(0), off, 403)
		request("PUT", path, operator, "", off, 428)
		request("PUT", path, operator, versionTag(0), map[string]any{}, 422)
		request("PUT", path, operator, versionTag(0), map[string]bool{"enabled": false, "not_found_monitor": true}, 400)
		request("PUT", path, operator, versionTag(0), map[string]any{"not_found_monitor": true, "excluded_ips": "not-an-ip"}, 422)
		saved := request("PUT", path, operator, versionTag(0), map[string]any{"not_found_monitor": false, "excluded_ips": "203.0.113.10, 2001:db8::/32"}, 200)
		decodeBody(saved, &setting)
		if saved.Header().Get("ETag") != versionTag(1) || setting.NotFoundMonitor || setting.ExcludedIPs != "203.0.113.10\n2001:db8::/32" {
			t.Fatalf("saved setting %+v", setting)
		}
		// Omitting excluded_ips preserves the saved list.
		preserved := request("PUT", path, operator, versionTag(1), map[string]any{"not_found_monitor": false}, 200)
		decodeBody(preserved, &setting)
		if preserved.Header().Get("ETag") != versionTag(2) || setting.ExcludedIPs != "203.0.113.10\n2001:db8::/32" {
			t.Fatalf("omitting excluded_ips should preserve saved list: %+v", setting)
		}
		if stale := request("PUT", path, operator, versionTag(0), map[string]bool{"not_found_monitor": true}, 409); stale.Header().Get("ETag") != versionTag(2) {
			t.Fatal("a stale save must report the current version")
		}
		cleared := request("PUT", path, operator, versionTag(2), map[string]any{"not_found_monitor": false, "excluded_ips": ""}, 200)
		decodeBody(cleared, &setting)
		if cleared.Header().Get("ETag") != versionTag(3) || setting.ExcludedIPs != "" {
			t.Fatalf("clearing excluded_ips failed: %+v", setting)
		}
		// Browser exclusion endpoint sets/clears the first-party no-track cookie.
		const browserPath = "/api/v1/analytics/browser-exclusion"
		request("GET", browserPath, editor, "", nil, 403)
		var browserStatus struct {
			Excluded         bool   `json:"excluded"`
			CookieName       string `json:"cookie_name"`
			SharedOrigin     bool   `json:"shared_origin"`
			ClientAddress    string `json:"client_address"`
			ClientIPExcluded bool   `json:"client_ip_excluded"`
			EnvExcludedIPs   string `json:"env_excluded_ips"`
		}
		decodeBody(request("GET", browserPath, analyst, "", nil, 200), &browserStatus)
		if browserStatus.Excluded || browserStatus.CookieName != analytics.NoTrackCookieName || !browserStatus.SharedOrigin {
			t.Fatalf("initial browser exclusion status %+v", browserStatus)
		}
		request("PUT", browserPath, analyst, "", map[string]any{}, 422)
		enabledReply := request("PUT", browserPath, analyst, "", map[string]any{"excluded": true}, 200)
		decodeBody(enabledReply, &browserStatus)
		if !browserStatus.Excluded {
			t.Fatalf("browser exclusion enable status %+v", browserStatus)
		}
		var setCookie *http.Cookie
		for _, c := range enabledReply.Result().Cookies() {
			if c.Name == analytics.NoTrackCookieName {
				setCookie = c
			}
		}
		if setCookie == nil || setCookie.Value != "1" || !setCookie.HttpOnly || !setCookie.Secure || setCookie.MaxAge <= 0 {
			t.Fatalf("expected secure HttpOnly no-track cookie, got %+v", setCookie)
		}
		checkReq := httptest.NewRequest("GET", origin.String()+browserPath, nil)
		checkReq.AddCookie(&http.Cookie{Name: api.cookie, Value: analyst})
		checkReq.AddCookie(setCookie)
		checkRec := httptest.NewRecorder()
		api.ServeHTTP(checkRec, checkReq)
		if checkRec.Code != 200 {
			t.Fatalf("GET browser exclusion with cookie HTTP %d", checkRec.Code)
		}
		decodeBody(checkRec, &browserStatus)
		if !browserStatus.Excluded {
			t.Fatalf("expected excluded=true when cookie sent, got %+v", browserStatus)
		}
		disabledReply := request("PUT", browserPath, analyst, "", map[string]any{"excluded": false}, 200)
		decodeBody(disabledReply, &browserStatus)
		if browserStatus.Excluded {
			t.Fatalf("expected excluded=false after disabling, got %+v", browserStatus)
		}
		// With the analytics module off its routes answer module_disabled and nothing reaches the database.
		_, err := store.SetModule(ctx, builtinmodules.Analytics, false)
		must(err)
		if body := request("GET", "/api/v1/analytics/overview", analyst, "", nil, 404).Body.String(); !strings.Contains(body, "module_disabled") {
			t.Fatalf("analytics off: %s", body)
		}
		visit(published.ContentID, "en", "")
		must(recorder.Flush())
		visit(published.ContentID, "en", "")
		must(recorder.Flush())
		_, err = store.SetModule(ctx, builtinmodules.Analytics, true)
		must(err)
		var overview struct {
			Totals struct {
				Views int64 `json:"views"`
			} `json:"totals"`
		}
		decodeBody(request("GET", "/api/v1/analytics/overview", analyst, "", nil, 200), &overview)
		if overview.Totals.Views != 0 {
			t.Fatalf("the analytics module counted while off: %+v", overview)
		}
		must(recorder.Flush())
	})

	t.Run("reports", func(t *testing.T) {
		visit(published.ContentID, "en", "https://www.google.com/")
		visit(published.ContentID, "en", "https://google.com/search?q=seeds")
		visit(published.ContentID, "en", "https://example.test/")
		visit(draft.ContentID, "uk", "")
		visit(draft.ContentID, "uk", "", "DNT", "1")
		visit(draft.ContentID, "uk", "", "User-Agent", "Googlebot/2.1")
		listing(storage.ListingHome, "", "https://t.co/abc")
		for range 3 {
			search("Seeds", false)
		}
		search("rare term", true)
		search("call 0671234567", true)
		must(recorder.Flush())

		today := time.Now().UTC().Format(time.DateOnly)
		var overview struct {
			From   string `json:"from"`
			To     string `json:"to"`
			Totals struct {
				storage.AnalyticsTotals
				Entrances int64 `json:"entrances"`
				NotFound  int64 `json:"not_found"`
			} `json:"totals"`
			Days           []map[string]any                `json:"days"`
			TopArticles    []storage.AnalyticsArticleTotal `json:"top_articles"`
			TopListings    []storage.AnalyticsListingTotal `json:"top_listings"`
			TopReferrers   []categorizedReferrer           `json:"top_referrers"`
			TopSearches    []storage.AnalyticsSearchCount  `json:"top_searches"`
			HiddenSearches int64                           `json:"hidden_searches"`
		}
		decodeBody(request("GET", "/api/v1/analytics/overview", analyst, "", nil, 200), &overview)
		want := storage.AnalyticsTotals{Views: 4, ListingViews: 1, ReferredViews: 3, DirectViews: 1, InternalViews: 1, SearchViews: 2, SocialViews: 1,
			Searches: 5, EmptySearches: 2, OtherSearches: 1, BotRequests: 1}
		if overview.To != today || len(overview.Days) != 30 || overview.Totals.AnalyticsTotals != want || overview.Totals.Entrances != 4 ||
			len(overview.TopListings) != 1 || overview.TopListings[0].Kind != storage.ListingHome {
			t.Fatalf("overview %+v", overview)
		}
		if len(overview.TopArticles) != 2 || overview.TopArticles[0].Title != "Seed guide" || overview.TopArticles[0].Status != "published" ||
			overview.TopArticles[0].Path != "/en/seed-guide" || overview.TopArticles[0].Views != 3 || overview.TopArticles[1].Status != "unpublished" ||
			overview.TopArticles[1].Title != "Чернетка" || overview.TopArticles[1].TypeLabel != "Posts" {
			t.Fatalf("top articles %+v", overview.TopArticles)
		}
		if len(overview.TopReferrers) != 2 || overview.TopReferrers[0] != (categorizedReferrer{AnalyticsReferrerCount: storage.AnalyticsReferrerCount{Host: "google.com", Views: 2}, Category: "search"}) ||
			overview.TopReferrers[1].Category != "social" {
			t.Fatalf("top referrers %+v", overview.TopReferrers)
		}
		if len(overview.TopSearches) != 1 || overview.TopSearches[0].Term != "seeds" || overview.HiddenSearches != 1 {
			t.Fatalf("top searches %+v (hidden %d)", overview.TopSearches, overview.HiddenSearches)
		}

		var article struct {
			Items []storage.AnalyticsArticleTotal `json:"items"`
			Days  []struct {
				Date   string  `json:"date"`
				Views  int64   `json:"views"`
				ByItem []int64 `json:"by_item"`
			} `json:"days"`
		}
		decodeBody(request("GET", "/api/v1/analytics/articles/"+published.ContentID.String()+"?from="+today+"&to="+today, analyst, "", nil, 200), &article)
		if len(article.Items) != 1 || article.Items[0].Views != 3 || len(article.Days) != 1 || article.Days[0].ByItem[0] != 3 {
			t.Fatalf("article stats %+v", article)
		}
		request("GET", "/api/v1/analytics/articles/"+uuid.NewString(), analyst, "", nil, 404)
		request("GET", "/api/v1/analytics/articles/not-an-id", analyst, "", nil, 404)

		var list struct {
			Total int                             `json:"total"`
			Items []storage.AnalyticsArticleTotal `json:"items"`
		}
		decodeBody(request("GET", "/api/v1/analytics/articles?locale=uk&per_page=5", analyst, "", nil, 200), &list)
		if list.Total != 1 || list.Items[0].ContentID != draft.ContentID {
			t.Fatalf("uk articles %+v", list)
		}
		request("GET", "/api/v1/analytics/articles?locale=UK", analyst, "", nil, 422)
		var searches struct {
			Total          int   `json:"total"`
			HiddenTerms    int   `json:"hidden_terms"`
			OtherSearches  int64 `json:"other_searches"`
			EmptySearches  int64 `json:"empty_searches"`
			HiddenSearches int64 `json:"hidden_searches"`
		}
		decodeBody(request("GET", "/api/v1/analytics/searches?sort=empty", analyst, "", nil, 200), &searches)
		if searches.Total != 1 || searches.HiddenTerms != 1 || searches.OtherSearches != 1 || searches.EmptySearches != 2 {
			t.Fatalf("searches %+v", searches)
		}
		var missing struct {
			Enabled     bool  `json:"enabled"`
			Total       int64 `json:"total"`
			CanRedirect bool  `json:"can_redirect"`
		}
		var referrers struct {
			Categories map[string]int64 `json:"categories"`
			Entrances  int64            `json:"entrances"`
		}
		decodeBody(request("GET", "/api/v1/analytics/referrers", analyst, "", nil, 200), &referrers)
		if referrers.Categories["search"] != 2 || referrers.Categories["social"] != 1 || referrers.Categories["direct"] != 1 ||
			referrers.Categories["other"] != 0 || referrers.Entrances != 4 {
			t.Fatalf("referrer categories %+v", referrers)
		}
		var listings struct {
			Total        int                             `json:"total"`
			ListingViews int64                           `json:"listing_views"`
			Items        []storage.AnalyticsListingTotal `json:"items"`
		}
		decodeBody(request("GET", "/api/v1/analytics/listings", analyst, "", nil, 200), &listings)
		if listings.Total != 1 || listings.ListingViews != 1 || listings.Items[0].Kind != storage.ListingHome || listings.Items[0].Views != 1 {
			t.Fatalf("listings %+v", listings)
		}
		request("GET", "/api/v1/analytics/listings", translator, "", nil, 403)
		decodeBody(request("GET", "/api/v1/analytics/not-found", analyst, "", nil, 200), &missing)
		if missing.Enabled || missing.Total != 0 || missing.CanRedirect {
			t.Fatalf("not found %+v", missing)
		}
		var summary struct {
			Views        int64                           `json:"views"`
			ListingViews int64                           `json:"listing_views"`
			Entrances    int64                           `json:"entrances"`
			Days         []map[string]any                `json:"days"`
			TopArticles  []storage.AnalyticsArticleTotal `json:"top_articles"`
		}
		decodeBody(request("GET", "/api/v1/analytics/summary", analyst, "", nil, 200), &summary)
		if summary.Views != 4 || summary.ListingViews != 1 || summary.Entrances != 4 || len(summary.Days) != 7 || len(summary.TopArticles) != 2 {
			t.Fatalf("summary %+v", summary)
		}
		for _, bad := range []string{"from=2026-13-01", "to=yesterday", "from=" + today + "&to=2000-01-01", "to=2000-01-01"} {
			request("GET", "/api/v1/analytics/overview?"+bad, analyst, "", nil, 422)
		}
	})

	t.Run("exports", func(t *testing.T) {
		request("GET", "/api/v1/analytics/export.csv?report=everything", analyst, "", nil, 422)
		read := func(report string) [][]string {
			t.Helper()
			reply := request("GET", "/api/v1/analytics/export.csv?report="+report, analyst, "", nil, 200)
			if !strings.HasPrefix(reply.Header().Get("Content-Disposition"), `attachment; filename="pressprout-analytics-`+report+"-") {
				t.Fatalf("%s disposition %q", report, reply.Header().Get("Content-Disposition"))
			}
			rows, err := csv.NewReader(reply.Body).ReadAll()
			must(err)
			return rows
		}
		if days := read("days"); len(days) != 31 || days[0][0] != "date" || days[30][1] != "4" {
			t.Fatalf("days csv %v", days[:2])
		}
		articles := read("articles")
		if len(articles) != 3 || articles[0][3] != "title" || articles[1][5] == "" {
			t.Fatalf("articles csv %v", articles)
		}
		if listings := read("listings"); len(listings) != 2 || listings[1][1] != "home" || listings[1][4] != "1" {
			t.Fatalf("listings csv %v", listings)
		}
		if referrers := read("referrers"); len(referrers) != 3 || referrers[1][1] != "google.com" || referrers[1][2] != "search" || referrers[1][3] != "2" {
			t.Fatalf("referrers csv %v", referrers)
		}
		if searches := read("searches"); len(searches) != 2 || searches[1][1] != "seeds" || searches[1][2] != "3" {
			t.Fatalf("searches csv %v", searches)
		}
	})
}

func TestAnalyticsRetention(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "desk", Key: "post", Label: "Posts"}))
	identity := access.New(store)
	password := uuid.NewString()
	actor, err := identity.CreateUser(ctx, site, "stats-retention", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "stats-retention", password)
	must(err)
	digest, err := sessionDigest(session.Token)
	must(err)
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	a := storage.OperationAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Retention", Body: []byte("[]")})
	must(err)
	now := time.Now().UTC()
	day := func(ago int) time.Time { return now.AddDate(0, 0, -ago) }
	service := analyticsservice.Service{Store: store, HostID: host, Now: func() time.Time { return now }}
	for _, ago := range []int{0, 365} {
		must(store.RecordAnalyticsDay(ctx, site, host, storage.AnalyticsDayBatch{At: day(ago), Totals: storage.AnalyticsTotals{Views: 365}, Articles: []storage.AnalyticsArticleCount{{ContentID: draft.ContentID, Locale: "en", Views: 365}}}))
	}
	for _, days := range []int{365, 400, 730} {
		q := analyticsservice.Query{From: day(days - 1).Format(time.DateOnly)}
		overview, err := service.Overview(ctx, a, q)
		must(err)
		article, err := service.Article(ctx, a, draft.ContentID, q)
		must(err)
		available := days == 365
		var previous int64
		if available {
			previous = 365
		}
		if overview.Data.ComparisonAvailable != available || article.Data.ComparisonAvailable != available || overview.Data.Previous.Views != previous || article.Data.PreviousViews != previous || available && (overview.Data.Totals.Views != previous || article.Data.Items[0].Views != previous) {
			t.Fatalf("incorrect comparison for %d days", days)
		}
	}
	for ago, count := range map[int]int64{0: 2, 89: 1} {
		must(store.RecordAnalyticsDay(ctx, site, host, storage.AnalyticsDayBatch{At: day(ago), Totals: storage.AnalyticsTotals{Searches: count}, Searches: []storage.AnalyticsSearchCount{{Locale: "en", Term: "retention", Searches: count}}}))
	}
	// Advance only the report clock so an expired 404 bucket still exists.
	must(store.RecordNotFound(ctx, site, host, []storage.NotFoundHit{{Path: "/expired", Hits: 4, LastSeen: day(29)}, {Path: "/retained", Hits: 1, LastSeen: day(27)}}))
	service.Now = func() time.Time { return day(-2) }
	q404 := analyticsservice.Query{From: day(87).Format(time.DateOnly), Report: "days"}
	stats, err := service.Overview(ctx, a, q404)
	must(err)
	if stats.Data.Totals.NotFound != 1 || stats.Data.Retention.NotFoundFrom != day(27).Format(time.DateOnly) {
		t.Fatalf("unexpected 404 coverage %+v", stats.Data.Retention)
	}
	export, err := service.ExportCSV(ctx, a, q404)
	must(err)
	daily, err := csv.NewReader(export).ReadAll()
	must(export.Close())
	must(err)
	if len(daily) != 91 || daily[59][12] != "" || daily[61][12] != "1" || daily[89][12] != "0" {
		t.Fatal("unexpected expired or retained 404 CSV values")
	}

	// Advance the report clock without pruning the stored terms.
	for _, tc := range []struct {
		today, to, visible int
		total, hidden      int64
	}{{0, 0, 1, 3, 0}, {-1, -1, 0, 3, 2}, {-1, 89, 0, 1, 0}} {
		service.Now = func() time.Time { return day(tc.today) }
		q := analyticsservice.Query{From: day(364).Format(time.DateOnly), To: day(tc.to).Format(time.DateOnly)}
		overview, err := service.Overview(ctx, a, q)
		must(err)
		searches, err := service.Searches(ctx, a, q)
		must(err)
		q.Report = "searches"
		file, err := service.ExportCSV(ctx, a, q)
		must(err)
		rows, err := csv.NewReader(file).ReadAll()
		must(file.Close())
		must(err)
		if searches.Data.SearchFrom != day(tc.today+89).Format(time.DateOnly) || overview.Data.Retention.SearchFrom != searches.Data.SearchFrom {
			t.Fatal("incorrect term coverage")
		}
		if len(overview.Data.TopSearches) != tc.visible || len(searches.Data.Items) != tc.visible || len(rows) != 1+tc.visible || searches.Data.Searches != tc.total || overview.Data.Totals.Searches != tc.total || searches.Data.HiddenSearches != tc.hidden || overview.Data.HiddenSearches != tc.hidden {
			t.Fatalf("unexpected search visibility for %+v", tc)
		}
	}
	recorder := analytics.NewRecorder(store)
	for _, hostName := range []string{"google.co.uk", "google.example.org"} {
		r := httptest.NewRequest(http.MethodGet, "https://example.test/", nil)
		r.Header.Set("Referer", "https://"+hostName+"/")
		r.Header.Set("Accept", "text/html")
		r.Header.Set("User-Agent", "Mozilla/5.0 Firefox/140.0")
		recorder.View(r, site, host, "example.test", draft.ContentID, "en")
	}
	must(recorder.Flush())
	refs, err := service.Referrers(ctx, a, analyticsservice.Query{})
	must(err)
	categories := map[string]string{}
	for _, item := range refs.Data.Items {
		categories[item.Host] = item.Category
	}
	if refs.Data.Categories["search"] != 1 || refs.Data.Categories["other"] != 1 || categories["google.co.uk"] != "search" || categories["google.example.org"] != "other" {
		t.Fatalf("unexpected referrers %+v", refs.Data)
	}
}
