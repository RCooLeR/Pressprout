package downloads

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RCooLeR/kit/imagevariant"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

var variantTestSource = storage.FeaturedRendition{Checksum: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Size: 16, Width: 1280, Height: 720, MediaType: "image/jpeg"}
var variantTestRecipe = imagevariant.Recipe{MaxWidth: 320, MaxHeight: 1280, Quality: 82}

func variantResult(source storage.FeaturedRendition, recipe imagevariant.Recipe, tag string) imagevariant.Result {
	dimensions, _ := imagevariant.Fit(source.Width, source.Height, recipe)
	data := []byte(tag)
	digest := sha256.Sum256(data)
	return imagevariant.Result{JPEG: data, SHA256: hex.EncodeToString(digest[:]), Width: dimensions.Width, Height: dimensions.Height}
}
func variantTestCache() *approvedImageVariants {
	cache := newApprovedImageVariants()
	cache.gate = make(chan struct{}, 2)
	return cache
}
func awaitVariant(t *testing.T, condition func() bool) {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if condition() {
			return
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			t.Fatal("variant coordination did not complete")
		}
	}
}
func testVariantWaiters(cache *approvedImageVariants) int {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	return cache.waiters
}

func TestVariantCoalescingKeepsOtherWaitersAlive(t *testing.T) {
	cache := variantTestCache()
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	cache.process = func(ctx context.Context, _ string, source storage.FeaturedRendition, recipe imagevariant.Recipe) (imagevariant.Result, error) {
		calls.Add(1)
		close(started)
		select {
		case <-release:
			return variantResult(source, recipe, "coalesced"), nil
		case <-ctx.Done():
			return imagevariant.Result{}, ctx.Err()
		}
	}
	first, cancel := context.WithCancel(t.Context())
	defer cancel()
	one, two := make(chan error, 1), make(chan error, 1)
	go func() { _, _, err := cache.get(first, "", variantTestSource, variantTestRecipe); one <- err }()
	<-started
	go func() { _, _, err := cache.get(t.Context(), "", variantTestSource, variantTestRecipe); two <- err }()
	awaitVariant(t, func() bool { return testVariantWaiters(cache) == 2 })
	cancel()
	if err := <-one; !errors.Is(err, context.Canceled) {
		t.Fatalf("first cancellation: %v", err)
	}
	close(release)
	if err := <-two; err != nil {
		t.Fatal("first waiter cancelled another request", err)
	}
	if calls.Load() != 1 {
		t.Fatal("same source/recipe decoded twice")
	}
	if _, generated, err := cache.get(t.Context(), "", variantTestSource, variantTestRecipe); err != nil || generated {
		t.Fatal("successful result was not cached")
	}
}

func TestAbandonedVariantDrainsBeforeFreshGeneration(t *testing.T) {
	cache := variantTestCache()
	started, abandoned, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	cache.process = func(ctx context.Context, _ string, source storage.FeaturedRendition, recipe imagevariant.Recipe) (imagevariant.Result, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			close(abandoned)
			<-release
			return imagevariant.Result{}, ctx.Err()
		}
		return variantResult(source, recipe, "fresh"), nil
	}
	first, cancel := context.WithCancel(t.Context())
	one := make(chan error, 1)
	go func() { _, _, err := cache.get(first, "", variantTestSource, variantTestRecipe); one <- err }()
	<-started
	cancel()
	<-one
	<-abandoned
	two := make(chan error, 1)
	go func() { _, _, err := cache.get(t.Context(), "", variantTestSource, variantTestRecipe); two <- err }()
	awaitVariant(t, func() bool { return testVariantWaiters(cache) == 1 })
	if calls.Load() != 1 {
		t.Fatal("started untracked duplicate before abandoned decoder returned")
	}
	close(release)
	if err := <-two; err != nil {
		t.Fatal("new request inherited old cancellation", err)
	}
	if calls.Load() != 2 {
		t.Fatal("fresh request did not get a new generation")
	}
}

