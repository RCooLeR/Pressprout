package downloads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/svgsanitize"
)

func TestDetectContentTypeRecognizesSVGDocuments(t *testing.T) {
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	editorHeader := "<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<!-- Generator: an editor " + strings.Repeat("x", 600) + " -->\n" +
		"<!DOCTYPE svg PUBLIC \"-//W3C//DTD SVG 1.1//EN\" \"http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd\">\n<svg xmlns=\"http://www.w3.org/2000/svg\"/>"
	for name, tc := range map[string]struct {
		data, want string
	}{
		"bare root":          {`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/>`, svgsanitize.MediaType},
		"comment first":      {`<!-- drawn by hand --><svg/>`, svgsanitize.MediaType},
		"editor header":      {editorHeader, svgsanitize.MediaType},
		"byte order mark":    {"\xef\xbb\xbf<svg>", svgsanitize.MediaType},
		"html with svg":      {`<html><body><svg/></body></html>`, "text/html; charset=utf-8"},
		"other xml":          {`<?xml version="1.0"?><feed/>`, "text/xml; charset=utf-8"},
		"plain text":         {"svg is a format", "text/plain; charset=utf-8"},
		"utf-16 svg":         {"\xff\xfe<\x00s\x00v\x00g\x00>\x00", "text/plain; charset=utf-16le"},
		"png with svg bytes": {raster.String() + "<svg>", "image/png"},
	} {
		got, err := readBlob(t.Context(), &bytes.Buffer{}, strings.NewReader(tc.data), MaxFileBytes)
		if err != nil || got.ContentType != tc.want {
			t.Errorf("%s: detected %q (%v), want %q", name, got.ContentType, err, tc.want)
		}
	}
}

func svgRenditionSource(t *testing.T, body string) (string, storage.FeaturedRendition) {
	t.Helper()
	dir := t.TempDir()
	digest := sha256.Sum256([]byte(body))
	source := storage.FeaturedRendition{Checksum: hex.EncodeToString(digest[:]), Size: int64(len(body)), Width: 1080, Height: 384, MediaType: content.SVGRendition}
	if err := os.WriteFile(filepath.Join(dir, source.Checksum), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, source
}

// Each public rendition URL has exactly one representation, and an SVG one is
// served inert even when a reader opens it directly.
func TestArticleImageHandlerServesSVGRenditionsInert(t *testing.T) {
	const body = `<svg xmlns="http://www.w3.org/2000/svg" width="1080" height="384" viewBox="0 0 1080 384"><text>Diagram</text></svg>`
	svgDir, svg := svgRenditionSource(t, body)
	jpegDir, jpeg := variantHTTPSource(t)
	site, host, article, version := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	serve := func(dir string, rendition storage.FeaturedRendition, path string) *httptest.ResponseRecorder {
		t.Helper()
		handler := articleImageHandlerUsing(site, host, dir, content.InlineImagePrefix, func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) (storage.FeaturedRendition, error) {
			return rendition, nil
		}, variantTestCache())
		return variantRequest(handler, http.MethodGet, path, "", "")
	}
	svgPath := content.InlineImagePath(article, version, content.SVGRendition)
	jpegPath := content.InlineImagePath(article, version, content.JPEGRendition)
	res := serve(svgDir, svg, svgPath)
	h := res.Header()
	if res.Code != http.StatusOK || res.Body.String() != body || h.Get("Content-Type") != "image/svg+xml" ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != SVGContentSecurityPolicy ||
		h.Get("ETag") != `"`+svg.Checksum+`"` || h.Get("Cache-Control") != "public, no-cache, must-revalidate" {
		t.Fatalf("SVG rendition response %d %v %q", res.Code, h, res.Body)
	}
	if res := serve(svgDir, svg, jpegPath); res.Code != http.StatusNotFound || strings.Contains(res.Header().Get("Cache-Control"), "public") {
		t.Fatalf("SVG rendition answered its JPEG URL: %d", res.Code)
	}
	if res := serve(svgDir, svg, strings.TrimSuffix(jpegPath, ".jpg")+"/small.jpg"); res.Code != http.StatusNotFound {
		t.Fatalf("SVG rendition answered a variant URL: %d", res.Code)
	}
	if res := serve(jpegDir, jpeg, svgPath); res.Code != http.StatusNotFound {
		t.Fatalf("JPEG rendition answered its SVG URL: %d", res.Code)
	}
	if res := serve(jpegDir, jpeg, jpegPath); res.Code != http.StatusOK || res.Header().Get("Content-Type") != "image/jpeg" || res.Header().Get("Content-Security-Policy") != "" {
		t.Fatalf("JPEG rendition response %d %v", res.Code, res.Header())
	}
	for _, path := range []string{strings.TrimSuffix(svgPath, ".svg") + "/small.svg", strings.ToUpper(svgPath), svgPath + ".svg"} {
		if res := serve(svgDir, svg, path); res.Code != http.StatusNotFound {
			t.Fatalf("%s answered %d", path, res.Code)
		}
	}

	// Private deliveries (previews, password editions, pickers) carry the same headers.
	private := httptest.NewRecorder()
	ServePrivateFeaturedRendition(private, httptest.NewRequest(http.MethodGet, "/preview", nil), svgDir, svg)
	if private.Code != http.StatusOK || private.Header().Get("Content-Type") != "image/svg+xml" ||
		private.Header().Get("Content-Security-Policy") != SVGContentSecurityPolicy || private.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("private SVG delivery %d %v", private.Code, private.Header())
	}
}

