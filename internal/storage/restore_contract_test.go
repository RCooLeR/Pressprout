package storage

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestStorageRestoreGuard(t *testing.T) {
	ctx, s, engine, dsn := openUpgradeFixture(t)
	site := upgradeID(t)
	runtimeDigest := [32]byte{1}
	routine := "CREATE FUNCTION restore_guard_probe() RETURNS INTEGER DETERMINISTIC RETURN 7"
	dropRoutine := "DROP FUNCTION restore_guard_probe"
	if engine == PostgreSQL {
		routine = "CREATE FUNCTION public.restore_guard_probe() RETURNS INTEGER LANGUAGE SQL AS 'SELECT 7'"
		dropRoutine = "DROP FUNCTION public.restore_guard_probe()"
	}
	if _, err := s.db.ExecContext(ctx, routine); err != nil {
		t.Fatal(err)
	}
	restoredScaleCount(t, ctx, s, "SELECT restore_guard_probe()", 7)
	refuseCallback := func() error {
		t.Error("restore callback ran against a database containing a routine")
		return nil
	}
	if err := s.RestoreIntoEmpty(ctx, site, runtimeDigest, refuseCallback, refuseCallback); err == nil {
		t.Fatal("restore accepted a database containing a routine")
	}
	restoredScaleCount(t, ctx, s, "SELECT restore_guard_probe()", 7)
	if _, err := s.db.ExecContext(ctx, dropRoutine); err != nil {
		t.Fatal(err)
	}
	if err := s.requireEmptyDatabase(ctx); err != nil {
		t.Fatalf("empty disposable fixture was changed by refusal: %v", err)
	}

	competitor, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer competitor.Close()
	leaderCtx, cancelLeader := context.WithCancel(ctx)
	defer cancelLeader()
	stageStarted, releaseStage := make(chan struct{}), make(chan struct{})
	competitorStarted := make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(releaseStage) })
	var staging, native atomic.Int32
	leaderResult, contenderResult := make(chan error, 1), make(chan error, 1)
	go func() {
		leaderResult <- s.RestoreIntoEmpty(leaderCtx, site, runtimeDigest, func() error {
			staging.Add(1)
			close(stageStarted)
			select {
			case <-releaseStage:
				return nil
			case <-leaderCtx.Done():
				return leaderCtx.Err()
			}
		}, func() error {
			native.Add(1)
			if _, err := s.db.ExecContext(leaderCtx, "CREATE TABLE restore_guard_partial (id INTEGER PRIMARY KEY)"); err != nil {
				return err
			}
			cancelLeader()
			return leaderCtx.Err()
		})
	}()
	select {
	case <-stageStarted:
	case err := <-leaderResult:
		t.Fatalf("first restore did not reach staging: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	go func() {
		close(competitorStarted)
		contenderResult <- competitor.RestoreIntoEmpty(ctx, site, runtimeDigest, func() error {
			staging.Add(1)
			return nil
		}, func() error {
			native.Add(1)
			return nil
		})
	}()
	<-competitorStarted
	// Neither restore has touched the database yet. The follower must wait
	// on the advisory lock, rather than finding the durable guard early.
	observe := time.NewTimer(100 * time.Millisecond)
	defer observe.Stop()
	select {
	case err := <-contenderResult:
		t.Fatalf("second restore crossed the staging lock: %v", err)
	case <-observe.C:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	release.Do(func() { close(releaseStage) })
	select {
	case err := <-leaderResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("native interruption returned %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-contenderResult:
		if err == nil {
			t.Fatal("second restore was authorized after native interruption")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if gotStages, gotNative := staging.Load(), native.Load(); gotStages != 1 || gotNative != 1 {
		t.Fatalf("concurrent restore authorization: stage=%d native=%d", gotStages, gotNative)
	}
	if err := competitor.CheckReady(ctx); !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatalf("partially restored DB exposed runtime: %v", err)
	}
	var checked bool
	if epoch, err := competitor.FinishRestore(ctx, site, runtimeDigest, func() error { checked = true; return nil }); err == nil || epoch != uuid.Nil || checked {
		t.Fatal("finish accepted an interrupted native restore")
	}
	state, err := competitor.recoveryState(ctx)
	if err != nil || state.phase != "restoring" || state.site != site || state.epoch == uuid.Nil {
		t.Fatalf("interrupted restore lost its durable state: %v", err)
	}
	restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM restore_guard_partial", 0)
}

func TestStorageRestoreFinish(t *testing.T) {
	ctx, s, engine, dsn := openUpgradeFixture(t)
	site, other := upgradeID(t), upgradeID(t)
	runtimeDigest, otherDigest := [32]byte{1}, [32]byte{2}
	if err := s.RestoreIntoEmpty(ctx, site, runtimeDigest, func() error { return nil }, func() error {
		if _, err := s.RuntimeEpoch(ctx); !errors.Is(err, ErrRestoreMaintenance) {
			return errors.New("guard was not active when native restore started")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	state, err := s.recoveryState(ctx)
	if err != nil || state.phase != "verified" || state.site != site || state.epoch == uuid.Nil {
		t.Fatalf("successful restore was not durably verified: %v", err)
	}
	if _, err := s.RuntimeEpoch(ctx); !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatalf("verified restore exited maintenance before finish: %v", err)
	}
	var checks int
	verify := func() error { checks++; return nil }
	if epoch, err := s.FinishRestore(ctx, other, runtimeDigest, verify); err == nil || epoch != uuid.Nil || checks != 0 {
		t.Fatal("finish accepted a different site")
	}
	if epoch, err := s.FinishRestore(ctx, site, otherDigest, verify); err == nil || epoch != uuid.Nil || checks != 0 {
		t.Fatal("finish accepted a different runtime manifest fingerprint")
	}
	failed := errors.New("verification failed")
	if _, err := s.FinishRestore(ctx, site, runtimeDigest, func() error { return failed }); !errors.Is(err, failed) {
		t.Fatalf("finish discarded verification failure: %v", err)
	}
	if _, err := s.RuntimeEpoch(ctx); !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatalf("failed finish exited maintenance: %v", err)
	}
	reader, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	first, err := s.FinishRestore(ctx, site, runtimeDigest, verify)
	if err != nil || first != state.epoch {
		t.Fatalf("finish changed the pre-import epoch: %v", err)
	}
	if engine == PostgreSQL {
		// reltuples stays -1 until a table is analyzed.
		restoredScaleCount(t, ctx, s, "SELECT COUNT(*) FROM pg_class WHERE relkind='r' AND relnamespace='public'::regnamespace AND reltuples<0", 0)
	}
	again, err := reader.FinishRestore(ctx, site, runtimeDigest, verify)
	if err != nil || again != first || checks != 2 {
		t.Fatalf("finish retry did not preserve the epoch or verification: %v", err)
	}
	runtime, err := reader.RuntimeEpoch(ctx)
	if err != nil || runtime != first {
		t.Fatalf("separate runtime connection did not observe the finished epoch: %v", err)
	}
}
