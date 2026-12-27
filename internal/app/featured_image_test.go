package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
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

const featuredSourceMarker = "private bytes after PNG end"

func importTestCover(t *testing.T, ctx context.Context, store *storage.Store, dir string, site, fileID uuid.UUID, width, height int) storage.PrivateFileVersion {
	t.Helper()
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	pngBytes.WriteString(featuredSourceMarker)
	cover, err := downloads.Import(ctx, dir, store, site, fileID, "private-cover.png", "", &pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	return cover
}

func TestFeaturedImagePublicationContract(t *testing.T) {
	ctx, first, _ := restoreDB(t, true)
	second, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, first, site)
	const origin, route = "https://covers.example.test", "/en/cover-contract"
	dir := t.TempDir()
	config := siteConfig{public: origin, privateFiles: dir, themesDir: t.TempDir(), cacheEpoch: uuid.NewString()}
	handler := func(store *storage.Store, site, host uuid.UUID) http.Handler {
		t.Helper()
		h, err := siteHandler(ctx, site, host, store, config)
		check(err)
		return h
	}
	firstSite, secondSite := handler(first, site, host), handler(second, site, host)
	request := func(h http.Handler, path, tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, origin+path, nil).WithContext(ctx)
		if tag != "" {
			r.Header.Set("If-None-Match", tag)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("GET %s returned %d, want %d", path, w.Code, want)
		}
		return w
	}
	check(first.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "featured", Key: "guide", Label: "Guide"}))
	original := importTestCover(t, ctx, first, dir, site, uuid.Nil, 3200, 800)
	check(downloads.PrepareFeaturedImage(ctx, dir, first, site, original.ID))
	draft, err := first.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Publication cover", Slug: "cover-contract", Body: []byte("[]"), FeaturedImageVersionID: &original.ID})
	check(err)
	imagePath := content.FeaturedImagePath(draft.ContentID, original.ID, content.JPEGRendition)
	request(firstSite, imagePath, "", http.StatusNotFound)
	publish := func(revision, version int64) {
		t.Helper()
		_, err := first.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
			SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: version,
		}, Revision: revision, HostID: host, Path: route, Visibility: "public"})
		check(err)
	}
	publish(draft.Revision, draft.Version)
	image := request(firstSite, imagePath, "", http.StatusOK)
	imageTag := image.Header().Get("ETag")
	jpegSize, err := jpeg.DecodeConfig(bytes.NewReader(image.Body.Bytes()))
	if err != nil || jpegSize.Width != 2560 || jpegSize.Height != 640 || imageTag == "" ||
		image.Header().Get("Content-Type") != "image/jpeg" || bytes.Contains(image.Body.Bytes(), []byte(featuredSourceMarker)) {
		t.Fatalf("public rendition did not return the resized JPEG: %+v, %v", jpegSize, err)
	}
	request(secondSite, imagePath, imageTag, http.StatusNotModified)
	request(firstSite, content.FeaturedImagePath(uuid.New(), original.ID, content.JPEGRendition), imageTag, http.StatusNotFound)
	request(handler(second, site, uuid.New()), imagePath, imageTag, http.StatusNotFound)
	request(handler(second, uuid.New(), host), imagePath, imageTag, http.StatusNotFound)
	assertCoverLinks := func(w *httptest.ResponseRecorder, path string, width, height int) string {
		t.Helper()
		html := w.Body.String()
		image := fmt.Sprintf(`<img src="%s" alt="" width="%d" height="%d"`, path, width, height)
		if !strings.Contains(html, `property="og:image" content="`+origin+path+`"`) || !strings.Contains(html, image) {
			t.Fatalf("public article omitted the featured image URL or its intrinsic dimensions %dx%d", width, height)
		}
		tag := w.Header().Get("ETag")
		if tag == "" {
			t.Fatal("public article has no cache validator")
		}
		return tag
	}
	firstTag := assertCoverLinks(request(firstSite, route, "", http.StatusOK), imagePath, 2560, 640)
	secondTag := assertCoverLinks(request(secondSite, route, "", http.StatusOK), imagePath, 2560, 640)

	check(second.SetFeaturedRendition(ctx, site, original.ID, nil))
	for _, entry := range []struct {
		h http.Handler
		t string
	}{{firstSite, firstTag}, {secondSite, secondTag}} {
		request(entry.h, imagePath, imageTag, http.StatusNotFound)
		revoked := request(entry.h, route, entry.t, http.StatusOK)
		if strings.Contains(revoked.Body.String(), imagePath) || revoked.Header().Get("ETag") == entry.t {
			t.Fatal("approval withdrawal left the featured image in cached HTML")
		}
	}
	check(downloads.PrepareFeaturedImage(ctx, dir, first, site, original.ID))
	assertCoverLinks(request(secondSite, route, "", http.StatusOK), imagePath, 2560, 640)

	replacement := importTestCover(t, ctx, first, dir, site, original.FileID, 20, 10)
	check(downloads.PrepareFeaturedImage(ctx, dir, first, site, replacement.ID))
	status, err := first.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	edit, err := first.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: status.Version, Title: draft.Title, Slug: draft.Slug, Body: draft.Body, FeaturedImageVersionID: &replacement.ID})
	check(err)
	replacementPath := content.FeaturedImagePath(draft.ContentID, replacement.ID, content.JPEGRendition)
	request(secondSite, replacementPath, "", http.StatusNotFound)
	request(secondSite, imagePath, imageTag, http.StatusNotModified)
	assertCoverLinks(request(secondSite, route, "", http.StatusOK), imagePath, 2560, 640)
	publish(edit.Revision, edit.Version)
	request(firstSite, imagePath, imageTag, http.StatusNotFound)
	newImage := request(firstSite, replacementPath, "", http.StatusOK)
	assertCoverLinks(request(secondSite, route, secondTag, http.StatusOK), replacementPath, 20, 10)
	status, err = first.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	check(first.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: status.Version}))
	request(secondSite, replacementPath, newImage.Header().Get("ETag"), http.StatusNotFound)
}
