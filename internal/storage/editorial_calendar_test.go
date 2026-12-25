package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEditorialCalendarDates(t *testing.T) {
	for _, trial := range []struct {
		from, through, zone string
		duration            time.Duration
	}{
		{"2027-03-14", "2027-03-14", "America/New_York", 23 * time.Hour},
		{"2027-11-07", "2027-11-07", "America/New_York", 25 * time.Hour},
		{"2011-12-30", "2011-12-30", "Pacific/Apia", 0},
		{"2027-10-03", "2027-10-03", "Australia/Lord_Howe", 23*time.Hour + 30*time.Minute},
		{"2400-12-30", "2401-01-02", "America/New_York", 96 * time.Hour},
	} {
		spans, err := calendarIntervals(trial.from, trial.through, trial.zone)
		var duration time.Duration
		for _, span := range spans {
			duration += span.until.Sub(span.from)
		}
		if err != nil || duration != trial.duration {
			t.Fatalf("%+v: covered %s, want %s: %v", trial, duration, trial.duration, err)
		}
	}
	for _, trial := range [][3]string{
		{"2027-03-15", "2027-03-14", "America/New_York"},
		{"2027-01-01", "2027-06-01", "UTC"},
		{"2027-01-01", "2027-01-02", "Unknown/Zone"},
		{"2027-01-01", "2027-01-02", "Local"},
	} {
		if _, err := calendarIntervals(trial[0], trial[1], trial[2]); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid selection %v: %v", trial, err)
		}
	}
}

func TestEditorialCalendarContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	store.now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
	site, foreign, host := uuid.New(), uuid.New(), uuid.New()
	setup := func(siteID uuid.UUID) (uuid.UUID, uuid.UUID, uuid.UUID) {
		t.Helper()
		first, err := store.CreateSiteUser(ctx, siteID, "calendar-scheduler", "fixture-verifier", UserGrant{Role: "admin"}, true)
		if err != nil {
			t.Fatal(err)
		}
		second, err := store.CreateSiteUser(ctx, siteID, "calendar-owner", "fixture-verifier", UserGrant{Role: "editor"}, false)
		if err != nil {
			t.Fatal(err)
		}
		typeID := uuid.New()
		if err := store.ProvisionType(ctx, TypeDefinition{SiteID: siteID, TypeID: typeID, Namespace: "calendar", Key: "story", Label: "Story"}); err != nil {
			t.Fatal(err)
		}
		return first, second, typeID
	}
	actor, owner, articleType := setup(site)
	foreignActor, _, foreignType := setup(foreign)
	schedule := func(siteID, typeID, actorID, ownerID uuid.UUID, locale, title, rawDue string, end ...time.Time) PublicationSchedule {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: siteID, TypeID: typeID, OwnerID: ownerID,
			EditorID: ownerID, Locale: locale, Title: title, Body: []byte(`[]`)})
		if err != nil {
			t.Fatal(err)
		}
		due, err := time.Parse(time.RFC3339, rawDue)
		if err != nil {
			t.Fatal(err)
		}
		var endAt *time.Time
		if len(end) > 0 {
			endAt = &end[0]
		}
		result, err := store.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{
			PublicationChange: PublicationChange{SiteID: siteID, ContentID: draft.ContentID, ActorID: actorID, ExpectedVersion: draft.Version},
			HostID:            host, Revision: draft.Revision, Path: "/" + locale + "/" + draft.ContentID.String(), Visibility: "public",
		}, DueAt: due, EndAt: endAt, Timezone: "America/New_York"})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	schedule(site, articleType, actor, actor, "en", "Before", "2027-11-07T03:59:59Z")
	first := schedule(site, articleType, actor, actor, "en", "First", "2027-11-07T05:30:00Z")
	tied := schedule(site, articleType, actor, owner, "en", "Tied", "2027-11-07T05:30:00Z")
	second := schedule(site, articleType, actor, owner, "uk", "Second", "2027-11-07T06:30:00Z")
	schedule(site, articleType, actor, actor, "en", "After", "2027-11-08T05:00:00Z")
	schedule(foreign, foreignType, foreignActor, foreignActor, "en", "Foreign", "2027-11-07T05:30:00Z")
	canceled := schedule(site, articleType, actor, owner, "en", "Canceled", "2027-11-07T06:30:00Z")
	if _, err := store.CancelSchedule(ctx, site, canceled.ContentID, actor, canceled.Generation); err != nil {
		t.Fatal(err)
	}
	q := EditorialCalendarQuery{Scope: EditorialScope{SiteID: site, Reach: EverythingReach()}, From: "2027-11-07", Through: "2027-11-07",
		Timezone: "America/New_York", State: "pending", Limit: 1}
	read := func(query EditorialCalendarQuery, expected int) []EditorialCalendarItem {
		t.Helper()
		items, err := store.EditorialCalendar(ctx, query)
		if err != nil || len(items) != expected {
			t.Fatalf("calendar loaded %d items, want %d: %v", len(items), expected, err)
		}
		return items
	}
	seen := map[uuid.UUID]string{}
	for range 3 {
		item := read(q, 1)[0]
		if _, duplicate := seen[item.ScheduleID]; duplicate {
			t.Fatal("keyset returned a duplicate schedule")
		}
		seen[item.ScheduleID] = item.Title
		q.After = &EditorialCalendarCursor{item.DueAt, item.ScheduleID}
	}
	read(q, 0)
	if seen[first.ID] != "First" || seen[tied.ID] != "Tied" || seen[second.ID] != "Second" {
		t.Fatalf("calendar returned wrong scheduled revisions: %+v", seen)
	}
	q.After, q.Limit, q.Scope.Locale, q.OwnerID = nil, 10, "en", owner
	if item := read(q, 1)[0]; item.ScheduleID != tied.ID {
		t.Fatal("owner filter used the scheduling actor or ignored locale")
	}
	q.OwnerID, q.Scope.ContentID = uuid.Nil, second.ContentID
	read(q, 0)
	q.Scope.Locale = ""
	if item := read(q, 1)[0]; item.ScheduleID != second.ID {
		t.Fatal("article scope was not applied")
	}
	q.Scope.ContentID, q.State = uuid.Nil, "canceled"
	if item := read(q, 1)[0]; item.ScheduleID != canceled.ID {
		t.Fatal("state filter did not isolate canceled schedule")
	}

	end := time.Date(2027, 2, 7, 12, 0, 0, 0, time.UTC)
	window := schedule(site, articleType, actor, owner, "en", "Weekend", "2027-02-06T12:00:00Z", end)
	q = EditorialCalendarQuery{Scope: EditorialScope{SiteID: site, Reach: EverythingReach()}, From: "2027-02-06", Through: "2027-02-07",
		Timezone: "UTC", State: "pending", Limit: 1}
	launch := read(q, 1)[0]
	if launch.ScheduleID != window.ID || launch.Projected || launch.Action != "publish" {
		t.Fatal("missing weekend launch")
	}
	q.After = &EditorialCalendarCursor{launch.DueAt, launch.ScheduleID}
	if item := read(q, 1)[0]; !item.Projected || item.ScheduleID != window.ID || !item.DueAt.Equal(end) {
		t.Fatal("missing projection across page boundary")
	}
	q.From, q.After, q.Limit = q.Through, nil, 10
	if item := read(q, 1)[0]; !item.Projected || item.Action != "withdraw" {
		t.Fatal("missing conditional withdrawal on Sunday")
	}
	store.now = func() time.Time { return launch.DueAt }
	if _, err := store.RunSchedule(ctx, site); err != nil {
		t.Fatal(err)
	}
	if item := read(q, 1)[0]; item.Projected || item.Action != "withdraw" || !item.DueAt.Equal(end) {
		t.Fatal("conditional withdrawal was not replaced")
	}
}
