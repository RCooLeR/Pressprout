package diagnostics

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTracePrivacyScopeAndRetention(t *testing.T) {
	store := NewStore(2, time.Minute)
	site, other := uuid.New(), uuid.New()
	ctx, trace := store.Begin(context.Background(), site, "GET", "/en/private-looking-path")
	for range 100 {
		SQL(ctx, "resolve", "SELECT published_revision FROM static_table WHERE digest=?", time.Now())
	}
	trace.Decision("canonical", "miss", 1, 3, 5, 7, 11)
	lookup := &TemplateLookup{Candidates: []string{"single.html"}, Packages: []string{"sample.theme@1.0.0"}, Dependencies: []string{"partials/header.html"}}
	trace.Render("single.html", "sample.theme@1.0.0/templates/single.html", time.Millisecond, lookup)
	lookup.Candidates[0] = "mutated"
	store.Finish(trace)
	one := store.Latest(site, 10)
	if len(one) != 1 || len(one[0].Operations) != maxOperations || one[0].RenderUS != 1000 {
		t.Fatalf("expected bounded trace: %+v", one)
	}
	if _, found := store.Get(other, one[0].ID); found || len(store.Latest(other, 5)) != 0 {
		t.Fatal("traces crossed site boundary")
	}
	one[0].Operations[0].Name = "changed"
	one[0].TemplateLookup.Packages[0] = "changed"
	one[0].TemplateLookup.Dependencies[0] = "changed"
	read, found := store.Get(site, one[0].ID)
	if !found || read.Operations[0].Name != "resolve" || read.TemplateLookup.Candidates[0] != "single.html" ||
		read.TemplateLookup.Packages[0] != "sample.theme@1.0.0" || read.TemplateLookup.Dependencies[0] != "partials/header.html" {
		t.Fatal("caller modified retained trace")
	}
	if body, err := json.Marshal(read); err != nil || !strings.Contains(string(body), `"module_projection_generation":11`) ||
		strings.Contains(string(body), "private-looking-path") ||
		strings.Contains(string(body), "SELECT") {
		t.Fatalf("diagnostics lost the projection generation or exposed raw request data: %s, %v", body, err)
	}
	SQL(ctx, "after-finish", "ignored", time.Now())
	for range 2 {
		_, next := store.Begin(context.Background(), site, "HEAD", "/en/guide")
		store.Finish(next)
	}
	if _, found := store.Get(site, read.ID); found || len(store.Latest(site, 10)) != 2 {
		t.Fatal("trace ring exceeded its bound")
	}
	store.now = func() time.Time { return time.Now().Add(time.Hour) }
	if len(store.Latest(site, 10)) != 0 {
		t.Fatal("expired traces were returned")
	}
}

func TestSQLTraceGroupsByCallerAndShapeWithinBound(t *testing.T) {
	store := NewStore(2, time.Minute)
	site := uuid.New()
	ctx, sample := store.Begin(context.Background(), site, "GET", "/")
	const first = "SELECT first FROM static_table WHERE id=?"
	const second = "SELECT second FROM static_table WHERE id=?"
	record := func(name, statement string) {
		SQL(ctx, name, statement, time.Now().Add(-time.Millisecond))
	}
	record("resolve", first)
	record("sidebar", first)
	record("resolve", first)
	for i := range maxSQLGroups - 2 {
		record("resolve", fmt.Sprintf("SELECT col%d FROM static_table WHERE id=?", i))
	}
	record("resolve", second)
	record("sidebar", first)
	record("resolve", first)
	record("resolve", second)
	store.Finish(sample)
	record("resolve", first)

	trace := store.Latest(site, 1)[0]
	if trace.SQLCalls != maxSQLGroups+5 || trace.UngroupedSQLCalls != 2 || len(trace.Operations) != maxOperations {
		t.Fatalf("unexpected SQL totals: %+v", trace)
	}
	if trace.Operations[0].Name != "resolve" || trace.Operations[1].Name != "sidebar" ||
		trace.Operations[maxOperations-1].Fingerprint != fingerprint(fmt.Sprintf("SELECT col%d FROM static_table WHERE id=?", maxSQLGroups-4)) {
		t.Fatalf("initial operation window changed: %+v", trace.Operations)
	}
	if len(trace.RepeatedSQL) != 2 {
		t.Fatalf("unexpected repeated groups: %+v", trace.RepeatedSQL)
	}
	for i, name := range []string{"resolve", "sidebar"} {
		group := trace.RepeatedSQL[i]
		wantCalls := 3 - i
		if group.Name != name || group.Fingerprint != fingerprint(first) || group.Calls != wantCalls || group.DurationUS < int64(1000*wantCalls) {
			t.Fatalf("unexpected group: %+v", group)
		}
	}
	trace.RepeatedSQL[0].Calls = 99
	retained, found := store.Get(site, trace.ID)
	if !found || retained.RepeatedSQL[0].Calls != 3 {
		t.Fatal("caller modified the retained SQL groups")
	}
}

