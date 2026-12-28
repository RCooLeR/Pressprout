package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
	"github.com/RCooLeR/Pressprout/pkg/host/pages"
)

func printerHandler(t *testing.T, reader *cachedReaderFixture, printer *PagePrinter, cached bool) http.Handler {
	t.Helper()
	item := reader.gate.Item
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	options := PublicPageOptions{Pages: printer}
	var handler http.Handler
	if cached {
		handler, err = newCachedPublic(item.SiteID, item.HostID, metadataOrigin, reader,
			func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil },
			PublicCacheOptions{PublicPageOptions: options})
	} else {
		handler, err = NewPublicWithThemes(item.SiteID, item.HostID, metadataOrigin, reader,
			func(context.Context) (*rendering.Renderer, error) { return theme, nil }, options)
	}
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func TestPrintedPageGetsTheThemesPageAndTheQuery(t *testing.T) {
	reader := metadataFixture()
	item := reader.gate.Item
	theme := publicRequest(printerHandler(t, reader, nil, false), http.MethodGet, item.Path, nil).Body.String()
	var got pages.Page
	printer := &PagePrinter{Hooks: pages.Hooks{Print: func(_ context.Context, page pages.Page) (pages.Printed, error) {
		got = page
		return pages.Printed{HTML: append([]byte("<!doctype html><title>own "+page.Query.Get("page")+"</title>"), page.HTML...)}, nil
	}}}
	for _, cached := range []bool{false, true} {
		handler := printerHandler(t, reader, printer, cached)
		res := publicRequest(handler, http.MethodGet, item.Path+"?page=2", nil)
		if res.Code != 200 || res.Body.String() != "<!doctype html><title>own 2</title>"+theme || res.Header().Get("X-Robots-Tag") != "nofollow" {
			t.Fatalf("printed page, cached = %t: %d %s", cached, res.Code, res.Body)
		}
		if got.Kind != pages.Public || got.SiteID != item.SiteID || got.HostID != item.HostID || got.ContentID != item.ContentID || got.TypeKey != "page" ||
			got.Locale != "en" || got.Title != "Kyiv" || got.Revision != 7 || got.Path != item.Path || got.CanonicalURL != metadataOrigin+item.Path {
			t.Fatalf("page for the hook = %+v", got)
		}
		if publicRequest(handler, http.MethodGet, item.Path, nil); got.Query != nil {
			t.Fatalf("a page without a query got %v", got.Query)
		}
	}
	raw := httptest.NewRequest(http.MethodGet, metadataOrigin+item.Path, nil)
	handler := printerHandler(t, reader, printer, true)
	for range 2 { // Neither printed, nor left in the cache for visitors.
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, raw.WithContext(pages.Raw(t.Context())))
		if res.Body.String() != theme || res.Header().Get("ETag") != "" || res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("raw page = %v %s", res.Header(), res.Body)
		}
		if res := publicRequest(handler, http.MethodGet, item.Path, nil); !strings.HasPrefix(res.Body.String(), "<!doctype html><title>own ") {
			t.Fatalf("a visitor got %s", res.Body)
		}
	}
}

func TestPrintedPageCacheFollowsTheContentVersion(t *testing.T) {
	reader := metadataFixture()
	path := reader.page.Path
	current, lists, prints := "1", "1", 0
	printer := &PagePrinter{
		ContentVersion: func(context.Context) (string, error) { return current, nil },
		Hooks: pages.Hooks{Print: func(context.Context, pages.Page) (pages.Printed, error) {
			prints++
			return pages.Printed{HTML: []byte("lists of " + lists), ContentVersion: lists}, nil
		}},
	}
	handler := printerHandler(t, reader, printer, true)
	get := func(want string, printed int) *httptest.ResponseRecorder {
		t.Helper()
		before := prints
		res := publicRequest(handler, http.MethodGet, path, nil)
		if res.Code != 200 || res.Body.String() != want || prints-before != printed {
			t.Fatalf("got %d %q after %d prints, want %q after %d", res.Code, res.Body, prints-before, want, printed)
		}
		return res
	}
	first := get("lists of 1", 1)
	get("lists of 1", 0)
	current, lists = "2", "2"
	if again := publicRequest(handler, http.MethodGet, path, http.Header{"If-None-Match": {first.Header().Get("ETag")}}); again.Code != 200 || again.Body.String() != "lists of 2" {
		t.Fatalf("an old validator still matched: %d %s", again.Code, again.Body)
	}
	get("lists of 2", 0)
	// Lists that lag behind are shown and never kept.
	current = "3"
	if res := publicRequest(handler, http.MethodGet, path, nil); res.Body.String() != "lists of 2" {
		t.Fatalf("lagging lists: %d %s", res.Code, res.Body)
	}
	lists = "3"
	get("lists of 3", 1)
	get("lists of 3", 0)
}

