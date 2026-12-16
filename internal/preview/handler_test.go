package preview

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestFeaturedImageUsesPrivatePreviewGrant(t *testing.T) {
	service, fixture := fixtureService(t)
	service.privateFilesDir = t.TempDir()
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 16, 8)), nil); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(jpg.Bytes())
	checksum := hex.EncodeToString(digest[:])
	if err := os.WriteFile(filepath.Join(service.privateFilesDir, checksum), jpg.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	version, sibling := uuid.New(), uuid.New()
	approved := &storage.PreviewFeaturedImage{
		VersionID: version, Rendition: storage.FeaturedRendition{Checksum: checksum, Size: int64(jpg.Len()), MediaType: "image/jpeg"},
	}
	fixture.featured = approved
	session := tokenCodec.EncodeToString(make([]byte, 32))
	contentID := uuid.New()
	link, err := service.Issue(t.Context(), session, Request{ContentID: contentID, Revision: 2})
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(link.URL)
	if err != nil {
		t.Fatal("issued an invalid preview URL")
	}
	imagePath := address.EscapedPath() + "/featured/" + version.String() + ".jpg"
	imageURL := service.origin.String() + imagePath
	handler := service.Handler()
	request := func(method, target string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(method, target, nil))
		return response
	}
	response := request(http.MethodGet, link.URL)
	// Breadcrumbs may link to the public site. Cover images must use the preview path.
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `src="`+imagePath+`"`) ||
		strings.Contains(response.Body.String(), content.FeaturedImagePrefix) || strings.Contains(response.Body.String(), `src="`+service.publicOrigin.String()) {
		t.Fatalf("preview did not render a same-origin cover scoped to the preview: %d", response.Code)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		response := request(method, imageURL)
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/jpeg" ||
			response.Header().Get("Cache-Control") != "private, no-store" || response.Header().Get("Referrer-Policy") != "no-referrer" ||
			response.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" ||
			!strings.Contains(response.Header().Get("Content-Security-Policy"), "img-src 'self'") ||
			response.Header().Get("ETag") != "" || (method == http.MethodHead && response.Body.Len() != 0) ||
			(method == http.MethodGet && !bytes.Equal(response.Body.Bytes(), jpg.Bytes())) {
			t.Fatalf("unexpected preview image %s response: %d %v", method, response.Code, response.Header())
		}
	}
	if fixture.pageReads != 1 {
		t.Fatalf("image reads also loaded the HTML page %d times", fixture.pageReads-1)
	}
	if response := request(http.MethodPost, imageURL); response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("preview accepted a rendition mutation: %d", response.Code)
	}

	for name, target := range map[string]string{
		"other origin":    service.publicOrigin.String() + imagePath,
		"public path":     service.origin.String() + content.FeaturedImagePath(contentID, version, content.JPEGRendition),
		"different token": service.origin.String() + PathPrefix + session + "/featured/" + version.String() + ".jpg",
		"sibling version": link.URL + "/featured/" + sibling.String() + ".jpg",
		"escaped slash":   link.URL + "/featured%2f" + version.String() + ".jpg",
		"extra segment":   imageURL + "/extra",
		"original file":   link.URL + "/featured/" + version.String() + ".png",
		"query":           imageURL + "?",
	} {
		if response := request(http.MethodGet, target); response.Code != http.StatusNotFound {
			t.Errorf("%s returned %d", name, response.Code)
		}
	}
	fixture.featured = nil
	if response := request(http.MethodGet, imageURL); response.Code != http.StatusNotFound {
		t.Fatalf("revoked rendition returned %d", response.Code)
	}
	if response := request(http.MethodGet, link.URL); response.Code != http.StatusOK || strings.Contains(response.Body.String(), imagePath) {
		t.Fatalf("preview still rendered a revoked rendition: %d", response.Code)
	}
	fixture.featured = approved
	fixture.target.User.Locale = "uk"
	if response := request(http.MethodGet, imageURL); response.Code != http.StatusNotFound {
		t.Fatalf("changed grant returned %d", response.Code)
	}
	fixture.target.User.Locale = ""
	role := fixture.target.User.Role
	fixture.target.User.Role = "custom:reviewer"
	if response := request(http.MethodGet, imageURL); response.Code != http.StatusNotFound {
		t.Fatalf("custom role without preview capability returned %d", response.Code)
	}
	fixture.target.User.Role = role
	now := service.now
	service.now = func() time.Time { return link.ExpiresAt }
	if response := request(http.MethodGet, imageURL); response.Code != http.StatusNotFound {
		t.Fatalf("expired preview returned %d", response.Code)
	}
	service.now = now
	if err := service.Revoke(t.Context(), session, contentID, link.ID); err != nil {
		t.Fatal(err)
	}
	if response := request(http.MethodGet, imageURL); response.Code != http.StatusNotFound {
		t.Fatalf("revoked preview returned %d", response.Code)
	}
}

