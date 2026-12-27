package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HugoSmits86/nativewebp"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestRebuildRenditionsCLIContract verifies Bug 45 end-to-end across all three
// engines: existing oversized lossless WebP renditions of photos with transparent
// corners are re-evaluated and converted to compact JPEG renditions (at most 1.5x
// JPEG) while transparent logos stay WebP, old blobs are released for media prune,
// and public image routes immediately serve the updated format.
func TestRebuildRenditionsCLIContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()

	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "rebuild", Key: "post", Label: "Post"}))
	dir := t.TempDir()

	// 1. Build a 640x660 photo with transparent rounded corners.
	photoImg := image.NewNRGBA(image.Rect(0, 0, 640, 660))
	var seed uint32 = 0x13579bdf
	for y := 0; y < 660; y++ {
		for x := 0; x < 640; x++ {
			seed ^= seed << 13
			seed ^= seed >> 17
			seed ^= seed << 5
			r := uint8(120 + 60*math.Sin(float64(x)/31.0+float64(y)/47.0) + float64(int(seed%31)-15))
			g := uint8(115 + 55*math.Cos(float64(x)/37.0-float64(y)/29.0) + float64(int(seed%31)-15))
			b := uint8(125 + 50*math.Sin(float64(x+y)/43.0) + float64(int(seed%31)-15))
			a := uint8(255)
			const cr = 32
			var dx, dy int
			if x < cr {
				dx = cr - 1 - x
			} else if x >= 640-cr {
				dx = x - (640 - cr)
			}
			if y < cr {
				dy = cr - 1 - y
			} else if y >= 660-cr {
				dy = y - (660 - cr)
			}
			if dx > 0 && dy > 0 && dx*dx+dy*dy > cr*cr {
				a = 0
			}
			photoImg.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: a})
		}
	}
	var photoPNG bytes.Buffer
	must(png.Encode(&photoPNG, photoImg))
	photoVer, err := downloads.Import(ctx, dir, store, site, uuid.Nil, "rounded-photo.png", "", bytes.NewReader(photoPNG.Bytes()))
	must(err)

	// Measure baseline JPEG size of the photo.
	var baselineJPG bytes.Buffer
	must(jpeg.Encode(&baselineJPG, photoImg, &jpeg.Options{Quality: 82}))

	// 2. Build a transparent flat logo.
	logoImg := image.NewNRGBA(image.Rect(0, 0, 400, 160))
	for y := 30; y < 130; y++ {
		for x := 60; x < 340; x++ {
			logoImg.SetNRGBA(x, y, color.NRGBA{R: 15, G: 105, B: 210, A: 255})
		}
	}
	var logoPNG bytes.Buffer
	must(png.Encode(&logoPNG, logoImg))
	logoVer, err := downloads.Import(ctx, dir, store, site, uuid.Nil, "brand-logo.png", "", bytes.NewReader(logoPNG.Bytes()))
	must(err)

	// Simulate pre-fix state: store bloated lossless WebP renditions for photoVer
	// in both public_featured_media and public_inline_media, and normal WebP for logoVer.
	var bloatedWebP bytes.Buffer
	must(nativewebp.Encode(&bloatedWebP, photoImg, nil))
	bloatedSum := sha256.Sum256(bloatedWebP.Bytes())
	bloatedHex := hex.EncodeToString(bloatedSum[:])
	must(os.WriteFile(filepath.Join(dir, bloatedHex), bloatedWebP.Bytes(), 0o600))
	bloatedRend := storage.FeaturedRendition{
		Checksum: bloatedHex, Size: int64(bloatedWebP.Len()), Width: 640, Height: 660, MediaType: content.WebPRendition,
	}
	must(store.SetFeaturedRendition(ctx, site, photoVer.ID, &bloatedRend))
	must(store.SetInlineRendition(ctx, site, photoVer.ID, &bloatedRend))
	must(downloads.PrepareFeaturedImage(ctx, dir, store, site, logoVer.ID))

	// Publish an article using photoVer as cover & inline image, and another using logoVer as cover.
	body, err := json.Marshal(map[string]any{
		"format": "pressprout.blocks", "version": 1,
		"blocks": []map[string]any{{
			"id": uuid.NewString(), "type": "core.image", "version": 1,
			"attrs": map[string]any{"version_id": photoVer.ID.String(), "alt": "Photo", "caption": ""},
		}},
	})
	must(err)
	photoPost, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en",
		Title: "Photo Post", Slug: "photo-post", Body: body, FeaturedImageVersionID: &photoVer.ID, CanSelectPrivateMedia: true,
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: photoPost.ContentID, ActorID: actor, ExpectedVersion: photoPost.Version},
		HostID:            host, Revision: photoPost.Revision, Path: "/en/photo-post", Visibility: "public",
	})
	must(err)

	logoPost, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en",
		Title: "Logo Post", Slug: "logo-post", Body: []byte(`[]`), FeaturedImageVersionID: &logoVer.ID, CanSelectPrivateMedia: true,
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: logoPost.ContentID, ActorID: actor, ExpectedVersion: logoPost.Version},
		HostID:            host, Revision: logoPost.Revision, Path: "/en/logo-post", Visibility: "public",
	})
	must(err)

	// Write DSN file for CLI invocation.
	dsnFile := filepath.Join(t.TempDir(), "db.dsn")
	must(os.WriteFile(dsnFile, []byte(dsn), 0o600))

	runCLIResult := func(extra ...string) (downloads.RebuildRenditionsReport, error) {
		t.Helper()
		var out bytes.Buffer
		args := append([]string{
			"pressprout",
			"--engine", string(engine),
			"--dsn-file", dsnFile,
			"media", "rebuild-renditions",
			"--private-files-dir", dir,
			"--site-id", site.String(),
		}, extra...)
		runErr := Run(ctx, args, &out)
		var rep struct {
			downloads.RebuildRenditionsReport
			Complete bool `json:"complete"`
		}
		must(json.Unmarshal(out.Bytes(), &rep))
		if rep.Complete != (runErr == nil) {
			t.Fatalf("CLI %v reports complete=%v with error %v", args, rep.Complete, runErr)
		}
		return rep.RebuildRenditionsReport, runErr
	}
	runCLI := func(extra ...string) downloads.RebuildRenditionsReport {
		t.Helper()
		rep, err := runCLIResult(extra...)
		must(err)
		return rep
	}

	// 3. Dry run reports 2 photo renditions (featured + inline) to convert, 1 logo unchanged, without mutating DB.
	dry := runCLI()
	if dry.Applied || dry.Checked != 3 || dry.Updated != 2 || dry.ConvertedToJPEG != 2 || dry.KeptWebP != 1 || dry.SavedBytes <= 0 {
		t.Fatalf("dry-run report = %+v", dry)
	}
	// DB still holds WebP after dry run.
	stillWebP, err := store.PublishedFeaturedRendition(ctx, site, host, photoPost.ContentID, photoVer.ID)
	must(err)
	if stillWebP.MediaType != content.WebPRendition {
		t.Fatalf("dry run modified rendition: %+v", stillWebP)
	}

	// 4. Apply rebuild: photo switches to compact JPEG (<= 1.5x baseline), logo stays WebP.
	applied := runCLI("--apply")
	if !applied.Applied || applied.Checked != 3 || applied.Updated != 2 || applied.ConvertedToJPEG != 2 || applied.KeptWebP != 1 || applied.SavedBytes <= 0 {
		t.Fatalf("applied report = %+v", applied)
	}
	rebuiltCover, err := store.PublishedFeaturedRendition(ctx, site, host, photoPost.ContentID, photoVer.ID)
	must(err)
	rebuiltInline, err := store.PublishedInlineRendition(ctx, site, host, photoPost.ContentID, photoVer.ID)
	must(err)
	if rebuiltCover.MediaType != content.JPEGRendition || rebuiltInline.MediaType != content.JPEGRendition {
		t.Fatalf("rebuilt photo renditions not JPEG: cover=%+v inline=%+v", rebuiltCover, rebuiltInline)
	}
	if rebuiltCover.Size*2 > int64(baselineJPG.Len())*3 {
		t.Fatalf("rebuilt photo cover size %d exceeds 1.5x JPEG baseline %d", rebuiltCover.Size, baselineJPG.Len())
	}
	rebuiltLogo, err := store.PublishedFeaturedRendition(ctx, site, host, logoPost.ContentID, logoVer.ID)
	must(err)
	if rebuiltLogo.MediaType != content.WebPRendition {
		t.Fatalf("rebuilt logo did not stay WebP: %+v", rebuiltLogo)
	}

	// Old bloated WebP blob must be released for media prune.
	states, err := store.PrivateBlobStates(ctx, []string{bloatedHex, rebuiltCover.Checksum})
	must(err)
	if states[bloatedHex].Referenced || states[bloatedHex].ReleasedAt == nil || !states[rebuiltCover.Checksum].Referenced {
		t.Fatalf("unexpected blob states after rebuild: %+v", states)
	}

	// Public handlers now serve JPEG for the photo and WebP for the logo.
	fHandler := downloads.FeaturedHandler(site, host, store, dir)
	recPhoto := httptest.NewRecorder()
	fHandler.ServeHTTP(recPhoto, httptest.NewRequest(http.MethodGet, content.FeaturedImagePath(photoPost.ContentID, photoVer.ID, content.JPEGRendition), nil))
	if recPhoto.Code != http.StatusOK || recPhoto.Header().Get("Content-Type") != content.JPEGRendition {
		t.Fatalf("rebuilt photo HTTP = %d (%q)", recPhoto.Code, recPhoto.Header().Get("Content-Type"))
	}
	// Pages and search engines that still hold the old address are led to the new one.
	address := strings.TrimSuffix(content.FeaturedImagePath(photoPost.ContentID, photoVer.ID, content.WebPRendition), ".webp")
	oldAddress := func(suffix string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		fHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, address+suffix, nil))
		return rec
	}
	for old, now := range map[string]string{".webp": ".jpg", "/small.webp": "/small.jpg"} {
		if rec := oldAddress(old); rec.Code != http.StatusFound || rec.Header().Get("Location") != address+now {
			t.Fatalf("old address %s = %d to %q", old, rec.Code, rec.Header().Get("Location"))
		}
	}
	recLogo := httptest.NewRecorder()
	fHandler.ServeHTTP(recLogo, httptest.NewRequest(http.MethodGet, content.FeaturedImagePath(logoPost.ContentID, logoVer.ID, content.WebPRendition), nil))
	if recLogo.Code != http.StatusOK || recLogo.Header().Get("Content-Type") != content.WebPRendition {
		t.Fatalf("rebuilt logo HTTP = %d (%q)", recLogo.Code, recLogo.Header().Get("Content-Type"))
	}

	// 5. Second run is a clean no-op (only logo remains webp, unchanged).
	again := runCLI("--apply")
	if again.Checked != 1 || again.Updated != 0 || again.Unchanged != 1 || again.KeptWebP != 1 {
		t.Fatalf("second run not idempotent: %+v", again)
	}

	// 6. An unreadable original does not stop the others, and the next run finishes the rest.
	originals := []storage.PrivateFileVersion{photoVer}
	for _, name := range []string{"second-photo.png", "third-photo.png"} {
		photoImg.SetNRGBA(300, 300+len(originals), color.NRGBA{R: uint8(len(originals)), A: 255})
		var raw bytes.Buffer
		must(png.Encode(&raw, photoImg))
		version, err := downloads.Import(ctx, dir, store, site, uuid.Nil, name, "", bytes.NewReader(raw.Bytes()))
		must(err)
		originals = append(originals, version)
	}
	for _, version := range originals {
		must(store.SetFeaturedRendition(ctx, site, version.ID, &bloatedRend))
	}
	broken := filepath.Join(dir, originals[1].Checksum)
	must(os.Rename(broken, broken+".away"))
	partial, err := runCLIResult("--apply")
	if err == nil || len(partial.Failed) != 1 || partial.Failed[0] != originals[1].ID || partial.ConvertedToJPEG != 2 {
		t.Fatalf("run with an unreadable original: %+v %v", partial, err)
	}
	must(os.Rename(broken+".away", broken))
	if rest := runCLI("--apply"); rest.ConvertedToJPEG != 1 || rest.Updated != 1 || len(rest.Failed) != 0 {
		t.Fatalf("the next run did not finish the rest: %+v", rest)
	}

	// 7. A picture withdrawn while it was remade stays withdrawn.
	must(store.SetFeaturedRendition(ctx, site, photoVer.ID, nil))
	if err := store.ReplaceFeaturedRendition(ctx, site, photoVer.ID, rebuiltCover.Checksum, rebuiltCover); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("a withdrawn cover was approved again: %v", err)
	}
	if _, err := store.PublishedFeaturedRendition(ctx, site, host, photoPost.ContentID, photoVer.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("a withdrawn cover is public: %v", err)
	}
	for _, suffix := range []string{".webp", "/small.webp", ".jpg"} {
		if rec := oldAddress(suffix); rec.Code != http.StatusNotFound {
			t.Fatalf("address %s of a withdrawn cover = %d", suffix, rec.Code)
		}
	}

	// 8. A round portrait that an earlier version turned into a JPEG gets its transparency back.
	portrait := image.NewNRGBA(photoImg.Rect)
	for y := range 660 {
		for x := range 640 {
			if dx, dy := 2*x-639, 2*y-659; dx*dx+dy*dy <= 640*640 {
				portrait.SetNRGBA(x, y, photoImg.NRGBAAt(x, y))
			}
		}
	}
	var portraitPNG, portraitJPG bytes.Buffer
	must(png.Encode(&portraitPNG, portrait))
	must(jpeg.Encode(&portraitJPG, portrait, &jpeg.Options{Quality: 82}))
	portraitVer, err := downloads.Import(ctx, dir, store, site, uuid.Nil, "portrait.png", "", bytes.NewReader(portraitPNG.Bytes()))
	must(err)
	flatSum := sha256.Sum256(portraitJPG.Bytes())
	flat := storage.FeaturedRendition{Checksum: hex.EncodeToString(flatSum[:]), Size: int64(portraitJPG.Len()), Width: 640, Height: 660, MediaType: content.JPEGRendition}
	must(os.WriteFile(filepath.Join(dir, flat.Checksum), portraitJPG.Bytes(), 0o600))
	must(store.SetFeaturedRendition(ctx, site, portraitVer.ID, &flat))
	portraitPost, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en",
		Title: "Portrait Post", Slug: "portrait-post", Body: []byte(`[]`), FeaturedImageVersionID: &portraitVer.ID, CanSelectPrivateMedia: true,
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: portraitPost.ContentID, ActorID: actor, ExpectedVersion: portraitPost.Version},
		HostID:            host, Revision: portraitPost.Revision, Path: "/en/portrait-post", Visibility: "public",
	})
	must(err)
	runCLI("--format", "all", "--apply")
	round, err := store.PublishedFeaturedRendition(ctx, site, host, portraitPost.ContentID, portraitVer.ID)
	must(err)
	if round.MediaType != content.WebPRendition || round.Size <= 64<<10 {
		t.Fatalf("portrait after the rebuild: %+v", round)
	}
	rec := httptest.NewRecorder()
	fHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, content.FeaturedImagePath(portraitPost.ContentID, portraitVer.ID, content.JPEGRendition), nil))
	if want := content.FeaturedImagePath(portraitPost.ContentID, portraitVer.ID, content.WebPRendition); rec.Code != http.StatusFound || rec.Header().Get("Location") != want {
		t.Fatalf("former address of the portrait = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
}
