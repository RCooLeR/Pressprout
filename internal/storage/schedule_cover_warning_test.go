package storage

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// A schedule whose revision has a cover without a prepared public rendition is
// saved with a warning, because the article would publish without its cover.
// The warning is not stored.
func TestScheduleCoverWarningContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := time.Unix(1_800_000_000, 0).UTC()
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin, err := s.CreateSiteUser(ctx, contractSite, "schedule-cover-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "covered", Label: "Covered"}))
	cover := registerEditorialTestMedia(t, ctx, s, contractSite, uuid.Nil, "scheduled cover", "image/jpeg")
	must(s.SetMediaEditorial(ctx, contractSite, cover.ID, true))
	schedule := func(slug string, image *uuid.UUID) PublicationSchedule {
		t.Helper()
		draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: admin, EditorID: admin, Locale: "en", Title: slug, Slug: slug,
			Body: json.RawMessage(`[]`), FeaturedImageVersionID: image, ReferenceScope: &EditorialScope{SiteID: contractSite, Reach: LocaleReach("en")}})
		must(err)
		scheduled, err := s.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: admin, ExpectedVersion: draft.Version},
			HostID:            contractHost, Revision: draft.Revision, Path: "/en/" + slug, Visibility: "public",
		}, DueAt: now.Add(time.Hour), Timezone: "UTC"})
		must(err)
		return scheduled
	}
	unprepared := schedule("unprepared", &cover.ID)
	if !slices.Equal(unprepared.Warnings, []string{ScheduleCoverNotPrepared}) {
		t.Fatalf("an unprepared cover scheduled with warnings %v", unprepared.Warnings)
	}
	stored, err := s.PublicationSchedule(ctx, contractSite, unprepared.ContentID)
	must(err)
	if stored.Warnings != nil {
		t.Fatalf("the warning was stored: %v", stored.Warnings)
	}
	if plain := schedule("plain", nil); plain.Warnings != nil {
		t.Fatalf("an article without a cover warned %v", plain.Warnings)
	}
	must(s.SetFeaturedRendition(ctx, contractSite, cover.ID, &FeaturedRendition{Checksum: strings.Repeat("b", 64), Size: 32, Width: 8, Height: 4, MediaType: "image/jpeg"}))
	if prepared := schedule("prepared", &cover.ID); prepared.Warnings != nil {
		t.Fatalf("a prepared cover warned %v", prepared.Warnings)
	}
}
