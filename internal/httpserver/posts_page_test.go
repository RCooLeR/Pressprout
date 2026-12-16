package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type sizedArchiveFixture struct {
	collectionFixture
	taxonomyFixture
	size int
}

func (f sizedArchiveFixture) ArchivePageSize(context.Context, uuid.UUID, uuid.UUID) (int, error) {
	return f.size, nil
}

func TestReadingSizeAppliesToHTMLArchives(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	rows := []storage.PublishedItem{
		{Title: "Recent article", ContentID: uuid.New(), Path: "/en/recent", PublishedAt: time.Unix(100, 0)},
		{Title: "Older article", ContentID: uuid.New(), Path: "/en/older", PublishedAt: time.Unix(90, 0)},
	}
	limit := 0
	list := func(q storage.ArchiveQuery) ([]storage.PublishedItem, error) {
		if q.SiteID != site || q.HostID != host || q.Locale != "en" {
			t.Fatal("archive used the wrong scope")
		}
		limit = q.Limit
		return rows, nil
	}
	reader := sizedArchiveFixture{size: 1, collectionFixture: collectionFixture{list: list},
		taxonomyFixture: func(_ context.Context, q storage.ArchiveQuery, kind, slug string) (storage.TaxonomyTerm, []storage.PublishedItem, error) {
			items, err := list(q)
			return storage.TaxonomyTerm{Locale: q.Locale, Kind: kind, Slug: slug, Label: "News"}, items, err
		},
	}
	collection := newTestPublic(t, site, host, reader)
	term, err := newTaxonomy(site, host, "https://public.example:8443", reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, archive := range []struct {
		path    string
		handler http.Handler
	}{{"/_pressprout/en/archive", collection}, {TaxonomyPrefix + "en/category/news", term}, {TaxonomyPrefix + "en/tag/news", term}} {
		res := publicRequest(archive.handler, http.MethodGet, archive.path, nil)
		body := res.Body.String()
		if res.Code != 200 || limit != 2 || !strings.Contains(body, rows[0].Path) || strings.Contains(body, rows[1].Path) ||
			!strings.Contains(body, "?after="+encodeArchiveCursor(rows[0])) {
			t.Fatalf("archive %s returned HTTP %d with storage limit %d", archive.path, res.Code, limit)
		}
	}
	for _, path := range []string{"/_pressprout/en/feed.rss", "/_pressprout/en/feed.atom"} {
		res := publicRequest(collection, http.MethodGet, path, nil)
		if res.Code != 200 || limit != 20 || !strings.Contains(res.Body.String(), rows[1].Title) {
			t.Fatalf("feed %s returned HTTP %d with storage limit %d", path, res.Code, limit)
		}
	}
}

// Even a theme that renders identical bytes for both policies must revalidate
// a caller's stored robots headers when the editor changes the assignment.
func TestArchiveValidatorTracksRobotsHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/en/journal", nil)
	first := httptest.NewRecorder()
	first.Header().Set("X-Robots-Tag", "noindex, follow")
	writeCollection(first, req, "en", "text/html", []byte("custom archive"))
	req.Header.Set("If-None-Match", first.Header().Get("ETag"))
	second := httptest.NewRecorder()
	writeCollection(second, req, "en", "text/html", []byte("custom archive"))
	if second.Code != 200 || second.Header().Get("ETag") == first.Header().Get("ETag") {
		t.Fatal("updated robots policy reused the old HTTP validator")
	}
}

// Drive the same route from an ordinary Page into an archive and back. A
// previously cached Page must never decide what to serve after reassignment.
type postsPageFixture struct {
	page    storage.PublicPage
	posts   []storage.PublishedItem
	failure error
}

func (f *postsPageFixture) LookupPublicPage(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
	return f.page, nil
}

func (f *postsPageFixture) ReadArticleRender(_ context.Context, _, _ uuid.UUID, _ string, _ bool, _ storage.NavigationSelector) (storage.PublicRenderGate, storage.PublicPage, error) {
	return storage.PublicRenderGate{Item: f.page.PublishedItem, IsPostsPage: f.page.IsPostsPage}, f.page, nil
}

