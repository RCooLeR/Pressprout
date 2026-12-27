package app

import (
	"bytes"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Two independent caches must recheck approval before returning either HTML
// or image bytes, including conditional requests against the previous grant.
func TestInlineImagePublicationContract(t *testing.T) {
	ctx, first, _ := restoreDB(t, true)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	second, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"))
	check(err)
	defer second.Close()
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, first, site)
	dir := t.TempDir()
	const origin, route = "https://inline.example.test", "/en/illustrated"
	config := siteConfig{public: origin, privateFiles: dir, themesDir: t.TempDir(), cacheEpoch: "inline-test"}
	instance := func(store *storage.Store, site, host uuid.UUID) http.Handler {
		t.Helper()
		h, err := siteHandler(ctx, site, host, store, config)
		check(err)
		return h
	}
	request := func(h http.Handler, method, path, tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, nil).WithContext(ctx)
		if tag != "" {
			r.Header.Set("If-None-Match", tag)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s = %d, want %d", method, path, w.Code, want)
		}
		return w
	}
	left, right := instance(first, site, host), instance(second, site, host)
	check(first.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "inline", Key: "guide", Label: "Guide"}))
	image := importTestCover(t, ctx, first, dir, site, uuid.Nil, 120, 60)
	check(downloads.PrepareFeaturedImage(ctx, dir, first, site, image.ID))
	body := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"%s","type":"core.image","version":1,"attrs":{"version_id":"%s","alt":"map &ampersand","caption":"<First>"}},
		{"id":"%s","type":"core.paragraph","version":1,"attrs":{"text":"Between images"}},
		{"id":"%s","type":"core.image","version":1,"attrs":{"version_id":"%s","alt":"","caption":"Second detail"}}]}`,
		uuid.New(), image.ID, uuid.New(), uuid.New(), image.ID)
	draft, err := first.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Illustrated", Slug: "illustrated", Body: body, CanSelectPrivateMedia: true})
	check(err)
	publish := func(snap storage.Snapshot) {
		t.Helper()
		_, err := first.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
			SiteID: site, ContentID: snap.ContentID, ActorID: actor, ExpectedVersion: snap.Version,
		}, Revision: snap.Revision, HostID: host, Path: route, Visibility: "public"})
		check(err)
	}
	publish(draft)
	path := content.InlineImagePath(draft.ContentID, image.ID, content.JPEGRendition)
	request(right, "HEAD", path, "", 404)
	before := request(left, "GET", route, "", 200)
	if strings.Contains(before.Body.String(), "Second detail") || !strings.Contains(before.Body.String(), "Between images") {
		t.Fatal("cover approval unexpectedly rendered an inline occurrence or hid a sibling")
	}
	check(downloads.PrepareInlineImage(ctx, dir, first, site, image.ID))
	page := request(left, "GET", route, before.Header().Get("ETag"), 200)
	html := page.Body.String()
	if strings.Count(html, `src="`+path+`"`) != 2 || !strings.Contains(html, `alt="map &amp;ampersand" width="120" height="60"`) ||
		!strings.Contains(html, `<figcaption>&lt;First&gt;</figcaption>`) || !strings.Contains(html, `<figcaption>Second detail</figcaption>`) {
		t.Fatal("approved image occurrences lost captions, alt text or intrinsic sizes")
	}
	pageTag := page.Header().Get("ETag")
	// During staged rollout, a node can serve the same DB without a file
	// mount. Neither its built-in nor its fixed-theme handler can serve JPEGs.
	for _, themeDir := range []string{"", t.TempDir()} {
		withoutFiles := config
		withoutFiles.privateFiles, withoutFiles.themeDir = "", themeDir
		textOnly, err := siteHandler(ctx, site, host, first, withoutFiles)
		check(err)
		request(textOnly, "GET", path, "", 404)
		textPage := request(textOnly, "GET", route, pageTag, 200)
		if strings.Contains(textPage.Body.String(), path) || !strings.Contains(textPage.Body.String(), "Between images") {
			t.Fatal("node without a file backend rendered a broken inline image")
		}
	}
	download := request(right, "GET", path, "", 200)
	imageTag := download.Header().Get("ETag")
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(download.Body.Bytes()))
	check(err)
	if cfg.Width != 120 || cfg.Height != 60 || bytes.Contains(download.Body.Bytes(), []byte(featuredSourceMarker)) || imageTag == "" || pageTag == "" {
		t.Fatal("delivery failed to serve and identify only the sanitized JPEG")
	}
	request(right, "GET", route, pageTag, 304)
	request(left, "HEAD", path, imageTag, 304)
	request(left, "GET", content.FeaturedImagePath(draft.ContentID, image.ID, content.JPEGRendition), "", 404)
	request(left, "GET", content.InlineImagePath(uuid.New(), image.ID, content.JPEGRendition), imageTag, 404)
	request(instance(second, site, uuid.New()), "GET", path, imageTag, 404)
	request(instance(second, uuid.New(), host), "GET", path, imageTag, 404)
	check(second.SetInlineRendition(ctx, site, image.ID, nil))
	for _, h := range []http.Handler{left, right} {
		denied := request(h, "HEAD", path, imageTag, 404)
		if !strings.Contains(denied.Header().Get("Cache-Control"), "no-store") || strings.Contains(request(h, "GET", route, pageTag, 200).Body.String(), path) {
			t.Fatal("revocation left a reusable image response or cached markup")
		}
	}
	check(downloads.PrepareInlineImage(ctx, dir, first, site, image.ID))
	status, err := first.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	updated, err := first.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: status.Version, Title: draft.Title, Slug: draft.Slug, Body: []byte("[]")})
	check(err)
	request(right, "GET", path, imageTag, 304)
	publish(updated)
	request(left, "GET", path, imageTag, 404)
	if strings.Contains(request(right, "GET", route, pageTag, 200).Body.String(), path) {
		t.Fatal("publishing a revision without images retained an older occurrence")
	}
}
