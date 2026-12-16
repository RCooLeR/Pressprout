package semantic

import (
	"context"
	"errors"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestIndexInputAndDSNRedaction(t *testing.T) {
	const password = "redaction-proof-secret"
	if _, err := OpenIndex("postgres://user:" + password + "@localhost:invalid/db"); err == nil || strings.Contains(err.Error(), password) {
		t.Fatal("expected a redacted configuration error")
	}
	index, err := OpenIndex("postgres://user:" + password + "@127.0.0.1:1/index?pool_min_conns=2")
	if err != nil {
		t.Fatal("opening the pool should not connect:", err)
	}
	defer index.Close()
	for _, vector := range [][]float32{nil, {0, 0}, {float32(math.NaN())}, {float32(math.Inf(1))}, make([]float32, maxDimensions+1)} {
		if _, err := unitVector(vector); !errors.Is(err, errIndexVector) {
			t.Fatal("invalid vector accepted")
		}
	}
	for _, vector := range [][]float32{{math.MaxFloat32, 0}, {math.SmallestNonzeroFloat32, 0}} {
		if unit, err := unitVector(vector); err != nil || unit != "[1,0]" {
			t.Fatalf("extreme finite vector failed normalization: %q, %v", unit, err)
		}
	}
}

func TestPostgresSemanticIndex(t *testing.T) {
	dsn := os.Getenv("PRESSPROUT_TEST_SEMANTIC_DSN")
	if dsn == "" {
		t.Skip("set PRESSPROUT_TEST_SEMANTIC_DSN for a fresh disposable pgvector database")
	}
	if os.Getenv("PRESSPROUT_TEST_SEMANTIC_DISPOSABLE") != "1" {
		t.Fatal("refusing to modify a non-disposable database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	index, err := OpenIndex(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(index.Prepare(ctx))
	must(index.Prepare(ctx))
	checkFieldPolicyIndexRebuild(t, ctx, index, func() error {
		_, err := index.pool.Exec(ctx, "ALTER TABLE pressprout_semantic.passages DROP COLUMN field_policy_version")
		return err
	})
	checkSharedIndexScope(t, ctx, index, index)
	scope := Scope{SiteID: uuid.New(), HostID: uuid.New(), Locale: "uk", Profile: "qwen3:fixture"}
	checkReady := func(candidate Scope, want bool) {
		t.Helper()
		got, err := index.Ready(ctx, candidate)
		must(err)
		if got != want {
			t.Fatalf("scope ready %v, want %v", got, want)
		}
	}
	checkReady(scope, false)
	item := func(id string) storage.PublishedItem {
		return storage.PublishedItem{ContentID: uuid.MustParse(id), SiteID: scope.SiteID, HostID: scope.HostID,
			Revision: 2, Generation: 4, Locale: scope.Locale, Title: "Ignored title", Path: "/ignored"}
	}
	first := item("00000000-0000-4000-8000-000000000001")
	second := item("00000000-0000-4000-8000-000000000002")
	far := item("00000000-0000-4000-8000-000000000003")
	coordinates := func(items ...storage.PublishedItem) []storage.PublishedItem {
		result := make([]storage.PublishedItem, 0, len(items))
		for _, item := range items {
			result = append(result, storage.PublishedItem{ContentID: item.ContentID, Revision: item.Revision, Generation: item.Generation})
		}
		return result
	}
	check := func(scope Scope, threshold float64, want ...storage.PublishedItem) {
		t.Helper()
		got, err := index.Nearest(ctx, scope, []float32{1, 0}, 10, threshold)
		must(err)
		if !reflect.DeepEqual(got, coordinates(want...)) {
			t.Fatalf("expected candidates %+v, got %+v", coordinates(want...), got)
		}
	}
	versions := func(item storage.PublishedItem) []string {
		t.Helper()
		args := append(scope.arguments(), item.ContentID)
		rows, err := index.pool.Query(ctx, `SELECT xmin::text FROM pressprout_semantic.passages WHERE `+
			indexScopeFilter+` AND content_id=$6 ORDER BY ordinal`, args...)
		must(err)
		defer rows.Close()
		var stamps []string
		for rows.Next() {
			var stamp string
			must(rows.Scan(&stamp))
			stamps = append(stamps, stamp)
		}
		must(rows.Err())
		return stamps
	}

	must(index.Rebuild(ctx, scope, func(_ func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
		must(put(second, [][]float32{{1, 0}}))
		must(put(far, [][]float32{{0, 1}}))
		must(put(first, [][]float32{{-1, 0}, {1, 0}}))
		check(scope, 2)
		return nil
	}))
	check(scope, 2, first, second, far)
	checkReady(scope, true)
	restored := scope
	restored.Epoch = uuid.New()
	checkReady(restored, false)
	must(index.Rebuild(ctx, restored, func(_ func(storage.PublishedItem) (bool, error), _ func(storage.PublishedItem, [][]float32) error) error {
		return nil
	}))
	checkReady(restored, true)
	check(restored, 2)
	check(scope, .1, first, second)
	got, err := index.Nearest(ctx, scope, []float32{1, 0}, 1, .1)
	must(err)
	if !reflect.DeepEqual(got, coordinates(first)) {
		t.Fatalf("nearest limit or tie-break mismatch: %+v", got)
	}
	for _, modify := range []func(*Scope){
		func(s *Scope) { s.SiteID = uuid.New() },
		func(s *Scope) { s.HostID = uuid.New() },
		func(s *Scope) { s.Epoch = uuid.New() },
		func(s *Scope) { s.Locale = "en" },
		func(s *Scope) { s.Profile = "alternate:fixture" },
	} {
		other := scope
		modify(&other)
		check(other, 2)
	}
	differentDimension, err := index.Nearest(ctx, scope, []float32{1, 0, 0}, 10, 2)
	must(err)
	if len(differentDimension) != 0 {
		t.Fatal("incompatible query dimension searched the scope")
	}
	firstVersion, secondVersion := versions(first), versions(second)

	changed := second
	changed.Generation++
	must(index.Rebuild(ctx, scope, func(reuse func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
		reused, err := reuse(first)
		must(err)
		if !reused {
			t.Fatal("exact revision and generation did not reuse prior passages")
		}
		reused, err = reuse(changed)
		must(err)
		if reused {
			t.Fatal("different generation reused stale passages")
		}
		newRevision := second
		newRevision.Revision++
		reused, err = reuse(newRevision)
		must(err)
		if reused {
			t.Fatal("different revision reused stale passages")
		}
		must(put(changed, [][]float32{{0, 1}}))
		check(scope, 2, first, second, far)
		waiting, stop := context.WithTimeout(ctx, 250*time.Millisecond)
		defer stop()
		err = index.Rebuild(waiting, scope, func(_ func(storage.PublishedItem) (bool, error), _ func(storage.PublishedItem, [][]float32) error) error {
			t.Fatal("another same-scope builder entered before activation")
			return nil
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiting writer returned %v", err)
		}
		return nil
	}))
	check(scope, 2, first, changed)
	check(scope, .25, first)
	if !reflect.DeepEqual(versions(first), firstVersion) || reflect.DeepEqual(versions(changed), secondVersion) {
		t.Fatal("mixed rebuild rewrote a reusable article or failed to rewrite the changed one")
	}
	changedVersion := versions(changed)
	must(index.Rebuild(ctx, scope, func(reuse func(storage.PublishedItem) (bool, error), _ func(storage.PublishedItem, [][]float32) error) error {
		for _, article := range []storage.PublishedItem{first, changed} {
			retained, err := reuse(article)
			must(err)
			if !retained {
				t.Fatal("unchanged rebuild failed to retain a live article")
			}
		}
		return nil
	}))
	if !reflect.DeepEqual(versions(first), firstVersion) || !reflect.DeepEqual(versions(changed), changedVersion) {
		t.Fatal("unchanged rebuild rewrote durable vector rows")
	}

	rejected := errors.New("builder rejected the scope")
	err = index.Rebuild(ctx, scope, func(_ func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
		must(put(far, [][]float32{{1, 0}}))
		return rejected
	})
	if !errors.Is(err, rejected) {
		t.Fatalf("builder error was not returned: %v", err)
	}
	check(scope, 2, first, changed)
	err = index.Rebuild(ctx, scope, func(_ func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
		must(put(far, [][]float32{{1, 0}}))
		_ = put(first, [][]float32{{1, 0, 0}})
		return nil
	})
	if !errors.Is(err, errIndexVector) {
		t.Fatalf("invalid passage should poison the staged index: %v", err)
	}
	check(scope, 2, first, changed)
	interrupted, stop := context.WithCancel(ctx)
	defer stop()
	err = index.Rebuild(interrupted, scope, func(_ func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
		must(put(far, [][]float32{{1, 0}}))
		stop()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stage returned %v", err)
	}
	check(scope, 2, first, changed)
	// Closing the client releases the writer session. PostgreSQL processes
	// its termination asynchronously before removing the temp catalog entries.
	cleanupDeadline := time.Now().Add(2 * time.Second)
	for {
		var stagingTables int
		must(index.pool.QueryRow(ctx, `
			SELECT count(*) FROM pg_catalog.pg_class WHERE relname IN ('semantic_stage','semantic_manifest')
		`).Scan(&stagingTables))
		if stagingTables == 0 {
			break
		}
		if time.Now().After(cleanupDeadline) {
			t.Fatal("a completed, canceled or failed build left stale staging tables")
		}
		time.Sleep(10 * time.Millisecond)
	}
	must(index.Rebuild(ctx, scope, func(_ func(storage.PublishedItem) (bool, error), _ func(storage.PublishedItem, [][]float32) error) error {
		return nil
	}))
	check(scope, 2)
}

func checkFieldPolicyIndexRebuild(t *testing.T, ctx context.Context, index VectorIndex, useOldSchema func() error) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	old := Scope{SiteID: uuid.New(), HostID: uuid.New(), Locale: "en", Profile: "body-only-v2-fixture"}
	item := storage.PublishedItem{ContentID: uuid.New(), SiteID: old.SiteID, HostID: old.HostID,
		Locale: old.Locale, Revision: 1, Generation: 1}
	put := func(scope Scope, selected storage.PublishedItem) {
		t.Helper()
		must(index.Rebuild(ctx, scope, func(_ func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
			return put(selected, [][]float32{{1, 0}})
		}))
	}
	put(old, item)
	must(useOldSchema())
	must(index.Prepare(ctx))
	legacy, err := index.Nearest(ctx, old, []float32{1, 0}, 1, 2)
	must(err)
	if len(legacy) != 1 || legacy[0].FieldPolicyVersion != 0 {
		t.Fatal("preexisting body-only index row was not retained")
	}
	current := old
	current.Profile = "placed-fields-v3-fixture"
	ready, err := index.Ready(ctx, current)
	must(err)
	if ready {
		t.Fatal("latest profile became ready from a body-only build")
	}
	stamp := func() int64 {
		value, err := index.(buildHistory).lastBuild(ctx, current)
		must(err)
		if value <= 0 {
			t.Fatal("missing last successful build")
		}
		return value
	}
	must(index.Rebuild(ctx, current, func(func(storage.PublishedItem) (bool, error), func(storage.PublishedItem, [][]float32) error) error {
		return nil
	}))
	emptyAt := stamp()
	if err := index.Rebuild(ctx, current, func(func(storage.PublishedItem) (bool, error), func(storage.PublishedItem, [][]float32) error) error {
		return context.Canceled
	}); err == nil || stamp() != emptyAt {
		t.Fatal("failed build changed completion")
	}
	item.FieldPolicyVersion = 2
	put(current, item)
	successAt := stamp()
	if successAt <= emptyAt {
		t.Fatal("publication did not advance completion")
	}
	must(index.Rebuild(ctx, current, func(reuse func(storage.PublishedItem) (bool, error), _ func(storage.PublishedItem, [][]float32) error) error {
		reused, err := reuse(item)
		if !reused {
			t.Fatal("expected unchanged article reuse")
		}
		return err
	}))
	if stamp() <= successAt {
		t.Fatal("reuse did not advance completion")
	}
	placed, err := index.Nearest(ctx, current, []float32{1, 0}, 1, 2)
	must(err)
	if len(placed) != 1 || placed[0].FieldPolicyVersion != 2 {
		t.Fatal("semantic hit lost its exact field policy version")
	}
	must(index.Rebuild(ctx, current, func(reuse func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
		item.FieldPolicyVersion++
		reused, err := reuse(item)
		if err != nil {
			return err
		}
		if reused {
			t.Fatal("vector reused after policy changed without a publication change")
		}
		return put(item, [][]float32{{0, 1}})
	}))
}

func checkSharedIndexScope(t *testing.T, ctx context.Context, writer, reader VectorIndex) {
	t.Helper()
	for _, mode := range []struct {
		name  string
		extra [][]float32
	}{{"one vector per article", nil}, {"multiple passages", [][]float32{{-1, 0}}}} {
		t.Run(mode.name, func(t *testing.T) {
			local := Scope{SiteID: uuid.New(), HostID: uuid.New(), Locale: "uk", Profile: "qwen3:shared-scope"}
			otherSite, otherHost := local, local
			otherSite.SiteID = uuid.New()
			otherHost.HostID = uuid.New()
			fixtures := []struct {
				scope  Scope
				vector []float32
				want   storage.PublishedItem
			}{
				{local, []float32{4, 3}, storage.PublishedItem{ContentID: uuid.New(), Revision: 2, Generation: 3}},
				{otherSite, []float32{1, 0}, storage.PublishedItem{ContentID: uuid.New(), Revision: 2, Generation: 3}},
				{otherHost, []float32{1, 0}, storage.PublishedItem{ContentID: uuid.New(), Revision: 2, Generation: 3}},
			}
			for _, fixture := range fixtures {
				article := fixture.want
				article.SiteID, article.HostID, article.Locale = fixture.scope.SiteID, fixture.scope.HostID, fixture.scope.Locale
				err := writer.Rebuild(ctx, fixture.scope, func(_ func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
					return put(article, append(slices.Clone(mode.extra), fixture.vector))
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, fixture := range fixtures {
				for _, limit := range []int{1, 10} {
					got, err := reader.Nearest(ctx, fixture.scope, []float32{1, 0}, limit, 2)
					if err != nil || !slices.Equal(got, []storage.PublishedItem{fixture.want}) {
						t.Fatalf("limit %d returned %+v, want %+v: %v", limit, got, fixture.want, err)
					}
				}
			}
		})
	}
}
