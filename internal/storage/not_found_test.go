package storage

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
)

func TestNotFoundReportContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	now := time.Date(2026, 5, 19, 15, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	peer, err := Open(ctx, engine, dsn, WithClock(store.now))
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	rollBack := func(t *testing.T, wantVersion uint) {
		t.Helper()
		db, err := openPool(engine, dsn, true)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
		if err != nil {
			t.Fatal(err)
		}
		source, err := newCoreMigrationSource(engine)
		if err != nil {
			t.Fatal(err)
		}
		runner, err := migrate.NewWithInstance("iofs", source, string(engine), driver)
		if err != nil {
			t.Fatal(err)
		}
		defer runner.Close()
		if err := runner.Migrate(wantVersion); err != nil && !errors.Is(err, migrate.ErrNoChange) {
			t.Fatal(err)
		}
		version, dirty, _, err := readCoreJournal(ctx, store.db)
		if err != nil || dirty || version != int64(wantVersion) {
			t.Fatalf("downgraded journal = (%d, dirty=%v, %v)", version, dirty, err)
		}
	}
	t.Run("migration", func(t *testing.T) {
		rollBack(t, 94)
		if err := Migrate(ctx, engine, dsn); err != nil {
			t.Fatal(err)
		}
		if err := store.CheckSchema(ctx); err != nil {
			t.Fatal(err)
		}
	})

	site, host, otherSite, otherHost := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	record := func(t *testing.T, site, host uuid.UUID, hits ...NotFoundHit) {
		t.Helper()
		if err := store.RecordNotFound(ctx, site, host, hits); err != nil {
			t.Fatal(err)
		}
	}
	report := func(t *testing.T, site, host uuid.UUID, limit int) []NotFoundHit {
		t.Helper()
		hits, err := peer.NotFoundReport(ctx, site, host, limit)
		if err != nil {
			t.Fatal(err)
		}
		return hits
	}
	fillDay := func(t *testing.T, site, host uuid.UUID, day time.Time, pathPrefix string, size int) {
		t.Helper()
		for start := 0; start < size; start += notFoundBatchSize {
			batch := make([]NotFoundHit, 0, notFoundBatchSize)
			for n := start; n < min(start+notFoundBatchSize, size); n++ {
				batch = append(batch, NotFoundHit{Path: fmt.Sprintf("/%s-%04d", pathPrefix, n), Hits: 1, LastSeen: day})
			}
			record(t, site, host, batch...)
		}
	}

	t.Run("normalization, ranking and isolation", func(t *testing.T) {
		for _, path := range []string{"/", "/old?secret=123", "/a#secret", "/%6fld", "/old/", "/_media/bad", "/a/../b"} {
			err := store.RecordNotFound(ctx, site, host, []NotFoundHit{{Path: path, Hits: 1, LastSeen: now}})
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("path %q accepted: %v", path, err)
			}
		}
		if err := store.RecordNotFound(ctx, site, host, make([]NotFoundHit, notFoundBatchSize+1)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("oversized batch = %v", err)
		}
		record(t, site, host,
			NotFoundHit{Path: "/Alpha", Hits: 6, LastSeen: now.AddDate(0, 0, -29)},
			NotFoundHit{Path: "/Alpha", Hits: 2, LastSeen: now},
			NotFoundHit{Path: "/alpha", Hits: 8, LastSeen: now},
			NotFoundHit{Path: "/é", Hits: 8, LastSeen: now},
			NotFoundHit{Path: "/older", Hits: 99, LastSeen: now.AddDate(0, 0, -30)},
		)
		record(t, site, otherHost, NotFoundHit{Path: "/different-host", Hits: 100, LastSeen: now})
		record(t, otherSite, host, NotFoundHit{Path: "/different-site", Hits: 100, LastSeen: now})
		rows := report(t, site, host, 5)
		if len(rows) != 3 || rows[0].Path != "/Alpha" || rows[1].Path != "/alpha" || rows[2].Path != "/é" ||
			rows[0].Hits != 8 || !rows[0].LastSeen.Equal(now) {
			t.Fatalf("got %+v", rows)
		}
		if limited := report(t, site, host, 1); len(limited) != 1 || limited[0] != rows[0] {
			t.Fatalf("limited report = %+v", limited)
		}
		for _, scope := range []struct{ site, host uuid.UUID }{{site, otherHost}, {otherSite, host}} {
			if rows := report(t, scope.site, scope.host, 10); len(rows) != 1 || rows[0].Hits != 100 {
				t.Fatalf("isolated report = %+v", rows)
			}
		}
	})

	t.Run("wall clock rollback across UTC midnight", func(t *testing.T) {
		previousClock := now
		defer func() { now = previousClock }()
		midnight := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, 1)
		site, host, otherHost := uuid.New(), uuid.New(), uuid.New()
		now = midnight.Add(-100 * time.Millisecond)
		existing := now
		record(t, site, host, NotFoundHit{Path: "/existing", Hits: 2, LastSeen: existing})

		// Requests arrived just after midnight before the writer clock
		// stepped back across the UTC day boundary.
		future := midnight.Add(306 * time.Millisecond)
		now = midnight.Add(-400*time.Millisecond + 431*time.Nanosecond)
		clamped := now.Truncate(time.Microsecond)
		past := now.Add(-time.Second).Truncate(time.Microsecond)
		record(t, site, host,
			NotFoundHit{Path: "/existing", Hits: 4, LastSeen: future},
			NotFoundHit{Path: "/across-midnight", Hits: 3, LastSeen: future},
			NotFoundHit{Path: "/before-writer", Hits: 2, LastSeen: past},
			NotFoundHit{Path: "/same-day-ahead", Hits: 1, LastSeen: existing},
			NotFoundHit{Path: "/expired", Hits: 99, LastSeen: past.AddDate(0, 0, -30)},
		)
		record(t, site, otherHost, NotFoundHit{Path: "/across-midnight", Hits: 99, LastSeen: future})

		want := []NotFoundHit{
			{Path: "/existing", Hits: 6, LastSeen: existing},
			{Path: "/across-midnight", Hits: 3, LastSeen: clamped},
			{Path: "/before-writer", Hits: 2, LastSeen: past},
			{Path: "/same-day-ahead", Hits: 1, LastSeen: clamped},
		}
		if got := report(t, site, host, 10); !slices.Equal(got, want) {
			t.Fatalf("report after clock rollback = %+v, want %+v", got, want)
		}
		if got := report(t, site, otherHost, 10); len(got) != 1 || got[0] != (NotFoundHit{Path: "/across-midnight", Hits: 99, LastSeen: clamped}) {
			t.Fatalf("other host report after clock rollback = %+v", got)
		}
		var futureDays int
		if err := store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM not_found_days WHERE site_id=? AND utc_day>=?"),
			store.id(site), SiteDay(midnight, time.UTC)).Scan(&futureDays); err != nil || futureDays != 0 {
			t.Fatalf("created %d future day buckets: %v", futureDays, err)
		}
		now = clamped.AddDate(0, 0, notFoundRetentionDays)
		if got := report(t, site, host, 10); len(got) != 0 {
			t.Fatalf("clamped rows extended the retention window: %+v", got)
		}
	})

	t.Run("capacity and concurrent increments", func(t *testing.T) {
		host := uuid.New()
		fillDay(t, site, host, now, "candidate", notFoundDailyPaths-2)
		record(t, site, host, NotFoundHit{Path: "/aaaa", Hits: 1, LastSeen: now},
			NotFoundHit{Path: "/hot", Hits: 50, LastSeen: now}, NotFoundHit{Path: "/quite-hot", Hits: 2, LastSeen: now})

		// Leave one slot open for concurrent admission on a different day.
		yesterday := now.AddDate(0, 0, -1)
		fillDay(t, site, host, yesterday, "yesterday", notFoundDailyPaths-1)
		var wg sync.WaitGroup
		for i := range 12 {
			wg.Go(func() {
				writer := store
				if i%2 != 0 {
					writer = peer
				}
				err := writer.RecordNotFound(ctx, site, host, []NotFoundHit{
					{Path: "/hot", Hits: 3, LastSeen: now.Add(-time.Second)},
					{Path: fmt.Sprintf("/untracked-%d", i), Hits: 8, LastSeen: now},
					{Path: fmt.Sprintf("/yesterday-extra-%d", i), Hits: 1, LastSeen: yesterday},
				})
				if err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		var count int
		if err := store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM not_found_hits WHERE site_id=? AND host_id=?"),
			store.id(site), store.id(host)).Scan(&count); err != nil || count != 2*notFoundDailyPaths {
			t.Fatalf("stored %d rows at capacity (%v)", count, err)
		}
		rows := report(t, site, host, notFoundReportLimit+1)
		if len(rows) != notFoundReportLimit || rows[0].Path != "/hot" || rows[0].Hits != 86 || !rows[0].LastSeen.Equal(now) ||
			rows[1].Path != "/quite-hot" || rows[2].Path != "/candidate-0000" {
			t.Fatalf("at capacity, first rows %+v (total %d)", rows[:min(3, len(rows))], len(rows))
		}
	})

	t.Run("retention and capped cleanup", func(t *testing.T) {
		site := uuid.New()
		for range notFoundPruneDays + 1 {
			record(t, site, uuid.New(), NotFoundHit{Path: "/idle", Hits: 5, LastSeen: now})
		}
		old := now
		now = now.AddDate(0, 0, 30)
		if rows := report(t, otherSite, host, 10); len(rows) != 0 {
			t.Fatalf("expired observations visible: %+v", rows)
		}
		record(t, site, host, NotFoundHit{Path: "/active", Hits: math.MaxInt64, LastSeen: now})
		record(t, site, host, NotFoundHit{Path: "/active", Hits: math.MaxInt64, LastSeen: now})
		more, err := store.PruneNotFound(ctx, site)
		if err != nil || !more {
			t.Fatalf("first prune = (%t, %v)", more, err)
		}
		count := func(site uuid.UUID, day int64) int {
			t.Helper()
			var remaining int
			err := store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM not_found_hits WHERE site_id=? AND utc_day=?"),
				store.id(site), day).Scan(&remaining)
			if err != nil {
				t.Fatal(err)
			}
			return remaining
		}
		if remaining := count(site, SiteDay(old, time.UTC)); remaining != 1 {
			t.Fatalf("first prune left %d expired rows", remaining)
		}
		more, err = store.PruneNotFound(ctx, site)
		if err != nil || more || count(site, SiteDay(old, time.UTC)) != 0 || count(otherSite, SiteDay(old, time.UTC)) != 1 {
			t.Fatalf("second site-scoped prune = (%t, %v)", more, err)
		}
		if rows := report(t, site, host, 10); len(rows) != 1 || rows[0].Path != "/active" || rows[0].Hits != notFoundDailyHits {
			t.Fatalf("active report after prune = %+v", rows)
		}
	})

	t.Run("populated one-step rollback and re-upgrade", func(t *testing.T) {
		site, host := uuid.New(), uuid.New()
		rollBack(t, 96)
		// Schema 96 predates the site time zone (General settings), which the
		// current writer reads, so the old day is written as that version did.
		day := SiteDay(now, time.UTC)
		if _, err := store.db.ExecContext(ctx, store.bind("INSERT INTO not_found_days(site_id,host_id,utc_day) VALUES (?,?,?)"),
			store.id(site), store.id(host), day); err != nil {
			t.Fatal(err)
		}
		for start := 0; start < notFoundDailyPaths; start += notFoundBatchSize {
			var args []any
			for n := start; n < min(start+notFoundBatchSize, notFoundDailyPaths); n++ {
				args = append(args, store.id(site), store.id(host), day, fmt.Sprintf("/previous-%04d", n), 1, now)
			}
			rows := len(args) / 6
			if _, err := store.db.ExecContext(ctx, store.bind("INSERT INTO not_found_hits(site_id,host_id,utc_day,normalized_path,hits,last_seen) VALUES "+
				strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?),", rows), ",")), args...); err != nil {
				t.Fatal(err)
			}
		}
		rollBack(t, 95)
		var days int
		if err := store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM not_found_days WHERE site_id=? AND host_id=?"),
			store.id(site), store.id(host)).Scan(&days); err != nil || days != 1 {
			t.Fatalf("one-step rollback retained %d day rows: %v", days, err)
		}
		if err := Migrate(ctx, engine, dsn); err != nil {
			t.Fatal(err)
		}
		record(t, site, host, NotFoundHit{Path: "/new", Hits: 4, LastSeen: now})
		if rows := report(t, site, host, 10); len(rows) != 1 || rows[0].Path != "/new" || rows[0].Hits != 4 {
			t.Fatalf("report after recording in the re-created table = %+v", rows)
		}
	})
}
