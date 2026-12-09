package diagnostics

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTraceStoreSummaryScopeRetentionAndWrap(t *testing.T) {
	store := NewStore(4, time.Minute)
	now := time.Now()
	store.now = func() time.Time { return now }
	site, other := uuid.New(), uuid.New()
	add := func(owner uuid.UUID, started time.Time) uuid.UUID {
		id := uuid.New()
		store.add(fullTrace(owner, id, started))
		return id
	}
	evicted := add(site, now)
	if partial := store.LatestSummaries(site, 100); len(partial) != 1 || cap(partial) != 1 || partial[0].ID != evicted {
		t.Fatalf("partly occupied ring returned %+v with capacity %d", partial, cap(partial))
	}
	firstStarted := now.Add(-time.Second)
	first := add(site, firstStarted)
	foreign := add(other, now)
	expired := add(site, now.Add(-time.Minute))
	last := add(site, now)

	for _, id := range []uuid.UUID{evicted, foreign, expired, uuid.Nil} {
		if _, ok := store.Get(site, id); ok {
			t.Fatalf("returned unavailable trace %s", id)
		}
	}
	if got, ok := store.Get(other, foreign); !ok || got.ID != foreign {
		t.Fatal("site could not retrieve its indexed trace")
	}
	if len(store.byID) != len(store.ring) {
		t.Fatalf("ID index size after wrap = %d", len(store.byID))
	}
	if summaries := store.LatestSummaries(site, 0); summaries == nil || len(summaries) != 0 {
		t.Fatalf("zero limit returned %+v", summaries)
	}
	if summaries := store.LatestSummaries(site, 1); len(summaries) != 1 || summaries[0].ID != last {
		t.Fatalf("limit did not return newest summary: %+v", summaries)
	}
	summaries := store.LatestSummaries(site, 100)
	want := []Summary{
		{ID: last, StartedAt: now, DurationUS: 12000, Method: "GET", Cache: "miss", Outcome: "canonical", SQLCalls: 32, RepeatedSQLCount: 16},
		{ID: first, StartedAt: firstStarted, DurationUS: 12000, Method: "GET", Cache: "miss", Outcome: "canonical", SQLCalls: 32, RepeatedSQLCount: 16},
	}
	if !slices.Equal(summaries, want) {
		t.Fatalf("unexpected summaries: %+v", summaries)
	}
	summaries[0].Outcome = "changed"
	if !slices.Equal(store.LatestSummaries(site, 100), want) {
		t.Fatal("returned summaries alias stored records")
	}
	full := store.Latest(site, 100)
	if len(full) != 2 || full[0].ID != last || full[1].ID != first {
		t.Fatalf("full list disagrees with summary ordering: %+v", full)
	}
	now = now.Add(time.Minute)
	if len(store.LatestSummaries(site, 100)) != 0 {
		t.Fatal("expired summaries were returned")
	}
}

func fullTrace(site, id uuid.UUID, started time.Time) Trace {
	navigation := int64(123)
	return Trace{
		ID: id, SiteID: site, StartedAt: started, Method: "GET", DurationUS: 12000,
		Outcome: "canonical", Cache: "miss", RouteFingerprint: "0123456789abcdef01234567",
		Revision: 100, PublicationGeneration: 100, ModuleProjectionGeneration: 100,
		AlternateGeneration: 100, ThemeGeneration: 100, NavigationKey: "primary", NavigationGeneration: &navigation,
		Template: "single.html", TemplateSource: "sample.theme@1.0.0/templates/single.html", RenderUS: 11500,
		SQLCalls: 2 * maxSQLGroups, BlockRenderCalls: maxBlockRenderGroups,
		Operations: make([]Operation, maxOperations), RepeatedSQL: make([]RepeatedSQL, maxSQLGroups),
		BlockRenders: make([]BlockRender, maxBlockRenderGroups),
	}
}

func BenchmarkTraceStoreGet(b *testing.B) {
	for _, capacity := range []int{DefaultCapacity, MaxCapacity} {
		b.Run(fmt.Sprint(capacity), func(b *testing.B) {
			store := NewStore(capacity, 0)
			site, missing := uuid.New(), uuid.New()
			started := time.Now()
			for range capacity {
				store.add(fullTrace(site, uuid.New(), started))
			}
			b.Run("LastHit", func(b *testing.B) {
				id := store.ring[capacity-1].ID
				b.ReportAllocs()
				for b.Loop() {
					store.Get(site, id)
				}
			})
			b.Run("Miss", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					store.Get(site, missing)
				}
			})
		})
	}
}

func BenchmarkTraceStoreNew(b *testing.B) {
	for _, capacity := range []int{DefaultCapacity, MaxCapacity} {
		b.Run(fmt.Sprint(capacity), func(b *testing.B) {
			b.ReportAllocs()
			var store *Store
			for b.Loop() {
				store = NewStore(capacity, 0)
			}
			if len(store.ring) != capacity {
				b.Fatal("invalid capacity")
			}
		})
	}
}

func BenchmarkTraceStoreLatest(b *testing.B) {
	store := NewStore(DefaultCapacity, 0)
	site := uuid.New()
	started := time.Now()
	for range DefaultCapacity {
		trace := fullTrace(site, uuid.New(), started)
		for i := range trace.Operations {
			trace.Operations[i] = Operation{"resolve_navigation", "0123456789abcdef01234567", 100}
		}
		for i := range trace.RepeatedSQL {
			trace.RepeatedSQL[i] = RepeatedSQL{"resolve_navigation", "0123456789abcdef01234567", 2, 200}
		}
		for i := range trace.BlockRenders {
			trace.BlockRenders[i] = BlockRender{"library.resource-tools", "library.resource-summary", i + 1, 1, 0, 200, 200}
		}
		store.add(trace)
	}
	b.Run("Full", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			store.Latest(site, 50)
		}
	})
	b.Run("FullJSON", func(b *testing.B) {
		b.ReportAllocs()
		var encoded []byte
		for b.Loop() {
			encoded, _ = json.Marshal(store.Latest(site, 50))
		}
		b.ReportMetric(float64(len(encoded)), "wire-B/op")
	})
	b.Run("Summaries", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			store.LatestSummaries(site, 50)
		}
	})
	b.Run("SummariesJSON", func(b *testing.B) {
		b.ReportAllocs()
		var encoded []byte
		for b.Loop() {
			encoded, _ = json.Marshal(store.LatestSummaries(site, 50))
		}
		b.ReportMetric(float64(len(encoded)), "wire-B/op")
	})
}
