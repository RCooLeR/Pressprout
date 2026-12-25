package httpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type lookupPublicFunc func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error)

func (f lookupPublicFunc) LookupPublicPage(ctx context.Context, siteID, hostID uuid.UUID, path string) (storage.PublicPage, error) {
	return f(ctx, siteID, hostID, path)
}

func TestPublicRepresentationAndRevalidation(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	page := storage.PublicPage{
		PublishedArticle: storage.PublishedArticle{
			PublishedItem: storage.PublishedItem{Locale: "uk", Title: "<article>", Path: "/uk/café", Revision: 3},
			Body:          []byte(`[{"type":"paragraph","text":"<script>alert(1)</script>"}]`),
		},
		TypeKey: "article",
	}
	calls := 0
	var failure error
	handler := newTestPublic(t, site, host, lookupPublicFunc(func(_ context.Context, siteID, hostID uuid.UUID, path string) (storage.PublicPage, error) {
		calls++
		if siteID != site || hostID != host || path != "/uk/caf%C3%A9" {
			t.Fatalf("lookup targeted %s, %s, %q", siteID, hostID, path)
		}
		return page, failure
	}))
	get := publicRequest(handler, http.MethodGet, "/uk/caf%C3%A9", nil)
	etag := get.Header().Get("ETag")
	if get.Code != 200 || get.Header().Get("Content-Language") != "uk" || etag == "" ||
		get.Header().Get("Cache-Control") != "no-cache" || get.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("GET status %d, headers %v", get.Code, get.Header())
	}
	body := get.Body.String()
	for _, wanted := range []string{`href="https://public.example:8443/uk/caf%C3%A9"`, "&lt;article&gt;", "&lt;script&gt;"} {
		if !strings.Contains(body, wanted) {
			t.Fatalf("GET body lacks %q", wanted)
		}
	}
	head := publicRequest(handler, http.MethodHead, "/uk/caf%C3%A9", nil)
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("ETag") != etag ||
		head.Header().Get("Content-Length") != strconv.Itoa(get.Body.Len()) {
		t.Fatalf("HEAD status %d, body length %d, headers %v", head.Code, head.Body.Len(), head.Header())
	}
	for _, tags := range [][]string{{etag}, {`"other,tag", W/` + etag}, {`"other"`, etag}, {"*"}} {
		res := publicRequest(handler, http.MethodGet, "/uk/caf%C3%A9", http.Header{"If-None-Match": tags})
		if res.Code != 304 || res.Body.Len() != 0 || res.Header().Get("ETag") != etag {
			t.Fatalf("conditional GET %q returned %d, body length %d, headers %v", tags, res.Code, res.Body.Len(), res.Header())
		}
	}
	conditionalHead := publicRequest(handler, http.MethodHead, "/uk/caf%C3%A9", http.Header{"If-None-Match": {etag}})
	if conditionalHead.Code != 304 || conditionalHead.Body.Len() != 0 {
		t.Fatalf("conditional HEAD status %d, body length %d", conditionalHead.Code, conditionalHead.Body.Len())
	}
	for _, tags := range [][]string{{etag + "bogus"}, {"*, " + etag}, {""}, {`"different"`}} {
		res := publicRequest(handler, http.MethodGet, "/uk/caf%C3%A9", http.Header{"If-None-Match": tags})
		if res.Code != 200 || res.Body.String() != body {
			t.Fatalf("nonmatching validator %q returned %d", tags, res.Code)
		}
	}
	for _, header := range []string{"Authorization", "Cookie"} {
		res := publicRequest(handler, http.MethodGet, "/uk/caf%C3%A9", http.Header{header: {"example"}, "If-None-Match": {etag}})
		if res.Code != 200 || res.Header().Get("Cache-Control") != "private, no-store" || res.Header().Get("ETag") != "" {
			t.Fatalf("%s status %d, headers %v", header, res.Code, res.Header())
		}
	}
	query := publicRequest(handler, http.MethodGet, "/uk/caf%C3%A9?preview=%zz", http.Header{"If-None-Match": {etag}})
	if query.Code != 200 || query.Body.String() != body || query.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("query variant status %d, headers %v", query.Code, query.Header())
	}
	page.Title = "New representation"
	current := publicRequest(handler, http.MethodGet, "/uk/caf%C3%A9", http.Header{"If-None-Match": {etag}})
	if current.Code != 200 || current.Header().Get("ETag") == etag || !strings.Contains(current.Body.String(), page.Title) {
		t.Fatalf("changed representation status %d, headers %v", current.Code, current.Header())
	}
	failure = storage.ErrNotFound
	withdrawn := publicRequest(handler, http.MethodGet, "/uk/caf%C3%A9", http.Header{"If-None-Match": {"*"}})
	if withdrawn.Code != 404 || withdrawn.Header().Get("Cache-Control") != "private, no-store" || withdrawn.Header().Get("ETag") != "" {
		t.Fatalf("withdrawn page status %d, headers %v", withdrawn.Code, withdrawn.Header())
	}
	if calls != 16 {
		t.Fatalf("lookup ran %d times, want one per request", calls)
	}
}

