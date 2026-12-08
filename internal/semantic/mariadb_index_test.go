package semantic

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func mariaDBSemanticFixture(t *testing.T, key string) string {
	t.Helper()
	dsn := os.Getenv(key)
	if dsn == "" {
		t.Skipf("set %s for a fresh disposable vector database", key)
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid MariaDB vector test DSN")
	}
	host, _, err := net.SplitHostPort(cfg.Addr)
	if os.Getenv("PRESSPROUT_TEST_SEMANTIC_DISPOSABLE") != "1" || cfg.Net != "tcp" ||
		err != nil || host != "127.0.0.1" || cfg.DBName != "pressprout_semantic_fixture" {
		t.Fatal("refusing to modify a database outside the disposable loopback fixture")
	}
	return dsn
}

func TestMariaDBSemanticIndexConfiguration(t *testing.T) {
	const secret = "fixture-dsn-redaction"
	for _, dsn := range []string{
		"root:" + secret + "@tcp(127.0.0.1:3306)/mysql",
		"root:" + secret + "@bad(",
	} {
		if _, err := OpenMariaDBIndex(dsn, 2); err == nil || strings.Contains(err.Error(), secret) {
			t.Fatal("invalid configuration must be rejected without revealing the supplied secret")
		}
	}
}

func TestMariaDBSemanticIndex(t *testing.T) {
	dsn := mariaDBSemanticFixture(t, "PRESSPROUT_TEST_SEMANTIC_MARIADB_DSN")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	index, err := OpenMariaDBIndex(dsn, 2)
	must(err)
	defer index.Close()
	must(index.Prepare(ctx))
	must(index.Prepare(ctx))
	secondClient, err := OpenMariaDBIndex(dsn, 2)
	must(err)
	defer secondClient.Close()
	must(secondClient.Prepare(ctx))
	checkSharedIndexScope(t, ctx, index, secondClient)
	database, err := sql.Open("mysql", dsn)
	must(err)
	defer database.Close()
	checkFieldPolicyIndexRebuild(t, ctx, index, func() error {
		_, err := database.ExecContext(ctx, "ALTER TABLE "+index.passages+" DROP COLUMN field_policy_version")
		return err
	})

	scope := Scope{SiteID: uuid.New(), HostID: uuid.New(), Epoch: uuid.New(), Locale: "uk", Profile: "qwen3:test"}
	checkReady := func(index *MariaDBIndex, scope Scope, want bool) {
		t.Helper()
		ready, err := index.Ready(ctx, scope)
		must(err)
		if ready != want {
			t.Fatalf("scope ready = %v, want %v", ready, want)
		}
	}
	makeItem := func() storage.PublishedItem {
		return storage.PublishedItem{ContentID: uuid.New(), SiteID: scope.SiteID, HostID: scope.HostID,
			Locale: scope.Locale, Revision: 2, Generation: 3, Title: "Fixture", Path: "/fixture"}
	}
	first, second, far := makeItem(), makeItem(), makeItem()
	check := func(scope Scope, limit int, threshold float64, want ...storage.PublishedItem) {
		t.Helper()
		got, err := secondClient.Nearest(ctx, scope, []float32{1, 0}, limit, threshold)
		must(err)
		coords := make([]storage.PublishedItem, 0, len(want))
		for _, article := range want {
			coords = append(coords, storage.PublishedItem{ContentID: article.ContentID, Revision: article.Revision, Generation: article.Generation})
		}
		if !slices.Equal(got, coords) {
			t.Fatalf("expected article coordinates %+v, got %+v", coords, got)
		}
	}
	checkReady(index, scope, false)
	check(scope, 10, 2)
	must(index.Rebuild(ctx, scope, func(_ func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
		must(put(far, [][]float32{{0, 1}}))
		must(put(second, [][]float32{{4, 3}}))
		must(put(first, [][]float32{{-1, 0}, {1, 0}}))
		check(scope, 10, 2)
		return nil
	}))
	checkReady(index, scope, true)
	check(scope, 10, 2, first, second, far)
	check(scope, 2, 2, first, second)
	check(scope, 10, .1, first)
	for _, modify := range []func(*Scope){
		func(s *Scope) { s.SiteID = uuid.New() },
		func(s *Scope) { s.HostID = uuid.New() },
		func(s *Scope) { s.Epoch = uuid.New() },
		func(s *Scope) { s.Locale = "en" },
		func(s *Scope) { s.Profile = "qwen3:Test" },
	} {
		other := scope
		modify(&other)
		checkReady(index, other, false)
		check(other, 10, 2)
	}
	threeDimensional, err := OpenMariaDBIndex(dsn, 3)
	must(err)
	defer threeDimensional.Close()
	must(threeDimensional.Prepare(ctx))
	checkReady(threeDimensional, scope, false)
	empty := func(_ func(storage.PublishedItem) (bool, error), _ func(storage.PublishedItem, [][]float32) error) error {
		return nil
	}
	must(threeDimensional.Rebuild(ctx, scope, empty))
	checkReady(threeDimensional, scope, true)
	got, err := threeDimensional.Nearest(ctx, scope, []float32{1, 0, 0}, 10, 2)
	must(err)
	if len(got) != 0 {
		t.Fatal("empty 3D scope saw the 2D passages")
	}
	_, err = index.Nearest(ctx, scope, []float32{1, 0, 0}, 10, 2)
	if !errors.Is(err, errIndexVector) {
		t.Fatalf("wrong query dimension returned %v", err)
	}

	// The audit remains outside the index. A retained passage must survive
	// without an update or delete/re-insert when its neighbors change.
	_, err = database.ExecContext(ctx, "CREATE TABLE fixture_passage_writes (content_id BINARY(16) NOT NULL)")
	must(err)
	for _, event := range []string{"UPDATE", "DELETE"} {
		_, err := database.ExecContext(ctx, "CREATE TRIGGER fixture_passage_"+event+" AFTER "+event+
			" ON pressprout_semantic_passages_2 FOR EACH ROW INSERT INTO fixture_passage_writes VALUES (OLD.content_id)")
		must(err)
	}
	changed := second
	changed.Generation++
	entered := make(chan struct{})
	writerErr := make(chan error, 1)
	must(index.Rebuild(ctx, scope, func(reuse func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
		reused, err := reuse(first)
		must(err)
		if !reused {
			t.Fatal("exact revision and generation did not reuse the indexed passages")
		}
		revised := second
		revised.Revision++
		for _, article := range []storage.PublishedItem{changed, revised} {
			reused, err := reuse(article)
			must(err)
			if reused {
				t.Fatal("stale revision or generation reused an old embedding")
			}
		}
		must(put(changed, [][]float32{{0, 1}}))
		waiting, stop := context.WithTimeout(ctx, 400*time.Millisecond)
		defer stop()
		go func() {
			writerErr <- secondClient.Rebuild(waiting, scope, func(_ func(storage.PublishedItem) (bool, error), _ func(storage.PublishedItem, [][]float32) error) error {
				close(entered)
				return nil
			})
		}()
		check(scope, 10, 2, first, second, far)
		if err := <-writerErr; !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiting writer returned %v", err)
		}
		select {
		case <-entered:
			t.Fatal("second client built the same scope before activation")
		default:
		}
		return nil
	}))
	check(scope, 10, 2, first, changed)
	var rewrites int
	must(database.QueryRowContext(ctx, "SELECT COUNT(*) FROM fixture_passage_writes WHERE content_id=?", first.ContentID[:]).Scan(&rewrites))
	if rewrites != 0 {
		t.Fatal("reuse rewrote a retained passage")
	}
	var changedWrites int
	must(database.QueryRowContext(ctx, "SELECT COUNT(*) FROM fixture_passage_writes WHERE content_id IN (?,?)",
		second.ContentID[:], far.ContentID[:]).Scan(&changedWrites))
	if changedWrites == 0 {
		t.Fatal("audit did not detect replacement or deletion of stale passages")
	}

	rejected := errors.New("fixture builder error")
	for _, test := range []struct {
		name  string
		build func(context.CancelFunc, func(storage.PublishedItem, [][]float32) error) error
		want  error
	}{
		{"callback", func(_ context.CancelFunc, _ func(storage.PublishedItem, [][]float32) error) error { return rejected }, rejected},
		{"canceled", func(stop context.CancelFunc, _ func(storage.PublishedItem, [][]float32) error) error {
			stop()
			return nil
		}, context.Canceled},
		{"dimension", func(_ context.CancelFunc, put func(storage.PublishedItem, [][]float32) error) error {
			_ = put(first, [][]float32{{1, 0, 0}})
			return nil
		}, errIndexVector},
		{"out-of-scope", func(_ context.CancelFunc, put func(storage.PublishedItem, [][]float32) error) error {
			other := first
			other.Locale = "en"
			_ = put(other, [][]float32{{1, 0}})
			return nil
		}, errIndexItem},
		{"duplicate", func(_ context.CancelFunc, put func(storage.PublishedItem, [][]float32) error) error {
			_ = put(far, [][]float32{{1, 0}})
			return nil
		}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			buildCtx, stop := context.WithCancel(ctx)
			defer stop()
			err := index.Rebuild(buildCtx, scope, func(_ func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
				if err := put(far, [][]float32{{1, 0}}); err != nil {
					return err
				}
				return test.build(stop, put)
			})
			if err == nil || (test.want != nil && !errors.Is(err, test.want)) {
				t.Fatalf("failed rebuild returned %v, want %v", err, test.want)
			}
		})
		check(scope, 10, 2, first, changed)
	}
	// Force failure after activation deletes stale rows, so restoring the
	// old snapshot depends on rollback of the durable transaction itself.
	_, err = database.ExecContext(ctx, "CREATE TRIGGER fixture_refuse_insert BEFORE INSERT ON pressprout_semantic_passages_2"+
		" FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='fixture activation failure'")
	must(err)
	err = index.Rebuild(ctx, scope, func(_ func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
		return put(far, [][]float32{{1, 0}})
	})
	if err == nil {
		t.Fatal("expected activation insert to fail")
	}
	check(scope, 10, 2, first, changed)
	_, err = database.ExecContext(ctx, "DROP TRIGGER fixture_refuse_insert")
	must(err)

	readerPassword := uuid.NewString()
	if _, err := database.ExecContext(ctx, "CREATE USER fixture_vector_reader@'%' IDENTIFIED BY '"+readerPassword+"'"); err != nil {
		t.Fatal("could not provision the fixture read-only account")
	}
	_, err = database.ExecContext(ctx, "GRANT SELECT ON pressprout_semantic_fixture.* TO fixture_vector_reader@'%'")
	must(err)
	readerConfig, err := mysql.ParseDSN(dsn)
	must(err)
	readerConfig.User, readerConfig.Passwd = "fixture_vector_reader", readerPassword
	reader, err := OpenMariaDBIndex(readerConfig.FormatDSN(), 2)
	must(err)
	defer reader.Close()
	checkReady(reader, scope, true)
	if items, err := reader.Nearest(ctx, scope, []float32{1, 0}, 10, 2); err != nil || len(items) != 2 {
		t.Fatal("read-only grant could not query the prepared scope")
	}
	if err := reader.Rebuild(ctx, scope, empty); err == nil || strings.Contains(err.Error(), readerPassword) {
		t.Fatal("read-only grant must fail cleanly when rebuilding")
	}
	check(scope, 10, 2, first, changed)
	must(secondClient.Rebuild(ctx, scope, empty))
	checkReady(index, scope, true)
	check(scope, 10, 2)

	_, err = database.ExecContext(ctx, "CREATE TABLE article_revisions (fixture INT)")
	must(err)
	if err := index.Prepare(ctx); err == nil {
		t.Fatal("semantic Prepare accepted a primary database")
	}
}

func TestMariaDBSemanticUnsupportedServer(t *testing.T) {
	dsn := mariaDBSemanticFixture(t, "PRESSPROUT_TEST_SEMANTIC_UNSUPPORTED_DSN")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	index, err := OpenMariaDBIndex(dsn, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	database, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal("could not open unsupported-server fixture")
	}
	defer database.Close()
	if err := database.PingContext(ctx); err != nil {
		t.Fatal("unsupported-server fixture was unreachable")
	}
	if err := index.Prepare(ctx); err == nil || strings.Contains(err.Error(), dsn) {
		t.Fatal("Prepare must reject a server without MariaDB vectors and redact the DSN")
	}
	var tables int
	err = database.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()").Scan(&tables)
	if err != nil || tables != 0 {
		t.Fatal("unsupported-server fixture must stay empty")
	}
}
