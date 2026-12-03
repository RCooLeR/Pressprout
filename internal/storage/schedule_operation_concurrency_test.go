package storage

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestScheduleOperationLockOrderAndFirstInsert(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	base := time.Now().UTC().Truncate(time.Second)
	var nanos atomic.Int64
	nanos.Store(base.UnixNano())
	s.now = func() time.Time { return time.Unix(0, nanos.Load()).UTC() }
	owner := analyticsOperationSession(t, s, contractSite, "schedule-lock-admin", UserGrant{Role: "admin"}, true)
	if err := s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "schedule", Key: "article", Label: "Article"}); err != nil {
		t.Fatal(err)
	}
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: uuid.New(), OwnerID: owner.ActorID, EditorID: owner.ActorID, Locale: "en", Title: "Race", Body: []byte(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	input := ScheduleInput{PublishInput: PublishInput{PublicationChange: PublicationChange{ExpectedVersion: draft.Version}, HostID: contractHost, Revision: draft.Revision, Path: "/en/schedule-race", Visibility: "private"}, DueAt: base.Add(15 * time.Minute), Timezone: "UTC"}
	start := make(chan struct{})
	absent := make(chan struct{}, 2)
	proceed := make(chan struct{})
	s.provisionHook = func(point string) error {
		if point == "schedule-operation:absent-before-lock" {
			absent <- struct{}{}
			<-proceed
		}
		return nil
	}
	results := make(chan error, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for range 2 {
		go func() {
			ready.Done()
			<-start
			_, err := s.WriteScheduleOperation(ctx, OperationAuthority(owner), "schedule", draft.ContentID, input, 0)
			results <- err
		}()
	}
	ready.Wait()
	close(start)
	<-absent
	<-absent
	close(proceed)
	successes, conflicts := 0, 0
	for range 2 {
		e := <-results
		if errors.Is(e, ErrWriteOutcomeUnknown) {
			t.Fatalf("unconfirmed first-save rollback: %v", e)
		}
		if e == nil {
			successes++
		} else if errors.Is(e, ErrConflict) {
			conflicts++
		} else {
			t.Fatalf("first insert: %v", e)
		}
	}
	s.provisionHook = nil
	if successes != 1 || conflicts != 1 {
		t.Fatal("concurrent first save did not select exactly one winner")
	}
	nanos.Store(base.Add(30 * time.Minute).UnixNano())
	input.DueAt = base.Add(45 * time.Minute)
	input.ExpectedGeneration = 1
	entered := make(chan struct{})
	release := make(chan struct{})
	s.provisionHook = func(point string) error {
		if point == "schedule-operation:before-commit" {
			close(entered)
			<-release
		}
		return nil
	}
	changed := make(chan error, 1)
	go func() {
		_, e := s.WriteScheduleOperation(ctx, OperationAuthority(owner), "schedule", draft.ContentID, input, 0)
		changed <- e
	}()
	<-entered
	canceled := make(chan error, 1)
	go func() {
		_, e := s.WriteScheduleOperation(ctx, OperationAuthority(owner), "cancelSchedule", draft.ContentID, ScheduleInput{}, 1)
		canceled <- e
	}()
	select {
	case e := <-canceled:
		t.Fatalf("cancel bypassed locked schedule: %v", e)
	case <-time.After(100 * time.Millisecond):
	}
	_, err = s.RunSchedule(ctx, contractSite)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("worker claimed locked schedule: %v", err)
	}
	close(release)
	if err = <-changed; err != nil {
		t.Fatal(err)
	}
	if err = <-canceled; !errors.Is(err, ErrConflict) {
		t.Fatalf("stale cancel bypassed generation: %v", err)
	}
	s.provisionHook = nil
}
