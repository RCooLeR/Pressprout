package storage

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

// A schedule can only name an address that its page could be published at. When
// a garden takes the address after planning, the due schedule fails and the page
// stays a draft, instead of counting as published where nobody can open it.
func TestScheduleGardenAddressContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := time.Unix(1_800_000_000, 0).UTC()
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin, err := s.CreateSiteUser(ctx, contractSite, "schedule-garden-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "planned", Label: "Planned"}))
	mainGarden(t, s, contractSite, contractHost)
	garden := func(key string) {
		t.Helper()
		_, err := s.CreateGarden(ctx, CreateGardenInput{SiteID: contractSite, ActorID: admin, Key: key, Name: key, Address: key, AllTypes: true})
		must(err)
	}
	plan := func(slug, path string) (uuid.UUID, error) {
		t.Helper()
		draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: admin, EditorID: admin,
			Locale: "en", Title: slug, Slug: slug, Body: json.RawMessage(`[]`)})
		must(err)
		_, err = s.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: admin, ExpectedVersion: draft.Version},
			HostID:            contractHost, Revision: draft.Revision, Path: path, Visibility: "public",
		}, DueAt: now.Add(time.Hour), Timezone: "UTC"})
		return draft.ContentID, err
	}
	garden("north")
	for _, path := range []string{"/north", "/north/plan"} {
		_, err := plan("taken", path)
		var address *PathError
		if !errors.As(err, &address) || !errors.Is(err, ErrConflict) {
			t.Fatalf("schedule at %s: %v", path, err)
		}
	}
	late, err := plan("late", "/south/plan")
	must(err)
	garden("south")
	now = now.Add(2 * time.Hour)
	result, err := s.RunSchedule(ctx, contractSite)
	must(err)
	status, err := s.ContentStatus(ctx, contractSite, late)
	must(err)
	if result.State != "failed" || result.FailureReason != "route_conflict" || status.PublishedRevision != nil {
		t.Fatalf("schedule at an address taken later: %+v, article %+v", result, status)
	}
}
