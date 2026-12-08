package httpserver

import (
	"context"
	"encoding/xml"
	"html"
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

func TestPublicDiscussionFeed(t *testing.T) {
	const origin = "https://public.example:8443"
	site, host, edition, closed, empty := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	newest, older := uuid.New(), uuid.New()
	instant := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	const title, author, body = "Article <section> & more", "Visitor & Co", "<strong>Source markup</strong> & literal &lt;b&gt;"
	reads := 0
	fixture := publicDiscussionFixture(func(gotSite, gotHost, id uuid.UUID, after *storage.DiscussionCursor, limit int) (storage.PublicDiscussionPage, error) {
		reads++
		if gotSite != site || gotHost != host || after != nil || limit != discussionPageSize {
			t.Fatalf("unexpected feed scope: %v/%v after=%v limit=%d", gotSite, gotHost, after, limit)
		}
		switch id {
		case edition, closed:
			return storage.PublicDiscussionPage{Title: title, Locale: "uk-UA", Path: "/uk/article", Open: id == edition,
				Comments: []storage.PublicDiscussionComment{
					{ID: newest, Body: body, AuthorName: author, CreatedAt: instant, Kind: storage.DiscussionCommentKind},
					{ID: older, Body: "Older reply", CreatedAt: instant.Add(-time.Hour), Kind: storage.DiscussionCommentKind, ParentID: newest},
				}, Next: &storage.DiscussionCursor{ID: older, CreatedAt: instant.Add(-time.Hour)}}, nil
		case empty:
			return storage.PublicDiscussionPage{Title: title, Locale: "uk-UA", Path: "/uk/article", Open: true}, nil
		default:
			return storage.PublicDiscussionPage{}, storage.ErrNotFound
		}
	})
	handler, err := newDiscussionWithThemes(site, host, origin, fixture, func(context.Context) (*rendering.Renderer, error) {
		t.Fatal("RSS feed attempted to load a theme")
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	getFeed := func(id uuid.UUID) (*httptest.ResponseRecorder, rssFeed) {
		t.Helper()
		res := publicRequest(handler, http.MethodGet, discussionPath(id)+discussionFeedSuffix, nil)
		if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "application/rss+xml; charset=utf-8" ||
			res.Header().Get("Content-Language") != "uk-UA" || res.Header().Get("Cache-Control") != "no-store" ||
			res.Header().Get("X-Robots-Tag") != "noindex, nofollow" || !strings.HasPrefix(res.Body.String(), xml.Header) {
			t.Fatalf("feed response = %d %v %s", res.Code, res.Header(), res.Body.String())
		}
		var feed rssFeed
		if err := xml.Unmarshal(res.Body.Bytes(), &feed); err != nil {
			t.Fatal(err)
		}
		if feed.Version != "2.0" || feed.Channel.Link != origin+discussionPath(id) ||
			feed.Channel.Title != title || feed.Channel.Description != title || feed.Channel.Language != "uk-UA" {
			t.Fatalf("feed metadata = %+v", feed)
		}
		return res, feed
	}
	res, feed := getFeed(edition)
	items := feed.Channel.Items
	if len(items) != 2 || items[0].Title != author || items[0].GUID.Value != newest.URN() || items[0].GUID.IsPermalink ||
		items[0].Link != origin+discussionCommentPath(edition, newest) || items[0].PubDate != instant.Format(time.RFC1123Z) ||
		items[1].GUID.Value != older.URN() {
		t.Fatalf("feed items = %+v", items)
	}
	if items[0].Description != html.EscapeString(body) || html.UnescapeString(items[0].Description) != body ||
		strings.Contains(items[0].Description, "<strong>") {
		t.Fatalf("RSS description can interpret visitor text as HTML: %s", items[0].Description)
	}
	path := discussionPath(edition) + discussionFeedSuffix
	head := publicRequest(handler, http.MethodHead, path, nil)
	if head.Code != http.StatusOK || head.Header().Get("Content-Type") != res.Header().Get("Content-Type") ||
		head.Header().Get("Content-Length") != strconv.Itoa(res.Body.Len()) || head.Body.Len() != 0 {
		t.Fatalf("feed HEAD = %d %v %q", head.Code, head.Header(), head.Body.String())
	}
	if _, feed := getFeed(closed); len(feed.Channel.Items) != 2 {
		t.Fatal("closed feed lost approved comments")
	}
	if _, feed := getFeed(empty); len(feed.Channel.Items) != 0 {
		t.Fatal("open empty feed published an unexpected item")
	}
	notFound := publicRequest(handler, http.MethodGet, discussionPath(uuid.New())+discussionFeedSuffix, nil)
	if notFound.Code != http.StatusNotFound {
		t.Fatalf("ineligible feed = %d", notFound.Code)
	}
	for _, target := range []string{path + "?", path + "?after=x", path + "/", strings.Replace(path, "/feed", "/%66eed", 1),
		DiscussionPrefix + strings.ToUpper(edition.String()) + discussionFeedSuffix,
		DiscussionPrefix + uuid.Nil.String() + discussionFeedSuffix,
	} {
		res := publicRequest(handler, http.MethodGet, target, nil)
		if res.Code != http.StatusNotFound {
			t.Fatalf("noncanonical feed %s = %d", target, res.Code)
		}
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodOptions} {
		res := publicRequest(handler, method, path, nil)
		if res.Code != http.StatusMethodNotAllowed || res.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("feed %s = %d %v", method, res.Code, res.Header())
		}
	}
	wrongHost := httptest.NewRecorder()
	handler.ServeHTTP(wrongHost, httptest.NewRequest(http.MethodGet, "https://other.example"+path, nil))
	if wrongHost.Code != http.StatusNotFound || wrongHost.Header().Get("X-Robots-Tag") != "noindex, nofollow" || reads != 5 {
		t.Fatalf("feed scope response = %d %v with %d reads", wrongHost.Code, wrongHost.Header(), reads)
	}
}

type discussionFeedFixture struct {
	publicDiscussionFixture
	list func(uuid.UUID, uuid.UUID, string, int) ([]storage.PublicDiscussionFeedItem, error)
}

func (f discussionFeedFixture) ListPublicDiscussionFeed(_ context.Context, site, host uuid.UUID, locale string, limit int) ([]storage.PublicDiscussionFeedItem, error) {
	return f.list(site, host, locale, limit)
}

func TestPublicDiscussionCollectionFeed(t *testing.T) {
	const origin = "https://public.example:8443"
	site, host, first, second, comment := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	instant := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	const article, author, body = "Article & More", "<Visitor>", "<b>Body</b> & literal"
	rows := []storage.PublicDiscussionFeedItem{
		{ContentID: first, ID: comment, ArticleTitle: article, AuthorName: author, Body: body, CreatedAt: instant},
		{ContentID: second, ID: comment, ArticleTitle: "Інша стаття", Body: "Коментар", CreatedAt: instant.Add(-time.Hour)},
	}
	reads := 0
	fixture := discussionFeedFixture{list: func(gotSite, gotHost uuid.UUID, locale string, limit int) ([]storage.PublicDiscussionFeedItem, error) {
		reads++
		if gotSite != site || gotHost != host || limit != discussionPageSize {
			t.Fatalf("unexpected feed scope: %v/%v limit=%d", gotSite, gotHost, limit)
		}
		switch locale {
		case "":
			return rows, nil
		case "uk-UA":
			return rows[1:], nil
		case "en":
			return nil, nil
		default:
			t.Fatalf("unexpected locale %q", locale)
			return nil, nil
		}
	}}
	handler, err := newDiscussionWithThemes(site, host, origin, fixture, func(context.Context) (*rendering.Renderer, error) {
		t.Fatal("RSS feed attempted to load a theme")
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	base, err := ParseOrigin(origin)
	if err != nil {
		t.Fatal(err)
	}
	mixedPath := DiscussionPrefix + "feed.rss"
	ukPath := DiscussionPrefix + "feeds/uk-UA.rss"
	getFeed := func(locale, path, link, title string) (*httptest.ResponseRecorder, []rssItem) {
		t.Helper()
		if url := discussionCollectionFeedURL(*base, locale); url != origin+path {
			t.Fatalf("discovery URL = %q, want %q", url, origin+path)
		}
		res := publicRequest(handler, http.MethodGet, path, nil)
		if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "application/rss+xml; charset=utf-8" ||
			res.Header().Get("Content-Language") != locale || res.Header().Get("Cache-Control") != "no-store" ||
			res.Header().Get("X-Robots-Tag") != "noindex, nofollow" || res.Header().Get("ETag") != "" {
			t.Fatalf("feed response = %d %v %s", res.Code, res.Header(), res.Body.String())
		}
		if locale == "" && strings.Contains(res.Body.String(), "<language") {
			t.Fatal("sitewide feed emitted a language")
		}
		var feed rssFeed
		if err := xml.Unmarshal(res.Body.Bytes(), &feed); err != nil {
			t.Fatal(err)
		}
		if feed.Version != "2.0" || feed.Channel.Link != origin+link || feed.Channel.Language != locale ||
			feed.Channel.Title != title || feed.Channel.Description != title {
			t.Fatalf("feed metadata = %+v", feed)
		}
		return res, feed.Channel.Items
	}
	res, mixed := getFeed("", mixedPath, recentDiscussionPath, "Recent comments")
	_, uk := getFeed("uk-UA", ukPath, "/_pressprout/uk-UA/archive", "Останні коментарі")
	_, en := getFeed("en", DiscussionPrefix+"feeds/en.rss", "/_pressprout/en/archive", "Recent comments")
	if len(mixed) != 2 || len(uk) != 1 || len(en) != 0 {
		t.Fatalf("feed items = mixed %+v, uk %+v, en %+v", mixed, uk, en)
	}
	if mixed[0].GUID.Value == "" || mixed[0].GUID.IsPermalink || mixed[0].GUID == mixed[1].GUID || mixed[1] != uk[0] ||
		mixed[0].Link != origin+discussionCommentPath(first, comment) || uk[0].Link != origin+discussionCommentPath(second, comment) ||
		mixed[0].Title != author+" — "+article || uk[0].Title != rows[1].ArticleTitle ||
		mixed[0].PubDate != instant.Format(time.RFC1123Z) || mixed[0].Description != html.EscapeString(body) {
		t.Fatalf("feed item fields = %+v", mixed)
	}
	head := publicRequest(handler, http.MethodHead, mixedPath, nil)
	if head.Code != http.StatusOK || head.Header().Get("Content-Type") != res.Header().Get("Content-Type") ||
		head.Header().Get("Content-Length") != strconv.Itoa(res.Body.Len()) || head.Body.Len() != 0 {
		t.Fatalf("feed HEAD = %d %v %q", head.Code, head.Header(), head.Body.String())
	}
	for _, path := range []string{mixedPath, ukPath} {
		response := publicRequest(handler, http.MethodPost, path, nil)
		if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("POST to %s = %d %v", path, response.Code, response.Header())
		}
	}
	for _, path := range []string{mixedPath + "?", mixedPath + "/", mixedPath + "?after=x", ukPath + "?after=x", ukPath + "/",
		DiscussionPrefix + "%66eed.rss", DiscussionPrefix + "feeds/uk-ua.rss", DiscussionPrefix + "feeds/%75k-UA.rss",
		DiscussionPrefix + "feeds/.rss", DiscussionPrefix + "feeds/en/feed.rss"} {
		response := publicRequest(handler, http.MethodGet, path, nil)
		if response.Code != http.StatusNotFound {
			t.Fatalf("noncanonical feed %s = %d", path, response.Code)
		}
	}
	wrongHost := httptest.NewRecorder()
	handler.ServeHTTP(wrongHost, httptest.NewRequest(http.MethodGet, "https://other.example"+mixedPath, nil))
	if wrongHost.Code != http.StatusNotFound || wrongHost.Header().Get("Cache-Control") != "no-store" || reads != 4 {
		t.Fatalf("feed scope response = %d %v with %d reads", wrongHost.Code, wrongHost.Header(), reads)
	}
}

func TestRecentDiscussion(t *testing.T) {
	const origin = "https://public.example:8443"
	site, host, edition, comment := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	rows := []storage.PublicDiscussionFeedItem{{
		ContentID: edition, ID: comment, ArticleTitle: "Новини & more", AuthorName: "<Visitor>",
		Body: "  Plain\n<em>text</em>  & more ", CreatedAt: time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC),
	}, {
		ContentID: edition, ID: uuid.New(), ArticleTitle: "Second", Body: " \n\t",
		CreatedAt: time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC),
	}}
	reads := 0
	fixture := discussionFeedFixture{list: func(gotSite, gotHost uuid.UUID, locale string, limit int) ([]storage.PublicDiscussionFeedItem, error) {
		reads++
		if gotSite != site || gotHost != host || locale != "" || limit != discussionPageSize {
			t.Fatalf("unexpected public read scope: %v/%v %q %d", gotSite, gotHost, locale, limit)
		}
		return rows, nil
	}}
	theme, err := defaultCurrentTheme()
	if err != nil {
		t.Fatal(err)
	}
	handler, err := newDiscussionWithThemes(site, host, origin, fixture, theme)
	if err != nil {
		t.Fatal(err)
	}
	get := publicRequest(handler, http.MethodGet, recentDiscussionPath, nil)
	if get.Code != http.StatusOK || get.Header().Get("Content-Type") != "text/html; charset=utf-8" ||
		get.Header().Get("Cache-Control") != "no-store" || get.Header().Get("ETag") != "" ||
		get.Header().Get("X-Robots-Tag") != "noindex, nofollow" {
		t.Fatalf("recent response = %d %v", get.Code, get.Header())
	}
	body := get.Body.String()
	for _, needle := range []string{
		"<h1>Recent comments</h1>",
		`rel="canonical" href="` + origin + recentDiscussionPath + `"`,
		`rel="alternate" type="application/rss+xml" href="` + origin + SiteDiscussionFeedPath + `"`,
		`<a href="` + origin + SiteDiscussionFeedPath + `">Recent comments (all languages) RSS</a>`,
		`<a href="` + origin + discussionCommentPath(edition, comment) + `">&lt;Visitor&gt; — Новини &amp; more</a>`,
		`<time datetime="2026-11-24T12:00:00Z">2026-11-24</time>`,
		`<p>Plain &lt;em&gt;text&lt;/em&gt; &amp; more</p>`,
	} {
		if !strings.Contains(body, needle) {
			t.Errorf("missing %q in %s", needle, body)
		}
	}
	if strings.Contains(body, "<Visitor>") || strings.Contains(body, "<em>text</em>") || strings.Count(body, "<p>") != 1 {
		t.Fatalf("unexpected comment content: %s", body)
	}
	head := publicRequest(handler, http.MethodHead, recentDiscussionPath, nil)
	if head.Code != http.StatusOK || head.Header().Get("Content-Length") != strconv.Itoa(get.Body.Len()) ||
		head.Header().Get("Cache-Control") != "no-store" || head.Body.Len() != 0 {
		t.Fatalf("recent HEAD = %d %v %q", head.Code, head.Header(), head.Body.String())
	}
	rows = nil // The prior item was withdrawn.
	empty := publicRequest(handler, http.MethodGet, recentDiscussionPath, http.Header{"If-None-Match": {"*"}})
	if empty.Code != http.StatusOK || empty.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(empty.Body.String(), "<p>No comments yet.</p>") ||
		strings.Contains(empty.Body.String(), comment.String()) {
		t.Fatalf("recent empty = %d %v %s", empty.Code, empty.Header(), empty.Body.String())
	}
	post := publicRequest(handler, http.MethodPost, recentDiscussionPath, nil)
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("recent POST = %d %v", post.Code, post.Header())
	}
	for _, path := range []string{recentDiscussionPath + "?", recentDiscussionPath + "?after=x", recentDiscussionPath + "/", DiscussionPrefix + "%72ecent"} {
		response := publicRequest(handler, http.MethodGet, path, nil)
		if response.Code != http.StatusNotFound {
			t.Fatalf("noncanonical recent path %s = %d", path, response.Code)
		}
	}
	wrongHost := httptest.NewRecorder()
	handler.ServeHTTP(wrongHost, httptest.NewRequest(http.MethodGet, "https://other.example"+recentDiscussionPath, nil))
	if wrongHost.Code != http.StatusNotFound || reads != 3 {
		t.Fatalf("recent scope = %d with %d reads", wrongHost.Code, reads)
	}
}

func TestRecentCommentExcerpt(t *testing.T) {
	for _, tt := range []struct{ body, want string }{
		{" \u00a0\t\r\n ", ""},
		{strings.Repeat("ї", 160), strings.Repeat("ї", 160)},
		{strings.Repeat("ї", 159) + " іще", strings.Repeat("ї", 159) + "…"},
		{strings.Repeat("ї", 158) + " іще", strings.Repeat("ї", 158) + "…"},
	} {
		if got := recentCommentExcerpt(tt.body); got != tt.want {
			t.Errorf("excerpt = %q, want %q", got, tt.want)
		}
	}
}
