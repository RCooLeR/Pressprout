package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicSecurityHeaders(t *testing.T) {
	live := NewLiveOptions(LiveOptionsSnapshot{})
	pageReader := lookupPublicFunc(func(_ context.Context, _, _ uuid.UUID, path string) (storage.PublicPage, error) {
		if path == "/hello" {
			return storage.PublicPage{PublishedArticle: storage.PublishedArticle{
				PublishedItem: storage.PublishedItem{Locale: "en", Title: "Hello", Path: "/hello", Revision: 1},
				Body:          []byte(`[]`),
			}}, nil
		}
		return storage.PublicPage{}, storage.ErrNotFound
	})
	theme, err := defaultCurrentTheme()
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewPublicWithThemes(uuid.New(), uuid.New(), "https://public.example:8443", pageReader,
		func(ctx context.Context) (*rendering.Renderer, error) { return theme(ctx) },
		PublicPageOptions{LiveOptions: live})
	if err != nil {
		t.Fatal(err)
	}

	// Default public page gets nosniff, strict-origin-when-cross-origin, SAMEORIGIN, and no CSP.
	res := publicRequest(handler, http.MethodGet, "/hello", nil)
	if res.Code != http.StatusOK {
		t.Fatalf("GET /hello = %d", res.Code)
	}
	if got := res.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if got := res.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Fatalf("Referrer-Policy = %q", got)
	}
	if got := res.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("X-Frame-Options = %q", got)
	}
	if got := res.Header().Get("Content-Security-Policy"); got != "" {
		t.Fatalf("unexpected default Content-Security-Policy = %q", got)
	}

	// Hot-updating LiveOptions with a site CSP emits it alongside SAMEORIGIN.
	live.Update(LiveOptionsSnapshot{PublicContentSecurityPolicy: "default-src 'self'; img-src 'self' https:"})
	res = publicRequest(handler, http.MethodGet, "/hello", nil)
	if got := res.Header().Get("Content-Security-Policy"); got != "default-src 'self'; img-src 'self' https:" {
		t.Fatalf("Content-Security-Policy = %q", got)
	}
	if got := res.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("X-Frame-Options = %q, want SAMEORIGIN", got)
	}

	// A site CSP that specifies frame-ancestors takes precedence without injecting X-Frame-Options.
	live.Update(LiveOptionsSnapshot{PublicContentSecurityPolicy: "default-src 'self'; frame-ancestors https://partner.example"})
	res = publicRequest(handler, http.MethodGet, "/hello", nil)
	if got := res.Header().Get("Content-Security-Policy"); got != "default-src 'self'; frame-ancestors https://partner.example" {
		t.Fatalf("Content-Security-Policy = %q", got)
	}
	if got := res.Header().Get("X-Frame-Options"); got != "" {
		t.Fatalf("X-Frame-Options = %q, want empty when frame-ancestors is configured", got)
	}

	// Middleware preserves stricter route-specific headers (such as password-protected or discussion pages).
	mw := PublicSecurityHeadersMiddleware(live, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://public.example/secret", nil))
	if rec.Header().Get("Referrer-Policy") != "no-referrer" ||
		rec.Header().Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'" ||
		rec.Header().Get("X-Frame-Options") != "" ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("route-specific security headers were overwritten: %v", rec.Header())
	}
}