func TestVariantDecodeBudgetSharedWithApprovalAndWaiterBounds(t *testing.T) {
	cache := newApprovedImageVariants()
	cache.maxWaiters = 2
	cache.maxFlights = 2
	// Existing approval and private-preview operations use these same slots.
	featuredDecodes <- struct{}{}
	featuredDecodes <- struct{}{}
	occupied := true
	defer func() {
		if occupied {
			<-featuredDecodes
			<-featuredDecodes
		}
	}()
	var calls atomic.Int32
	release := make(chan struct{})
	cache.process = func(ctx context.Context, _ string, source storage.FeaturedRendition, recipe imagevariant.Recipe) (imagevariant.Result, error) {
		calls.Add(1)
		select {
		case <-release:
			return variantResult(source, recipe, "budget"), nil
		case <-ctx.Done():
			return imagevariant.Result{}, ctx.Err()
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 2)
	for index := 0; index < 2; index++ {
		source := variantTestSource
		source.Checksum = string(rune('a'+index)) + source.Checksum[1:]
		go func() { _, _, err := cache.get(ctx, "", source, variantTestRecipe); done <- err }()
	}
	awaitVariant(t, func() bool { return testVariantWaiters(cache) == 2 })
	if calls.Load() != 0 {
		t.Fatal("bypassed occupied approval slots")
	}
	if _, _, err := cache.get(ctx, "", variantTestSource, variantTestRecipe); !errors.Is(err, errVariantBusy) {
		t.Fatal("unbounded waiter admission")
	}
	<-featuredDecodes
	<-featuredDecodes
	occupied = false
	awaitVariant(t, func() bool { return calls.Load() == 2 })
	if len(featuredDecodes) != 2 {
		t.Fatal("generation did not own actual shared decode slots")
	}
	close(release)
	for index := 0; index < 2; index++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	awaitVariant(t, func() bool { return len(featuredDecodes) == 0 })
}

func TestVariantLRUBoundsNoFailedResultsAndPanicRecovery(t *testing.T) {
	cache := variantTestCache()
	cache.maxBytes = 12
	cache.maxEntries = 2
	var calls atomic.Int32
	cache.process = func(ctx context.Context, _ string, source storage.FeaturedRendition, recipe imagevariant.Recipe) (imagevariant.Result, error) {
		calls.Add(1)
		return variantResult(source, recipe, "123456"), nil
	}
	for index := 0; index < 3; index++ {
		source := variantTestSource
		source.Checksum = string(rune('a'+index)) + source.Checksum[1:]
		if _, _, err := cache.get(t.Context(), "", source, variantTestRecipe); err != nil {
			t.Fatal(err)
		}
	}
	cache.mu.Lock()
	entries, bytes := len(cache.cache), cache.bytes
	cache.mu.Unlock()
	if entries != 2 || bytes != 12 {
		t.Fatal("LRU accounting exceeded bounds")
	}
	if _, _, err := cache.get(t.Context(), "", variantTestSource, variantTestRecipe); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 4 {
		t.Fatal("oldest entry was not evicted")
	}
	cache = variantTestCache()
	attempt := 0
	cache.process = func(ctx context.Context, _ string, source storage.FeaturedRendition, recipe imagevariant.Recipe) (imagevariant.Result, error) {
		attempt++
		if attempt == 1 {
			panic("synthetic codec failure")
		}
		return variantResult(source, recipe, "recovered"), nil
	}
	if result, _, err := cache.get(t.Context(), "", variantTestSource, variantTestRecipe); !errors.Is(err, errVariantFailed) || len(result.JPEG) != 0 {
		t.Fatal("panic returned bytes or retained admission")
	}
	if _, _, err := cache.get(t.Context(), "", variantTestSource, variantTestRecipe); err != nil {
		t.Fatal("failed result was cached", err)
	}
}

func TestVariantIndependentGenerationDeadlineAndFlightBound(t *testing.T) {
	cache := variantTestCache()
	cache.deadline = 25 * time.Millisecond
	cache.maxFlights = 1
	entered, release := make(chan struct{}), make(chan struct{})
	cache.process = func(ctx context.Context, _ string, _ storage.FeaturedRendition, _ imagevariant.Recipe) (imagevariant.Result, error) {
		close(entered)
		<-ctx.Done()
		<-release
		return imagevariant.Result{}, ctx.Err()
	}
	first := make(chan error, 1)
	go func() { _, _, err := cache.get(t.Context(), "", variantTestSource, variantTestRecipe); first <- err }()
	<-entered
	other := variantTestSource
	other.Checksum = "b" + other.Checksum[1:]
	if _, _, err := cache.get(t.Context(), "", other, variantTestRecipe); !errors.Is(err, errVariantBusy) {
		t.Fatal("unbounded generation admission")
	}
	awaitVariant(t, func() bool {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		for _, f := range cache.flights {
			return f.generation.Err() != nil
		}
		return false
	})
	// A noninterruptible codec still owns its slot after the shared deadline.
	if len(cache.gate) != 1 {
		t.Fatal("released decoder admission before synchronous return")
	}
	close(release)
	if err := <-first; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("independent generation deadline: %v", err)
	}
}
func TestVariantRejectsProcessorContractViolations(t *testing.T) {
	for _, mode := range []string{"empty", "dimensions", "digest", "output"} {
		t.Run(mode, func(t *testing.T) {
			cache := variantTestCache()
			cache.process = func(_ context.Context, _ string, source storage.FeaturedRendition, recipe imagevariant.Recipe) (imagevariant.Result, error) {
				result := variantResult(source, recipe, "good")
				switch mode {
				case "empty":
					result.JPEG = nil
				case "dimensions":
					result.Width++
				case "digest":
					result.SHA256 = "wrong"
				case "output":
					result.JPEG = make([]byte, variantOutputBytes+1)
				}
				return result, nil
			}
			if result, _, err := cache.get(t.Context(), "", variantTestSource, variantTestRecipe); !errors.Is(err, errVariantFailed) || len(result.JPEG) != 0 {
				t.Fatal("invalid processor result escaped")
			}
			cache.mu.Lock()
			defer cache.mu.Unlock()
			if len(cache.cache) != 0 || cache.bytes != 0 || len(cache.flights) != 0 {
				t.Fatal("invalid result persisted")
			}
		})
	}
}
