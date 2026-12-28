package app

import (
	"context"
	"encoding/xml"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/net/html"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSiteDiscussionFeedContract(t *testing.T) {
	dsn, database := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || dsn == "" {
		t.Skip("site discussion feed contract requires a disposable database")
	}
	if !regexp.MustCompile(`^ps_[0-9a-f]{32}$`).MatchString(database) {
		t.Fatal("expected a disposable storage contract database")
	}
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	checkBackupTestDSN(t, engine, dsn, database)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(storage.Migrate(ctx, engine, dsn))
	first, err := storage.Open(ctx, engine, dsn)
	check(err)
	defer first.Close()
	second, err := storage.Open(ctx, engine, dsn)
	check(err)
	defer second.Close()

	const origin = "https://discussion.example.test"
	const hostFeed = "/_pressprout/discussion/feed.rss"
	const englishFeed = "/_pressprout/discussion/feeds/en.rss"
	const ukrainianFeed = "/_pressprout/discussion/feeds/uk-UA.rss"
	const englishPath = "/en/discussion-feed"
	const ukrainianPath = "/uk-UA/discussion-feed"
	const hiddenText = "Pending visitor text stays private"
	site, host, typ, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, first, site)
	config := siteConfig{public: origin, themesDir: t.TempDir(), cacheEpoch: uuid.NewString()}
	// The WordPress comment feed addresses follow the import and discussion modules.
	turnOnModules(t, first, builtinmodules.Import, builtinmodules.Discussion)
	firstSite, err := siteHandler(ctx, site, host, first, config)
	check(err)
	secondSite, err := siteHandler(ctx, site, host, second, config)
	check(err)
	check(first.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "visitor", Key: "article", Label: "Article"}))

	request := func(handler http.Handler, method, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(method, origin+path, nil).WithContext(ctx))
		if rec.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, rec.Code, want, rec.Body)
		}
		return rec
	}
	for _, legacyPath := range []string{"/comments/feed/", "/?feed=comments-rss2"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			redirect := request(firstSite, method, legacyPath, http.StatusPermanentRedirect)
			if got := redirect.Header().Get("Location"); got != origin+hostFeed || redirect.Body.Len() != 0 {
				t.Fatalf("%s %s returned location %q and %d bytes", method, legacyPath, got, redirect.Body.Len())
			}
		}
		if res := request(firstSite, http.MethodPost, legacyPath, http.StatusMethodNotAllowed); res.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("%s allowed unexpected methods", legacyPath)
		}
		otherHost := httptest.NewRecorder()
		firstSite.ServeHTTP(otherHost, httptest.NewRequest(http.MethodGet, "https://other.example.test"+legacyPath, nil).WithContext(ctx))
		if otherHost.Code != http.StatusNotFound || otherHost.Header().Get("Location") != "" {
			t.Fatalf("legacy URL on a different host returned %d with %q", otherHost.Code, otherHost.Header().Get("Location"))
		}
		turnOffModules(t, first, builtinmodules.Import)
		_, err := second.ReadModules(ctx)
		check(err)
		withoutRedirect := httptest.NewRecorder()
		secondSite.ServeHTTP(withoutRedirect, httptest.NewRequest(http.MethodGet, origin+legacyPath, nil).WithContext(ctx))
		if withoutRedirect.Code == http.StatusPermanentRedirect && withoutRedirect.Header().Get("Location") == origin+hostFeed {
			t.Fatalf("%s redirected to the comment feed with the import module off", legacyPath)
		}
		turnOnModules(t, first, builtinmodules.Import)
		_, err = second.ReadModules(ctx)
		check(err)
	}
	change := func(content uuid.UUID) storage.PublicationChange {
		t.Helper()
		status, statusErr := first.ContentStatus(ctx, site, content)
		check(statusErr)
		return storage.PublicationChange{SiteID: site, ContentID: content, ActorID: actor, ExpectedVersion: status.Version}
	}
	publish := func(content uuid.UUID, revision int64, path, visibility string) {
		t.Helper()
		_, publishErr := first.Publish(ctx, storage.PublishInput{PublicationChange: change(content),
			HostID: host, Revision: revision, Path: path, Visibility: visibility})
		check(publishErr)
	}
	article := func(locale, path, title string) uuid.UUID {
		t.Helper()
		draft, draftErr := first.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor,
			Locale: locale, Title: title, Slug: "discussion-feed", Body: []byte(`[]`)})
		check(draftErr)
		publish(draft.ContentID, draft.Revision, path, "public")
		_, policyErr := first.SetDiscussionPolicy(ctx, storage.DiscussionPolicyChange{SiteID: site, ContentID: draft.ContentID,
			ActorID: actor, CommentsOpen: true})
		check(policyErr)
		return draft.ContentID
	}
	moderate := func(comment storage.DiscussionComment, status storage.DiscussionStatus) storage.DiscussionComment {
		t.Helper()
		updated, moderateErr := first.ModerateDiscussion(ctx, storage.DiscussionModeration{SiteID: site, ContentID: comment.ContentID,
			ID: comment.ID, ActorID: actor, Status: status, ExpectedVersion: comment.Version})
		check(moderateErr)
		return updated
	}
	submit := func(content uuid.UUID, body string) storage.DiscussionComment {
		t.Helper()
		check(first.SubmitDiscussion(ctx, storage.DiscussionSubmission{SiteID: site, HostID: host, ContentID: content,
			RequestID: uuid.New(), AuthorName: "Visitor", Body: body, ClientIP: netip.MustParseAddr("192.0.2.10")}))
		pending, listErr := second.ListDiscussion(ctx, storage.DiscussionQuery{SiteID: site, ContentID: content, Status: storage.DiscussionPending})
		check(listErr)
		if len(pending.Comments) != 1 || pending.Comments[0].Body != body {
			t.Fatalf("expected one pending visitor comment for %s", content)
		}
		return pending.Comments[0]
	}
	english := article("en", englishPath, "English discussion")
	ukrainian := article("uk-UA", ukrainianPath, "Ukrainian discussion")
	englishComment := moderate(submit(english, "English visitor text"), storage.DiscussionApproved)
	ukrainianComment := moderate(submit(ukrainian, "Ukrainian visitor text"), storage.DiscussionApproved)
	hidden := submit(english, hiddenText)
	commentPath := func(comment storage.DiscussionComment) string {
		return httpserver.DiscussionPrefix + comment.ContentID.String() + "/comments/" + comment.ID.String()
	}
	guids := make(map[uuid.UUID]string)
	feed := func(handler http.Handler, path, language string, want ...storage.DiscussionComment) {
		t.Helper()
		res := request(handler, http.MethodGet, path, http.StatusOK)
		head := request(handler, http.MethodHead, path, http.StatusOK)
		mediaType, _, mediaErr := mime.ParseMediaType(res.Header().Get("Content-Type"))
		if mediaErr != nil || mediaType != "application/rss+xml" || head.Body.Len() != 0 ||
			res.Header().Get("Content-Language") != language || head.Header().Get("Content-Language") != language ||
			head.Header().Get("Content-Type") != res.Header().Get("Content-Type") ||
			head.Header().Get("Content-Length") != strconv.Itoa(res.Body.Len()) {
			t.Fatalf("unexpected RSS GET/HEAD response for %s: %v and %v", path, res.Header(), head.Header())
		}
		if strings.Contains(res.Body.String(), hiddenText) || strings.Contains(res.Body.String(), hidden.ID.String()) {
			t.Fatalf("%s exposed a pending comment", path)
		}
		var doc struct {
			XMLName  xml.Name `xml:"rss"`
			Language *string  `xml:"channel>language"`
			Items    []struct {
				Link string `xml:"link"`
				GUID string `xml:"guid"`
			} `xml:"channel>item"`
		}
		check(xml.Unmarshal(res.Body.Bytes(), &doc))
		if language == "" && doc.Language != nil || language != "" && (doc.Language == nil || *doc.Language != language) {
			t.Fatalf("%s did not use the expected channel language %q", path, language)
		}
		if len(doc.Items) != len(want) {
			t.Fatalf("%s returned %d comments, want %d", path, len(doc.Items), len(want))
		}
		links := make(map[string]string, len(doc.Items))
		for _, item := range doc.Items {
			links[item.Link] = item.GUID
		}
		for _, comment := range want {
			link := origin + commentPath(comment)
			guid := links[link]
			if id, parseErr := uuid.Parse(guid); parseErr != nil || id == uuid.Nil {
				t.Fatalf("%s did not include the public comment permalink and a UUID GUID for %s: %v", path, comment.ID, links)
			}
			if previous := guids[comment.ID]; previous != "" && previous != guid {
				t.Fatalf("%s changed the GUID of comment %s from %s to %s", path, comment.ID, previous, guid)
			}
			guids[comment.ID] = guid
		}
	}
	for _, handler := range []http.Handler{firstSite, secondSite} {
		feed(handler, hostFeed, "", englishComment, ukrainianComment)
		feed(handler, englishFeed, "en", englishComment)
		feed(handler, ukrainianFeed, "uk-UA", ukrainianComment)
		request(handler, http.MethodGet, "/_pressprout/discussion/feeds/uk-ua.rss", http.StatusNotFound)
		for _, archive := range []struct{ locale, feed string }{{"en", englishFeed}, {"uk-UA", ukrainianFeed}} {
			page := request(handler, http.MethodGet, "/_pressprout/"+archive.locale+"/archive", http.StatusOK)
			if !hasDiscussionRSSAlternate(page.Body.String(), origin+archive.feed) && !hasDiscussionRSSAlternate(page.Body.String(), archive.feed) {
				t.Fatalf("%s archive did not advertise %s", archive.locale, archive.feed)
			}
		}
	}
	request(secondSite, http.MethodGet, commentPath(hidden), http.StatusNotFound)

	const movedPath = "/en/moved-discussion"
	next, err := first.SaveDraft(ctx, storage.SaveDraftInput{ContentID: english, TypeID: typ, EditorID: actor, ExpectedVersion: change(english).ExpectedVersion,
		Title: "Moved discussion", Slug: "moved-discussion", Body: []byte(`[]`)})
	check(err)
	publish(english, next.Revision, movedPath, "public")
	feed(secondSite, englishFeed, "en", englishComment)
	permalink := request(secondSite, http.MethodGet, commentPath(englishComment), http.StatusOK)
	if !strings.Contains(permalink.Body.String(), movedPath) {
		t.Fatal("comment permalink did not link to the current article URL")
	}
	request(secondSite, http.MethodGet, movedPath, http.StatusOK)

	moderate(englishComment, storage.DiscussionTrash)
	feed(secondSite, hostFeed, "", ukrainianComment)
	feed(secondSite, englishFeed, "en")
	request(secondSite, http.MethodGet, commentPath(englishComment), http.StatusNotFound)
	publish(ukrainian, 1, ukrainianPath, "private")
	feed(secondSite, hostFeed, "")
	feed(secondSite, ukrainianFeed, "uk-UA")
	request(secondSite, http.MethodGet, commentPath(ukrainianComment), http.StatusNotFound)
	publish(ukrainian, 1, ukrainianPath, "public")
	feed(secondSite, ukrainianFeed, "uk-UA", ukrainianComment)
	check(first.Unpublish(ctx, change(ukrainian)))
	feed(secondSite, hostFeed, "")
	feed(secondSite, ukrainianFeed, "uk-UA")
}

func hasDiscussionRSSAlternate(page, href string) bool {
	tokens := html.NewTokenizer(strings.NewReader(page))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return false
		case html.StartTagToken, html.SelfClosingTagToken:
			tag := tokens.Token()
			if tag.Data != "link" {
				continue
			}
			attrs := make(map[string]string, len(tag.Attr))
			for _, attr := range tag.Attr {
				attrs[attr.Key] = attr.Val
			}
			if attrs["rel"] == "alternate" && attrs["type"] == "application/rss+xml" && attrs["href"] == href {
				return true
			}
		}
	}
}
