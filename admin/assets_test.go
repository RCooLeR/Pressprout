package admin

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func assertNoCacheHeaders(t *testing.T, label string, h http.Header) {
	t.Helper()
	if h.Get("Cache-Control") != "private, no-store" ||
		h.Get("CDN-Cache-Control") != "no-store" ||
		h.Get("Pragma") != "no-cache" ||
		h.Get("Expires") != "0" ||
		h.Get("ETag") != "" {
		t.Errorf("%s unexpected cache headers: Cache-Control=%q CDN-Cache-Control=%q Pragma=%q Expires=%q ETag=%q",
			label, h.Get("Cache-Control"), h.Get("CDN-Cache-Control"), h.Get("Pragma"), h.Get("Expires"), h.Get("ETag"))
	}
}

func TestHandlerServesEmbeddedAdmin(t *testing.T) {
	for _, tt := range []struct{ path, contentType, marker string }{
		{"/admin/", "text/html", `<script type="module" src="/admin/admin.js"></script>`},
		{"/admin/media", "text/html", `<script type="module" src="/admin/admin.js"></script>`},
		{"/admin/articles/019ac000-0000-7000-8000-000000000001", "text/html", `<div id="pressprout-admin">`},
		{"/admin/tools/404", "text/html", `<div id="pressprout-admin">`},
		{"/admin/admin.js", "text/javascript", "Publishing desk"},
		{"/admin/admin.css", "text/css", ".ps-admin"},
		{"/admin/admin.css", "text/css", "--bs-"},
		{"/admin/admin.css", "text/css", ".ps-article-editor"},
		{"/admin/admin.css", "text/css", ".ps-menus-columns"},
		{"/admin/admin.css", "text/css", ".ps-taxonomy"},
		{"/admin/admin.css.LEGAL.txt", "text/plain", "Bootstrap"},
		{"/admin/social/apple-en.png", "image/png", "\x89PNG"},
		{"/admin/social/apple-pl.png", "image/png", "\x89PNG"},
		{"/admin/social/apple-uk.png", "image/png", "\x89PNG"},
		{"/admin/social/google.png", "image/png", "\x89PNG"},
		{"/admin/social/google-sans-medium.woff2", "font/woff2", "wOF2"},
		{"/admin/social/google-sans-license.txt", "text/plain", "SIL OPEN FONT LICENSE"},
		{"/admin/third-party-licenses.txt", "text/plain", "@tiptap/core@"},
	} {
		response := httptest.NewRecorder()
		Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, tt.path, nil))
		if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Type"), tt.contentType) || !strings.Contains(response.Body.String(), tt.marker) {
			t.Errorf("unexpected embedded response for %s: %d, %s", tt.path, response.Code, response.Header().Get("Content-Type"))
		}
		assertNoCacheHeaders(t, tt.path, response.Header())
	}
	for _, tt := range []struct {
		method, path string
		status       int
	}{
		{http.MethodHead, "/admin/", http.StatusOK},
		{http.MethodPost, "/admin/", http.StatusMethodNotAllowed},
		{http.MethodGet, "/admin/missing.js", http.StatusNotFound},
		{http.MethodGet, "/admin/desk.css", http.StatusNotFound},
		{http.MethodGet, "/admin/editor.css", http.StatusNotFound},
		{http.MethodGet, "/admin/social/missing.png", http.StatusNotFound},
		{http.MethodGet, "/admin/chunks/missing", http.StatusNotFound},
		{http.MethodGet, "/admin/social/unknown", http.StatusNotFound},
		{http.MethodGet, "/admin/articles/new.json", http.StatusNotFound},
		{http.MethodGet, "/admin/a%20b", http.StatusNotFound},
		{http.MethodPost, "/admin/media", http.StatusMethodNotAllowed},
	} {
		response := httptest.NewRecorder()
		Handler().ServeHTTP(response, httptest.NewRequest(tt.method, tt.path, nil))
		if response.Code != tt.status || (tt.method == http.MethodHead && response.Body.Len() != 0) {
			t.Errorf("unexpected response to %s %s: %d", tt.method, tt.path, response.Code)
		}
		assertNoCacheHeaders(t, tt.method+" "+tt.path, response.Header())
	}
}

