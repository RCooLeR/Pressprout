package httpserver

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func archiveWithModules(handler http.Handler, path string, modules builtinmodules.Set) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "https://public.example:8443"+path, nil)
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, req.WithContext(builtinmodules.NewContext(req.Context(), modules)))
	return out
}

func TestArchiveDiscussionSubscriptions(t *testing.T) {
	f := &latestHomeFixture{
		homepageFixture: homepageFixture{
			fallback: "en", paths: map[string]string{"en": ""},
			lookupPublicFunc: cleanPermalinkReader(storage.PermalinkBases{}).lookupPublicFunc,
		},
		list: func(storage.ArchiveQuery) ([]storage.PublishedItem, error) { return nil, nil },
	}
	h := newTestPublic(t, uuid.New(), uuid.New(), f).(*publicHandler)
	for _, enabled := range []bool{false, true} {
		for _, path := range []string{"/", collectionPrefix + "en/archive"} {
			res := archiveWithModules(h, path, builtinmodules.Everything().With(builtinmodules.Discussion, enabled))
			head, body, ok := strings.Cut(res.Body.String(), "</head>")
			if res.Code != 200 || !ok {
				t.Fatalf("%s: %d", path, res.Code)
			}
			for _, part := range []string{head, body} {
				for _, locale := range []string{"en", ""} {
					if strings.Contains(part, discussionCollectionFeedURL(h.origin, locale)) != enabled {
						t.Fatalf("%s discussion=%v: %s", path, enabled, part)
					}
				}
				for _, kind := range []string{"feed.rss", "feed.atom"} {
					if !strings.Contains(part, collectionURL(h.origin, "en", kind)) {
						t.Fatalf("%s missing %s", path, kind)
					}
				}
			}
		}
	}
}

func TestArchiveTermModules(t *testing.T) {
	const origin = "https://public.example:8443"
	theme, err := rendering.LoadEntries(map[string]string{"archive.html": `{{if .Modules.downloads}}<a href="/downloads">Downloads</a>{{end}}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	site, host := uuid.New(), uuid.New()
	standard, err := newTaxonomyWithThemes(site, host, origin, cleanPermalinkReader(storage.PermalinkBases{}), func(context.Context) (*rendering.Renderer, error) { return theme, nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	clean, err := NewPublic(site, host, origin, cleanPermalinkReader(storage.PermalinkBases{CategoryBase: "topics", TagBase: "tags"}), theme)
	if err != nil {
		t.Fatal(err)
	}
	cursor := encodeArchiveCursor(storage.PublishedItem{ContentID: uuid.New(), PublishedAt: time.Now()})
	for _, enabled := range []bool{false, true} {
		for kind, base := range map[string]string{"category": "topics", "tag": "tags"} {
			for path, h := range map[string]http.Handler{TaxonomyPrefix + "en/" + kind + "/events": standard, "/" + base + "/events/": clean} {
				for _, query := range []string{"", "?after=" + cursor} {
					res := archiveWithModules(h, path+query, builtinmodules.Everything().With(builtinmodules.Downloads, enabled))
					if res.Code != 200 || strings.Contains(res.Body.String(), `href="/downloads"`) != enabled {
						t.Fatalf("%s%s downloads=%v: %d %s", path, query, enabled, res.Code, res.Body.String())
					}
				}
			}
		}
	}
}

func TestArchiveAtomSelf(t *testing.T) {
	const origin = "https://public.example:8443"
	for _, base := range []string{"", "updates"} {
		h := newTestPublic(t, uuid.New(), uuid.New(), cleanPermalinkReader(storage.PermalinkBases{FeedBase: base}))
		for locale, prefix := range map[string]string{"en": "/", "uk": "/uk/"} {
			archive := collectionPrefix + locale + "/archive"
			id := origin + collectionPrefix + locale + "/feed.atom"
			self := id
			if base != "" {
				self = origin + prefix + base + ".atom"
			}
			if res := publicRequest(h, http.MethodGet, archive, nil); !strings.Contains(res.Body.String(), `href="`+self+`"`) {
				t.Fatalf("%s missing %s", archive, self)
			}
			res := publicRequest(h, http.MethodGet, self, nil)
			var feed atomFeed
			if err := xml.Unmarshal(res.Body.Bytes(), &feed); err != nil || res.Code != 200 || feed.ID != id || !slices.Contains(feed.Links, atomLink{Rel: "self", Href: self}) {
				t.Fatalf("%s: %d %v %+v", self, res.Code, err, feed)
			}
		}
	}
}

func TestArchiveNewestFilters(t *testing.T) {
	const path = "/_pressprout/uk/archive/library/guide?age_group=young&species=cat"
	h := newTestPublic(t, uuid.New(), uuid.New(), typedArchiveFixture{listType: func(q storage.ArchiveQuery, _, _ string) (string, []storage.PublishedItem, error) {
		if q.Locale != "uk" || q.ChoiceFilters["species"] != "cat" || q.ChoiceFilters["age_group"] != "young" {
			t.Fatalf("unexpected query %+v", q)
		}
		return "Guide", nil, nil
	}})
	cursor := encodeArchiveCursor(storage.PublishedItem{ContentID: uuid.New(), PublishedAt: time.Now()})
	last := publicRequest(h, http.MethodGet, path+"&after="+cursor, nil)
	link := `<a href="https://public.example:8443` + strings.ReplaceAll(path, "&", "&amp;") + `">` + publicText("uk", "Newest articles") + `</a>`
	if last.Code != 200 || !strings.Contains(last.Body.String(), link) {
		t.Fatalf("missing newest link: %s", last.Body.String())
	}
	first := publicRequest(h, http.MethodGet, path, nil)
	if first.Code != 200 || strings.Contains(first.Body.String(), link) {
		t.Fatalf("unexpected first page: %s", first.Body.String())
	}
}
