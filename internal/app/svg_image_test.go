package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/exporter"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// An approved SVG serves as a cover and as a figure in a blocks document: the
// page links the sanitized .svg rendition, social cards fall back to raster
// images, and the file itself is served inert.
func TestSVGImagePublicationContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("SVG publication requires a disposable database")
	}
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	check(err)
	t.Cleanup(func() { store.Close() })
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, store, site)
	dir := t.TempDir()
	const origin, route = "https://svg.example.test", "/en/grid-backup"
	handler, err := siteHandler(ctx, site, host, store, siteConfig{public: origin, privateFiles: dir, themesDir: t.TempDir(), cacheEpoch: uuid.NewString()})
	check(err)
	request := func(path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, origin+path, nil).WithContext(ctx))
		if w.Code != want {
			t.Fatalf("GET %s = %d, want %d", path, w.Code, want)
		}
		return w
	}
	check(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "svg", Key: "post", Label: "Post"}))
	importSVG := func(name, body string) storage.PrivateFileVersion {
		t.Helper()
		version, err := downloads.Import(ctx, dir, store, site, uuid.Nil, name, "", strings.NewReader(body))
		check(err)
		if version.ContentType != content.SVGRendition {
			t.Fatalf("%s detected as %q", name, version.ContentType)
		}
		return version
	}
	cover := importSVG("cover.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="3200" height="800" onload="alert(1)"><script>alert(2)</script>`+
		`<rect width="3200" height="800" fill="#174d5b"/><text x="40" y="80" font-family="Segoe UI, Arial, sans-serif">Cover text</text></svg>`)
	diagram := importSVG("diagram.svg", `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 996 243">`+
		`<image xlink:href="https://tracker.example/p.png" width="1" height="1"/><text x="10" y="20">Diagram text</text></svg>`)
	check(downloads.PrepareFeaturedImage(ctx, dir, store, site, cover.ID))
	check(downloads.PrepareInlineImage(ctx, dir, store, site, diagram.ID))
	body := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"%s","type":"core.image","version":1,"attrs":{"version_id":"%s","alt":"Backup sequence","caption":"How the backup starts"}}]}`, uuid.New(), diagram.ID)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en",
		Title: "Grid backup", Slug: "grid-backup", Body: body, FeaturedImageVersionID: &cover.ID, CanSelectPrivateMedia: true})
	check(err)
	coverPath := content.FeaturedImagePath(draft.ContentID, cover.ID, content.SVGRendition)
	figurePath := content.InlineImagePath(draft.ContentID, diagram.ID, content.SVGRendition)
	// Approval alone publishes nothing.
	request(coverPath, http.StatusNotFound)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
		SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version,
	}, Revision: draft.Revision, HostID: host, Path: route, Visibility: "public"})
	check(err)

	var wxr strings.Builder
	base, err := url.Parse(origin)
	check(err)
	check(exporter.WordPress(ctx, store, &wxr, exporter.WordPressOptions{Origin: *base, Query: storage.WordPressExportQuery{SiteID: site}}))
	if !strings.Contains(wxr.String(), `src="`+origin+figurePath+`"`) || !strings.Contains(wxr.String(), "<wp:attachment_url><![CDATA["+origin+figurePath+"]]>") {
		t.Fatal("export did not retain the public SVG URL and attachment")
	}
	html := request(route, http.StatusOK).Body.String()
	for _, want := range []string{
		`<img src="` + coverPath + `" alt="" width="2560" height="640"`,
		`src="` + figurePath + `"`, `alt="Backup sequence" width="996" height="243"`,
		`"image":"` + origin + coverPath + `"`,
		`<meta name="twitter:card" content="summary">`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(html, "og:image") || strings.Contains(html, ".jpg") || strings.Contains(html, "/small.") {
		t.Errorf("page offers a raster or social copy of an SVG:\n%s", html)
	}

	for path, text := range map[string]string{coverPath: "Cover text", figurePath: "Diagram text"} {
		res := request(path, http.StatusOK)
		h := res.Header()
		if h.Get("Content-Type") != content.SVGRendition || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Content-Security-Policy") != downloads.SVGContentSecurityPolicy || h.Get("ETag") == "" {
			t.Fatalf("%s headers %v", path, h)
		}
		out := res.Body.String()
		if !strings.Contains(out, text) || strings.Contains(out, "alert") || strings.Contains(out, "tracker.example") {
			t.Fatalf("%s served\n%s", path, out)
		}
		// One representation per URL: no JPEG twin and no derived sizes.
		jpeg := strings.TrimSuffix(path, ".svg")
		request(jpeg+".jpg", http.StatusNotFound)
		request(jpeg+"/small.jpg", http.StatusNotFound)
	}
	request(content.FeaturedImagePath(uuid.New(), cover.ID, content.SVGRendition), http.StatusNotFound)
	request(content.InlineImagePath(draft.ContentID, cover.ID, content.SVGRendition), http.StatusNotFound)

	check(store.SetFeaturedRendition(ctx, site, cover.ID, nil))
	request(coverPath, http.StatusNotFound)
	if strings.Contains(request(route, http.StatusOK).Body.String(), coverPath) {
		t.Fatal("withdrawn SVG cover stayed on the page")
	}
}
