package httpserver

import (
	"context"
	"encoding/xml"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type articleFeedFixture struct {
	collectionFixture
	mode string
	row  storage.FeedEntry
	fail error
}

type localizedFeedFixture struct {
	collectionFixture
	profiles map[string]storage.SiteProfile
}

func (f localizedFeedFixture) WalkPublicFeedWithProfile(_ context.Context, _, _ uuid.UUID, locale string, begin func(storage.SiteProfile) error, _ func(string, storage.FeedEntry) error) error {
	// A new site can name its subscription before publishing the first article.
	return begin(f.profiles[locale])
}

func TestEmptyLocalizedFeedProfile(t *testing.T) {
	profiles := map[string]storage.SiteProfile{"uk": {SiteTitle: "Море & <берег>", Tagline: "Листи з узбережжя"}}
	handler := newTestPublic(t, uuid.New(), uuid.New(), localizedFeedFixture{profiles: profiles})
	for _, format := range []string{"rss", "atom"} {
		path := collectionPrefix + "uk/feed." + format
		profile := profiles["uk"]
		result := publicRequest(handler, http.MethodGet, path, nil)
		if result.Code != 200 || result.Header().Get("Content-Language") != "uk" {
			t.Fatalf("%s: %d, %v", path, result.Code, result.Header())
		}
		tag := result.Header().Get("ETag")
		var id string
		if format == "rss" {
			var feed rssFeed
			if err := xml.Unmarshal(result.Body.Bytes(), &feed); err != nil || feed.Channel.Title != profile.SiteTitle || feed.Channel.Description != profile.Tagline || len(feed.Channel.Items) != 0 {
				t.Fatalf("unexpected RSS channel: %+v, %v", feed.Channel, err)
			}
		} else {
			var feed atomFeed
			if err := xml.Unmarshal(result.Body.Bytes(), &feed); err != nil || feed.Title != profile.SiteTitle || feed.Author.Name != profile.SiteTitle || !strings.Contains(result.Body.String(), "<generator>Pressprout</generator>") || feed.Subtitle != profile.Tagline || len(feed.Entries) != 0 || feed.ID == "" {
				t.Fatalf("unexpected Atom metadata: %+v, %v", feed, err)
			}
			id = feed.ID
		}
		if tag == "" || publicRequest(handler, http.MethodHead, path, http.Header{"If-None-Match": {tag}}).Code != 304 {
			t.Fatal("unchanged profile did not revalidate")
		}
		english := publicRequest(handler, http.MethodGet, collectionPrefix+"en/feed."+format, nil)
		if english.Code != 200 || !strings.Contains(english.Body.String(), "<title>"+articleArchiveTitle("en")+"</title>") || strings.Contains(english.Body.String(), profile.Tagline) {
			t.Fatal("English subscription used another language's profile")
		}
		delete(profiles, "uk")
		reset := publicRequest(handler, http.MethodGet, path, http.Header{"If-None-Match": {tag}})
		if reset.Code != 200 || reset.Header().Get("ETag") == tag || strings.Contains(reset.Body.String(), profile.Tagline) ||
			!strings.Contains(reset.Body.String(), "<title>"+articleArchiveTitle("uk")+"</title>") {
			t.Fatal("clearing a profile did not restore the default subscription")
		}
		if format == "atom" {
			var feed atomFeed
			if err := xml.Unmarshal(reset.Body.Bytes(), &feed); err != nil || feed.ID != id || feed.Author.Name != "Editorial team" || feed.Subtitle != "" {
				t.Fatal("clearing the profile changed Atom identity or left its subtitle")
			}
		}
		profiles["uk"] = profile
	}
}

func (f *articleFeedFixture) WalkPublicFeed(_ context.Context, _, _ uuid.UUID, _ string, emit func(string, storage.FeedEntry) error) error {
	entry := f.row
	if entry.Summary == "" {
		entry.Summary = content.SyndicationExcerpt(entry.Text)
	}
	if err := emit(f.mode, entry); err != nil {
		return err
	}
	return f.fail
}

func TestAuthoredArticleFeedSummary(t *testing.T) {
	manual := "<em>Authored editor's & notes</em>\n\n" + strings.Repeat("Довгий текст ", 60) + "final word"
	f := &wordPressFeedFixture{site: uuid.New(), host: uuid.New()}
	f.row = storage.FeedEntry{PublishedItem: storage.PublishedItem{
		ContentID: uuid.New(), Path: "/uk/text", Locale: "uk", Title: "Article",
	}, Summary: manual}
	h, err := newPublicHandler(f.site, f.host, "https://public.example:8443", f, PublicPageOptions{WordPressFeedSource: "source-site"})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/_pressprout/uk/feed.rss", "/_pressprout/uk/feed.atom", "/feed/rss2/", "/feed/atom/"} {
		for _, mode := range []string{storage.FeedContentLinks, storage.FeedContentExcerpt, storage.FeedContentFull} {
			for _, body := range []string{"", "Published article body"} {
				f.mode, f.row.Text = mode, body
				res := publicRequest(h, http.MethodGet, path, nil)
				if res.Code != 200 {
					t.Fatalf("%s %s returned HTTP %d", path, mode, res.Code)
				}
				wantSummary, wantBody := manual, body
				if mode == storage.FeedContentLinks {
					wantSummary = ""
				}
				if mode != storage.FeedContentFull {
					wantBody = ""
				}
				if strings.Contains(path, "atom") {
					var feed atomFeed
					if err := xml.Unmarshal(res.Body.Bytes(), &feed); err != nil || len(feed.Entries) == 0 {
						t.Fatalf("%s has no readable Atom entries: %v", path, err)
					}
					item := feed.Entries[0]
					if (wantSummary == "" && item.Summary != nil) ||
						(wantSummary != "" && (item.Summary == nil || item.Summary.Text != wantSummary || item.Summary.Type != "text")) ||
						(wantBody == "" && item.Content != nil) ||
						(wantBody != "" && (item.Content == nil || item.Content.Text != wantBody || item.Content.Type != "text")) {
						t.Fatalf("%s %s emitted the wrong Atom summary or content", path, mode)
					}
				} else {
					var feed struct {
						Items []struct {
							Description string `xml:"description"`
							HTML        string `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
						} `xml:"channel>item"`
					}
					if err := xml.Unmarshal(res.Body.Bytes(), &feed); err != nil || len(feed.Items) == 0 {
						t.Fatalf("%s has no readable RSS items: %v", path, err)
					}
					item := feed.Items[0]
					if wantBody != "" {
						wantBody = "<p>" + wantBody + "</p>"
					}
					if item.Description != html.EscapeString(wantSummary) || item.HTML != wantBody {
						t.Fatalf("%s %s emitted the wrong RSS description or content", path, mode)
					}
				}
			}
		}
	}
}

func TestArticleFeedContentAndValidators(t *testing.T) {
	const first = "2 < 3 & 5 > 4. <em>Literal markup</em>"
	const end = "Останній абзац."
	row := storage.FeedEntry{PublishedItem: storage.PublishedItem{ContentID: uuid.New(), Path: "/uk/text",
		Locale: "uk", Title: "Текст", PublishedAt: time.Unix(70, 0).UTC()}}
	row.Text = first + "\n\n" + strings.Repeat("слово ", 72) + end
	f := &articleFeedFixture{row: row}
	handler := newTestPublic(t, uuid.New(), uuid.New(), f)
	for _, format := range []string{"rss", "atom"} {
		path := collectionPrefix + "uk/feed." + format
		etag := ""
		for _, mode := range []string{storage.FeedContentLinks, storage.FeedContentExcerpt, storage.FeedContentFull} {
			f.mode = mode
			result := publicRequest(handler, http.MethodGet, path, http.Header{"If-None-Match": {etag}})
			if result.Code != 200 || len(result.Body.Bytes()) == 0 || result.Header().Get("ETag") == etag {
				t.Fatalf("%s %s did not replace the previous representation: %d", format, mode, result.Code)
			}
			etag = result.Header().Get("ETag")
			head := publicRequest(handler, http.MethodHead, path, http.Header{"If-None-Match": {etag}})
			if head.Code != 304 || head.Body.Len() != 0 || head.Header().Get("Content-Language") != "uk" {
				t.Fatalf("%s %s invalid conditional HEAD", format, mode)
			}
			if format == "rss" {
				var feed struct {
					Item struct {
						Description string `xml:"description"`
						HTML        string `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
					} `xml:"channel>item"`
				}
				if err := xml.Unmarshal(result.Body.Bytes(), &feed); err != nil {
					t.Fatal(err)
				}
				item := feed.Item
				if mode == storage.FeedContentLinks && (item.Description != "" || item.HTML != "") ||
					mode != storage.FeedContentLinks && (html.UnescapeString(item.Description) != content.SyndicationExcerpt(row.Text) || strings.Contains(item.Description, "<em>")) ||
					mode == storage.FeedContentFull && (!strings.Contains(item.HTML, "<p>"+html.EscapeString(first)+"</p>") || !strings.Contains(item.HTML, end)) ||
					mode != storage.FeedContentFull && item.HTML != "" {
					t.Fatalf("unexpected RSS item for %s: %+v", mode, item)
				}
			} else {
				var feed atomFeed
				if err := xml.Unmarshal(result.Body.Bytes(), &feed); err != nil || len(feed.Entries) != 1 {
					t.Fatalf("invalid Atom document: %v", err)
				}
				item := feed.Entries[0]
				if mode != storage.FeedContentLinks {
					if item.Summary == nil || item.Summary.Text != content.SyndicationExcerpt(row.Text) || item.Summary.Type != "text" {
						t.Fatal("Atom did not expose a plain-text excerpt")
					}
				} else if item.Summary != nil {
					t.Fatal("unexpected Atom summary")
				}
				if mode == storage.FeedContentFull {
					if item.Content == nil || item.Content.Text != row.Text || item.Content.Type != "text" {
						t.Fatal("Atom changed the published full text")
					}
				} else if item.Content != nil {
					t.Fatal("unexpected Atom content")
				}
			}
		}
	}
}

func TestArticleFeedSpillAndFailure(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	f := &articleFeedFixture{mode: storage.FeedContentFull, row: storage.FeedEntry{
		PublishedItem: storage.PublishedItem{ContentID: uuid.New(), Path: "/en/large", Locale: "en", Title: "Long read"},
		Text:          strings.Repeat("Some text. ", feedMemoryLimit/8) + "The complete final paragraph.",
	}}
	handler := newTestPublic(t, uuid.New(), uuid.New(), f)
	path := collectionPrefix + "en/feed.rss"
	response := publicRequest(handler, http.MethodGet, path, nil)
	if response.Code != 200 || response.Body.Len() <= feedMemoryLimit ||
		response.Header().Get("Content-Length") != strconv.Itoa(response.Body.Len()) || !strings.Contains(response.Body.String(), "The complete final paragraph.") {
		t.Fatal("large feed was truncated")
	}
	f.fail = errors.New("snapshot commit failed")
	failed := publicRequest(handler, http.MethodGet, path, http.Header{"If-None-Match": {response.Header().Get("ETag")}})
	if failed.Code != 503 || failed.Header().Get("ETag") != "" || strings.Contains(failed.Body.String(), "Some text.") {
		t.Fatal("partial feed or a successful validator escaped after a failed snapshot")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("feed response left a temporary file: %v, %v", files, err)
	}
}

type busyFeedFixture struct {
	collectionFixture
	started chan struct{}
	release chan struct{}
}

func (f busyFeedFixture) WalkPublicFeed(ctx context.Context, _, _ uuid.UUID, _ string, _ func(string, storage.FeedEntry) error) error {
	select {
	case f.started <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-f.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestFeedBuildLimitHonorsCanceledWaiters(t *testing.T) {
	f := busyFeedFixture{started: make(chan struct{}, 1), release: make(chan struct{})}
	h := newTestPublic(t, uuid.New(), uuid.New(), f).(*publicHandler)
	// With the single slot occupied, a canceled subscriber must never open
	// another read snapshot or prevent a later subscriber from being served.
	h.feedSlots = make(chan struct{}, 1)
	path := collectionPrefix + "en/feed.atom"
	done := make(chan int, 1)
	go func() { done <- publicRequest(h, http.MethodGet, path, nil).Code }()
	select {
	case <-f.started:
	case status := <-done:
		t.Fatalf("request exited before reaching storage: HTTP %d", status)
	case <-time.After(3 * time.Second):
		close(f.release)
		t.Fatal("first subscriber did not enter storage")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	req.Host = "public.example:8443"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	close(f.release)
	if status := <-done; status != 200 || w.Code != 503 {
		t.Fatalf("active request returned %d, canceled waiter returned %d", status, w.Code)
	}
	if next := publicRequest(h, http.MethodGet, path, nil); next.Code != 200 {
		t.Fatalf("next subscriber returned %d", next.Code)
	}
}