type fieldPreviewFixture struct {
	*previewFixture
	fields content.ThemeFields
}

func (f *fieldPreviewFixture) PreviewPage(ctx context.Context, siteID, hostID uuid.UUID, digest [32]byte, now time.Time) (storage.PreviewPage, error) {
	page, err := f.previewFixture.PreviewPage(ctx, siteID, hostID, digest, now)
	page.Fields = f.fields
	return page, err
}

func TestSignedPreviewRendersScopedRevisionFields(t *testing.T) {
	service, base := fixtureService(t)
	fixture := &fieldPreviewFixture{previewFixture: base, fields: content.ThemeFields{
		"subtitle": {Kind: "text", State: "scalar", Value: "Pinned <subtitle>"},
		"rows": {Kind: "container", State: "container", Value: []content.ThemeRow{{Fields: content.ThemeFields{
			"related": {Kind: "reference", State: "scalar", Value: []content.ArticleLink{{Title: "<Target>", URL: "/two%20words"}}},
		}}}},
	}}
	service.store = fixture
	var err error
	service.builtIn, err = rendering.LoadEntries(map[string]string{"single-resource.html": `<main>{{with index .Content.Fields "subtitle"}}{{.Value}}{{end}}{{with index .Content.Fields "rows"}}{{range .Value}}{{with index .Fields "related"}}{{range .Value}}<a href="{{.URL}}">{{.Title}}</a>{{end}}{{end}}{{end}}{{end}}</main>`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	session := [32]byte{1}
	link, err := service.Issue(context.Background(), tokenCodec.EncodeToString(session[:]), Request{ContentID: uuid.New(), Revision: 3})
	if err != nil {
		t.Fatal(err)
	}
	handler := service.Handler()
	request := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, link.URL, nil))
		return w
	}
	first := request()
	if first.Code != http.StatusOK || strings.TrimSpace(first.Body.String()) != `<main>Pinned &lt;subtitle&gt;<a href="https://public.example.test:8443/two%20words">&lt;Target&gt;</a></main>` ||
		first.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("preview failed to render the escaped pinned field: %d %q", first.Code, first.Body.String())
	}
	// The store evaluates the current policy for every use of the same link.
	fixture.fields = nil
	revoked := request()
	if revoked.Code != http.StatusOK || strings.TrimSpace(revoked.Body.String()) != "<main></main>" {
		t.Fatalf("a subsequent request reused a revoked field: %d %q", revoked.Code, revoked.Body.String())
	}
}

// A pinned SVG cover keeps its format in the preview: the page links the
// .svg asset, which carries the inert SVG policy, and the .jpg name is not it.
func TestPreviewServesSVGCoverInert(t *testing.T) {
	service, fixture := fixtureService(t)
	service.privateFilesDir = t.TempDir()
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="8" viewBox="0 0 16 8"/>`
	digest := sha256.Sum256([]byte(svg))
	checksum := hex.EncodeToString(digest[:])
	if err := os.WriteFile(filepath.Join(service.privateFilesDir, checksum), []byte(svg), 0o600); err != nil {
		t.Fatal(err)
	}
	version := uuid.New()
	fixture.featured = &storage.PreviewFeaturedImage{VersionID: version, Rendition: storage.FeaturedRendition{
		Checksum: checksum, Size: int64(len(svg)), Width: 16, Height: 8, MediaType: content.SVGRendition}}
	session := tokenCodec.EncodeToString(make([]byte, 32))
	link, err := service.Issue(t.Context(), session, Request{ContentID: uuid.New(), Revision: 2})
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(link.URL)
	if err != nil {
		t.Fatal(err)
	}
	imagePath := address.EscapedPath() + "/featured/" + version.String() + ".svg"
	handler := service.Handler()
	request := func(target string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
		return response
	}
	if page := request(link.URL); page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `src="`+imagePath+`"`) {
		t.Fatalf("preview did not link the SVG cover: %d", page.Code)
	}
	response := request(service.origin.String() + imagePath)
	if response.Code != http.StatusOK || response.Body.String() != svg || response.Header().Get("Content-Type") != content.SVGRendition ||
		response.Header().Get("Content-Security-Policy") != downloads.SVGContentSecurityPolicy || response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("preview SVG response %d %v", response.Code, response.Header())
	}
	if response := request(service.origin.String() + strings.TrimSuffix(imagePath, ".svg") + ".jpg"); response.Code != http.StatusNotFound {
		t.Fatalf("SVG cover answered its JPEG name: %d", response.Code)
	}
}
