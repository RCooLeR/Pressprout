package storage

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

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
		UserGrant{Role: "publisher", Locale: "en", ObjectID: contractContent}, false)
	if err != nil {
		t.Fatal(err)
	}
	restricted, err := store.CreateSiteUser(ctx, contractSite, "schedule-translator", "fixture-verifier",
		UserGrant{Role: "translator", Locale: "en", ObjectID: contractContent}, false)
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
	// At the predecessor schema the same durable schedule and outbox rows
	// exist without the lookup index. Run only the migrator at that version.
	migrateUpgradeFixture(t, ctx, engine, dsn, 119)
	if err = Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	completed, err := second.PublicationSchedule(ctx, contractSite, contractContent)
	if err != nil || completed.State != "completed" || completed.PublicationEventID == nil || *completed.PublicationEventID != eventID {
		t.Fatalf("upgraded schedule %+v did not resolve historical event %v, err %v", completed, eventID, err)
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
	pending, err := store.SchedulePublication(ctx, request)
	if err != nil {
		t.Fatal(err)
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
	if err != nil || stored != failed {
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
