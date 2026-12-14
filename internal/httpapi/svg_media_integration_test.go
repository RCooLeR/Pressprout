package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// An uploaded SVG is reviewed and approved as its sanitized document; a
// document that cannot be made safe is refused with its reason.
func TestSVGMediaHTTPContract(t *testing.T) {
	ctx := t.Context()
	store := editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	identity := access.New(store)
	password := uuid.NewString()
	_, err := identity.CreateUser(ctx, site, "svg-operator", password, access.Admin, "", true)
	must(err)
	_, err = identity.CreateUser(ctx, site, "svg-editor", password, access.Publisher, "", false)
	must(err)
	signIn := func(name string) string {
		t.Helper()
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return session.Token
	}
	operator, editor := signIn("svg-operator"), signIn("svg-editor")
	dir := t.TempDir()
	origin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: publicOrigin, PrivateFilesDir: dir})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	importFile := func(name, raw string) storage.PrivateFileVersion {
		t.Helper()
		version, err := downloads.Import(ctx, dir, store, site, uuid.Nil, name, "", strings.NewReader(raw))
		must(err)
		return version
	}
	const hostile = `<?xml version="1.0" encoding="UTF-8"?>
<!-- Generator: an editor; author path C:\Users\someone -->
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="1600" height="400" onload="alert(1)">
<script>alert(document.cookie)</script>
<image href="https://tracker.example/pixel.png" width="1" height="1"/>
<a xlink:href="javascript:alert(2)"><text x="20" y="40" font-family="Segoe UI, Arial, sans-serif">Grid backup</text></a>
<rect width="1600" height="400" fill="#174d5b" style="fill:url(https://tracker.example/x)"/>
</svg>`
	drawing := importFile("cover.svg", hostile)
	if drawing.ContentType != content.SVGRendition {
		t.Fatalf("SVG detected as %q", drawing.ContentType)
	}
	unsafe := importFile("laughs.svg", `<?xml version="1.0"?><!DOCTYPE svg [<!ENTITY a "aaaa">]><svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"><text>&a;</text></svg>`)
	versionPath := "/api/v1/media/versions/"
	clean := func(t *testing.T, res []byte) string {
		t.Helper()
		out := string(res)
		for _, gone := range []string{"script", "onload", "alert", "tracker.example", "javascript", "someone", "Generator"} {
			if strings.Contains(out, gone) {
				t.Fatalf("%q reached a served SVG:\n%s", gone, out)
			}
		}
		if !strings.Contains(out, ">Grid backup</text>") || !strings.Contains(out, `font-family="Segoe UI, Arial, sans-serif"`) {
			t.Fatalf("served SVG lost its drawing:\n%s", out)
		}
		return out
	}
	svgHeaders := func(t *testing.T, h http.Header) {
		t.Helper()
		if h.Get("Content-Type") != content.SVGRendition || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Content-Security-Policy") != downloads.SVGContentSecurityPolicy {
			t.Fatalf("SVG served without its locked-down headers: %v", h)
		}
	}

	// The operator reviews exactly what approval would publish, at preview size.
	preview := request(http.MethodGet, versionPath+drawing.ID.String()+"/preview", operator, "", nil, 200)
	svgHeaders(t, preview.Header())
	if out := clean(t, preview.Body.Bytes()); !strings.HasPrefix(out, `<svg xmlns="http://www.w3.org/2000/svg" width="480" height="120" viewBox="0 0 1600 400"`) {
		t.Fatalf("preview size:\n%s", out)
	}
	request(http.MethodGet, versionPath+drawing.ID.String()+"/preview", editor, "", nil, 403)
	rejected := request(http.MethodGet, versionPath+unsafe.ID.String()+"/preview", operator, "", nil, 422)
	var problem struct{ Type, Title string }
	must(json.Unmarshal(rejected.Body.Bytes(), &problem))
	if problem.Type != "urn:pressprout:problem:svg-rejected" || !strings.Contains(problem.Title, "document type or entities") {
		t.Fatalf("unsafe SVG preview problem %+v", problem)
	}

	// Approval stores the sanitized document beside the untouched original.
	request(http.MethodPut, versionPath+drawing.ID.String()+"/featured-rendition", editor, "", map[string]bool{"enabled": true}, 403)
	request(http.MethodPut, versionPath+drawing.ID.String()+"/featured-rendition", operator, "", map[string]bool{"enabled": true}, 200)
	request(http.MethodPut, versionPath+drawing.ID.String()+"/inline-rendition", operator, "", map[string]bool{"enabled": true}, 200)
	for _, placement := range []string{"featured", "inline"} {
		res := request(http.MethodPut, versionPath+unsafe.ID.String()+"/"+placement+"-rendition", operator, "", map[string]bool{"enabled": true}, 422)
		must(json.Unmarshal(res.Body.Bytes(), &problem))
		if problem.Type != "urn:pressprout:problem:svg-rejected" {
			t.Fatalf("%s approval of an unsafe SVG: %+v", placement, problem)
		}
	}
	original, err := os.ReadFile(filepath.Join(dir, drawing.Checksum))
	must(err)
	if string(original) != hostile {
		t.Fatal("approval changed the private original")
	}
	versions, err := store.MediaVersions(ctx, site, uuid.Nil, uuid.Nil, 100)
	must(err)
	for _, v := range versions {
		if v.ID == drawing.ID && (!v.FeaturedRendition || !v.InlineRendition) || v.ID == unsafe.ID && (v.FeaturedRendition || v.InlineRendition) {
			t.Fatalf("rendition state %+v", v)
		}
	}

	// Pickers show the approved rendition to editors once the version is shared.
	thumbnail := versionPath + drawing.ID.String() + "/thumbnail"
	request(http.MethodGet, thumbnail, editor, "", nil, 404)
	must(store.SetMediaEditorial(ctx, site, drawing.ID, true))
	for _, token := range []string{operator, editor} {
		res := request(http.MethodGet, thumbnail, token, "", nil, 200)
		svgHeaders(t, res.Header())
		if out := clean(t, res.Body.Bytes()); !strings.HasPrefix(out, `<svg xmlns="http://www.w3.org/2000/svg" width="1280" height="320" viewBox="0 0 1600 400"`) {
			t.Fatalf("thumbnail size:\n%s", out)
		}
	}

	// A social image needs pixels.
	current := request(http.MethodGet, "/api/v1/site/seo", operator, "", nil, 200)
	res := request(http.MethodPut, "/api/v1/site/seo", operator, current.Header().Get("ETag"), map[string]any{"social_image": drawing.ID.String()}, 422)
	must(json.Unmarshal(res.Body.Bytes(), &problem))
	if problem.Type != "urn:pressprout:problem:seo-image-unavailable" {
		t.Fatalf("SVG social image problem %+v", problem)
	}

	request(http.MethodPut, versionPath+drawing.ID.String()+"/inline-rendition", operator, "", map[string]bool{"enabled": false}, 200)
	request(http.MethodPut, versionPath+drawing.ID.String()+"/featured-rendition", operator, "", map[string]bool{"enabled": false}, 200)
	request(http.MethodGet, thumbnail, operator, "", nil, 404)
}
