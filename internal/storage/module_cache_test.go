package storage

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

func moduleSet(on bool) builtinmodules.Set {
	return builtinmodules.Everything().With(builtinmodules.Forms, on)
}

func loadsModules(set builtinmodules.Set) moduleLoad {
	return func(context.Context) (builtinmodules.Set, error) { return set, nil }
}

func mustNotLoadModules(t *testing.T) moduleLoad {
	return func(context.Context) (builtinmodules.Set, error) {
		t.Error("read the module state again")
		return builtinmodules.Set{}, errors.New("unexpected read")
	}
}

// A read that began before a local change must not publish the older state.
func TestModuleCacheLateReadKeepsLocalChange(t *testing.T) {
	var cache moduleCache
	set, err := cache.read(t.Context(), func(context.Context) (builtinmodules.Set, error) {
		cache.wrote(cache.orderWrite(), moduleSet(false), time.Now())
		return moduleSet(true), nil
	})
	if err != nil || set.On(builtinmodules.Forms) {
		t.Fatalf("late read returned %v, %v", set, err)
	}
	if cache.current(t.Context(), mustNotLoadModules(t)).On(builtinmodules.Forms) {
		t.Fatal("a late read undid a local change")
	}
}

// A read that began between a change's lock and its commit sees the old state;
// the change still wins when it is published.
func TestModuleCacheChangeReplacesReadBeforeCommit(t *testing.T) {
	var cache moduleCache
	order := cache.orderWrite()
	if _, err := cache.read(t.Context(), loadsModules(moduleSet(true))); err != nil {
		t.Fatal(err)
	}
	cache.wrote(order, moduleSet(false), time.Now())
	if cache.current(t.Context(), mustNotLoadModules(t)).On(builtinmodules.Forms) {
		t.Fatal("the committed change was not published")
	}
}

// Changes are published in commit order, whichever request returns first.
func TestModuleCacheKeepsLastCommittedChange(t *testing.T) {
	var cache moduleCache
	first, second := cache.orderWrite(), cache.orderWrite()
	cache.wrote(second, moduleSet(false), time.Now())
	cache.wrote(first, moduleSet(true), time.Now())
	if cache.current(t.Context(), mustNotLoadModules(t)).On(builtinmodules.Forms) {
		t.Fatal("an earlier change replaced a later one")
	}
}

// Of two overlapping reads, the one that began last holds the newer state.
func TestModuleCacheKeepsNewestRead(t *testing.T) {
	var cache moduleCache
	if _, err := cache.read(t.Context(), func(ctx context.Context) (builtinmodules.Set, error) {
		if _, err := cache.read(ctx, loadsModules(moduleSet(false))); err != nil {
			return builtinmodules.Set{}, err
		}
		return moduleSet(true), nil
	}); err != nil {
		t.Fatal(err)
	}
	if cache.current(t.Context(), mustNotLoadModules(t)).On(builtinmodules.Forms) {
		t.Fatal("an older read replaced a newer one")
	}
}

func TestModuleCacheSharesExpiredRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cache moduleCache
		cache.wrote(cache.orderWrite(), moduleSet(true), time.Now())
		time.Sleep(moduleSnapshotAge)
		var loads atomic.Int32
		release := make(chan struct{})
		load := func(context.Context) (builtinmodules.Set, error) {
			loads.Add(1)
			<-release
			return moduleSet(false), nil
		}
		// The request that starts the read gives up; the others still get its result.
		leader, cancel := context.WithCancel(t.Context())
		var requests sync.WaitGroup
		requests.Go(func() {
			if !cache.current(leader, load).On(builtinmodules.Forms) {
				t.Error("an abandoned request lost the last state")
			}
		})
		synctest.Wait()
		for range 20 {
			requests.Go(func() {
				if cache.current(t.Context(), load).On(builtinmodules.Forms) {
					t.Error("a waiting request got the expired state")
				}
			})
		}
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(release)
		requests.Wait()
		if loads.Load() != 1 {
			t.Fatalf("%d reads for one expiry", loads.Load())
		}
	})
}

func TestModuleCacheFailedRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cache moduleCache
		failing := func(context.Context) (builtinmodules.Set, error) {
			return builtinmodules.Set{}, errors.New("unavailable")
		}
		if cache.current(t.Context(), failing) != (builtinmodules.Set{}) {
			t.Fatal("a module is on before the first successful read")
		}
		cache.wrote(cache.orderWrite(), moduleSet(true), time.Now())
		time.Sleep(moduleSnapshotAge)
		if !cache.current(t.Context(), failing).On(builtinmodules.Forms) {
			t.Fatal("a failed read dropped the last state")
		}
		if cache.current(t.Context(), loadsModules(moduleSet(false))).On(builtinmodules.Forms) {
			t.Fatal("the next read did not recover")
		}
	})
}