func TestPublicRedirectsAndFailures(t *testing.T) {
	calls := 0
	handler := newTestPublic(t, uuid.New(), uuid.New(), lookupPublicFunc(func(_ context.Context, _, _ uuid.UUID, path string) (storage.PublicPage, error) {
		calls++
		page := storage.PublicPage{PublishedArticle: storage.PublishedArticle{
			PublishedItem: storage.PublishedItem{Path: "/en/a b"},
		}}
		switch path {
		case "/old":
			page.Redirect = true
		case "/campaign":
			page.Redirect, page.RedirectStatus = true, http.StatusTemporaryRedirect
		case "/broken-rule":
			page.Redirect, page.RedirectStatus = true, http.StatusOK
		case "/en/a%20b/", "/en/%61%20b":
		case "/bad%2fpath":
			return storage.PublicPage{}, fmt.Errorf("internal details: %w", storage.ErrInvalid)
		case "/missing":
			return storage.PublicPage{}, fmt.Errorf("internal details: %w", storage.ErrNotFound)
		default:
			return storage.PublicPage{}, errors.New("internal details")
		}
		return page, nil
	}))
	for _, tc := range []struct {
		path, want string
	}{
		{"/old?tracking=1", "https://public.example:8443/en/a%20b?tracking=1"},
		{"/en/a%20b/", "https://public.example:8443/en/a%20b"},
		{"/en/%61%20b", "https://public.example:8443/en/a%20b"},
	} {
		res := publicRequest(handler, http.MethodHead, tc.path, http.Header{"If-None-Match": {"*"}, "X-Forwarded-Host": {"other.example"}})
		if res.Code != 308 || res.Header().Get("Location") != tc.want ||
			res.Body.Len() != 0 || res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("redirect %q status %d, body length %d, headers %v", tc.path, res.Code, res.Body.Len(), res.Header())
		}
	}
	campaign := publicRequest(handler, http.MethodGet, "/campaign?ref=private", http.Header{"If-None-Match": {"*"}})
	if campaign.Code != 307 || campaign.Header().Get("Location") != "https://public.example:8443/en/a%20b?ref=private" ||
		campaign.Header().Get("ETag") != "" || campaign.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("temporary redirect returned %d, headers %v", campaign.Code, campaign.Header())
	}
	for path, status := range map[string]int{"/bad%2fpath": 400, "/missing": 404, "/unavailable": 503, "/broken-rule": 503} {
		res := publicRequest(handler, http.MethodGet, path, nil)
		if res.Code != status || strings.Contains(res.Body.String(), "internal details") ||
			res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("error for %q status %d, body %q, headers %v", path, res.Code, res.Body.String(), res.Header())
		}
	}
	res := publicRequest(handler, http.MethodPost, "/old", nil)
	if res.Code != 405 || res.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST status %d, headers %v", res.Code, res.Header())
	}
	wrongHost := httptest.NewRequest(http.MethodHead, "/old", nil)
	wrongHost.Host = "other.example:8443"
	wrongHost.Header.Set("X-Forwarded-Host", "public.example:8443")
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, wrongHost)
	if res.Code != 404 || res.Body.Len() != 0 || res.Header().Get("Location") != "" {
		t.Fatalf("wrong host status %d, body length %d, headers %v", res.Code, res.Body.Len(), res.Header())
	}
	if calls != 8 {
		t.Fatalf("request rejected before lookup still reached lookup: %d calls", calls)
	}
}