func TestPrintedPageDependenciesAndExpiry(t *testing.T) {
	reader := metadataFixture()
	path := reader.page.Path
	prints, version := 0, "a"
	printed := pages.Printed{HTML: []byte("own"), Dependencies: []metadata.Dependency{{Key: "prices", Version: "a"}}}
	print := func(context.Context, pages.Page) (pages.Printed, error) { prints++; return printed, nil }
	count := func(handler http.Handler, want int) {
		t.Helper()
		before := prints
		for range 2 {
			if res := publicRequest(handler, http.MethodGet, path, nil); res.Code != 200 || res.Body.String() != "own" {
				t.Fatalf("got %d %s", res.Code, res.Body)
			}
		}
		if prints-before != want {
			t.Fatalf("%d prints, want %d", prints-before, want)
		}
	}
	checked := printerHandler(t, reader, &PagePrinter{Hooks: pages.Hooks{Print: print, Version: func(_ context.Context, key string) (string, error) {
		if key != "prices" {
			t.Errorf("asked for %q", key)
		}
		return version, nil
	}}}, true)
	count(checked, 1)
	version, printed.Dependencies[0].Version = "b", "b"
	count(checked, 1)
	// Without a way to check them, the page is printed for everybody.
	unchecked := printerHandler(t, reader, &PagePrinter{Hooks: pages.Hooks{Print: print}}, true)
	before := prints
	publicRequest(unchecked, http.MethodGet, path, nil)
	first := prints - before
	publicRequest(unchecked, http.MethodGet, path, nil)
	if prints-before <= first {
		t.Fatal("a page with unknown dependencies was cached")
	}
	printed = pages.Printed{HTML: []byte("own"), ExpiresAt: time.Now().Add(-time.Second)}
	expired := printerHandler(t, reader, &PagePrinter{Hooks: pages.Hooks{Print: print}}, true)
	before = prints
	publicRequest(expired, http.MethodGet, path, nil)
	first = prints - before
	publicRequest(expired, http.MethodGet, path, nil)
	if prints-before <= first {
		t.Fatal("an expired page was cached")
	}
}

func TestPrintedPageFailures(t *testing.T) {
	reader := metadataFixture()
	path := reader.page.Path
	for _, tc := range []struct {
		name  string
		print func(context.Context, pages.Page) (pages.Printed, error)
		code  int
	}{
		{"error", func(context.Context, pages.Page) (pages.Printed, error) {
			return pages.Printed{}, errors.New("private detail")
		}, 503},
		{"panic", func(context.Context, pages.Page) (pages.Printed, error) { panic("private detail") }, 503},
		{"missing", func(context.Context, pages.Page) (pages.Printed, error) {
			return pages.Printed{Missing: true, HTML: []byte("private detail")}, nil
		}, 404},
	} {
		for _, cached := range []bool{false, true} {
			handler := printerHandler(t, reader, &PagePrinter{Hooks: pages.Hooks{Print: tc.print}}, cached)
			for _, target := range []string{path, path, path + "?page=2"} {
				res := publicRequest(handler, http.MethodGet, target, nil)
				if res.Code != tc.code || strings.Contains(res.Body.String(), "private detail") || strings.Contains(res.Body.String(), "Kyiv") || res.Header().Get("ETag") != "" {
					t.Errorf("%s, cached = %t, %s: %d %v %s", tc.name, cached, target, res.Code, res.Header(), res.Body)
				}
			}
		}
	}
}

func TestPagePrinterAsksForTheAddress(t *testing.T) {
	garden := uuid.New()
	var got string
	printer := &PagePrinter{
		Address: func(_ context.Context, id uuid.UUID, path string) (string, error) {
			if id != garden {
				t.Errorf("garden = %s", id)
			}
			return "https://public.example" + path + "/", nil
		},
		Hooks: pages.Hooks{Print: func(_ context.Context, page pages.Page) (pages.Printed, error) {
			got = page.CanonicalURL
			return pages.Printed{HTML: page.HTML}, nil
		}},
	}
	if _, err := printer.Print(t.Context(), pages.Page{Kind: pages.Preview, HostID: garden, Path: "/draft"}); err != nil || got != "https://public.example/draft/" {
		t.Fatalf("address = %q, %v", got, err)
	}
}
