package storage

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestUnpreparedPicturesContract lists every picture that visitors would miss:
// the cover, a picture in the text and one in a public gallery. A picture that
// only editors see is not one of them.
func TestUnpreparedPicturesContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := time.Unix(1_800_000_000, 0).UTC()
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin, err := s.CreateSiteUser(ctx, contractSite, "pictures-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	gallery := FieldDefinition{ID: uuid.New(), Key: "gallery", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true, MaxRows: 2}
	hidden := gallery
	hidden.ID, hidden.Key, hidden.Public = uuid.New(), "hidden", false
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "pictures", Label: "Pictures", Fields: []FieldDefinition{gallery, hidden}}))
	register := func(name string) uuid.UUID {
		t.Helper()
		version := registerEditorialTestMedia(t, ctx, s, contractSite, uuid.Nil, name, "image/jpeg")
		must(s.SetMediaEditorial(ctx, contractSite, version.ID, true))
		return version.ID
	}
	cover, inText, inGallery, internal := register("cover"), register("text"), register("gallery"), register("internal")
	value := func(field, version uuid.UUID, ordinal int64) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: field, State: "scalar", Kind: "reference", Reference: &version, Ordinal: ordinal}
	}
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: admin, EditorID: admin, Locale: "en", Title: "Pictures", Slug: "pictures",
		Body: inlineImageBody(inText, inText, inGallery), FeaturedImageVersionID: &cover, Values: []FieldValue{value(gallery.ID, inGallery, 0), value(hidden.ID, internal, 1)},
		ReferenceScope: &EditorialScope{SiteID: contractSite, Reach: LocaleReach("en")}})
	must(err)
	everything := AccessFromGrant(UserGrant{UserID: admin, Role: "admin"})
	list := func(acc Access) []string {
		t.Helper()
		pictures, err := s.UnpreparedPictures(ctx, contractSite, draft.ContentID, draft.Revision, acc)
		must(err)
		var found []string
		for _, picture := range pictures {
			if acc.Site(CapMedia) != picture.CanPrepare {
				t.Fatalf("%+v", picture)
			}
			found = append(found, picture.Placement+":"+picture.Name)
		}
		return found
	}
	warnings := func() []string {
		t.Helper()
		current, err := s.PublicationSchedule(ctx, contractSite, draft.ContentID)
		if err != nil {
			current = PublicationSchedule{}
		}
		scheduled, err := s.SchedulePublication(ctx, ScheduleInput{PublishInput: PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: admin, ExpectedVersion: draft.Version},
			HostID:            contractHost, Revision: draft.Revision, Path: "/en/pictures", Visibility: "public",
		}, DueAt: now.Add(time.Hour), Timezone: "UTC", ExpectedGeneration: current.Generation})
		must(err)
		return scheduled.Warnings
	}
	want := func(got []string, expected ...string) {
		t.Helper()
		if !slices.Equal(got, expected) {
			t.Fatalf("got %v, want %v", got, expected)
		}
	}
	want(list(everything), "cover:cover", "content:gallery", "content:text")
	// Without media rights an account sees the names of shared files only.
	must(s.SetMediaEditorial(ctx, contractSite, inText, false))
	want(list(AccessFromGrant(UserGrant{UserID: admin, Role: "translator"})), "cover:cover", "content:gallery", "content:")
	want(list(everything), "cover:cover", "content:gallery", "content:text")
	want(warnings(), ScheduleCoverNotPrepared, SchedulePicturesNotPrepared)

	rendition := FeaturedRendition{Checksum: strings.Repeat("d", 64), Size: 32, Width: 8, Height: 4, MediaType: "image/jpeg"}
	must(s.SetFeaturedRendition(ctx, contractSite, cover, &rendition))
	want(warnings(), SchedulePicturesNotPrepared)
	must(s.SetInlineRendition(ctx, contractSite, inText, &rendition))
	want(list(everything), "content:gallery")
	must(s.SetInlineRendition(ctx, contractSite, inGallery, &rendition))
	want(list(everything))
	want(warnings())
	if _, err := s.UnpreparedPictures(ctx, contractSite, draft.ContentID, 0, everything); err == nil {
		t.Fatal("read the pictures of no revision")
	}
}
