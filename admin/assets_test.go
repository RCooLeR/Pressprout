package admin

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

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
				!strings.Contains(response.Header().Get("Cache-Control"), "immutable") || response.Body.Len() == 0 {
				t.Fatalf("%s module returned HTTP %d with %v", name, response.Code, response.Header())
			}
		})
	}
}

func TestDeskEntryRevalidation(t *testing.T) {
	handler := Handler()
	head := httptest.NewRecorder()
	handler.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/admin/admin.js", nil))
	tag := head.Header().Get("ETag")
	if head.Code != http.StatusOK || tag == "" || head.Header().Get("Cache-Control") != "no-cache" ||
		head.Header().Get("Content-Length") == "" || head.Body.Len() != 0 {
		t.Fatalf("entry HEAD: status %d, headers %v", head.Code, head.Header())
	}
	reload := httptest.NewRequest(http.MethodGet, "/admin/admin.js", nil)
	reload.Header.Set("If-None-Match", tag)
	cached := httptest.NewRecorder()
	handler.ServeHTTP(cached, reload)
	if cached.Code != http.StatusNotModified || cached.Body.Len() != 0 {
		t.Fatalf("entry revalidation: status %d, bytes %d", cached.Code, cached.Body.Len())
	}
}
