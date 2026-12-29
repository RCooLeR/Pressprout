package httpserver

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type testPatternRedirectReader struct {
	*cachedReaderFixture
	resolve func(context.Context, uuid.UUID, uuid.UUID, string) (string, int, error)
}

func (f testPatternRedirectReader) ResolvePatternRedirect(ctx context.Context, site, host uuid.UUID, path string) (string, int, error) {
	return f.resolve(ctx, site, host, path)
}

func (f testPatternRedirectReader) PublicHomepages(context.Context, uuid.UUID, uuid.UUID) (string, map[string]string, error) {
	return "en", map[string]string{"en": "/home"}, nil
}

func TestPublicPatternRedirectFallback(t *testing.T) {
	const origin = "https://public.example:8443"
	site, host := uuid.New(), uuid.New()
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	var reads int
	reader := testPatternRedirectReader{cachedReaderFixture: &cachedReaderFixture{lookupErr: storage.ErrNotFound},
		resolve: func(ctx context.Context, s, h uuid.UUID, path string) (string, int, error) {
			reads++
			if s != site || h != host {
				t.Fatal("fallback lookup changed its site or host")
			}
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("fallback lookup has no deadline")
			}
			switch path {
			case "/uk/obsolete/item":
				return "/uk/статті/item", 308, nil
			case "/uk/unavailable":
				return "", 0, errors.New("internal reader details")
			case "/uk/unsafe":
				return "//evil.example", 301, nil
			default:
				return "", 0, storage.ErrNotFound
			}
		}}
	current := func(context.Context) (*rendering.Renderer, error) { return theme, nil }
	// Prefix redirects need no switch: a resolver that offers them is consulted after exact routes.
	opts := PublicPageOptions{}
	live, err := NewPublicWithThemes(site, host, origin, reader, current, opts)
	if err != nil {
		t.Fatal(err)
	}
	cached, err := newCachedPublic(site, host, origin, reader, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
		return theme, nil
	}, PublicCacheOptions{CurrentTheme: current, PublicPageOptions: opts})
	if err != nil {
		t.Fatal(err)
	}
	for _, handler := range []http.Handler{live, cached} {
		for _, test := range []struct {
			method, source, wantLocation string
			status, lookups              int
		}{
			{"GET", "/uk/obsolete/item", origin + "/uk/%D1%81%D1%82%D0%B0%D1%82%D1%82%D1%96/item", 308, 1},
			{"HEAD", "/uk/obsolete/item?campaign=keep", origin + "/uk/%D1%81%D1%82%D0%B0%D1%82%D1%82%D1%96/item?campaign=keep", 308, 1},
			{"GET", "/uk/obsolete/item?pp_asset=private", "", 404, 0},
			{"GET", "/admin/missing", "", 404, 0},
			{"GET", "/", "", 302, 0},
			{"POST", "/uk/obsolete/item", "", 405, 0},
			{"GET", "/uk/no-pattern", "", 404, 1},
			{"GET", "/uk/unavailable", "", 503, 1},
			{"GET", "/uk/unsafe", "", 503, 1},
		} {
			before := reads
			res := publicRequest(handler, test.method, test.source, nil)
			if res.Code != test.status || reads-before != test.lookups {
				t.Fatalf("%s %s: got %d and %d lookup(s), want %d and %d lookup(s)", test.method, test.source,
					res.Code, reads-before, test.status, test.lookups)
			}
			if test.status == 308 && (res.Header().Get("Location") != test.wantLocation ||
				res.Header().Get("Cache-Control") != "private, no-store" || res.Body.Len() != 0) {
				t.Fatalf("redirect lost canonical origin, escaping, or query: %v", res.Header())
			}
		}
	}
}

type testExternalRedirectReader struct {
	*cachedReaderFixture
	resolve func(context.Context, uuid.UUID, uuid.UUID, string) (storage.ResolvedExternalRedirect, error)
}

func (f testExternalRedirectReader) ResolveExternalRedirect(ctx context.Context, site, host uuid.UUID, path string) (storage.ResolvedExternalRedirect, error) {
	return f.resolve(ctx, site, host, path)
}

func TestPublicExternalRedirectFallback(t *testing.T) {
	const origin = "https://public.example:8443"
	site, host := uuid.New(), uuid.New()
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	reader := testExternalRedirectReader{
		cachedReaderFixture: &cachedReaderFixture{lookupErr: storage.ErrNotFound},
		resolve: func(_ context.Context, _, _ uuid.UUID, path string) (storage.ResolvedExternalRedirect, error) {
			switch path {
			case "/old-docs/a/b":
				return storage.ResolvedExternalRedirect{Target: "https://docs.other.example/v2/a/b#intro", Status: 308}, nil
			case "/old-section":
				return storage.ResolvedExternalRedirect{Target: "/en/guide#pricing", Status: 301}, nil
			case "/loop":
				return storage.ResolvedExternalRedirect{Target: "/loop", Status: 301}, nil
			case "/loop-frag":
				return storage.ResolvedExternalRedirect{Target: "/loop-frag#top", Status: 301}, nil
			default:
				return storage.ResolvedExternalRedirect{}, storage.ErrNotFound
			}
		},
	}
	handler, err := NewPublic(site, host, origin, reader, theme)
	if err != nil {
		t.Fatal(err)
	}
	res := publicRequest(handler, http.MethodGet, "/old-docs/a/b?utm=1", nil)
	if res.Code != 308 || res.Header().Get("Location") != "https://docs.other.example/v2/a/b?utm=1#intro" {
		t.Fatalf("external redirect failed: %d loc=%q", res.Code, res.Header().Get("Location"))
	}
	res = publicRequest(handler, http.MethodGet, "/old-section?ref=nav", nil)
	if res.Code != 301 || res.Header().Get("Location") != origin+"/en/guide?ref=nav#pricing" {
		t.Fatalf("fragment redirect failed: %d loc=%q", res.Code, res.Header().Get("Location"))
	}
	res = publicRequest(handler, http.MethodGet, "/loop", nil)
	if res.Code != 503 {
		t.Fatalf("self-redirect should refuse with 503, got %d", res.Code)
	}
	res = publicRequest(handler, http.MethodGet, "/loop-frag", nil)
	if res.Code != 503 {
		t.Fatalf("fragment self-redirect should refuse with 503, got %d", res.Code)
	}
}
