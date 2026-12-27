package app

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestResponsiveImagesHTTPContract(t *testing.T) {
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
	site, host, kind, actor, field := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "responsive", Key: "article", Label: "Responsive", Fields: []storage.FieldDefinition{{ID: field, Key: "photos", Kind: "reference", ReferenceEditor: "image", ReferenceList: true, Public: true}}}))
	withoutClosingSlash(t, store, site)
	dir := t.TempDir()
	original := importTestCover(t, ctx, store, dir, site, uuid.Nil, 1600, 800)
	must(downloads.PrepareFeaturedImage(ctx, dir, store, site, original.ID))
	body := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":"%s","type":"core.image","version":1,"attrs":{"version_id":"%s","alt":"Diagram","caption":""}}]}`, uuid.New(), original.ID)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Responsive", Slug: "responsive", Body: body, FeaturedImageVersionID: &original.ID, CanSelectPrivateMedia: true, Values: []storage.FieldValue{{ID: uuid.New(), FieldID: field, Kind: "reference", State: "scalar", Reference: &original.ID}}})
	must(err)
	publish := func(snap storage.Snapshot) {
		t.Helper()
		_, err := store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: snap.Version}, Revision: snap.Revision, HostID: host, Path: "/en/responsive", Visibility: "public"})
		must(err)
	}
	publish(draft)
	_, err = store.SetSiteSEOSettings(ctx, site, 0, content.SiteSEO{SocialImage: original.ID.String()})
	must(err)
	node := func(host uuid.UUID, files string) http.Handler {
		t.Helper()
		h, err := siteHandler(ctx, site, host, store, siteConfig{public: "https://responsive.example", privateFiles: files, themesDir: t.TempDir(), cacheEpoch: uuid.NewString()})
		must(err)
		return h
	}
	handler := node(host, dir)
	request := func(h http.Handler, path, tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", "https://responsive.example"+path, nil)
		if tag != "" {
			r.Header.Set("If-None-Match", tag)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("GET %s = %d, want %d", path, w.Code, want)
		}
		return w
	}
	featured := strings.TrimSuffix(content.FeaturedImagePath(draft.ContentID, original.ID, content.JPEGRendition), ".jpg") + "/small.jpg"
	inline := strings.TrimSuffix(content.InlineImagePath(draft.ContentID, original.ID, content.JPEGRendition), ".jpg") + "/small.jpg"
	gallery := strings.TrimSuffix(content.GalleryImagePath(draft.ContentID, original.ID, content.JPEGRendition), ".jpg") + "/small.jpg"
	siteImage := strings.TrimSuffix(content.SiteImagePath(original.ID.String()), ".jpg") + "/small.jpg"
	request(handler, inline, "", 404)
	request(handler, gallery, "", 404)
	must(downloads.PrepareInlineImage(ctx, dir, store, site, original.ID))
	tags := make(map[string]string)
	for _, path := range []string{featured, inline, gallery, siteImage} {
		response := request(handler, path, "", 200)
		dimensions, err := jpeg.DecodeConfig(bytes.NewReader(response.Body.Bytes()))
		must(err)
		if dimensions.Width != 320 || dimensions.Height != 160 || bytes.Contains(response.Body.Bytes(), []byte(featuredSourceMarker)) {
			t.Fatal("variant was not derived from the approved pixels")
		}
		tags[path] = response.Header().Get("ETag")
		if tags[path] == "" {
			t.Fatal("missing validator")
		}
		request(handler, path, tags[path], 304)
		request(node(host, ""), path, tags[path], 404)
	}
	request(node(uuid.New(), dir), featured, tags[featured], 404)
	html := request(handler, "/en/responsive", "", 200).Body.String()
	if !strings.Contains(html, "/small.jpg 320w") || !strings.Contains(html, "/medium.jpg 640w") {
		t.Fatal("native page omitted responsive images")
	}
	must(store.SetInlineRendition(ctx, site, original.ID, nil))
	request(handler, inline, tags[inline], 404)
	request(handler, gallery, tags[gallery], 404)
	request(handler, featured, tags[featured], 304)
	must(downloads.PrepareInlineImage(ctx, dir, store, site, original.ID))
	must(store.SetFeaturedRendition(ctx, site, original.ID, nil))
	request(handler, featured, tags[featured], 404)
	request(handler, siteImage, tags[siteImage], 404)
	request(handler, inline, tags[inline], 304)
	must(downloads.PrepareFeaturedImage(ctx, dir, store, site, original.ID))
	// A replacement draft cannot revoke or grant a current-publication placement.
	status, err := store.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	replacement, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor, ExpectedVersion: status.Version, Title: draft.Title, Slug: draft.Slug, Body: []byte("[]"), FeaturedImageVersionID: new(uuid.Nil)})
	must(err)
	request(handler, inline, tags[inline], 304)
	publish(replacement)
	for _, path := range []string{featured, inline, gallery} {
		request(handler, path, tags[path], 404)
	}
	request(handler, siteImage, tags[siteImage], 304)
	seo, err := store.SiteSEOSettings(ctx, site)
	must(err)
	_, err = store.SetSiteSEOSettings(ctx, site, seo.Version, content.SiteSEO{})
	must(err)
	request(handler, siteImage, tags[siteImage], 404)

	// A transparent PNG produces a lossless WebP rendition with .webp responsive variants.
	alphaImg := image.NewNRGBA(image.Rect(0, 0, 2000, 1000))
	for y := 0; y < 1000; y++ {
		for x := 0; x < 1000; x++ {
			alphaImg.SetNRGBA(x, y, color.NRGBA{R: 40, G: 130, B: 210, A: 255})
		}
	}
	var alphaPNG bytes.Buffer
	must(png.Encode(&alphaPNG, alphaImg))
	logo, err := downloads.Import(ctx, dir, store, site, uuid.Nil, "transparent-logo.png", "", &alphaPNG)
	must(err)
	must(downloads.PrepareFeaturedImage(ctx, dir, store, site, logo.ID))
	status, err = store.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	withLogo, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor, ExpectedVersion: status.Version, Title: draft.Title, Slug: draft.Slug, Body: []byte("[]"), FeaturedImageVersionID: &logo.ID})
	must(err)
	publish(withLogo)
	webpApproved := content.FeaturedImagePath(draft.ContentID, logo.ID, content.WebPRendition)
	webpSmall := strings.TrimSuffix(webpApproved, ".webp") + "/small.webp"
	webpXLarge := strings.TrimSuffix(webpApproved, ".webp") + "/xlarge.webp"
	// The address in the other raster format leads to the approved picture.
	former := request(handler, content.FeaturedImagePath(draft.ContentID, logo.ID, content.JPEGRendition), "", 302)
	if former.Header().Get("Location") != webpApproved {
		t.Fatalf("the .jpg address leads to %q, want %q", former.Header().Get("Location"), webpApproved)
	}
	gotWebP := request(handler, webpSmall, "", 200)
	if gotWebP.Header().Get("Content-Type") != content.WebPRendition {
		t.Fatalf("small.webp content-type = %q", gotWebP.Header().Get("Content-Type"))
	}
	decodedWebP, fmtName, err := image.Decode(bytes.NewReader(gotWebP.Body.Bytes()))
	must(err)
	if fmtName != "webp" || decodedWebP.Bounds().Dx() != 320 || decodedWebP.Bounds().Dy() != 160 {
		t.Fatalf("small.webp decoded = %q %v", fmtName, decodedWebP.Bounds())
	}
	if _, _, _, a := decodedWebP.At(300, 80).RGBA(); a != 0 {
		t.Fatalf("small.webp lost transparency: alpha=%d", a)
	}
	gotXL := request(handler, webpXLarge, "", 200)
	if gotXL.Header().Get("X-Pressprout-Image-Width") != "1920" {
		t.Fatalf("xlarge.webp width = %q", gotXL.Header().Get("X-Pressprout-Image-Width"))
	}
}
