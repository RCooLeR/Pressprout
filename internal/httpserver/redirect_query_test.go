package httpserver

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type queryRedirectReader struct {
	lookupPublicFunc
	pattern func(context.Context, uuid.UUID, uuid.UUID, string) (string, int, error)
}

func (r queryRedirectReader) ResolvePatternRedirect(ctx context.Context, site, host uuid.UUID, path string) (string, int, error) {
	if r.pattern == nil {
		return "", 0, storage.ErrNotFound
	}
	return r.pattern(ctx, site, host, path)
}

func TestArticleRedirectsPreserveQueryString(t *testing.T) {
	const origin = "https://public.example:8443"
	reader := queryRedirectReader{
		lookupPublicFunc: func(_ context.Context, _, _ uuid.UUID, path string) (storage.PublicPage, error) {
			switch path {
			case "/blog", "/blog/":
				return storage.PublicPage{PublishedArticle: storage.PublishedArticle{
					PublishedItem: storage.PublishedItem{Locale: "en", Title: "Blog", Path: "/blog", Revision: 1},
					Body:          []byte(`[]`),
				}}, nil
			case "/old-301", "/old-301/":
				return storage.PublicPage{
					PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{Path: "/blog"}},
					Redirect:         true, RedirectStatus: http.StatusMovedPermanently,
				}, nil
			case "/old-302":
				return storage.PublicPage{
					PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{Path: "/blog"}},
					Redirect:         true, RedirectStatus: http.StatusFound,
				}, nil
			case "/old-307":
				return storage.PublicPage{
					PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{Path: "/blog"}},
					Redirect:         true, RedirectStatus: http.StatusTemporaryRedirect,
				}, nil
			case "/old-308", "/old-308/":
				return storage.PublicPage{
					PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{Path: "/blog"}},
					Redirect:         true, RedirectStatus: http.StatusPermanentRedirect,
				}, nil
			case "/":
				return storage.PublicPage{PublishedArticle: storage.PublishedArticle{
					PublishedItem: storage.PublishedItem{Locale: "en", Title: "Home", Path: "/", Revision: 1},
					Body:          []byte(`[]`),
				}}, nil
			case "/home", "/home/":
				return storage.PublicPage{
					PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{Path: "/"}},
					Redirect:         true, RedirectStatus: http.StatusPermanentRedirect,
				}, nil
			default:
				return storage.PublicPage{}, storage.ErrNotFound
			}
		},
		pattern: func(_ context.Context, _, _ uuid.UUID, path string) (string, int, error) {
			if path == "/legacy/guide" {
				return "/blog", http.StatusMovedPermanently, nil
			}
			return "", 0, storage.ErrNotFound
		},
	}
	handler := newTestPublic(t, uuid.New(), uuid.New(), reader)

	for _, tc := range []struct {
		name     string
		target   string
		wantCode int
		wantLoc  string
	}{
		{"trailing_slash_with_query", "/blog/?utm_source=mail&q=data", http.StatusPermanentRedirect, origin + "/blog?utm_source=mail&q=data"},
		{"trailing_slash_no_query", "/blog/", http.StatusPermanentRedirect, origin + "/blog"},
		{"alias_301_with_query", "/old-301?utm_source=mail&q=data", http.StatusMovedPermanently, origin + "/blog?utm_source=mail&q=data"},
		{"alias_301_trailing_slash_and_query", "/old-301/?utm_source=mail&q=data", http.StatusMovedPermanently, origin + "/blog?utm_source=mail&q=data"},
		{"alias_302_with_query", "/old-302?utm_source=mail", http.StatusFound, origin + "/blog?utm_source=mail"},
		{"alias_307_with_query", "/old-307?ref=1", http.StatusTemporaryRedirect, origin + "/blog?ref=1"},
		{"alias_308_special_chars", "/old-308/?utm_source=mail&q=a+b&x=%2F&k=1%262", http.StatusPermanentRedirect, origin + "/blog?utm_source=mail&q=a+b&x=%2F&k=1%262"},
		{"start_page_alias_with_query", "/home/?utm_source=mail&q=data", http.StatusPermanentRedirect, origin + "/?utm_source=mail&q=data"},
		{"pattern_redirect_with_query", "/legacy/guide?utm_source=mail&q=a+b", http.StatusMovedPermanently, origin + "/blog?utm_source=mail&q=a+b"},
		{"pattern_redirect_no_query", "/legacy/guide", http.StatusMovedPermanently, origin + "/blog"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := publicRequest(handler, http.MethodGet, tc.target, nil)
			if res.Code != tc.wantCode || res.Header().Get("Location") != tc.wantLoc {
				t.Fatalf("GET %s = %d Location=%q, want %d Location=%q", tc.target, res.Code, res.Header().Get("Location"), tc.wantCode, tc.wantLoc)
			}
		})
	}

	// Canonical link in rendered HTML stays query-free even when requested with query parameters.
	res := publicRequest(handler, http.MethodGet, "/blog?utm_source=mail&q=data", nil)
	if res.Code != http.StatusOK {
		t.Fatalf("GET /blog?utm_source=mail&q=data = %d", res.Code)
	}
	if !strings.Contains(res.Body.String(), `<link rel="canonical" href="`+origin+`/blog">`) {
		t.Fatalf("canonical link included query or was missing: %s", res.Body.String())
	}
	homeRes := publicRequest(handler, http.MethodGet, "/?utm_source=mail", nil)
	if homeRes.Code != http.StatusOK || !strings.Contains(homeRes.Body.String(), `<link rel="canonical" href="`+origin+`/">`) {
		t.Fatalf("start page canonical link was wrong: %d %s", homeRes.Code, homeRes.Body.String())
	}
}