func (f *postsPageFixture) ReadPostsPage(_ context.Context, _, _ uuid.UUID, _ string, after *storage.ArchiveCursor) (storage.PostsPage, error) {
	items := f.posts
	if after != nil {
		items = nil
		if len(f.posts) > 1 && f.posts[0].ContentID == after.ContentID && f.posts[0].PublishedAt.Equal(after.PublishedAt) {
			items = f.posts[1:]
		}
	}
	return storage.PostsPage{Page: f.page.PublishedItem, SiteProfile: f.page.SiteProfile, SEOSettings: f.page.SEOSettings, SEO: content.ReadSEO(f.page.Body),
		NoIndex: f.page.NoIndex, Items: items, PostsPerPage: 1}, f.failure
}

func TestPostsPageReassignmentAndRevalidation(t *testing.T) {
	for _, variant := range []string{"local theme", "installed theme"} {
		t.Run(variant, func(t *testing.T) {
			site, host := uuid.New(), uuid.New()
			const path = "/en/journal"
			page := storage.PublicPage{PublishedArticle: storage.PublishedArticle{
				PublishedItem: storage.PublishedItem{ContentID: uuid.New(), Locale: "en", Title: "Journal", Path: path, Revision: 1},
				Body:          []byte(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"019ab080-0000-8000-8000-00000000ed01","type":"core.paragraph","version":1,"attrs":{"text":"Original Page body"}}],"seo":{"title":"Journal in search","social_title":"Journal social","twitter_title":"Short title","nofollow":true}}`),
			}, TypeKey: "page", SiteProfile: storage.SiteProfile{SiteTitle: "Edition", Tagline: "Site tagline"}}
			page.SEOSettings.Types = map[string]content.TypeSEO{"page": {Description: "The Page description", Robots: content.TypeRobots{NoIndex: true, NoSnippet: true}}}
			sharing := func(body string) bool {
				return strings.Contains(body, `property="og:title" content="Journal social"`) &&
					strings.Contains(body, `property="og:description" content="The Page description"`) &&
					strings.Contains(body, `name="twitter:title" content="Short title"`)
			}
			const robots = "noindex, nofollow, nosnippet"
			f := &postsPageFixture{page: page, posts: []storage.PublishedItem{
				{Title: "Newest Post", Path: "/en/new", ContentID: uuid.New(), PublishedAt: time.Unix(100, 0)},
				{Title: "Previous Post", Path: "/en/old", ContentID: uuid.New(), PublishedAt: time.Unix(90, 0)},
			}}
			var handler http.Handler
			if variant == "local theme" {
				handler = newTestPublic(t, site, host, f)
			} else {
				theme, err := rendering.Load("")
				if err != nil {
					t.Fatal(err)
				}
				current := func(context.Context) (*rendering.Renderer, error) { return theme, nil }
				handler, err = newCachedPublic(site, host, "https://public.example:8443", f,
					func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil },
					PublicCacheOptions{CurrentTheme: current})
				if err != nil {
					t.Fatal(err)
				}
			}
			before := publicRequest(handler, http.MethodGet, path, nil)
			if before.Code != 200 || before.Header().Get("X-Robots-Tag") != robots || !strings.Contains(before.Body.String(), robots) || !strings.Contains(before.Body.String(), "Original Page body") ||
				!strings.Contains(before.Body.String(), `<meta name="description" content="The Page description">`) {
				t.Fatal("ordinary Page body missing before assignment")
			}
			f.page.IsPostsPage = true
			first := publicRequest(handler, http.MethodGet, path, http.Header{"If-None-Match": {before.Header().Get("ETag")}})
			cursor := "?after=" + encodeArchiveCursor(f.posts[0])
			const canonical = "https://public.example:8443" + path
			body, etag := first.Body.String(), first.Header().Get("ETag")
			if first.Code != 200 || !sharing(body) || !strings.Contains(body, "Newest Post") || strings.Contains(body, "Previous Post") ||
				strings.Contains(body, "Original Page body") || !strings.Contains(body, canonical+cursor) ||
				!strings.Contains(body, `<h1>Journal</h1>`) || !strings.Contains(body, `content="`+robots+`"`) ||
				!strings.Contains(body, `<title>Journal in search</title>`) || !strings.Contains(body, `<meta name="description" content="The Page description">`) ||
				!strings.Contains(body, `<meta property="og:site_name" content="Edition">`) || strings.Contains(body, "Site tagline") ||
				first.Header().Get("X-Robots-Tag") != robots || etag == "" {
				t.Fatalf("unexpected posts page: HTTP %d, %s", first.Code, body)
			}
			head := publicRequest(handler, http.MethodHead, path, http.Header{"If-None-Match": {etag}})
			if head.Code != 304 || head.Body.Len() != 0 {
				t.Fatal("conditional HEAD on the current archive lost its validator")
			}
			second := publicRequest(handler, http.MethodGet, path+cursor+"&utm_source=test", nil)
			body = second.Body.String()
			if second.Code != 200 || !sharing(body) || second.Header().Get("X-Robots-Tag") != robots || !strings.Contains(body, robots) || !strings.Contains(body, "Previous Post") || strings.Contains(body, "Newest Post") ||
				strings.Contains(body, `rel="next"`) || strings.Contains(body, "utm_source") ||
				!strings.Contains(body, `rel="canonical" href="`+canonical+cursor+`"`) {
				t.Fatalf("unexpected continuation: HTTP %d, %s", second.Code, body)
			}
			bad := publicRequest(handler, http.MethodGet, path+"?after=invalid", nil)
			if bad.Code != 400 {
				t.Fatalf("invalid continuation returned %d", bad.Code)
			}
			f.posts = nil
			empty := publicRequest(handler, http.MethodGet, path, http.Header{"If-None-Match": {etag}})
			if empty.Code != 200 || !strings.Contains(empty.Body.String(), "No published posts yet.") {
				t.Fatal("withdrawn Post survived revalidation")
			}
			f.failure = storage.ErrNotFound
			lost := publicRequest(handler, http.MethodGet, path, nil)
			if lost.Code != 404 || strings.Contains(lost.Body.String(), "Original Page body") {
				t.Fatal("lost archive assignment exposed stale content during lookup")
			}
			f.page.IsPostsPage, f.page.NoIndex = false, false
			after := publicRequest(handler, http.MethodGet, path, http.Header{"If-None-Match": {empty.Header().Get("ETag")}})
			if after.Code != 200 || !strings.Contains(after.Body.String(), "Original Page body") {
				t.Fatal("cleared assignment did not restore the Page")
			}
		})
	}
}

type canonicalPageFixture struct {
	postsPageFixture
	target uuid.UUID
	path   string
}

func (f *canonicalPageFixture) PublicCanonicalTarget(_ context.Context, _, _, id uuid.UUID) (string, error) {
	if id != f.target {
		return "", nil
	}
	return f.path, nil
}

func TestCanonicalPageFollowsMoves(t *testing.T) {
	f := &canonicalPageFixture{target: uuid.New()}
	article := storage.PublishedItem{ContentID: uuid.New(), Locale: "en", Title: "Copy", Path: "/en/copy", Revision: 1}
	f.page = storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: article, Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"canonical_content_id":"` + f.target.String() + `"}}`)}, TypeKey: "page"}
	handler := newTestPublic(t, uuid.New(), uuid.New(), f)
	for _, tc := range []struct{ target, want string }{{"/en/first", "/en/first"}, {"/en/moved", "/en/moved"}, {"", article.Path}, {"/en/cleared", article.Path}} {
		if tc.target == "/en/cleared" {
			f.page.Body = []byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)
		}
		f.path = tc.target
		response := publicRequest(handler, http.MethodGet, article.Path, nil)
		if response.Code != 200 || !strings.Contains(response.Body.String(), `rel="canonical" href="https://public.example:8443`+tc.want+`"`) {
			t.Fatalf("target %q got HTTP %d, %s", tc.target, response.Code, response.Body.String())
		}
	}
}
