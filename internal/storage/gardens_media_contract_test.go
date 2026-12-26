package storage

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/mp4"
	"github.com/RCooLeR/Pressprout/internal/password"
)

// TestGardensPublicMediaContract proves Bug 26 across all three engines:
// public cover, SEO image override, inline image, gallery image, video, video
// poster, and video subtitles of articles published in open sub-gardens and
// child gardens are served through the main host (and for cross-garden cards),
// while closed gardens, children of closed parents, offline/trashed/password-
// protected articles, wrong hosts, and cross-origin separate-host gardens are
// refused with ErrNotFound.
func TestGardensPublicMediaContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	installed, err := store.InstallSite(ctx, "media-gardens-admin", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	actor, err := store.CreateSiteUser(ctx, site, "media-gardens-editor", "fixture-verifier", UserGrant{Role: "admin"}, false)
	must(err)

	mediaTypeID := uuid.New()
	galleryFieldID := uuid.New()
	videoFieldID := uuid.New()
	cardRefFieldID := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: site, TypeID: mediaTypeID, Namespace: "gardens", Key: "showcase", Label: "Showcase",
		Fields: []FieldDefinition{
			{ID: galleryFieldID, Key: "photos", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true},
			{ID: videoFieldID, Key: "clip", Kind: "reference", ReferenceEditor: "video", Public: true},
			{ID: cardRefFieldID, Key: "cards", Kind: "reference", ReferenceEditor: "article", ReferenceList: true, Public: true},
		},
	}))

	// Create top-level garden, nested child garden, and a separate-host garden.
	patents, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: actor,
		Key: "patents", Name: "Patents", Address: "patents",
		SegmentsBeforeLanguage: 1, AllTypes: true,
		DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)
	awards, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ParentGardenID: patents.GardenID, ActorID: actor,
		Key: "awards", Name: "Awards", Address: "awards",
		SegmentsBeforeLanguage: 1, AllTypes: true,
		DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)
	separateHost := uuid.New()
	now := time.Now().UTC().Truncate(time.Microsecond)
	_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO gardens
		(site_id,garden_id,garden_key,name,main_slot,parent_garden_id,address,segments_before_language,state,all_types,version,updated_by,updated_at)
		VALUES (?,?,'standalone','Standalone',NULL,NULL,'',0,?,TRUE,1,?,?)`),
		store.id(site), store.id(separateHost), GardenStateSeparate, store.id(actor), now)
	must(err)

	// Register media fixtures (shared across gardens of this site).
	regShared := func(name, mime string) PrivateFileVersion {
		t.Helper()
		v := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, name, mime)
		_, err := store.db.ExecContext(ctx, store.bind(`UPDATE private_file_versions SET all_gardens=TRUE WHERE site_id=? AND version_id=?`),
			store.id(site), store.id(v.ID))
		must(err)
		return v
	}
	cover := regShared("cover.jpg", "image/jpeg")
	seoImg := regShared("seo.jpg", "image/jpeg")
	inlineImg := regShared("inline.png", "image/png")
	galleryImg := regShared("gallery.jpg", "image/jpeg")
	posterImg := regShared("poster.png", "image/png")
	film := regShared("clip.mp4", mp4.MediaType)
	subs := regShared("en.vtt", SubtitlesMediaType)

	coverRend := FeaturedRendition{Checksum: strings.Repeat("1", 64), Size: 200, Width: 800, Height: 600, MediaType: "image/jpeg"}
	seoRend := FeaturedRendition{Checksum: strings.Repeat("2", 64), Size: 210, Width: 1200, Height: 630, MediaType: "image/jpeg"}
	inlineRend := FeaturedRendition{Checksum: strings.Repeat("3", 64), Size: 220, Width: 640, Height: 480, MediaType: "image/jpeg"}
	galleryRend := FeaturedRendition{Checksum: strings.Repeat("4", 64), Size: 230, Width: 640, Height: 480, MediaType: "image/jpeg"}
	posterRend := FeaturedRendition{Checksum: strings.Repeat("5", 64), Size: 240, Width: 640, Height: 360, MediaType: "image/jpeg"}

	must(store.SetFeaturedRendition(ctx, site, cover.ID, &coverRend))
	must(store.SetFeaturedRendition(ctx, site, seoImg.ID, &seoRend))
	must(store.SetInlineRendition(ctx, site, inlineImg.ID, &inlineRend))
	must(store.SetInlineRendition(ctx, site, galleryImg.ID, &galleryRend))
	must(store.SetInlineRendition(ctx, site, posterImg.ID, &posterRend))
	must(store.SetPublicVideo(ctx, site, film.ID, &PublicVideo{Width: 1280, Height: 720, DurationMS: 12000}))
	must(store.SetVideoCompanions(ctx, site, film.ID, VideoCompanions{
		PosterVersionID: &posterImg.ID,
		Subtitles:       []VideoSubtitles{{VersionID: subs.ID, Locale: "en", Label: "English", Kind: "subtitles"}},
	}))

	makeBody := func() json.RawMessage {
		raw, err := json.Marshal(map[string]any{
			"format":  "pressprout.blocks",
			"version": 1,
			"blocks": []map[string]any{{
				"id": uuid.New(), "type": "core.image", "version": 1,
				"attrs": map[string]any{"version_id": inlineImg.ID, "alt": "Inline", "caption": ""},
			}},
			"seo": map[string]any{"image_version_id": seoImg.ID.String()},
		})
		must(err)
		return raw
	}

	publishIllustrated := func(gardenID uuid.UUID, slug, path, visibility string, cardTarget *uuid.UUID) Snapshot {
		t.Helper()
		vals := []FieldValue{
			{ID: uuid.New(), FieldID: galleryFieldID, State: "scalar", Kind: "reference", Reference: &galleryImg.ID, Ordinal: 0},
			{ID: uuid.New(), FieldID: videoFieldID, State: "scalar", Kind: "reference", Reference: &film.ID, Ordinal: 1},
		}
		if cardTarget != nil {
			vals = append(vals, FieldValue{ID: uuid.New(), FieldID: cardRefFieldID, State: "scalar", Kind: "reference", Reference: cardTarget, Ordinal: 2})
		}
		draft, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID:                 site,
			GardenID:               gardenID,
			TypeID:                 mediaTypeID,
			OwnerID:                actor,
			EditorID:               actor,
			Locale:                 "en",
			Title:                  "Article " + slug,
			Slug:                   slug,
			Body:                   makeBody(),
			FeaturedImageVersionID: &cover.ID,
			CanSelectPrivateMedia:  true,
			Values:                 vals,
		})
		must(err)
		_, err = store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
			HostID:            gardenID,
			Revision:          draft.Revision,
			Path:              path,
			Visibility:        visibility,
		})
		must(err)
		return draft
	}

	patentsArt := publishIllustrated(patents.GardenID, "patent-one", "/patent-one", "public", nil)
	awardsArt := publishIllustrated(awards.GardenID, "award-one", "/award-one", "public", nil)
	mainArt := publishIllustrated(mainHost, "main-home", "/main-home", "public", &patentsArt.ContentID)
	sepArt := publishIllustrated(separateHost, "sep-one", "/sep-one", "public", nil)
	pwArt := publishIllustrated(patents.GardenID, "secret-patent", "/secret-patent", "private", nil)
	verifier, err := password.NewVerifier("garden-secret-password")
	must(err)
	pwStatus, err := store.ContentStatus(ctx, site, pwArt.ContentID)
	must(err)
	must(store.SetArticlePassword(ctx, PublicationChange{SiteID: site, ContentID: pwArt.ContentID, ActorID: actor, ExpectedVersion: pwStatus.Version}, verifier))

	assertAllMedia := func(label string, requestHost, articleID uuid.UUID, wantOK bool) {
		t.Helper()
		check := func(kind string, err error) {
			t.Helper()
			if wantOK && err != nil {
				t.Fatalf("%s (%s): unexpected error %v", label, kind, err)
			}
			if !wantOK && !errors.Is(err, ErrNotFound) {
				t.Fatalf("%s (%s): err = %v, want ErrNotFound", label, kind, err)
			}
		}
		_, err := store.PublishedFeaturedRendition(ctx, site, requestHost, articleID, cover.ID)
		check("cover", err)
		_, err = store.PublishedFeaturedRendition(ctx, site, requestHost, articleID, seoImg.ID)
		check("seo-image", err)
		_, err = store.PublishedInlineRendition(ctx, site, requestHost, articleID, inlineImg.ID)
		check("inline", err)
		_, err = store.PublishedGalleryRendition(ctx, site, requestHost, articleID, galleryImg.ID)
		check("gallery", err)
		_, err = store.PublishedVideo(ctx, site, requestHost, articleID, film.ID)
		check("video", err)
		_, err = store.PublishedVideoPoster(ctx, site, requestHost, articleID, film.ID, posterImg.ID)
		check("video-poster", err)
		_, err = store.PublishedVideoSubtitles(ctx, site, requestHost, articleID, film.ID, subs.ID)
		check("video-subtitles", err)
	}

	// 1. Main, top-level garden, and nested child garden articles all serve through the main host.
	assertAllMedia("main via mainHost", mainHost, mainArt.ContentID, true)
	assertAllMedia("patents via mainHost", mainHost, patentsArt.ContentID, true)
	assertAllMedia("awards child via mainHost", mainHost, awardsArt.ContentID, true)
	assertAllMedia("patents via patents host", patents.GardenID, patentsArt.ContentID, true)

	// Verify cross-garden card on main page resolves the patents article URL while media serves via mainHost.
	_, mainPage, err := store.ReadPublicRender(ctx, site, mainHost, "/main-home")
	must(err)
	if mainPage.Fields["cards"].Value == nil {
		t.Fatalf("main page cross-garden card reference missing: %+v", mainPage.Fields)
	}

	// 2. Password-protected article in an open sub-garden is refused.
	assertAllMedia("password article in patents via mainHost", mainHost, pwArt.ContentID, false)

	// 3. Separate-host garden serves only its own host, never via mainHost or vice versa.
	assertAllMedia("separate via separateHost", separateHost, sepArt.ContentID, true)
	assertAllMedia("separate via mainHost", mainHost, sepArt.ContentID, false)
	assertAllMedia("main via separateHost", separateHost, mainArt.ContentID, false)
	assertAllMedia("patents via separateHost", separateHost, patentsArt.ContentID, false)
	assertAllMedia("random unknown host", uuid.New(), mainArt.ContentID, false)

	// 4. Closing parent garden immediately blocks both parent and child garden media.
	closedState := GardenStateClosed
	openState := GardenStateOpen
	patents, err = store.UpdateGarden(ctx, UpdateGardenInput{
		SiteID: site, GardenID: patents.GardenID, ActorID: actor,
		ExpectedVersion: patents.Version, State: &closedState,
	})
	must(err)
	assertAllMedia("closed patents via mainHost", mainHost, patentsArt.ContentID, false)
	assertAllMedia("closed patents via patents host", patents.GardenID, patentsArt.ContentID, false)
	assertAllMedia("child of closed parent via mainHost", mainHost, awardsArt.ContentID, false)
	assertAllMedia("child of closed parent via awards host", awards.GardenID, awardsArt.ContentID, false)

	// Reopening restores both parent and child garden media.
	patents, err = store.UpdateGarden(ctx, UpdateGardenInput{
		SiteID: site, GardenID: patents.GardenID, ActorID: actor,
		ExpectedVersion: patents.Version, State: &openState,
	})
	must(err)
	assertAllMedia("reopened patents via mainHost", mainHost, patentsArt.ContentID, true)
	assertAllMedia("reopened awards via mainHost", mainHost, awardsArt.ContentID, true)

	// 5. Unpublishing and trashing remove media access in the sub-garden.
	st, err := store.ContentStatus(ctx, site, patentsArt.ContentID)
	must(err)
	must(store.Unpublish(ctx, PublicationChange{SiteID: site, ContentID: patentsArt.ContentID, ActorID: actor, ExpectedVersion: st.Version}))
	assertAllMedia("unpublished patents article via mainHost", mainHost, patentsArt.ContentID, false)

	stChild, err := store.ContentStatus(ctx, site, awardsArt.ContentID)
	must(err)
	_, err = store.Trash(ctx, PublicationChange{SiteID: site, ContentID: awardsArt.ContentID, ActorID: actor, ExpectedVersion: stChild.Version})
	must(err)
	assertAllMedia("trashed child article via mainHost", mainHost, awardsArt.ContentID, false)
}
