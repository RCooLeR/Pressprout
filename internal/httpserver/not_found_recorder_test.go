package httpserver

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type notFoundWriterFunc func(context.Context, uuid.UUID, uuid.UUID, []storage.NotFoundHit) error

func (write notFoundWriterFunc) RecordNotFound(ctx context.Context, site, host uuid.UUID, hits []storage.NotFoundHit) error {
	return write(ctx, site, host, hits)
}

// Every site runs the monitor unless a test says otherwise.
func (notFoundWriterFunc) GetAnalyticsSetting(context.Context, uuid.UUID) (storage.AnalyticsSetting, error) {
	return storage.AnalyticsSetting{NotFoundMonitor: true}, nil
}

func (notFoundWriterFunc) ReadModules(context.Context) (builtinmodules.Set, error) {
	return builtinmodules.Everything(), nil
}

func TestNotFoundRecorderShutdown(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	scope := notFoundHost{site: site, host: host}
	first := time.Date(2026, time.November, 22, 23, 59, 59, 0, time.UTC)
	second := first.Add(time.Second)
	failed := errors.New("writer failed")
	var saved []storage.NotFoundHit
	var writes int
	var firstInBucket = make(map[int64]string)
	recorder := NewNotFoundRecorder(notFoundWriterFunc(func(ctx context.Context, gotSite, gotHost uuid.UUID, hits []storage.NotFoundHit) error {
		if gotSite != site || gotHost != host || len(hits) > notFoundBatchSize {
			t.Fatalf("invalid write: %s %s, %d hits", gotSite, gotHost, len(hits))
		}
		if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
			t.Fatalf("write requires a live, bounded context: %v", ctx.Err())
		}
		writes++
		day := hits[0].LastSeen.Unix() / 86400
		if _, ok := firstInBucket[day]; !ok {
			firstInBucket[day] = hits[0].Path
		}
		saved = append(saved, hits...)
		return failed
	}))
	recorder.record(scope, "/repeat", first)
	recorder.record(scope, "/repeat", first.Add(250*time.Millisecond))
	recorder.record(scope, "/repeat", second)
	for i := range notFoundPendingLimit {
		recorder.record(scope, fmt.Sprintf("/path/%d", i), second)
	}
	recorder.record(scope, "/repeat", second.Add(time.Second))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := recorder.Run(ctx); !errors.Is(err, failed) {
		t.Fatalf("shutdown did not report the write failure: %v", err)
	}
	if len(saved) != notFoundPendingLimit || writes != 9 {
		t.Fatalf("flushed %d hits in %d batches", len(saved), writes)
	}
	for day, path := range firstInBucket {
		if path != "/repeat" {
			t.Fatalf("first path for UTC day %d was %q, want hottest path", day, path)
		}
	}
	repeated := make(map[time.Time]int64)
	for _, hit := range saved {
		if hit.Path == "/repeat" {
			repeated[hit.LastSeen] = hit.Hits
		}
	}
	if len(repeated) != 2 || repeated[first.Add(250*time.Millisecond)] != 2 || repeated[second.Add(time.Second)] != 2 {
		t.Fatalf("misses did not aggregate per UTC day: %v", repeated)
	}
	recorder.record(scope, "/late", second)
	if pending := recorder.takePending(true); len(pending) != 0 {
		t.Fatalf("closed recorder retained %d new hits", len(pending))
	}
}

func TestNotFoundRecorderConcurrentHits(t *testing.T) {
	const workers, perWorker = 32, 1000
	recorder := NewNotFoundRecorder(nil)
	scope := notFoundHost{site: uuid.New(), host: uuid.New()}
	now := time.Now()
	var group sync.WaitGroup
	start := make(chan struct{})
	for range workers {
		group.Go(func() {
			<-start
			for range perWorker {
				recorder.record(scope, "/repeat", now)
			}
		})
	}
	close(start)
	group.Wait()
	for _, hit := range recorder.takePending(true) {
		if hit.Hits == workers*perWorker {
			return
		}
		t.Fatalf("counted %d hits, want %d", hit.Hits, workers*perWorker)
	}
	t.Fatal("recorder did not capture the repeated path")
}

func TestNotFoundRecorderCanCaptureDuringFlush(t *testing.T) {
	scope := notFoundHost{site: uuid.New(), host: uuid.New()}
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan error, 1)
	recorder := NewNotFoundRecorder(notFoundWriterFunc(func(ctx context.Context, _, _ uuid.UUID, _ []storage.NotFoundHit) error {
		close(started)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}))
	recorder.record(scope, "/first", time.Now())
	go func() {
		finished <- recorder.flush(recorder.takePending(false))
	}()
	<-started
	recorder.record(scope, "/second", time.Now())
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	for _, hit := range recorder.takePending(true) {
		if hit.Path == "/second" && hit.Hits == 1 {
			return
		}
	}
	t.Fatal("the writer prevented capture of a subsequent miss")
}
