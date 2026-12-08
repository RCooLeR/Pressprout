package httpserver

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type wordPressFeedFixture struct {
	articleFeedFixture
	site, host uuid.UUID
}

func (f *wordPressFeedFixture) WalkWordPressFeed(_ context.Context, site, host uuid.UUID, source string, begin func(string) error, emit func(string, storage.FeedEntry) error) error {
	if site != f.site || host != f.host || source != "source-site" {
		return storage.ErrNotFound
	}
	if err := begin("tag:old.example,2017:feed"); err != nil {
		return err
	}
	if err := emit(f.mode, f.row); err != nil {
		return err
	}
	return emit(storage.FeedContentLinks, storage.FeedEntry{PublishedItem: storage.PublishedItem{
		ContentID: uuid.MustParse("d373801f-6f7c-4db3-a9a7-3e51fc614493"), Title: "New article",
		Locale: "en", Path: "/en/native", PublishedAt: f.row.PublishedAt,
	}})
}

func TestWordPressSubscriptionIdentity(t *testing.T) {
	f := &wordPressFeedFixture{site: uuid.New(), host: uuid.New()}
	f.mode = storage.FeedContentFull
	f.row = storage.FeedEntry{PublishedItem: storage.PublishedItem{ContentID: uuid.New(), Title: "Архівний запис",
		Locale: "uk", Path: "/uk/changed-link", PublishedAt: time.Unix(100, 0).UTC()},
		RSSGUID: "https://old.example/?id=81&source=rss", RSSPermalink: true,
		AtomID: "tag:old.example,2017:ENTRY/81", Text: "Текст публікації"}
	h, err := newPublicHandler(f.site, f.host, "https://public.example:8443", f, PublicPageOptions{
		WordPressFeedSource: "source-site", WordPressFeedBase: "/network/science/",
	})
	if err != nil {
		t.Fatal(err)
	}
	home := "https://public.example:8443/network/science/"
	for _, format := range []string{"rss2", "atom"} {
		path := "/network/science/feed/" + format + "/"
		res := publicRequest(h, http.MethodGet, path, nil)
		if res.Code != 200 || res.Header().Get("Content-Language") != "" {
			t.Fatalf("mixed-language %s returned %d with Content-Language %q", format, res.Code, res.Header().Get("Content-Language"))
		}
		xmlBody := res.Body.Bytes()
		if format == "rss2" {
			var feed rssFeed
			if err := xml.Unmarshal(xmlBody, &feed); err != nil || len(feed.Channel.Items) != 2 {
				t.Fatalf("invalid RSS subscription: %v", err)
			}
			first, next := feed.Channel.Items[0], feed.Channel.Items[1]
			if feed.Channel.Link != home || first.GUID != (rssGUID{true, f.row.RSSGUID}) || first.Link != "https://public.example:8443/uk/changed-link" ||
				next.GUID.IsPermalink || !strings.HasSuffix(next.GUID.Value, "#pressprout-entry") {
				t.Fatal("RSS identity, membership or destination link changed")
			}
		} else {
			var feed atomFeed
			if err := xml.Unmarshal(xmlBody, &feed); err != nil || len(feed.Entries) != 2 || len(feed.Links) != 2 {
				t.Fatalf("invalid Atom subscription: %v", err)
			}
			if feed.ID != "tag:old.example,2017:feed" || feed.Links[0].Href != home+"feed/atom/" ||
				feed.Entries[0].ID != f.row.AtomID || !strings.Contains(string(xmlBody), `<entry xml:lang="uk">`) {
				t.Fatal("Atom lost its source identities, current self link or entry language")
			}
		}
		queryPath := "/network/science/index.php?feed=" + format
		etag := res.Header().Get("ETag")
		conditional := publicRequest(h, http.MethodHead, queryPath, http.Header{"If-None-Match": {etag}})
		if etag == "" || conditional.Code != http.StatusNotModified || conditional.Body.Len() != 0 {
			t.Fatalf("%s query and pretty aliases did not share an HTTP validator", format)
		}
		if res := publicRequest(h, http.MethodPost, queryPath, nil); res.Code != 405 || res.Header().Get("Allow") != "GET, HEAD" {
			t.Fatal("submission to a subscription URL should be rejected")
		}
	}
	// The same imported row can already have subscribers on a native
	// language feed. Their previously published UUID is its identity there.
	f.mode = storage.FeedContentLinks
	native := publicRequest(h, http.MethodGet, "/_pressprout/uk/feed.atom", nil)
	if native.Code != 200 || !strings.Contains(native.Body.String(), f.row.ContentID.URN()) || strings.Contains(native.Body.String(), f.row.AtomID) {
		t.Fatal("a captured WordPress identity changed the native subscription")
	}
}

func TestWordPressArticleFeedRoutes(t *testing.T) {
	origin := url.URL{Scheme: "https", Host: "example.test"}
	for _, base := range []string{"", "/network/science/", "/київ"} {
		f, err := newWordPressFeed(&wordPressFeedFixture{}, origin, "test", base)
		if err != nil {
			t.Fatal(err)
		}
		prefix := f.home.EscapedPath()
		for target, want := range map[string]string{
			"?feed=rss2": "feed.rss", "index.php?feed=atom": "feed.atom", "index.php/feed/": "feed.rss",
			"feed/rss2": "feed.rss", "rss2/": "feed.rss", "feed/atom/": "feed.atom", "atom": "feed.atom",
			"comments/feed/": "", "feed/rdf/": "", "feed/rss/": "", "feed//": "", "feed/?": "", "%66eed/": "",
			"?feed=rss2&p=7": "", "?feed=rss2&feed=atom": "", "category/news/feed/": "", "feed/atom/?paged=2": "",
		} {
			u, err := url.ParseRequestURI(prefix + target)
			if err != nil || f.format(u) != want {
				t.Fatalf("subscription alias %q should match %q", prefix+target, want)
			}
		}
	}
	for _, base := range []string{"//", "/science//", "/../science", "/two?sites", "science", "/encoded%2Fslash"} {
		if _, err := newWordPressFeed(&wordPressFeedFixture{}, origin, "test", base); err == nil {
			t.Errorf("accepted invalid source base %q", base)
		}
	}
}
