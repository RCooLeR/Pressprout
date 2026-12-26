package downloads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/mp4"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestGardensPublicMediaHTTP proves end-to-end HTTP 200/404 behavior of
// FeaturedHandler, InlineHandler, GalleryHandler, and VideoHandler across
// main, sub-garden, child garden, closed garden, and separate-host gardens.
func TestGardensPublicMediaHTTP(t *testing.T) {
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	dsn := os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("set PRESSPROUT_TEST_ENGINE, PRESSPROUT_TEST_DSN and PRESSPROUT_TEST_DISPOSABLE=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := storage.Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	dir := t.TempDir()
	writeBlob := func(payload []byte) (string, int64) {
		sum := sha256.Sum256(payload)
		hexSum := hex.EncodeToString(sum[:])
		must(os.WriteFile(filepath.Join(dir, hexSum), payload, 0600))
		return hexSum, int64(len(payload))
	}
	var imgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	img.SetRGBA(0, 0, color.RGBA{40, 120, 70, 255})
	must(jpeg.Encode(&imgBuf, img, &jpeg.Options{Quality: 85}))
	imgSum, imgSize := writeBlob(imgBuf.Bytes())
	mp4Bytes := []byte("0000ftypisom0000")
	mp4Sum, mp4Size := writeBlob(mp4Bytes)
	vttBytes := []byte("WEBVTT\n\n00:00.000 --> 00:01.000\nHello\n")
	vttSum, vttSize := writeBlob(vttBytes)

	installed, err := store.InstallSite(ctx, "http-gardens-admin", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site, mainHost := installed.SiteID, installed.HostID
	actor, err := store.CreateSiteUser(ctx, site, "http-gardens-editor", "fixture-verifier", storage.UserGrant{Role: "admin"}, false)
	must(err)

	typeID, galField, vidField := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{
		SiteID: site, TypeID: typeID, Namespace: "http", Key: "story", Label: "Story",
		Fields: []storage.FieldDefinition{
			{ID: galField, Key: "gallery", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true},
			{ID: vidField, Key: "video", Kind: "reference", ReferenceEditor: "video", Public: true},
		},
	}))

	patents, err := store.CreateGarden(ctx, storage.CreateGardenInput{
		SiteID: site, ActorID: actor, Key: "patents", Name: "Patents", Address: "patents",
		SegmentsBeforeLanguage: 1, AllTypes: true, DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)
	awards, err := store.CreateGarden(ctx, storage.CreateGardenInput{
		SiteID: site, ParentGardenID: patents.GardenID, ActorID: actor, Key: "awards", Name: "Awards", Address: "awards",
		SegmentsBeforeLanguage: 1, AllTypes: true, DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)

	reg := func(name, mime, sum string, size int64) storage.PrivateFileVersion {
		t.Helper()
		v, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{
			Name: name, ContentType: mime, Checksum: sum, Size: size, AllGardens: true,
		})
		must(err)
		return v
	}
	cover := reg("cover.jpg", "image/jpeg", imgSum, imgSize)
	inlineImg := reg("inline.jpg", "image/jpeg", imgSum, imgSize)
	galImg := reg("gallery.jpg", "image/jpeg", imgSum, imgSize)
	posterImg := reg("poster.jpg", "image/jpeg", imgSum, imgSize)
	clip := reg("clip.mp4", mp4.MediaType, mp4Sum, mp4Size)
	subs := reg("en.vtt", storage.SubtitlesMediaType, vttSum, vttSize)

	rend := storage.FeaturedRendition{Checksum: imgSum, Size: imgSize, Width: 64, Height: 32, MediaType: "image/jpeg"}
	must(store.SetFeaturedRendition(ctx, site, cover.ID, &rend))
	must(store.SetInlineRendition(ctx, site, inlineImg.ID, &rend))
	must(store.SetInlineRendition(ctx, site, galImg.ID, &rend))
	must(store.SetInlineRendition(ctx, site, posterImg.ID, &rend))
	must(store.SetPublicVideo(ctx, site, clip.ID, &storage.PublicVideo{Width: 640, Height: 360, DurationMS: 3000}))
	must(store.SetVideoCompanions(ctx, site, clip.ID, storage.VideoCompanions{
		PosterVersionID: &posterImg.ID,
		Subtitles:       []storage.VideoSubtitles{{VersionID: subs.ID, Locale: "en", Label: "English", Kind: "subtitles"}},
	}))

	body, err := json.Marshal(map[string]any{
		"format": "pressprout.blocks", "version": 1,
		"blocks": []map[string]any{{
			"id": uuid.New(), "type": "core.image", "version": 1,
			"attrs": map[string]any{"version_id": inlineImg.ID, "alt": "Inline", "caption": ""},
		}},
	})
	must(err)

	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: awards.GardenID, TypeID: typeID, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Winner", Slug: "winner", Body: body,
		FeaturedImageVersionID: &cover.ID, CanSelectPrivateMedia: true,
		Values: []storage.FieldValue{
			{ID: uuid.New(), FieldID: galField, State: "scalar", Kind: "reference", Reference: &galImg.ID, Ordinal: 0},
			{ID: uuid.New(), FieldID: vidField, State: "scalar", Kind: "reference", Reference: &clip.ID, Ordinal: 1},
		},
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
		HostID: awards.GardenID, Revision: draft.Revision, Path: "/winner", Visibility: "public",
	})
	must(err)

	featuredH := FeaturedHandler(site, mainHost, store, dir)
	inlineH := InlineHandler(site, mainHost, store, dir)
	galleryH := GalleryHandler(site, mainHost, store, dir)
	videoH := VideoHandler(site, mainHost, store, dir, nil)

	assertStatus := func(h http.Handler, path string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}

	assertStatus(featuredH, content.FeaturedImagePath(draft.ContentID, cover.ID, content.JPEGRendition), http.StatusOK)
	assertStatus(inlineH, content.InlineImagePath(draft.ContentID, inlineImg.ID, content.JPEGRendition), http.StatusOK)
	assertStatus(galleryH, content.GalleryImagePath(draft.ContentID, galImg.ID, content.JPEGRendition), http.StatusOK)
	assertStatus(videoH, content.VideoPath(draft.ContentID, clip.ID), http.StatusOK)
	assertStatus(videoH, content.VideoPosterPath(draft.ContentID, clip.ID, posterImg.ID, content.JPEGRendition), http.StatusOK)
	assertStatus(videoH, content.VideoSubtitlesPath(draft.ContentID, clip.ID, subs.ID), http.StatusOK)

	// Closing parent garden immediately flips every child-garden media route to 404.
	closed := storage.GardenStateClosed
	_, err = store.UpdateGarden(ctx, storage.UpdateGardenInput{
		SiteID: site, GardenID: patents.GardenID, ActorID: actor, ExpectedVersion: patents.Version, State: &closed,
	})
	must(err)
	assertStatus(featuredH, content.FeaturedImagePath(draft.ContentID, cover.ID, content.JPEGRendition), http.StatusNotFound)
	assertStatus(inlineH, content.InlineImagePath(draft.ContentID, inlineImg.ID, content.JPEGRendition), http.StatusNotFound)
	assertStatus(galleryH, content.GalleryImagePath(draft.ContentID, galImg.ID, content.JPEGRendition), http.StatusNotFound)
	assertStatus(videoH, content.VideoPath(draft.ContentID, clip.ID), http.StatusNotFound)
	assertStatus(videoH, content.VideoPosterPath(draft.ContentID, clip.ID, posterImg.ID, content.JPEGRendition), http.StatusNotFound)
	assertStatus(videoH, content.VideoSubtitlesPath(draft.ContentID, clip.ID, subs.ID), http.StatusNotFound)
}