func TestLazyModulesAreEmbedded(t *testing.T) {
	for _, name := range []string{"workspace", "editorial-assistant", "rich-editor-surface"} {
		t.Run(name, func(t *testing.T) {
			chunks, err := fs.Glob(Assets, "dist/chunks/"+name+"-*.js")
			if err != nil || len(chunks) != 1 {
				t.Fatalf("expected one compiled %s module: %v, %v", name, chunks, err)
			}
			response := httptest.NewRecorder()
			path := "/admin/" + strings.TrimPrefix(chunks[0], "dist/")
			Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
			if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Type"), "text/javascript") ||
				response.Body.Len() == 0 {
				t.Fatalf("%s module returned HTTP %d with %v", name, response.Code, response.Header())
			}
			assertChunkHeaders(t, path, response.Header())
		})
	}
}

func TestDeskEntryNeverCached(t *testing.T) {
	handler := Handler()
	head := httptest.NewRecorder()
	handler.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/admin/admin.js", nil))
	if head.Code != http.StatusOK || head.Header().Get("Content-Length") == "" || head.Body.Len() != 0 {
		t.Fatalf("entry HEAD: status %d, headers %v", head.Code, head.Header())
	}
	assertNoCacheHeaders(t, "HEAD /admin/admin.js", head.Header())
	reload := httptest.NewRequest(http.MethodGet, "/admin/admin.js", nil)
	reload.Header.Set("If-None-Match", `"stale-etag"`)
	fresh := httptest.NewRecorder()
	handler.ServeHTTP(fresh, reload)
	if fresh.Code != http.StatusOK || fresh.Body.Len() == 0 {
		t.Fatalf("entry reload: status %d, bytes %d", fresh.Code, fresh.Body.Len())
	}
	assertNoCacheHeaders(t, "GET /admin/admin.js", fresh.Header())
}

func assertChunkHeaders(t *testing.T, path string, h http.Header) {
	t.Helper()
	if h.Get("Cache-Control") != "public, max-age=31536000, immutable" || h.Get("CDN-Cache-Control") != "" || h.Get("Pragma") != "" || h.Get("Expires") != "" {
		t.Errorf("%s: incorrect chunk headers %v", path, h)
	}
}
func TestDeskCompression(t *testing.T) {
	handler := Handler()
	files, err := fs.Glob(Assets, "dist/chunks/workspace-*.js")
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	for _, name := range []string{files[0], "dist/admin.js", "dist/admin.css"} {
		path := "/admin/" + strings.TrimPrefix(name, "dist/")
		want, err := Assets.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		request := func(method, enc, byteRange string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, path, nil)
			req.Header.Set("Accept-Encoding", enc)
			req.Header.Set("Range", byteRange)
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, req)
			return out
		}
		z := request("GET", "br, gzip", "")
		if z.Header().Get("Content-Encoding") != "gzip" || z.Header().Get("Vary") != "Accept-Encoding" || z.Body.Len() >= len(want) {
			t.Fatal(path, z.Header())
		}
		t.Logf("%s identity %d gzip %d", path, len(want), z.Body.Len())
		if name == files[0] {
			assertChunkHeaders(t, path, z.Header())
		} else {
			assertNoCacheHeaders(t, path, z.Header())
		}
		reader, err := gzip.NewReader(z.Body)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(reader)
		reader.Close()
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("bad representation", path, err)
		}
		head := request("HEAD", "gzip", "")
		if head.Header().Get("Content-Length") != z.Header().Get("Content-Length") || head.Body.Len() != 0 || head.Header().Get("Content-Encoding") != "gzip" {
			t.Fatal(head.Header())
		}
		for _, enc := range []string{"gzip;q=0, *", "gzip;q=0.2,identity;q=0.8", "br"} {
			out := request("GET", enc, "")
			if out.Header().Get("Content-Encoding") != "" || !bytes.Equal(out.Body.Bytes(), want) {
				t.Fatal("wrong encoding", enc)
			}
		}
		partial := request("GET", "gzip", "bytes=0-3")
		if partial.Code != 206 || !bytes.Equal(partial.Body.Bytes(), want[:4]) {
			t.Fatal("invalid range", partial.Code)
		}
		bad := request("GET", "gzip", "bytes=999999999-")
		if bad.Code != 416 {
			t.Fatal(bad.Code)
		}
		assertNoCacheHeaders(t, path, bad.Header())
	}
}