func TestSQLTraceCountsConcurrentCallsAndIsolatesRequests(t *testing.T) {
	store := NewStore(2, time.Minute)
	site := uuid.New()
	firstCtx, first := store.Begin(context.Background(), site, "GET", "/first")
	_, second := store.Begin(context.Background(), site, "GET", "/second")
	SQL(context.Background(), "ignored", "SELECT 1", time.Now())
	const calls = 64
	var writers sync.WaitGroup
	for range calls {
		writers.Go(func() {
			SQL(firstCtx, "resolve", "SELECT col FROM static_table WHERE id=?", time.Now())
		})
	}
	writers.Wait()
	store.Finish(first)
	store.Finish(second)
	latest := store.Latest(site, 2)
	if got := latest[1]; got.SQLCalls != calls || len(got.RepeatedSQL) != 1 || got.RepeatedSQL[0].Calls != calls {
		t.Fatalf("concurrent calls lost: %+v", got)
	}
	body, err := json.Marshal(latest[0])
	if err != nil || !strings.Contains(string(body), `"sql_calls":0`) ||
		strings.Contains(string(body), "repeated_sql") || strings.Contains(string(body), "ungrouped_sql_calls") {
		t.Fatalf("unexpected empty request SQL groups: %s, %v", body, err)
	}
}

func TestNavigationTraceRetainsOnlyValidDeclarations(t *testing.T) {
	store := NewStore(2, time.Minute)
	site := uuid.New()
	for _, check := range []struct {
		key        string
		generation int64
		recorded   bool
	}{
		{"primary", 0, true},
		{"section-menu", 9007199254740993, true},
		{"", 0, false},
		{"https://example.com/private?token=secret", 1, false},
		{strings.Repeat("a", 49), 1, false},
		{"primary", -1, false},
	} {
		_, sample := store.Begin(context.Background(), site, "GET", "/guide")
		sample.Navigation(check.key, check.generation)
		store.Finish(sample)
		trace := store.Latest(site, 1)[0]
		if !check.recorded {
			if trace.NavigationKey != "" || trace.NavigationGeneration != nil {
				t.Fatalf("invalid declaration was retained: %+v", trace)
			}
			continue
		}
		if trace.NavigationKey != check.key || trace.NavigationGeneration == nil || *trace.NavigationGeneration != check.generation {
			t.Fatalf("navigation mismatch: %+v", trace)
		}
		*trace.NavigationGeneration = -1
		again, ok := store.Get(site, trace.ID)
		if !ok || again.NavigationGeneration == nil || *again.NavigationGeneration != check.generation {
			t.Fatal("caller modified the retained navigation generation")
		}
	}
}

func TestBlockRenderTraceBoundsGroupsAndCountsConcurrentCalls(t *testing.T) {
	store := NewStore(1, time.Minute)
	site := uuid.New()
	_, capture := store.Begin(t.Context(), site, "GET", "/")
	record := func(version int, failed bool) {
		timing := capture.BlockRenderTiming()
		if !timing.Start("library.tools", "library.summary", version) {
			t.Error("live timing unexpectedly declined invocation")
		}
		timing.Finish(failed)
	}
	for version := 1; version <= maxBlockRenderGroups+1; version++ {
		record(version, false)
	}
	timed := capture.BlockRenderTiming()
	timed.Start("library.tools", "library.summary", 1)
	timed.started = timed.started.Add(-time.Millisecond)
	timed.Finish(false)
	const concurrentCalls = 32
	var writers sync.WaitGroup
	for range concurrentCalls {
		writers.Go(func() {
			record(1, true)
			record(maxBlockRenderGroups+1, false)
		})
	}
	writers.Wait()
	store.Finish(capture)
	record(1, true)
	trace := store.Latest(site, 1)[0]
	if trace.BlockRenderCalls != maxBlockRenderGroups+2+2*concurrentCalls ||
		trace.UngroupedBlockRenderCalls != concurrentCalls+1 || len(trace.BlockRenders) != maxBlockRenderGroups {
		t.Fatalf("unexpected block renderer totals: %+v", trace)
	}
	for i, group := range trace.BlockRenders {
		if group.Version != i+1 || group.DurationUS < group.MaxDurationUS {
			t.Fatalf("unexpected renderer group: %+v", group)
		}
	}
	first := trace.BlockRenders[0]
	if first.Calls != concurrentCalls+2 || first.Failures != concurrentCalls || first.MaxDurationUS < 1000 {
		t.Fatalf("unexpected first renderer group: %+v", first)
	}
	trace.BlockRenders[0].Failures = 0
	again, ok := store.Get(site, trace.ID)
	if !ok || again.BlockRenders[0] != first {
		t.Fatal("trace retrieval mutated the retained block renderer groups")
	}
}
