package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestAnalyticsContract covers site statistics on every engine: the collection
// setting, additive daily writes from several stores, the daily caps, reports,
// exports, retention and pruning.
func TestAnalyticsContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	store.now = clock
	peer, err := Open(ctx, engine, dsn, WithClock(clock))
	must(err)
	defer peer.Close()

	site, host, otherHost, otherSite := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	today := SiteDay(now, time.UTC)
	at := func(day int64) time.Time { return time.Unix(day*86400+12*3600, 0).UTC() }

	t.Run("provider refresh respects edits and disconnects", func(t *testing.T) {
		in := AnalyticsProviderConnection{Provider: "google", Enabled: true, ConfigJSON: []byte("{}"), SecretsEnc: []byte("first")}
		saved, err := store.SaveAnalyticsProviderConnection(ctx, site, 0, in)
		must(err)
		must(peer.RefreshAnalyticsProviderSecrets(ctx, site, saved, []byte("second")))
		if err := store.RefreshAnalyticsProviderSecrets(ctx, site, saved, []byte("late")); !errors.Is(err, ErrConflict) {
			t.Fatalf("late refresh: %v", err)
		}
		current, err := store.ReadAnalyticsProviderConnection(ctx, site, in.Provider)
		must(err)
		if current.Version != saved.Version || string(current.SecretsEnc) != "second" {
			t.Fatal("refresh changed settings version or lost the current credentials")
		}
		current.Enabled = false
		updated, err := store.SaveAnalyticsProviderConnection(ctx, site, current.Version, current)
		must(err)
		if err := peer.RefreshAnalyticsProviderSecrets(ctx, site, current, []byte("late")); !errors.Is(err, ErrConflict) {
			t.Fatalf("refresh after settings change: %v", err)
		}
		must(store.DeleteAnalyticsProviderConnection(ctx, site, in.Provider))
		if err := peer.RefreshAnalyticsProviderSecrets(ctx, site, updated, []byte("late")); !errors.Is(err, ErrConflict) {
			t.Fatalf("refresh after disconnect: %v", err)
		}
		if _, err := store.ReadAnalyticsProviderConnection(ctx, site, in.Provider); !errors.Is(err, ErrNotFound) {
			t.Fatalf("disconnected provider reappeared: %v", err)
		}
	})

	t.Run("setting", func(t *testing.T) {
		if got, err := store.GetAnalyticsSetting(ctx, site); err != nil || got != (AnalyticsSetting{NotFoundMonitor: true}) {
			t.Fatalf("default setting = %+v, %v", got, err)
		}
		off, err := store.SetAnalyticsSetting(ctx, site, 0, AnalyticsSetting{NotFoundMonitor: false})
		if err != nil || off != (AnalyticsSetting{NotFoundMonitor: false, Version: 1}) {
			t.Fatalf("disable = %+v, %v", off, err)
		}
		if _, err := peer.SetAnalyticsSetting(ctx, site, 0, AnalyticsSetting{NotFoundMonitor: true}); !errors.Is(err, ErrConflict) {
			t.Fatalf("stale save: %v", err)
		}
		if got, err := peer.GetAnalyticsSetting(ctx, site); err != nil || got != off {
			t.Fatalf("saved setting = %+v, %v", got, err)
		}
		if on, err := peer.SetAnalyticsSetting(ctx, site, 1, AnalyticsSetting{NotFoundMonitor: true, ExcludedIPs: "203.0.113.10/32, 2001:db8::1/48\n203.0.113.10"}); err != nil ||
			on != (AnalyticsSetting{NotFoundMonitor: true, ExcludedIPs: "203.0.113.10\n2001:db8::/48", Version: 2}) {
			t.Fatalf("enable with excluded IPs = %+v, %v", on, err)
		}
		if preserved, err := store.SetAnalyticsSetting(ctx, site, 2, AnalyticsSetting{NotFoundMonitor: false, KeepExcludedIPs: true}); err != nil ||
			preserved != (AnalyticsSetting{NotFoundMonitor: false, ExcludedIPs: "203.0.113.10\n2001:db8::/48", Version: 3}) {
			t.Fatalf("preserve excluded IPs = %+v, %v", preserved, err)
		}
		if _, err := store.SetAnalyticsSetting(ctx, site, 3, AnalyticsSetting{NotFoundMonitor: true, ExcludedIPs: "not-an-ip"}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid excluded IP: %v", err)
		}
		if cleared, err := peer.SetAnalyticsSetting(ctx, site, 3, AnalyticsSetting{NotFoundMonitor: true}); err != nil ||
			cleared != (AnalyticsSetting{NotFoundMonitor: true, Version: 4}) {
			t.Fatalf("clear excluded IPs = %+v, %v", cleared, err)
		}
		if got, err := store.GetAnalyticsSetting(ctx, otherSite); err != nil || !got.NotFoundMonitor || got.ExcludedIPs != "" || got.Version != 0 {
			t.Fatalf("setting crossed sites: %+v, %v", got, err)
		}
		testAnalyticsExcludedIPsDowngradeGuard(t, ctx, engine, store, otherSite)
	})

	first, second := uuid.New(), uuid.New()
	batch := AnalyticsDayBatch{
		At: at(today),
		Totals: AnalyticsTotals{Views: 5, ListingViews: 2, ReferredViews: 4, DirectViews: 2, InternalViews: 1, SearchViews: 2, SocialViews: 1,
			Searches: 4, EmptySearches: 1, BotRequests: 2},
		Articles:  []AnalyticsArticleCount{{ContentID: first, Locale: "en", Views: 3}, {ContentID: second, Locale: "uk", Views: 2}},
		Listings:  []AnalyticsListingCount{{Kind: ListingHome, Locale: "en", Views: 1}, {Kind: ListingType, Ref: "core/post", Locale: "uk", Views: 1}},
		Referrers: []AnalyticsReferrerCount{{Host: "google.com", Views: 2}, {Host: "news.example.org", Views: 1}},
		Searches: []AnalyticsSearchCount{{Locale: "en", Term: "tomato", Searches: 2, Empty: 0}, {Locale: "uk", Term: "компост", Searches: 1, Empty: 1},
			{Locale: "en", Term: "=cmd()", Searches: 1}},
	}

	t.Run("record", func(t *testing.T) {
		for _, invalid := range []AnalyticsDayBatch{
			{At: at(today), Referrers: []AnalyticsReferrerCount{{Host: "Bad Host", Views: 1}}},
			{At: at(today), Articles: []AnalyticsArticleCount{{ContentID: first, Locale: "EN", Views: 1}}},
			{At: at(today), Articles: []AnalyticsArticleCount{{ContentID: first, Locale: "en", Views: 1}, {ContentID: first, Locale: "uk", Views: 1}}},
			{At: at(today), Searches: []AnalyticsSearchCount{{Locale: "en", Term: " padded", Searches: 1}}},
			{At: at(today), Searches: []AnalyticsSearchCount{{Locale: "en", Term: "x", Searches: 1, Empty: 2}}},
			{At: at(today), Totals: AnalyticsTotals{Views: -1}},
			{At: at(today), Listings: []AnalyticsListingCount{{Kind: ListingHome, Ref: "x", Locale: "en", Views: 1}}},
			{At: at(today), Listings: []AnalyticsListingCount{{Kind: ListingTerm, Ref: "not-a-uuid", Locale: "en", Views: 1}}},
			{At: at(today), Listings: []AnalyticsListingCount{{Kind: "feed", Locale: "en", Views: 1}}},
			{Totals: AnalyticsTotals{Views: 1}},
		} {
			if err := store.RecordAnalyticsDay(ctx, site, host, invalid); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invalid batch %+v: %v", invalid, err)
			}
		}
		// Two serving processes add the same counts concurrently.
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for i := range 8 {
			wg.Add(1)
			go func(writer *Store) {
				defer wg.Done()
				errs <- writer.RecordAnalyticsDay(ctx, site, host, batch)
			}([]*Store{store, peer}[i%2])
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			must(err)
		}
		must(store.RecordAnalyticsDay(ctx, site, otherHost, AnalyticsDayBatch{At: at(today + 3), Totals: AnalyticsTotals{Views: 1},
			Articles: []AnalyticsArticleCount{{ContentID: first, Locale: "en", Views: 1}}}))
		must(store.RecordAnalyticsDay(ctx, otherSite, host, batch))
		must(store.RecordAnalyticsDay(ctx, site, host, AnalyticsDayBatch{At: at(today - AnalyticsRetentionDays), Totals: AnalyticsTotals{Views: 9}}))
	})

	t.Run("reports", func(t *testing.T) {
		days, err := peer.AnalyticsDays(ctx, site, today-AnalyticsRetentionDays, today)
		if err != nil || len(days) != 1 || days[0].Day != today {
			t.Fatalf("days = %+v, %v", days, err)
		}
		want := AnalyticsTotals{Views: 41, ListingViews: 16, ReferredViews: 32, DirectViews: 16, InternalViews: 8, SearchViews: 16, SocialViews: 8,
			Searches: 32, EmptySearches: 8, BotRequests: 16}
		if days[0].AnalyticsTotals != want || days[0].Entrances() != 48 {
			t.Fatalf("day totals = %+v, want %+v", days[0].AnalyticsTotals, want)
		}
		listings, total, err := peer.AnalyticsListings(ctx, site, today-6, today, 10, 0)
		if err != nil || total != 2 || len(listings) != 2 || listings[0].Views != 8 || listings[0].Kind != ListingHome ||
			listings[1].Ref != "core/post" || listings[1].Title != "" {
			t.Fatalf("listings = %+v (%d), %v", listings, total, err)
		}
		articles, total, err := peer.AnalyticsArticles(ctx, site, today-6, today, "", 1, 0)
		if err != nil || total != 2 || len(articles) != 1 || articles[0].ContentID != first || articles[0].Views != 25 || articles[0].Status != "deleted" {
			t.Fatalf("articles = %+v (%d), %v", articles, total, err)
		}
		if articles, total, err = peer.AnalyticsArticles(ctx, site, today-6, today, "uk", 10, 0); err != nil || total != 1 || articles[0].Views != 16 {
			t.Fatalf("uk articles = %+v (%d), %v", articles, total, err)
		}
		if _, _, err = peer.AnalyticsArticles(ctx, site, today, today-1, "", 10, 0); !errors.Is(err, ErrInvalid) {
			t.Fatalf("reversed range: %v", err)
		}
		group, err := peer.AnalyticsArticleGroup(ctx, site, first)
		if err != nil || len(group) != 1 || group[0].Locale != "en" || group[0].Status != "deleted" {
			t.Fatalf("deleted article group = %+v, %v", group, err)
		}
		if _, err = peer.AnalyticsArticleGroup(ctx, site, uuid.New()); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unknown article: %v", err)
		}
		series, err := peer.AnalyticsArticleDays(ctx, site, []uuid.UUID{first, second}, today-6, today)
		if err != nil || len(series) != 2 || series[0].Views+series[1].Views != 41 {
			t.Fatalf("article days = %+v, %v", series, err)
		}
		referrers, total, err := peer.AnalyticsReferrers(ctx, site, today-6, today, 10, 0)
		if err != nil || total != 2 || referrers[0] != (AnalyticsReferrerCount{Host: "google.com", Views: 16}) {
			t.Fatalf("referrers = %+v (%d), %v", referrers, total, err)
		}
		searches, err := peer.AnalyticsSearches(ctx, site, today-6, today, false, 10, 0)
		if err != nil || searches.Total != 3 || searches.HiddenTerms != 0 || searches.Items[0] != (AnalyticsSearchCount{Locale: "en", Term: "tomato", Searches: 16}) {
			t.Fatalf("searches = %+v, %v", searches, err)
		}
		if searches, err = peer.AnalyticsSearches(ctx, site, today-6, today, true, 1, 0); err != nil || len(searches.Items) != 1 || searches.Items[0].Term != "компост" {
			t.Fatalf("searches without results first = %+v, %v", searches, err)
		}
	})

	t.Run("caps and threshold", func(t *testing.T) {
		day := today - 1
		var hosts []AnalyticsReferrerCount
		for i := range analyticsDailyReferrers + 1 {
			hosts = append(hosts, AnalyticsReferrerCount{Host: fmt.Sprintf("r%03d.example", i), Views: int64(1000 - i)})
		}
		must(store.RecordAnalyticsDay(ctx, site, host, AnalyticsDayBatch{At: at(day), Totals: AnalyticsTotals{Views: 1}, Referrers: hosts}))
		// The day is full: a new host overflows, an admitted one still counts.
		must(store.RecordAnalyticsDay(ctx, site, host, AnalyticsDayBatch{At: at(day), Referrers: []AnalyticsReferrerCount{{Host: "late.example", Views: 7}, {Host: "r000.example", Views: 1}}}))
		days, err := store.AnalyticsDays(ctx, site, day, day)
		if err != nil || len(days) != 1 || days[0].OtherReferrerViews != int64(1000-analyticsDailyReferrers)+7 {
			t.Fatalf("referrer overflow = %+v, %v", days, err)
		}
		referrers, total, err := store.AnalyticsReferrers(ctx, site, day, day, 1, 0)
		if err != nil || total != analyticsDailyReferrers || referrers[0] != (AnalyticsReferrerCount{Host: "r000.example", Views: 1001}) {
			t.Fatalf("capped referrers = %+v (%d), %v", referrers, total, err)
		}
		must(store.RecordAnalyticsDay(ctx, site, host, AnalyticsDayBatch{At: at(day), Searches: []AnalyticsSearchCount{
			{Locale: "en", Term: "rare", Searches: 2}, {Locale: "en", Term: "common", Searches: 3, Empty: 3}}}))
		searches, err := store.AnalyticsSearches(ctx, site, day, day, false, 0, 0)
		if err != nil || searches.Total != 1 || searches.Items[0].Term != "common" || searches.HiddenTerms != 1 || searches.HiddenSearches != 2 {
			t.Fatalf("threshold = %+v, %v", searches, err)
		}
	})

	t.Run("exports and 404 days", func(t *testing.T) {
		var rows []AnalyticsArticleDayRow
		must(store.VisitAnalyticsArticleDays(ctx, site, today-6, today, func(row AnalyticsArticleDayRow) error {
			rows = append(rows, row)
			return nil
		}))
		if len(rows) != 2 || rows[0].Day != today || rows[0].Title != "" {
			t.Fatalf("article rows = %+v", rows)
		}
		var referred int
		must(store.VisitAnalyticsReferrerDays(ctx, site, today-6, today, func(row AnalyticsReferrerDayRow) error {
			referred++
			return nil
		}))
		if referred != 2+analyticsDailyReferrers {
			t.Fatalf("referrer rows = %d", referred)
		}
		var listed []AnalyticsListingDayRow
		must(store.VisitAnalyticsListingDays(ctx, site, today-6, today, func(row AnalyticsListingDayRow) error {
			listed = append(listed, row)
			return nil
		}))
		if len(listed) != 2 || listed[0].Day != today || listed[0].Views != 8 {
			t.Fatalf("listing rows = %+v", listed)
		}
		must(store.RecordNotFound(ctx, site, host, []NotFoundHit{{Path: "/missing", Hits: 4, LastSeen: now}}))
		missing, err := store.AnalyticsNotFoundDays(ctx, site, host, today-29, today)
		if err != nil || len(missing) != 1 || missing[today] != 4 {
			t.Fatalf("404 days = %v, %v", missing, err)
		}
	})

	t.Run("site time zone", func(t *testing.T) {
		zoned := uuid.New()
		general := DefaultSiteGeneralSettings()
		general.TimeZone = "Pacific/Kiritimati"
		_, err := store.SaveSiteGeneral(ctx, zoned, 0, general)
		must(err)
		// 12:00 UTC is already 02:00 of the next day at UTC+14.
		local := today + 1
		must(store.RecordAnalyticsDay(ctx, zoned, host, AnalyticsDayBatch{At: now, Totals: AnalyticsTotals{Views: 2}}))
		if days, err := store.AnalyticsDays(ctx, zoned, local-1, local); err != nil || len(days) != 1 || days[0].Day != local || days[0].Views != 2 {
			t.Fatalf("site day buckets = %+v, %v", days, err)
		}
		must(store.RecordNotFound(ctx, zoned, host, []NotFoundHit{{Path: "/gone", Hits: 1, LastSeen: now}}))
		if missing, err := store.AnalyticsNotFoundDays(ctx, zoned, host, local-1, local); err != nil || len(missing) != 1 || missing[local] != 1 {
			t.Fatalf("404 site days = %v, %v", missing, err)
		}
		if report, err := store.NotFoundReport(ctx, zoned, host, 10); err != nil || len(report) != 1 || report[0].Path != "/gone" {
			t.Fatalf("404 report in the site time zone = %+v, %v", report, err)
		}
	})

	t.Run("retention", func(t *testing.T) {
		old := today - AnalyticsSearchRetentionDays
		must(store.RecordAnalyticsDay(ctx, site, host, AnalyticsDayBatch{At: at(old), Totals: AnalyticsTotals{Searches: 1},
			Searches: []AnalyticsSearchCount{{Locale: "en", Term: "late", Searches: 1}}}))
		if searches, err := store.AnalyticsSearches(ctx, site, old, old, false, 0, 0); err != nil || searches.Total+searches.HiddenTerms != 0 {
			t.Fatalf("expired term was stored: %+v, %v", searches, err)
		}
		// Ninety days later the search terms of today go, the views stay.
		now = now.AddDate(0, 0, AnalyticsSearchRetentionDays)
		more, err := store.PruneAnalytics(ctx, site)
		if err != nil || more {
			t.Fatalf("prune terms: more=%v, %v", more, err)
		}
		if searches, err := store.AnalyticsSearches(ctx, site, today-6, today, false, 0, 0); err != nil || searches.Total+searches.HiddenTerms != 0 {
			t.Fatalf("terms survived pruning: %+v, %v", searches, err)
		}
		if days, err := store.AnalyticsDays(ctx, site, today-6, today); err != nil || len(days) != 2 || days[1].Searches == 0 {
			t.Fatalf("pruning terms removed totals: %+v, %v", days, err)
		}
		// Two years later the days go with their article and referrer rows.
		now = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC).AddDate(0, 0, AnalyticsRetentionDays+4)
		for {
			more, err = store.PruneAnalytics(ctx, site)
			must(err)
			if !more {
				break
			}
		}
		var left int
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT (SELECT COUNT(*) FROM analytics_days WHERE site_id=?)
			+(SELECT COUNT(*) FROM analytics_article_days WHERE site_id=?)+(SELECT COUNT(*) FROM analytics_referrer_days WHERE site_id=?)`),
			store.id(site), store.id(site), store.id(site)).Scan(&left))
		if left != 0 {
			t.Fatalf("%d expired statistics rows left", left)
		}
		if days, err := store.AnalyticsDays(ctx, otherSite, today-6, today); err != nil || len(days) != 1 {
			t.Fatalf("pruning crossed sites: %+v, %v", days, err)
		}
	})
}

func TestParseAnalyticsExcludedIPs(t *testing.T) {
	canonical, prefixes, err := ParseAnalyticsExcludedIPs(" 203.0.113.10/32 , 198.51.100.7/24\r\n::ffff:203.0.113.10\n2001:db8::5/128 2001:db8:1::9/48\n")
	if err != nil {
		t.Fatalf("valid list failed: %v", err)
	}
	want := "203.0.113.10\n198.51.100.0/24\n2001:db8::5\n2001:db8:1::/48"
	if canonical != want || len(prefixes) != 4 {
		t.Fatalf("got (%q, %d), want (%q, 4)", canonical, len(prefixes), want)
	}
	if empty, list, err := ParseAnalyticsExcludedIPs(" \n,\t "); err != nil || empty != "" || len(list) != 0 {
		t.Fatalf("blank input = (%q, %d, %v)", empty, len(list), err)
	}
	for _, bad := range []string{
		"example.com",
		"203.0.113.999",
		"fe80::1%eth0",
		"::ffff:203.0.113.0/80",
		strings.Repeat("1", MaxAnalyticsExcludedIPBytes+1),
	} {
		if _, _, err := ParseAnalyticsExcludedIPs(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseAnalyticsExcludedIPs(%q) err = %v, want ErrInvalid", bad, err)
		}
	}
	var tooMany strings.Builder
	for i := range MaxAnalyticsExcludedIPs + 1 {
		fmt.Fprintf(&tooMany, "10.0.%d.%d\n", i/256, i%256)
	}
	if _, _, err := ParseAnalyticsExcludedIPs(tooMany.String()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("over limit err = %v, want ErrInvalid", err)
	}
}

func testAnalyticsExcludedIPsDowngradeGuard(t *testing.T, ctx context.Context, engine Engine, store *Store, site uuid.UUID) {
	t.Helper()
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	runStep := func(read func(uint) (io.ReadCloser, string, error)) error {
		r, _, err := read(382)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return err
		}
		if engine != PostgreSQL && strings.HasPrefix(string(body), "-- require") {
			return (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(body)))
		}
		_, err = store.db.ExecContext(ctx, string(body))
		return err
	}
	saved, err := store.SetAnalyticsSetting(ctx, site, 0, AnalyticsSetting{NotFoundMonitor: true, ExcludedIPs: "198.51.100.7"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runStep(source.ReadDown); err == nil {
		t.Fatal("downgraded below schema 382 while analytics_settings.excluded_ips holds values")
	}
	if _, err := store.SetAnalyticsSetting(ctx, site, saved.Version, AnalyticsSetting{NotFoundMonitor: true, ExcludedIPs: ""}); err != nil {
		t.Fatal(err)
	}
	if err := runStep(source.ReadDown); err != nil {
		t.Fatalf("downgrade 382 after clearing excluded_ips: %v", err)
	}
	if err := runStep(source.ReadUp); err != nil {
		t.Fatalf("re-apply 382 after downgrade: %v", err)
	}
}