func TestPublicOriginValidation(t *testing.T) {
	for _, raw := range []string{
		"", "public.example", "ftp://public.example", "http://", "http://user@public.example",
		"https://public.example/path", "https://public.example/?", "https://public.example/#",
		"https://public.example:", "https://public.example:65536", "https://[public.example]",
		"http://public.example:0", "http://public_example", "http://K.example", "http://[fe80::1%25eth0]",
	} {
		if _, err := parsePublicOrigin(raw); err == nil {
			t.Errorf("invalid origin %q was accepted", raw)
		}
	}
	for _, raw := range []string{"https://PUBLIC.Example/", "http://localhost:8080", "https://127.0.0.1", "https://[::1]:8443"} {
		if _, err := parsePublicOrigin(raw); err != nil {
			t.Errorf("valid origin %q failed: %v", raw, err)
		}
	}
}

func TestPublicLookupContext(t *testing.T) {
	t.Run("bounds the lookup and releases its context", func(t *testing.T) {
		var lookupCtx context.Context
		handler := newTestPublic(t, uuid.New(), uuid.New(), lookupPublicFunc(func(ctx context.Context, _, _ uuid.UUID, _ string) (storage.PublicPage, error) {
			lookupCtx = ctx
			return storage.PublicPage{}, storage.ErrNotFound
		}))
		start := time.Now()
		res := publicRequest(handler, http.MethodGet, "/missing", nil)
		if res.Code != http.StatusNotFound || lookupCtx == nil {
			t.Fatalf("request returned %d, lookup context present %t", res.Code, lookupCtx != nil)
		}
		deadline, ok := lookupCtx.Deadline()
		if !ok || deadline.Before(start.Add(publicLookupTimeout)) || deadline.After(time.Now().Add(publicLookupTimeout)) {
			t.Fatalf("lookup deadline %v, want a %s timeout", deadline, publicLookupTimeout)
		}
		if err := lookupCtx.Err(); !errors.Is(err, context.Canceled) {
			t.Fatalf("lookup context error %v after the request, want cancellation", err)
		}
	})

	t.Run("inherits the earlier deadline and cancellation", func(t *testing.T) {
		parentDeadline := time.Now().Add(publicLookupTimeout / 2)
		ctx, cancel := context.WithDeadline(t.Context(), parentDeadline)
		defer cancel()
		handler := newTestPublic(t, uuid.New(), uuid.New(), lookupPublicFunc(func(ctx context.Context, _, _ uuid.UUID, _ string) (storage.PublicPage, error) {
			if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(parentDeadline) {
				t.Fatalf("lookup deadline %v, want %v", deadline, parentDeadline)
			}
			cancel()
			if !errors.Is(ctx.Err(), context.Canceled) {
				t.Fatalf("lookup context error %v, want client cancellation", ctx.Err())
			}
			return storage.PublicPage{}, ctx.Err()
		}))
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/missing", nil)
		req.Host = "public.example:8443"
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusServiceUnavailable || res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("canceled request returned %d, headers %v", res.Code, res.Header())
		}
	})
}

func newTestPublic(t *testing.T, site, host uuid.UUID, lookup PublicReader) http.Handler {
	t.Helper()
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewPublic(site, host, "https://public.example:8443", lookup, theme)
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func publicRequest(handler http.Handler, method, target string, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = "PUBLIC.example:8443"
	req.Header = header
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}
