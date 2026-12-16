package storage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMediaReplacementVersionContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	clock := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	site := uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin, err := s.CreateSiteUser(ctx, site, "library-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	original := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "harbour.jpg", "image/jpeg")
	_, err = s.SetMediaTexts(ctx, site, original.ID, "en", 0, "Boats in the harbour", "The east pier at dawn.")
	must(err)
	_, err = s.SetMediaTexts(ctx, site, original.ID, "uk", 0, "Човни в гавані", "")
	must(err)
	_, err = s.SetMediaTexts(ctx, site, original.ID, "pl", 0, "", "")
	must(err)
	_, err = s.SetImageDescription(ctx, site, original.ID, 0, "Fishing boats moored at the east pier")
	must(err)
	expires := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err = s.SaveMediaVersionRights(ctx, SaveMediaRightsInput{SiteID: site, VersionID: original.ID, ActorID: admin, Territory: "GLOBAL",
		MediaRightsTerms: MediaRightsTerms{Creator: "Photographer", Credit: "Harbour archive", License: "Editorial", ExpiresAt: &expires}})
	must(err)
	_, err = s.SaveMediaVersionRights(ctx, SaveMediaRightsInput{SiteID: site, VersionID: original.ID, ActorID: admin, Territory: "GLOBAL",
		ExpectedRevision: 1, MediaRightsTerms: MediaRightsTerms{Creator: "Photographer", Credit: "Harbour archive 2", License: "Editorial", ExpiresAt: &expires}})
	must(err)

	clock = clock.Add(time.Minute)
	upload := PrivateFileVersion{FileID: original.FileID, Checksum: strings.Repeat("c", 64), Size: 456, ContentType: "image/jpeg", Name: "harbour-v2.jpg"}
	if _, err := s.RegisterReplacementVersion(ctx, site, admin, PrivateFileVersion{Checksum: upload.Checksum, Size: 1, ContentType: "image/jpeg", Name: "x.jpg"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("new file through replacement: %v", err)
	}
	if _, err := s.RegisterReplacementVersion(ctx, site, admin, PrivateFileVersion{FileID: uuid.New(), Checksum: upload.Checksum, Size: 1, ContentType: "image/jpeg", Name: "x.jpg"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing file: %v", err)
	}
	if _, err := s.RegisterReplacementVersion(ctx, uuid.New(), admin, upload); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other site: %v", err)
	}
	second, err := s.RegisterReplacementVersion(ctx, site, admin, upload)
	must(err)
	if second.FileID != original.FileID || second.ID == original.ID || second.ID == uuid.Nil {
		t.Fatalf("replacement identity: %+v", second)
	}
	texts, err := s.GetMediaTexts(ctx, site, second.ID, "en")
	if err != nil || texts.Alt != "Boats in the harbour" || texts.Caption != "The east pier at dawn." || texts.Revision != 1 {
		t.Fatalf("copied English texts: %+v %v", texts, err)
	}
	if texts, err = s.GetMediaTexts(ctx, site, second.ID, "uk"); err != nil || texts.Alt != "Човни в гавані" || texts.Revision != 1 {
		t.Fatalf("copied Ukrainian texts: %+v %v", texts, err)
	}
	if texts, err = s.GetMediaTexts(ctx, site, second.ID, "pl"); err != nil || texts.Revision != 0 {
		t.Fatalf("empty texts are not copied: %+v %v", texts, err)
	}
	description, err := s.GetImageDescription(ctx, site, second.ID)
	if err != nil || description.Description != "Fishing boats moored at the east pier" || description.Revision != 1 {
		t.Fatalf("copied description: %+v %v", description, err)
	}
	rights, err := s.MediaVersionRights(ctx, site, second.ID, "GLOBAL")
	if err != nil || rights.Credit != "Harbour archive 2" || rights.Revision != 1 || rights.ChangedBy != admin ||
		rights.ExpiresAt == nil || !rights.ExpiresAt.Equal(expires) || !rights.ChangedAt.Equal(clock) {
		t.Fatalf("copied rights: %+v %v", rights, err)
	}
	// The copies stay editable and independent of the previous version.
	if _, err := s.SetMediaTexts(ctx, site, second.ID, "en", 1, "Boats at the east pier", ""); err != nil {
		t.Fatal(err)
	}
	if texts, err = s.GetMediaTexts(ctx, site, original.ID, "en"); err != nil || texts.Alt != "Boats in the harbour" {
		t.Fatalf("previous texts changed: %+v %v", texts, err)
	}

	_, err = s.SaveMediaVersionRights(ctx, SaveMediaRightsInput{SiteID: site, VersionID: second.ID, ActorID: admin, Territory: "GLOBAL",
		ExpectedRevision: 1, MediaRightsTerms: MediaRightsTerms{Creator: "Photographer", Credit: "Newest credit", License: "Editorial"}})
	must(err)

	// The next version copies from the newest one; a non-image skips the description.
	clock = clock.Add(time.Minute)
	third, err := s.RegisterReplacementVersion(ctx, site, admin, PrivateFileVersion{FileID: original.FileID,
		Checksum: strings.Repeat("d", 64), Size: 789, ContentType: "application/pdf", Name: "harbour.pdf"})
	must(err)
	if texts, err = s.GetMediaTexts(ctx, site, third.ID, "en"); err != nil || texts.Alt != "Boats at the east pier" || texts.Caption != "" {
		t.Fatalf("newest texts: %+v %v", texts, err)
	}
	if _, err := s.GetImageDescription(ctx, site, third.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("description on a document: %v", err)
	}
	if rights, err = s.MediaVersionRights(ctx, site, third.ID, "GLOBAL"); err != nil || rights.Revision != 1 || rights.Credit != "Newest credit" {
		t.Fatalf("document rights: %+v %v", rights, err)
	}
}

func TestMediaPickerThumbnailContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	featured := &FeaturedRendition{Checksum: strings.Repeat("e", 64), Size: 90, Width: 640, Height: 480, MediaType: "image/jpeg"}
	inline := &FeaturedRendition{Checksum: strings.Repeat("f", 64), Size: 70, Width: 320, Height: 240, MediaType: "image/jpeg"}
	both := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "both.png", "image/png")
	must(s.SetMediaEditorial(ctx, site, both.ID, true))
	must(s.SetFeaturedRendition(ctx, site, both.ID, featured))
	must(s.SetInlineRendition(ctx, site, both.ID, inline))
	onlyInline := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "inline.jpg", "image/jpeg")
	must(s.SetMediaEditorial(ctx, site, onlyInline.ID, true))
	must(s.SetInlineRendition(ctx, site, onlyInline.ID, inline))
	private := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "private.jpg", "image/jpeg")
	must(s.SetFeaturedRendition(ctx, site, private.ID, featured))
	plain := registerEditorialTestMedia(t, ctx, s, site, uuid.Nil, "plain.jpg", "image/jpeg")
	must(s.SetMediaEditorial(ctx, site, plain.ID, true))

	if got, err := s.MediaPickerThumbnail(ctx, site, both.ID, false); err != nil || got != *featured {
		t.Fatalf("featured first: %+v %v", got, err)
	}
	if got, err := s.MediaPickerThumbnail(ctx, site, onlyInline.ID, false); err != nil || got != *inline {
		t.Fatalf("inline fallback: %+v %v", got, err)
	}
	if _, err := s.MediaPickerThumbnail(ctx, site, private.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unshared version for an editor: %v", err)
	}
	if got, err := s.MediaPickerThumbnail(ctx, site, private.ID, true); err != nil || got != *featured {
		t.Fatalf("unshared version for an operator: %+v %v", got, err)
	}
	if _, err := s.MediaPickerThumbnail(ctx, site, plain.ID, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no approved rendition: %v", err)
	}
	if _, err := s.MediaPickerThumbnail(ctx, uuid.New(), both.ID, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other site: %v", err)
	}
}
