package analytics

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const browserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36"

func pageRequest(headers ...string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "https://example.test/news/a", nil)
	r.Header.Set("User-Agent", browserAgent)
	r.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i+1] == "" {
			r.Header.Del(headers[i])
		} else {
			r.Header.Set(headers[i], headers[i+1])
		}
	}
	return r
}

func TestClassify(t *testing.T) {
	head := pageRequest()
	head.Method = http.MethodHead
	staffCookie := pageRequest()
	staffCookie.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: "sess"})
	devStaffCookie := pageRequest()
	devStaffCookie.AddCookie(&http.Cookie{Name: "pressprout_dev", Value: "sess"})
	noTrack := pageRequest()
	noTrack.AddCookie(&http.Cookie{Name: NoTrackCookieName, Value: "1"})
	noTrackDev := pageRequest()
	noTrackDev.AddCookie(&http.Cookie{Name: NoTrackDevCookieName, Value: "1"})
	excludedIPReq := pageRequest()
	excludedIPReq = excludedIPReq.WithContext(WithExcludedIP(excludedIPReq.Context(), true))
	cases := []struct {
		name string
		r    *http.Request
		want decision
	}{
		{"browser", pageRequest(), counted},
		{"navigation headers", pageRequest("Sec-Fetch-Dest", "document", "Sec-Fetch-Mode", "navigate"), counted},
		{"head", head, skipped},
		{"staff cookie", staffCookie, skipped},
		{"dev staff cookie", devStaffCookie, skipped},
		{"authorization header", pageRequest("Authorization", "Bearer key"), skipped},
		{"no-track cookie", noTrack, skipped},
		{"dev no-track cookie", noTrackDev, skipped},
		{"excluded ip context", excludedIPReq, skipped},
		{"do not track", pageRequest("DNT", "1"), skipped},
		{"do not track off", pageRequest("DNT", "0"), counted},
		{"global privacy control", pageRequest("Sec-GPC", "1"), skipped},
		{"bot that also sends DNT", pageRequest("User-Agent", "Googlebot/2.1", "DNT", "1"), skipped},
		{"prefetch", pageRequest("Sec-Purpose", "prefetch"), skipped},
		{"prerender", pageRequest("Sec-Purpose", "prefetch;prerender"), skipped},
		{"legacy prefetch", pageRequest("X-Moz", "prefetch"), skipped},
		{"iframe", pageRequest("Sec-Fetch-Dest", "iframe"), skipped},
		{"no user agent", pageRequest("User-Agent", ""), bot},
		{"command line", pageRequest("User-Agent", "curl/8.9.1"), bot},
		{"crawler", pageRequest("User-Agent", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"), bot},
		{"link preview", pageRequest("User-Agent", "Mozilla/5.0 (compatible) facebookexternalhit/1.1"), bot},
		{"headless", pageRequest("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) HeadlessChrome/140.0"), bot},
		{"no html accept", pageRequest("Accept", "*/*"), bot},
	}
	for _, c := range cases {
		if got := classify(c.r); got != c.want {
			t.Errorf("%s: classify = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestReferrer(t *testing.T) {
	cases := []struct {
		referer string
		source  source
		host    string
	}{
		{"", direct, ""},
		{"android-app://com.google.android.gm/", direct, ""},
		{"not a url %%", direct, ""},
		{"https://example.test/other", internal, ""},
		{"https://WWW.Example.test:8443/x?y=1", internal, ""},
		{"https://www.google.com/", external, "google.com"},
		{"https://News.Example.org/path/to/story?id=7#c", external, "news.example.org"},
		{"http://[2001:db8::1]/", external, ""},
		{"https://bad_host.example/", external, ""},
	}
	for _, c := range cases {
		r := pageRequest("Referer", c.referer)
		source, host := referrer(r, "example.test")
		if source != c.source || host != c.host {
			t.Errorf("referrer(%q) = (%d, %q), want (%d, %q)", c.referer, source, host, c.source, c.host)
		}
	}
}

func TestNormalizeSearchTerm(t *testing.T) {
	cases := []struct {
		query, term string
		ok          bool
	}{
		{"  Tomato   SEEDS ", "tomato seeds", true},
		{"Компост", "компост", true},
		{"café", "café", true},
		{"events 2026", "events 2026", true},
		{"   ", "", false},
		{"someone@example.org", "", false},
		{"order 123456", "", false},
		{"+38 (067) 123-45-67", "", false},
		{"4111 1111 1111 1111", "", false},
		{"12345 apples", "12345 apples", true},
		{strings.Repeat("a", storage.MaxSearchQueryBytes+1), "", false},
	}
	for _, c := range cases {
		term, ok := NormalizeSearchTerm(c.query)
		if term != c.term || ok != c.ok {
			t.Errorf("NormalizeSearchTerm(%q) = (%q, %v), want (%q, %v)", c.query, term, ok, c.term, c.ok)
		}
	}
}

type fakeStore struct {
	mu       sync.Mutex
	batches  map[bucket]storage.AnalyticsDayBatch
	disabled map[uuid.UUID]bool
	fail     error
}

func (f *fakeStore) RecordAnalyticsDay(_ context.Context, site, host uuid.UUID, batch storage.AnalyticsDayBatch) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	if f.batches == nil {
		f.batches = make(map[bucket]storage.AnalyticsDayBatch)
	}
	f.batches[bucket{site, host, batch.At.Unix() / slotSeconds}] = batch
	return nil
}

// ReadModules turns the analytics module off while any site is marked disabled:
// module state belongs to the installation.
func (f *fakeStore) ReadModules(context.Context) (builtinmodules.Set, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return builtinmodules.Everything().With(builtinmodules.Analytics, len(f.disabled) == 0), nil
}

func TestRecorderAggregatesDailyCounts(t *testing.T) {
	store := &fakeStore{}
	recorder := NewRecorder(store)
	now := time.Date(2026, 11, 28, 23, 59, 59, 0, time.UTC)
	recorder.now = func() time.Time { return now }
	site, host, article, other := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	view := func(article uuid.UUID, headers ...string) {
		recorder.View(pageRequest(headers...), site, host, "example.test", article, "en")
	}
	view(article)
	view(article, "Referer", "https://example.test/")
	view(article, "Referer", "https://www.google.com/")
	view(other, "Referer", "https://google.com/search")
	view(other, "Referer", "https://bad_host.example/")
	view(article, "DNT", "1")
	view(article, "User-Agent", "curl/8")
	recorder.Search(pageRequest(), site, host, "en", "Tomato", false)
	recorder.Search(pageRequest(), site, host, "en", "tomato ", true)
	recorder.Search(pageRequest(), site, host, "en", "me@example.org", true)
	recorder.Search(pageRequest("Sec-GPC", "1"), site, host, "en", "tomato", false)
	recorder.Listing(pageRequest("Referer", "https://t.co/x"), site, host, "example.test", storage.ListingHome, "", "en")
	recorder.Listing(pageRequest(), site, host, "example.test", storage.ListingHome, "not-a-ref", "en")
	now = now.Add(time.Second) // The next quarter hour gets its own slot.
	view(article)
	if err := recorder.Flush(); err != nil {
		t.Fatal(err)
	}
	slot := time.Date(2026, 11, 28, 23, 45, 0, 0, time.UTC).Unix() / slotSeconds
	first := store.batches[bucket{site, host, slot}]
	want := storage.AnalyticsTotals{Views: 5, ListingViews: 1, ReferredViews: 4, DirectViews: 1, InternalViews: 1, OtherReferrerViews: 1,
		SearchViews: 2, SocialViews: 1, Searches: 3, EmptySearches: 2, OtherSearches: 1, BotRequests: 1}
	if first.Totals != want {
		t.Fatalf("totals = %+v, want %+v", first.Totals, want)
	}
	slices.SortFunc(first.Articles, func(a, b storage.AnalyticsArticleCount) int { return int(b.Views - a.Views) })
	if len(first.Articles) != 2 || first.Articles[0] != (storage.AnalyticsArticleCount{ContentID: article, Locale: "en", Views: 3}) || first.Articles[1].Views != 2 {
		t.Fatalf("articles = %+v", first.Articles)
	}
	if !first.At.Equal(time.Unix(slot*slotSeconds, 0)) {
		t.Fatalf("batch instant = %v", first.At)
	}
	if len(first.Listings) != 1 || first.Listings[0] != (storage.AnalyticsListingCount{Kind: storage.ListingHome, Locale: "en", Views: 1}) {
		t.Fatalf("listings = %+v", first.Listings)
	}
	slices.SortFunc(first.Referrers, func(a, b storage.AnalyticsReferrerCount) int { return int(b.Views - a.Views) })
	if len(first.Referrers) != 2 || first.Referrers[0] != (storage.AnalyticsReferrerCount{Host: "google.com", Views: 2}) {
		t.Fatalf("referrers = %+v", first.Referrers)
	}
	if len(first.Searches) != 1 || first.Searches[0] != (storage.AnalyticsSearchCount{Locale: "en", Term: "tomato", Searches: 2, Empty: 1}) {
		t.Fatalf("searches = %+v", first.Searches)
	}
	if next := store.batches[bucket{site, host, slot + 1}]; next.Totals.Views != 1 || len(next.Articles) != 1 {
		t.Fatalf("next slot = %+v", next)
	}
	store.batches = nil
	if err := recorder.Flush(); err != nil || len(store.batches) != 0 {
		t.Fatalf("empty flush wrote %v (%v)", store.batches, err)
	}
}

func TestRecorderBoundsKeysButKeepsTotals(t *testing.T) {
	store := &fakeStore{}
	recorder := NewRecorder(store)
	site, host := uuid.New(), uuid.New()
	for i := range maxReferrerKeys + 5 {
		recorder.View(pageRequest("Referer", "https://r"+strings.Repeat("x", i%7)+uuid.NewString()[:8]+".example/"), site, host, "example.test", uuid.New(), "en")
	}
	if err := recorder.Flush(); err != nil {
		t.Fatal(err)
	}
	var batch storage.AnalyticsDayBatch
	for _, b := range store.batches {
		batch = b
	}
	if len(batch.Referrers) != maxReferrerKeys || batch.Totals.OtherReferrerViews != 5 || batch.Totals.ReferredViews != maxReferrerKeys+5 ||
		batch.Totals.Views != maxReferrerKeys+5 || len(batch.Articles) != maxReferrerKeys+5 {
		t.Fatalf("bounded batch: %d referrers, totals %+v, %d articles", len(batch.Referrers), batch.Totals, len(batch.Articles))
	}
}

func TestRecorderHonoursTheCollectionSetting(t *testing.T) {
	site, host, article := uuid.New(), uuid.New(), uuid.New()
	store := &fakeStore{disabled: map[uuid.UUID]bool{site: true}}
	recorder := NewRecorder(store)
	recorder.View(pageRequest(), site, host, "example.test", article, "en")
	if err := recorder.Flush(); err != nil || len(store.batches) != 0 {
		t.Fatalf("disabled site was written: %v (%v)", store.batches, err)
	}
	recorder.View(pageRequest(), site, host, "example.test", article, "en")
	if len(recorder.pending) != 0 {
		t.Fatal("a known disabled site is still counted in memory")
	}
	store.disabled = nil
	if err := recorder.Flush(); err != nil {
		t.Fatal(err)
	}
	recorder.View(pageRequest(), site, host, "example.test", article, "en")
	if err := recorder.Flush(); err != nil || len(store.batches) != 1 {
		t.Fatalf("re-enabled site: %v (%v)", store.batches, err)
	}
}

func TestRecorderRunFlushesOnShutdownAndDropsFailedBatches(t *testing.T) {
	store := &fakeStore{fail: errors.New("down")}
	recorder := NewRecorder(store)
	site, host := uuid.New(), uuid.New()
	recorder.View(pageRequest(), site, host, "example.test", uuid.New(), "en")
	if err := recorder.Flush(); err == nil {
		t.Fatal("a failed write was not reported")
	}
	store.fail = nil
	if err := recorder.Flush(); err != nil || len(store.batches) != 0 {
		t.Fatalf("a failed batch was retried: %v (%v)", store.batches, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- recorder.Run(ctx) }()
	recorder.View(pageRequest(), site, host, "example.test", uuid.New(), "en")
	cancel()
	if err := <-done; err != nil || len(store.batches) != 1 {
		t.Fatalf("shutdown flush: %v (%v)", store.batches, err)
	}
	recorder.View(pageRequest(), site, host, "example.test", uuid.New(), "en")
	if len(recorder.pending) != 0 {
		t.Fatal("a closed recorder still counts")
	}
}

func TestReferrerCategory(t *testing.T) {
	for host, want := range map[string]string{
		"google.com": ReferrerSearch, "google.co.uk": ReferrerSearch,
		"google.example.org": ReferrerOther, "yandex.example": ReferrerOther, "pinterest.example.com": ReferrerOther, "bing.com": ReferrerSearch, "search.yahoo.com": ReferrerSearch,
		"duckduckgo.com": ReferrerSearch, "yandex.ua": ReferrerSearch, "news.google.com": ReferrerOther, "mail.google.co.uk": ReferrerOther,
		"t.co": ReferrerSocial, "l.facebook.com": ReferrerSocial, "old.reddit.com": ReferrerSocial, "pinterest.de": ReferrerSocial,
		"x.com": ReferrerSocial, "notx.com": ReferrerOther, "news.example.org": ReferrerOther, "": ReferrerOther,
	} {
		if got := ReferrerCategory(host); got != want {
			t.Errorf("ReferrerCategory(%q) = %q, want %q", host, got, want)
		}
	}
}

func TestExclusionFilterAndRecorderMetrics(t *testing.T) {
	siteList := "198.51.100.0/24"
	filter, err := NewExclusionFilter("203.0.113.10, 2001:db8::/48", func(context.Context) (string, error) {
		return siteList, nil
	})
	if err != nil {
		t.Fatalf("NewExclusionFilter: %v", err)
	}
	if err := filter.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if filter.EnvExcludedIPs() != "203.0.113.10\n2001:db8::/48" {
		t.Fatalf("EnvExcludedIPs = %q", filter.EnvExcludedIPs())
	}
	for ip, want := range map[string]bool{
		"203.0.113.10":      true,
		"203.0.113.11":      false,
		"198.51.100.42":     true,
		"2001:db8::99":      true,
		"::ffff:198.51.100.5": true,
		"192.0.2.1":         false,
	} {
		if got := filter.ExcludedIP(netip.MustParseAddr(ip)); got != want {
			t.Errorf("ExcludedIP(%s) = %v, want %v", ip, got, want)
		}
	}
	filter.SetSiteExcludedIPs("192.0.2.0/24")
	if filter.ExcludedIP(netip.MustParseAddr("198.51.100.42")) || !filter.ExcludedIP(netip.MustParseAddr("192.0.2.5")) {
		t.Fatal("SetSiteExcludedIPs did not replace site prefixes immediately")
	}

	store := &fakeStore{}
	recorder := NewRecorder(store)
	recorder.SetExclusions(filter, func(r *http.Request) netip.Addr {
		addr, _ := netip.ParseAddr(r.Header.Get("X-Test-IP"))
		return addr
	})
	site, host, article := uuid.New(), uuid.New(), uuid.New()
	staff := pageRequest()
	staff.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: "tok"})
	optOut := pageRequest()
	optOut.AddCookie(&http.Cookie{Name: NoTrackCookieName, Value: "1"})
	recorder.View(staff, site, host, "example.test", article, "en")
	recorder.View(optOut, site, host, "example.test", article, "en")
	recorder.View(pageRequest("X-Test-IP", "203.0.113.10"), site, host, "example.test", article, "en")
	recorder.View(pageRequest("DNT", "1"), site, host, "example.test", article, "en")
	recorder.View(pageRequest("Sec-Purpose", "prefetch"), site, host, "example.test", article, "en")
	recorder.View(pageRequest("User-Agent", "curl/8.0"), site, host, "example.test", article, "en")
	recorder.View(pageRequest("X-Test-IP", "198.51.100.1", "Referer", "https://google.com/"), site, host, "example.test", article, "en")
	recorder.Listing(pageRequest("X-Test-IP", "198.51.100.1"), site, host, "example.test", storage.ListingHome, "", "en")
	recorder.Search(pageRequest("X-Test-IP", "198.51.100.1"), site, host, "en", "apples", false)
	recorder.Search(pageRequest("X-Test-IP", "198.51.100.1"), site, host, "en", "pears", true)
	if err := recorder.Flush(); err != nil {
		t.Fatal(err)
	}
	got := recorder.Metrics()
	want := RecorderMetrics{
		ArticleViews:          1,
		ListingViews:          1,
		DirectViews:           1,
		SearchViews:           1,
		SearchesMatched:       1,
		SearchesEmpty:         1,
		BotRequests:           1,
		ExcludedStaff:         1,
		ExcludedBrowserCookie: 1,
		ExcludedIP:            1,
		ExcludedPrivacy:       1,
		ExcludedPrefetch:      1,
	}
	if got != want {
		t.Fatalf("Metrics() = %+v, want %+v", got, want)
	}
}
