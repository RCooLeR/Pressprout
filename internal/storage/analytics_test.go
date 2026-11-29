package storage

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestAnalyticsContract covers site statistics on every engine: the guarded
// migrations, the collection setting, additive daily writes from several
// stores, the daily caps, reports, exports, retention and pruning.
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

	t.Run("migration", func(t *testing.T) {
		migrateUpgradeFixture(t, ctx, engine, dsn, 229)
		must(Migrate(ctx, engine, dsn))
		must(store.CheckSchema(ctx))
	})

	site, host, otherHost, otherSite := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	today := AnalyticsDay(now)

	t.Run("setting", func(t *testing.T) {
		if got, err := store.GetAnalyticsSetting(ctx, site); err != nil || got != (AnalyticsSetting{Enabled: true}) {
			t.Fatalf("default setting = %+v, %v", got, err)
		}
		off, err := store.SetAnalyticsSetting(ctx, site, 0, false)
		if err != nil || off != (AnalyticsSetting{Enabled: false, Version: 1}) {
			t.Fatalf("disable = %+v, %v", off, err)
		}
		if _, err := peer.SetAnalyticsSetting(ctx, site, 0, true); !errors.Is(err, ErrConflict) {
			t.Fatalf("stale save: %v", err)
		}
		if got, err := peer.GetAnalyticsSetting(ctx, site); err != nil || got != off {
			t.Fatalf("saved setting = %+v, %v", got, err)
		}
		if on, err := peer.SetAnalyticsSetting(ctx, site, 1, true); err != nil || on != (AnalyticsSetting{Enabled: true, Version: 2}) {
			t.Fatalf("enable = %+v, %v", on, err)
		}
		if got, err := store.GetAnalyticsSetting(ctx, otherSite); err != nil || !got.Enabled || got.Version != 0 {
			t.Fatalf("setting crossed sites: %+v, %v", got, err)
		}
	})

	first, second := uuid.New(), uuid.New()
	batch := AnalyticsDayBatch{
		Day:       today,
		Totals:    AnalyticsTotals{Views: 5, ReferredViews: 3, DirectViews: 1, InternalViews: 1, Searches: 4, EmptySearches: 1, BotRequests: 2},
		Articles:  []AnalyticsArticleCount{{ContentID: first, Locale: "en", Views: 3}, {ContentID: second, Locale: "uk", Views: 2}},
		Referrers: []AnalyticsReferrerCount{{Host: "google.com", Views: 2}, {Host: "news.example.org", Views: 1}},
		Searches: []AnalyticsSearchCount{{Locale: "en", Term: "tomato", Searches: 2, Empty: 0}, {Locale: "uk", Term: "компост", Searches: 1, Empty: 1},
			{Locale: "en", Term: "=cmd()", Searches: 1}},
	}

	t.Run("record", func(t *testing.T) {
		for _, invalid := range []AnalyticsDayBatch{
			{Day: today, Referrers: []AnalyticsReferrerCount{{Host: "Bad Host", Views: 1}}},
			{Day: today, Articles: []AnalyticsArticleCount{{ContentID: first, Locale: "EN", Views: 1}}},
			{Day: today, Articles: []AnalyticsArticleCount{{ContentID: first, Locale: "en", Views: 1}, {ContentID: first, Locale: "uk", Views: 1}}},
			{Day: today, Searches: []AnalyticsSearchCount{{Locale: "en", Term: " padded", Searches: 1}}},
			{Day: today, Searches: []AnalyticsSearchCount{{Locale: "en", Term: "x", Searches: 1, Empty: 2}}},
			{Day: today, Totals: AnalyticsTotals{Views: -1}},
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
		must(store.RecordAnalyticsDay(ctx, site, otherHost, AnalyticsDayBatch{Day: today + 3, Totals: AnalyticsTotals{Views: 1},
			Articles: []AnalyticsArticleCount{{ContentID: first, Locale: "en", Views: 1}}}))
		must(store.RecordAnalyticsDay(ctx, otherSite, host, batch))
		must(store.RecordAnalyticsDay(ctx, site, host, AnalyticsDayBatch{Day: today - AnalyticsRetentionDays, Totals: AnalyticsTotals{Views: 9}}))
	})

	t.Run("reports", func(t *testing.T) {
		days, err := peer.AnalyticsDays(ctx, site, today-AnalyticsRetentionDays, today)
		if err != nil || len(days) != 1 || days[0].Day != today {
			t.Fatalf("days = %+v, %v", days, err)
		}
		want := AnalyticsTotals{Views: 41, ReferredViews: 24, DirectViews: 8, InternalViews: 8, Searches: 32, EmptySearches: 8, BotRequests: 16}
		if days[0].AnalyticsTotals != want {
			t.Fatalf("day totals = %+v, want %+v", days[0].AnalyticsTotals, want)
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
		must(store.RecordAnalyticsDay(ctx, site, host, AnalyticsDayBatch{Day: day, Totals: AnalyticsTotals{Views: 1}, Referrers: hosts}))
		// The day is full: a new host overflows, an admitted one still counts.
		must(store.RecordAnalyticsDay(ctx, site, host, AnalyticsDayBatch{Day: day, Referrers: []AnalyticsReferrerCount{{Host: "late.example", Views: 7}, {Host: "r000.example", Views: 1}}}))
		days, err := store.AnalyticsDays(ctx, site, day, day)
		if err != nil || len(days) != 1 || days[0].OtherReferrerViews != int64(1000-analyticsDailyReferrers)+7 {
			t.Fatalf("referrer overflow = %+v, %v", days, err)
		}
		referrers, total, err := store.AnalyticsReferrers(ctx, site, day, day, 1, 0)
		if err != nil || total != analyticsDailyReferrers || referrers[0] != (AnalyticsReferrerCount{Host: "r000.example", Views: 1001}) {
			t.Fatalf("capped referrers = %+v (%d), %v", referrers, total, err)
		}
		must(store.RecordAnalyticsDay(ctx, site, host, AnalyticsDayBatch{Day: day, Searches: []AnalyticsSearchCount{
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
		must(store.RecordNotFound(ctx, site, host, []NotFoundHit{{Path: "/missing", Hits: 4, LastSeen: now}}))
		missing, err := store.AnalyticsNotFoundDays(ctx, site, host, today-29, today)
		if err != nil || len(missing) != 1 || missing[today] != 4 {
			t.Fatalf("404 days = %v, %v", missing, err)
		}
	})

	t.Run("guarded downgrade", func(t *testing.T) {
		source, err := newCoreMigrationSource(engine)
		must(err)
		defer source.Close()
		for version, message := range map[uint]string{234: "analytics search statistics", 231: "analytics daily statistics"} {
			down, _, err := source.ReadDown(version)
			must(err)
			if engine == PostgreSQL {
				script, readErr := io.ReadAll(down)
				must(readErr)
				_, err = store.db.ExecContext(ctx, string(script))
			} else {
				err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(down)
			}
			down.Close()
			if err == nil || !strings.Contains(err.Error(), "retained "+message+" require a verified pre-update backup") {
				t.Fatalf("downgrade %d with statistics returned %v", version, err)
			}
		}
		must(store.CheckSchema(ctx))
	})

	t.Run("retention", func(t *testing.T) {
		old := today - AnalyticsSearchRetentionDays
		must(store.RecordAnalyticsDay(ctx, site, host, AnalyticsDayBatch{Day: old, Totals: AnalyticsTotals{Searches: 1},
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
