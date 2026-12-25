package storage

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPendingLaunchPublicationContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	now := time.Now().UTC().Truncate(time.Second)
	store.now = func() time.Time { return now }
	admin := analyticsOperationSession(t, store, contractSite, "launch-admin", UserGrant{Role: "admin"}, true)
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "launch", Key: "article", Label: "Article"}); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"correct", "withdraw", "cancel", "keep", "library", "library-live"} {
		t.Run(action, func(t *testing.T) {
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: admin.ActorID,
				EditorID: admin.ActorID, Locale: "en", Title: action, Slug: action, Body: []byte("[]")})
			check(err)
			in := ScheduleInput{PublishInput: PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID,
				ActorID: admin.ActorID, ExpectedVersion: draft.Version}, HostID: contractHost, Revision: 1, Path: "/en/" + action, Visibility: "public"},
				DueAt: now.Add(time.Minute), Timezone: "UTC"}
			p, err := store.SchedulePublication(ctx, in)
			check(err)
			if action == "library" || action == "library-live" {
				if action == "library-live" {
					_, err = store.Publish(ctx, in.PublishInput)
					check(err)
					in.ExpectedVersion++
				}
				listed := func() int64 {
					page, err := store.ContentLibrary(ctx, ContentLibraryQuery{Scope: EditorialScope{SiteID: contractSite, Reach: EverythingReach()}, Status: LibraryAll, Limit: 10})
					check(err)
					for _, row := range page.Items {
						if row.ContentID == draft.ContentID {
							return row.ScheduleGeneration
						}
					}
					t.Fatal("draft missing from library")
					return 0
				}
				move := func(expected, version int64) (PublicationOperationResult, error) {
					return store.WritePublicationOperation(ctx, OperationAuthority(admin), "unpublish", PublicationOperationInput{
						ContentID: draft.ContentID, ExpectedVersion: version, Schedule: &WithdrawalSchedule{DraftScheduleGeneration: &expected}})
				}
				if _, err := move(0, in.ExpectedVersion); !errors.Is(err, ErrConflict) {
					t.Fatalf("new schedule: %v", err)
				}
				seen := listed()
				if seen != p.Generation {
					t.Fatalf("listed generation %d, want %d", seen, p.Generation)
				}
				in.ExpectedGeneration = seen
				in.DueAt = now.Add(time.Hour)
				if action == "library-live" {
					in.Action, in.ExpectedPublicRevision, in.ExpectedPublicationGeneration = "replace", 1, 1
				}
				next, err := store.SchedulePublication(ctx, in)
				check(err)
				if _, err := move(seen, in.ExpectedVersion); !errors.Is(err, ErrConflict) {
					t.Fatalf("replacement schedule: %v", err)
				}
				if _, err := move(next.Generation, in.ExpectedVersion+1); !errors.Is(err, ErrConflict) {
					t.Fatalf("stale article: %v", err)
				}
				if action == "library-live" {
					_, _, err = store.ResolvePublic(ctx, contractSite, contractHost, in.Path)
					check(err)
				}
				result, err := move(listed(), in.ExpectedVersion)
				check(err)
				if listed() != 0 || result.Access.Status.PublishedRevision != nil || (result.EventID != uuid.Nil) != (action == "library-live") {
					t.Fatalf("draft transition: %+v", result.Access.Status)
				}
				if _, err := move(next.Generation, result.Access.Status.Version); !errors.Is(err, ErrConflict) {
					t.Fatalf("already canceled: %v", err)
				}
				_, err = move(0, result.Access.Status.Version)
				check(err)
				return
			}
			if action == "correct" {
				latest, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: contractType, EditorID: admin.ActorID,
					ExpectedVersion: draft.Version, Title: "Corrected", Slug: action, Body: []byte("[]")})
				check(err)
				in.Revision, in.ExpectedVersion = latest.Revision, latest.Version
			}
			_, err = store.Publish(ctx, in.PublishInput)
			check(err)
			if action != "correct" {
				change := PublicationOperationInput{ContentID: draft.ContentID, ExpectedVersion: in.ExpectedVersion + 1}
				if action != "withdraw" {
					cancel := action == "cancel"
					change.Schedule = &WithdrawalSchedule{ExpectedGeneration: p.Generation + 1, Cancel: &cancel}
					if _, err := store.WritePublicationOperation(ctx, OperationAuthority(admin), "unpublish", change); !errors.Is(err, ErrConflict) {
						t.Fatalf("stale withdrawal: %v", err)
					}
					change.Schedule.ExpectedGeneration = p.Generation
				}
				_, err = store.WritePublicationOperation(ctx, OperationAuthority(admin), "unpublish", change)
				check(err)
				if _, _, err := store.ResolvePublic(ctx, contractSite, contractHost, in.Path); !errors.Is(err, ErrNotFound) {
					t.Fatalf("withdrawal: %v", err)
				}
			}
			now = in.DueAt
			done, err := store.RunSchedule(ctx, contractSite)
			switch action {
			case "cancel":
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("canceled job ran: %+v, %v", done, err)
				}
			case "keep":
				check(err)
				if done.State != "completed" {
					t.Fatalf("kept launch: %+v", done)
				}
			default:
				check(err)
				if done.FailureReason != "edition_changed" {
					t.Fatalf("unexpected result: %+v", done)
				}
			}
			live, _, err := store.ResolvePublic(ctx, contractSite, contractHost, in.Path)
			if action == "keep" || action == "correct" {
				check(err)
				if live.Revision != in.Revision {
					t.Fatalf("public revision: %d", live.Revision)
				}
			} else if !errors.Is(err, ErrNotFound) {
				t.Fatalf("withdrawn publication returned: %+v, %v", live, err)
			}
		})
	}
}

func TestScheduleContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	now := time.Unix(1_800_000_000, 0).UTC()
	clock := func() time.Time { return now }
	store.now = clock
	second, err := Open(ctx, engine, dsn, WithClock(clock))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })

	admin, err := store.CreateSiteUser(ctx, contractSite, "schedule-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	if err != nil {
		t.Fatal(err)
	}
	publisher, err := store.CreateSiteUser(ctx, contractSite, "schedule-publisher", "fixture-verifier",
		UserGrant{Role: "publisher", Locale: "en"}, false)
	if err != nil {
		t.Fatal(err)
	}
	restricted, err := store.CreateSiteUser(ctx, contractSite, "schedule-translator", "fixture-verifier",
		UserGrant{Role: "translator", Locale: "en"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType,
		Namespace: "contract", Key: "scheduled_article", Label: "Scheduled article"}); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, ContentID: contractContent,
		OwnerID: admin, EditorID: admin, Locale: "en", Title: "Pinned first revision", Slug: "pinned", LayoutKey: "feature", Body: json.RawMessage(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	request := ScheduleInput{PublishInput: PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: contractContent, ActorID: restricted, ExpectedVersion: draft.Version},
		HostID:            contractHost, Revision: draft.Revision, Path: "/en/caf%C3%A9", Visibility: "public",
	}, DueAt: now.Add(time.Hour), Timezone: "Europe/Kyiv"}
	if _, err = store.SchedulePublication(ctx, request); !errors.Is(err, ErrScheduleForbidden) {
		t.Fatalf("translator scheduled a publication: %v", err)
	}
	request.ActorID = publisher
	initial, err := store.SchedulePublication(ctx, request)
	if err != nil || initial.Generation != 1 || initial.Path != "/en/café" || initial.Timezone != request.Timezone || initial.PublicationEventID != nil {
		t.Fatalf("schedule registration returned %+v, %v", initial, err)
	}
	if _, err = second.RunSchedule(ctx, contractSite); !errors.Is(err, ErrNotFound) {
		t.Fatalf("worker ran before due time: %v", err)
	}
	if _, err = second.CancelSchedule(ctx, contractSite, contractContent, restricted, initial.Generation); !errors.Is(err, ErrScheduleForbidden) {
		t.Fatalf("translator canceled a schedule: %v", err)
	}
	canceled, err := second.CancelSchedule(ctx, contractSite, contractContent, admin, initial.Generation)
	if err != nil || canceled.State != "canceled" || canceled.Generation != 2 || canceled.PublicationEventID != nil {
		t.Fatalf("cancel returned %+v, %v", canceled, err)
	}
	now = initial.DueAt
	if _, err = store.RunSchedule(ctx, contractSite); !errors.Is(err, ErrNotFound) {
		t.Fatalf("worker ran a canceled schedule: %v", err)
	}
	request.DueAt = now.Add(time.Minute)
	request.ExpectedGeneration = initial.Generation
	if _, err = store.SchedulePublication(ctx, request); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale replacement returned %v", err)
	}
	request.ExpectedGeneration = canceled.Generation
	replacement, err := store.SchedulePublication(ctx, request)
	if err != nil || replacement.ID != initial.ID || replacement.Generation != 3 || replacement.State != "pending" {
		t.Fatalf("replacement returned %+v, %v", replacement, err)
	}
	newLayout := "compact"
	latest, err := second.SaveDraft(ctx, SaveDraftInput{ContentID: contractContent, TypeID: contractType,
		EditorID: admin, ExpectedVersion: draft.Version, Title: "New unscheduled draft", Slug: "new", LayoutKey: &newLayout, Body: json.RawMessage(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	checkOverdue := func(due bool) {
		t.Helper()
		health, err := store.DatabaseHealth(ctx, contractSite)
		if err != nil || (health.OverduePublication != nil) != due || due && !health.OverduePublication.Equal(replacement.DueAt) {
			t.Fatalf("overdue=%v, health=%+v, err=%v", due, health, err)
		}
	}
	checkOverdue(false)
	now = replacement.DueAt.Add(24 * time.Hour)
	checkOverdue(true)
	now = replacement.DueAt
	lock, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback()
	if _, err = store.lockSchedule(ctx, lock, contractSite, contractContent); err != nil {
		t.Fatal(err)
	}
	if _, err = second.RunSchedule(ctx, contractSite); !errors.Is(err, ErrNotFound) {
		t.Fatalf("worker did not skip the schedule held by another connection: %v", err)
	}
	if err = lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	type result struct {
		outcome PublicationSchedule
		err     error
	}
	arrived := make(chan result, 2)
	start := make(chan struct{})
	for _, worker := range []*Store{store, second} {
		go func() {
			<-start
			outcome, runErr := worker.RunSchedule(ctx, contractSite)
			arrived <- result{outcome, runErr}
		}()
	}
	close(start)
	commits := 0
	var eventID uuid.UUID
	for range 2 {
		got := <-arrived
		if errors.Is(got.err, ErrNotFound) {
			continue
		}
		if got.err != nil || got.outcome.State != "completed" || got.outcome.PublicationGeneration != 1 ||
			got.outcome.PublicationEventID == nil || *got.outcome.PublicationEventID == uuid.Nil {
			t.Fatalf("worker result %+v, %v", got.outcome, got.err)
		}
		eventID = *got.outcome.PublicationEventID
		commits++
	}
	now = replacement.DueAt.Add(24 * time.Hour)
	checkOverdue(false)
	now = replacement.DueAt
	if commits != 1 {
		t.Fatalf("workers committed %d publications", commits)
	}
	item, _, err := store.ResolvePublic(ctx, contractSite, contractHost, request.Path)
	if err != nil || item.Revision != draft.Revision || item.Title != draft.Title {
		t.Fatalf("scheduled publication returned %+v, %v", item, err)
	}
	page, err := store.LookupPublicPage(ctx, contractSite, contractHost, request.Path)
	if err != nil || page.LayoutKey != draft.LayoutKey {
		t.Fatalf("scheduled publication did not pin the first revision layout: %q, %v", page.LayoutKey, err)
	}
	for _, table := range []string{"audit_entries", "outbox"} {
		var count int
		if err = second.db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s count %d, want 1, err %v", table, count, err)
		}
	}
	var committedEventID uuid.UUID
	if err = second.db.QueryRowContext(ctx, "SELECT event_id FROM outbox").Scan(&committedEventID); err != nil || committedEventID != eventID {
		t.Fatalf("outbox event ID %v differs from worker outcome %v, err %v", committedEventID, eventID, err)
	}
	// A later manual publication of the same revision must not replace the
	// historical event associated with the completed schedule.
	manual := request.PublishInput
	manual.ExpectedVersion = latest.Version + 1
	republished, laterEventID, err := second.PublishWithEvent(ctx, manual)
	if err != nil || republished.Generation != 2 || laterEventID == uuid.Nil || laterEventID == eventID {
		t.Fatalf("later publication %+v returned event %v, err %v", republished, laterEventID, err)
	}
	completed, err := second.PublicationSchedule(ctx, contractSite, contractContent)
	if err != nil || completed.State != "completed" || completed.PublicationEventID == nil || *completed.PublicationEventID != eventID {
		t.Fatalf("completed schedule %+v did not resolve historical event %v, err %v", completed, eventID, err)
	}
	duplicateID := uuid.New()
	insertEventCopy := store.bind(`INSERT INTO outbox (event_id,event_name,event_version,site_id,content_id,revision,publication_generation,payload,created_at)
		SELECT ?,event_name,?,site_id,content_id,revision,publication_generation,payload,created_at FROM outbox WHERE event_id=?`)
	if _, err = store.db.ExecContext(ctx, insertEventCopy, store.id(duplicateID), 2, store.id(eventID)); err != nil {
		t.Fatal(err)
	}
	completed, err = second.PublicationSchedule(ctx, contractSite, contractContent)
	if err != nil || completed.PublicationEventID == nil || *completed.PublicationEventID != eventID {
		t.Fatalf("different event version interfered with historical link %+v, err %v", completed, err)
	}
	updateEventVersion := store.bind("UPDATE outbox SET event_version=? WHERE event_id=?")
	if _, err = store.db.ExecContext(ctx, updateEventVersion, 1, store.id(duplicateID)); err != nil {
		t.Fatal(err)
	}
	completed, err = second.PublicationSchedule(ctx, contractSite, contractContent)
	if err != nil || completed.State != "completed" || completed.PublicationEventID != nil {
		t.Fatalf("ambiguous history returned a publication event link %+v, err %v", completed, err)
	}
	for _, id := range []uuid.UUID{eventID, duplicateID} {
		if _, err = store.db.ExecContext(ctx, updateEventVersion, 2, store.id(id)); err != nil {
			t.Fatal(err)
		}
	}
	completed, err = second.PublicationSchedule(ctx, contractSite, contractContent)
	if err != nil || completed.State != "completed" || completed.PublicationEventID != nil {
		t.Fatalf("missing history returned a publication event link %+v, err %v", completed, err)
	}

	request.ExpectedGeneration = replacement.Generation
	request.ExpectedVersion = latest.Version + 2
	request.DueAt = now.Add(time.Minute)
	request.Revision = latest.Revision
	request.Action = "publish"
	if _, err := store.SchedulePublication(ctx, request); !errors.Is(err, ErrConflict) {
		t.Fatalf("explicit launch over live edition: %v", err)
	}
	request.Action = ""
	pending, err := store.SchedulePublication(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if pending.Action != "replace" || pending.ExpectedPublicRevision != draft.Revision || pending.ExpectedPublicationGeneration != republished.Generation {
		t.Fatalf("implicit replacement did not pin the current edition: %+v", pending)
	}
	pendingRead, err := second.PublicationSchedule(ctx, contractSite, contractContent)
	if err != nil || pending.PublicationEventID != nil || pendingRead.State != "pending" || pendingRead.PublicationEventID != nil {
		t.Fatalf("rescheduled publication returned an obsolete event: write %+v, read %+v, err %v", pending, pendingRead, err)
	}
	if err = second.ChangeSiteUserGrant(ctx, contractSite, "schedule-publisher", UserGrant{Role: "editor"}); err != nil {
		t.Fatal(err)
	}
	now = pending.DueAt
	failed, err := store.RunSchedule(ctx, contractSite)
	if err != nil || failed.State != "failed" || failed.FailureReason != "grant_revoked" || failed.PublicationEventID != nil {
		t.Fatalf("revoked grant result %+v, %v", failed, err)
	}
	item, _, err = second.ResolvePublic(ctx, contractSite, contractHost, request.Path)
	if err != nil || item.Generation != republished.Generation || item.Revision != draft.Revision {
		t.Fatalf("revoked publisher changed publication: %+v, %v", item, err)
	}
	stored, err := second.PublicationSchedule(ctx, contractSite, contractContent)
	if err != nil || !reflect.DeepEqual(stored, failed) {
		t.Fatalf("recorded failure %+v differs from worker outcome %+v, %v", stored, failed, err)
	}
	if _, err = second.PublicationSchedule(ctx, uuid.New(), contractContent); !errors.Is(err, ErrNotFound) {
		t.Fatalf("schedule could be retrieved from another site: %v", err)
	}

	other, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType,
		OwnerID: admin, EditorID: admin, Locale: "en", Title: "Route owner", Slug: "taken", Body: json.RawMessage(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite,
		ContentID: other.ContentID, ActorID: admin, ExpectedVersion: other.Version}, HostID: contractHost,
		Revision: other.Revision, Path: "/en/taken", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	originalPath := request.Path
	request.ActorID, request.Path, request.ExpectedGeneration = admin, claimed.Path, failed.Generation
	request.DueAt = now.Add(time.Minute)
	conflict, err := store.SchedulePublication(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	now = conflict.DueAt
	failed, err = second.RunSchedule(ctx, contractSite)
	if err != nil || failed.State != "failed" || failed.FailureReason != "route_conflict" || failed.PublicationEventID != nil {
		t.Fatalf("route conflict result %+v, %v", failed, err)
	}
	item, redirect, err := store.ResolvePublic(ctx, contractSite, contractHost, originalPath)
	if err != nil || redirect || item.ContentID != contractContent || item.Revision != draft.Revision {
		t.Fatalf("failed publish changed the prior canonical route: %+v, redirect %t, err %v", item, redirect, err)
	}
}