func TestPrivateSVGPreviewSanitizesWithoutWrites(t *testing.T) {
	const hostile = `<svg xmlns="http://www.w3.org/2000/svg" width="1600" height="400" onload="alert(1)"><script>alert(2)</script><text>Kept</text></svg>`
	dir, source := previewSource(t, []byte(hostile))
	if source.ContentType != svgsanitize.MediaType {
		t.Fatalf("staged as %q", source.ContentType)
	}
	preview, err := PrivateSVGPreview(t.Context(), dir, source)
	if err != nil {
		t.Fatal(err)
	}
	want := `<svg xmlns="http://www.w3.org/2000/svg" width="480" height="120" viewBox="0 0 1600 400"><text>Kept</text></svg>`
	if string(preview) != want {
		t.Fatalf("preview\n%s\nwant\n%s", preview, want)
	}
	if stored, err := os.ReadFile(filepath.Join(dir, source.Checksum)); err != nil || string(stored) != hostile {
		t.Fatal("preview changed the immutable original")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("preview installed a blob or staging file")
	}
	if _, err := PrivateImagePreview(t.Context(), dir, source); !errors.Is(err, ErrFeaturedImageFormat) {
		t.Fatalf("raster preview of an SVG: %v", err)
	}

	unsafeDir, unsafe := previewSource(t, []byte(`<!DOCTYPE svg [<!ENTITY a "b">]><svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`))
	if _, err := PrivateSVGPreview(t.Context(), unsafeDir, unsafe); !errors.Is(err, svgsanitize.ErrRejected) {
		t.Fatalf("unsafe SVG preview: %v", err)
	}
	for name, mutate := range map[string]func(*storage.PrivateFileVersion){
		"raster type":    func(v *storage.PrivateFileVersion) { v.ContentType = "image/png" },
		"too large":      func(v *storage.PrivateFileVersion) { v.Size = svgsanitize.MaxBytes + 1 },
		"wrong size":     func(v *storage.PrivateFileVersion) { v.Size++ },
		"wrong checksum": func(v *storage.PrivateFileVersion) { v.Checksum = strings.Repeat("0", 64) },
	} {
		bad := source
		mutate(&bad)
		if _, err := PrivateSVGPreview(t.Context(), dir, bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	corrupt := []byte(strings.Replace(hostile, "Kept", "Kepu", 1))
	if err := os.WriteFile(filepath.Join(dir, source.Checksum), corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := PrivateSVGPreview(t.Context(), dir, source); !errors.Is(err, ErrBlobCorrupt) {
		t.Fatalf("same-size corruption: %v", err)
	}
	if _, err := PrivateSVGPreview(t.Context(), dir, storage.PrivateFileVersion{Size: svgsanitize.MaxBytes + 1, ContentType: svgsanitize.MediaType}); !errors.Is(err, svgsanitize.ErrTooLarge) {
		t.Fatalf("oversized SVG: %v", err)
	}
	if len(featuredDecodes) != 0 {
		t.Fatal("SVG previews leaked decode admission")
	}
}
