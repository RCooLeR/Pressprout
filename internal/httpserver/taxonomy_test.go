package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/net/html"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type taxonomyFixture func(context.Context, storage.ArchiveQuery, string, string) (storage.TaxonomyTerm, []storage.PublishedItem, error)

func (f taxonomyFixture) PublicTaxonomyPage(ctx context.Context, q storage.ArchiveQuery, kind, slug string) (storage.TaxonomyArchivePage, error) {
	term, items, err := f(ctx, q, kind, slug)
	return storage.TaxonomyArchivePage{Term: term, Items: items}, err
}

type translatedTaxonomyFixture []storage.TaxonomyTerm

func (terms translatedTaxonomyFixture) PublicTaxonomyPage(_ context.Context, q storage.ArchiveQuery, kind, _ string) (storage.TaxonomyArchivePage, error) {
	for _, term := range terms {
		if term.Locale == q.Locale && term.Kind == kind {
			return storage.TaxonomyArchivePage{Term: term, Translations: terms}, nil
		}
	}
	return storage.TaxonomyArchivePage{}, storage.ErrNotFound
}

func TestTaxonomyArchiveDescriptions(t *testing.T) {
	const origin = "https://site.example"
	id := uuid.New()
	reader := struct {
		PublicReader
		translatedTaxonomyFixture
	}{nil, translatedTaxonomyFixture{
		{ID: id, Locale: "en", Kind: "tag", Label: "Tea", Slug: "tea", Description: "Black tea"},
		{ID: id, Locale: "uk", Kind: "tag", Label: "Чай", Slug: "tea", Description: "Чорний чай"},
	}}
	theme, err := rendering.LoadEntries(map[string]string{"taxonomy-tag.html": "{{.Archive.TermDescription}}|{{.Archive.Description}}"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	current := func(context.Context) (*rendering.Renderer, error) { return theme, nil }
	base, _ := url.Parse(origin)
	h := publicHandler{siteID: uuid.New(), hostID: uuid.New(), origin: *base, lookup: reader, theme: current}
	handler, err := newTaxonomyWithThemes(h.siteID, h.hostID, origin, reader, current, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, term := range reader.translatedTaxonomyFixture {
		for _, clean := range []bool{false, true} {
			path := TaxonomyPrefix + term.Locale + "/tag/tea"
			if clean {
				path = "/" + term.Locale + "/tags/tea"
			}
			out := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, origin+path, nil)
			if clean {
				h.serveCleanTerm(req.Context(), out, req, (storage.LanguageLayout{}).AddressPolicy(false), storage.PermalinkBases{TagBase: "tags"}, term.Locale, term.Kind, term.Slug, path)
			} else {
				handler.ServeHTTP(out, req)
			}
			if out.Code != 200 || out.Body.String() != term.Description+"|" {
				t.Fatalf("%s: %d %q", path, out.Code, out.Body.String())
			}
		}
	}
	var output strings.Builder
	if err := theme.RenderArchive(&output, rendering.ArchivePage{Taxonomy: "tag", TermDescription: "Tea", Description: "SEO"}); err != nil || output.String() != "Tea|SEO" {
		t.Fatalf("SEO override: %q, %v", output.String(), err)
	}
}

func TestTaxonomyArchiveTranslationLinks(t *testing.T) {
	const origin = "https://site.example"
	id := uuid.New()
	terms := translatedTaxonomyFixture{
		{ID: id, Kind: "tag", Locale: "en", Label: "Coffee & tea", Slug: "coffee"},
		{ID: id, Kind: "tag", Locale: "uk", Label: "Кава <та чай>", Slug: "кава"},
	}
	handler, err := newTaxonomy(uuid.New(), uuid.New(), origin, terms)
	if err != nil {
		t.Fatal(err)
	}
	uris := []string{origin + TaxonomyPrefix + "en/tag/coffee", origin + TaxonomyPrefix + "uk/tag/" + url.PathEscape("кава")}
	call := func(method, path, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("If-None-Match", etag)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		return out
	}
	for i, uri := range uris {
		out := call(http.MethodGet, uri, "")
		if out.Code != http.StatusOK {
			t.Fatalf("archive %s returned %d", uri, out.Code)
		}
		doc, err := html.Parse(out.Body)
		if err != nil {
			t.Fatal(err)
		}
		var headLinks, switchLinks []string
		for node := range doc.Descendants() {
			attrs := map[string]string{}
			for _, a := range node.Attr {
				attrs[a.Key] = a.Val
			}
			if node.Data == "link" && attrs["rel"] == "alternate" {
				headLinks = append(headLinks, attrs["hreflang"]+" "+attrs["href"])
			}
			if node.Data == "a" && attrs["hreflang"] != "" {
				if node.FirstChild == nil || node.FirstChild.Type != html.TextNode ||
					!strings.Contains(node.FirstChild.Data, terms[1-i].Label) {
					t.Fatal("language link lost the localized term label")
				}
				switchLinks = append(switchLinks, attrs["href"])
			}
		}
		if !slices.Equal(headLinks, []string{"en " + uris[0], "uk " + uris[1]}) || !slices.Equal(switchLinks, []string{uris[1-i]}) {
			t.Fatalf("archive %s returned language metadata %v and switch links %v", uri, headLinks, switchLinks)
		}
		etag := out.Header().Get("ETag")
		if etag == "" || call(http.MethodHead, uri, etag).Code != http.StatusNotModified {
			t.Fatal("stable translated archive failed conditional HEAD")
		}
	}
	before := call(http.MethodGet, uris[0], "").Header().Get("ETag")
	terms[1].Slug = "napoi"
	updated := call(http.MethodGet, uris[0], before)
	if updated.Code != http.StatusOK || updated.Header().Get("ETag") == before || !strings.Contains(updated.Body.String(), "/uk/tag/napoi") {
		t.Fatal("changing a sibling slug left the other archive's validator or links stale")
	}
	cursor := encodeArchiveCursor(storage.PublishedItem{ContentID: id, PublishedAt: time.Now().UTC()})
	tail := call(http.MethodGet, uris[0]+"?after="+cursor, "")
	if tail.Code != http.StatusOK || strings.Contains(tail.Body.String(), "hreflang") ||
		!strings.Contains(tail.Body.String(), uris[0]+"?after="+cursor) {
		t.Fatal("a localized continuation must keep its own canonical URL and cannot share another edition's cursor")
	}
}

func TestTaxonomyArchiveHistoricalAddress(t *testing.T) {
	const origin = "https://site.example"
	target := storage.PublishedItem{ContentID: uuid.New(), PublishedAt: time.Now().UTC().Truncate(time.Microsecond)}
	query := "?after=" + encodeArchiveCursor(target)
	readerCalls := 0
	handler, err := newTaxonomy(uuid.New(), uuid.New(), origin, taxonomyFixture(func(_ context.Context, q storage.ArchiveQuery, kind, slug string) (storage.TaxonomyTerm, []storage.PublishedItem, error) {
		readerCalls++
		if q.After == nil || q.After.ContentID != target.ContentID || !q.After.PublishedAt.Equal(target.PublishedAt) {
			t.Fatal("lost the supplied archive cursor")
		}
		if kind != "tag" || (slug != "first" && slug != "second") {
			return storage.TaxonomyTerm{}, nil, storage.ErrNotFound
		}
		current := "café"
		if q.Locale == "uk" {
			current = "kava"
		}
		return storage.TaxonomyTerm{Locale: q.Locale, Kind: kind, Slug: current, Label: "Coffee"}, nil, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, origin+TaxonomyPrefix+path, nil)
		req.Header.Set("If-None-Match", "*")
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		return out
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, old := range []string{"first", "second"} {
			for locale, current := range map[string]string{"en": "caf%C3%A9", "uk": "kava"} {
				out := call(method, locale+"/tag/"+old+query)
				want := origin + TaxonomyPrefix + locale + "/tag/" + current + query
				if out.Code != http.StatusPermanentRedirect || out.Header().Get("Location") != want ||
					!strings.Contains(out.Header().Get("Cache-Control"), "no-store") || out.Body.Len() != 0 {
					t.Fatalf("%s historical %s/%s: status %d, headers %v, body %q", method, locale, old, out.Code, out.Header(), out.Body)
				}
			}
		}
	}
	if out := call(http.MethodGet, "en/category/first"+query); out.Code != http.StatusNotFound {
		t.Fatalf("tag address in category namespace returned %d", out.Code)
	}
	before := readerCalls
	if out := call(http.MethodGet, "en/tag/first?after=bad"); out.Code != http.StatusBadRequest {
		t.Fatalf("malformed cursor on a historical URL returned %d", out.Code)
	}
	target.PublishedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	if out := call(http.MethodGet, "en/tag/first?after="+encodeArchiveCursor(target)); out.Code != http.StatusBadRequest {
		t.Fatalf("cursor outside the SQL timestamp range returned %d", out.Code)
	}
	if out := call(http.MethodPost, "en/tag/first"+query); out.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST to a historical URL returned %d", out.Code)
	}
	if readerCalls != before {
		t.Fatal("invalid request performed an archive lookup")
	}
}

func TestTaxonomyArchiveHTTP(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	items := []storage.PublishedItem{{ContentID: uuid.New(), Path: "/en/live", Title: "Current <article>", PublishedAt: time.Now().UTC()}}
	handler, err := newTaxonomy(site, host, "https://site.example", taxonomyFixture(func(_ context.Context, q storage.ArchiveQuery, kind, _ string) (storage.TaxonomyTerm, []storage.PublishedItem, error) {
		if q.SiteID != site || q.HostID != host || q.Locale != "en" || kind != "category" || q.Limit != archivePageSize+1 {
			t.Fatalf("unscoped archive query: %+v", q)
		}
		return storage.TaxonomyTerm{Locale: "en", Kind: kind, Slug: "café", Label: "Coffee <break>"}, items, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://site.example"+path, nil)
		if etag != "" {
			r.Header.Set("If-None-Match", etag)
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, r)
		return out
	}
	canonical := TaxonomyPrefix + "en/category/caf%C3%A9"
	redirect := call(http.MethodGet, TaxonomyPrefix+"en/category/cafe%CC%81/", "")
	if redirect.Code != 308 || redirect.Header().Get("Location") != "https://site.example"+canonical {
		t.Fatalf("noncanonical term redirected to %q with status %d", redirect.Header().Get("Location"), redirect.Code)
	}
	first := call(http.MethodGet, canonical, "")
	tag := first.Header().Get("ETag")
	if first.Code != 200 || tag == "" || !strings.Contains(first.Body.String(), "Current &lt;article&gt;") ||
		!strings.Contains(first.Body.String(), "Coffee &lt;break&gt;") {
		t.Fatalf("term archive status %d and body %q", first.Code, first.Body.String())
	}
	head := call(http.MethodHead, canonical, tag)
	tailPath := canonical + "?after=" + encodeArchiveCursor(items[0])
	if tail := call(http.MethodGet, tailPath, ""); !strings.Contains(tail.Body.String(), `rel="canonical" href="https://site.example`+tailPath+`"`) {
		t.Fatal("term archive continuation lost its canonical cursor")
	}
	if head.Code != 304 || head.Body.Len() != 0 {
		t.Fatalf("conditional HEAD returned %d with body size %d", head.Code, head.Body.Len())
	}
	items = nil
	withdrawn := call(http.MethodGet, canonical, tag)
	if withdrawn.Code != 200 || strings.Contains(withdrawn.Body.String(), "/en/live") {
		t.Fatalf("old conditional request exposed a withdrawn member: %d", withdrawn.Code)
	}
}
