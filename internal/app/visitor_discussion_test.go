package app

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestVisitorDiscussionContract(t *testing.T) {
	ctx, first, _ := restoreDB(t, true)
	engine, dsn := os.Getenv("PRESSPROUT_TEST_ENGINE"), os.Getenv("PRESSPROUT_TEST_DSN")
	second, err := storage.Open(ctx, storage.Engine(engine), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	site, host, typ, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, first, site)
	const origin, articlePath = "https://discussion.example.test", "/en/native-discussion"
	config := siteConfig{public: origin, themesDir: t.TempDir(), cacheEpoch: uuid.NewString()}
	firstSite, err := siteHandler(ctx, site, host, first, config)
	check(err)
	secondSite, err := siteHandler(ctx, site, host, second, config)
	check(err)
	proxies, err := httpserver.ParseTrustedProxies([]string{"192.0.2.10"})
	check(err)
	proxiedSite := proxies.Handler(secondSite)

	check(first.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "visitor", Key: "article", Label: "Article"}))
	draft, err := first.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Native discussion", Slug: "native-discussion", Body: []byte("[]")})
	check(err)
	_, err = first.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{
		SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version,
	}, HostID: host, Revision: draft.Revision, Path: articlePath, Visibility: "public"})
	check(err)
	thread := httpserver.DiscussionPrefix + draft.ContentID.String()

	get := func(handler http.Handler, path string, want int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, origin+path, nil).WithContext(ctx)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("GET %s returned %d, want %d: %s", path, rec.Code, want, rec.Body.String())
		}
		return rec.Body.String()
	}
	if article := get(firstSite, articlePath, http.StatusOK); strings.Contains(article, thread) {
		t.Fatal("native article linked to discussion before it was opened")
	}
	get(firstSite, thread, http.StatusNotFound)
	policyChange := storage.DiscussionPolicyChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, CommentsOpen: true}
	policy, err := second.SetDiscussionPolicy(ctx, policyChange)
	check(err)
	if article := get(firstSite, articlePath, http.StatusOK); !strings.Contains(article, `href="`+thread+`"`) {
		t.Fatal("native article did not link to its newly open discussion")
	}

	dsnFile := filepath.Join(t.TempDir(), "dsn")
	check(os.WriteFile(dsnFile, []byte(dsn), 0o600))
	rates := func(action string, flags ...string) (storage.DiscussionRatePolicy, error) {
		t.Helper()
		args := []string{"pressprout", "--engine", engine, "--dsn-file", dsnFile,
			"discussion", "limits", action, "--site-id", site.String()}
		var result storage.DiscussionRatePolicy
		var output bytes.Buffer
		if err := Run(ctx, append(args, flags...), &output); err != nil {
			return result, err
		}
		err := json.Unmarshal(output.Bytes(), &result)
		return result, err
	}
	defaultLimits, err := rates("show")
	check(err)
	version := strconv.FormatInt(defaultLimits.Version, 10)
	limits, err := rates("set", "--expected-version", version, "--client", "2", "--site", "5")
	check(err)
	if limits != (storage.DiscussionRatePolicy{ClientLimit: 2, SiteLimit: 5, Version: defaultLimits.Version + 1}) {
		t.Fatalf("unexpected CLI limit update: %+v", limits)
	}
	if _, err := rates("set", "--expected-version", version, "--client", "3", "--site", "6"); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("stale CLI limit update returned %v", err)
	}
	saved, err := rates("show")
	check(err)
	if saved != limits {
		t.Fatalf("CLI reread returned %+v, want %+v", saved, limits)
	}

	formInputs := regexp.MustCompile(`name="request_id" value="([a-f0-9-]+)">\s*<input type="hidden" name="parent_id" value="([^"]*)"`)
	form := func(handler http.Handler, parent, body string) url.Values {
		t.Helper()
		page := get(handler, thread, http.StatusOK)
		if !strings.Contains(page, `<form method="post" action="`+thread+`">`) {
			t.Fatal("discussion form action did not match its origin-relative route")
		}
		for _, fields := range formInputs.FindAllStringSubmatch(page, -1) {
			if fields[2] == parent {
				_, err := uuid.Parse(fields[1])
				check(err)
				return url.Values{"request_id": {fields[1]}, "parent_id": {parent},
					"author_name": {"Visitor Name"}, "body": {body}}
			}
		}
		t.Fatalf("discussion form for parent %q was missing", parent)
		return nil
	}
	post := func(handler http.Handler, data url.Values, submittedOrigin, forwarded string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, origin+thread, strings.NewReader(data.Encode())).WithContext(ctx)
		req.RemoteAddr = "192.0.2.10:34567"
		req.Header.Set("Origin", submittedOrigin)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if forwarded != "" {
			req.Header.Set("X-Forwarded-For", forwarded)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	assertPost := func(rec *httptest.ResponseRecorder, want int) {
		t.Helper()
		if rec.Code != want {
			t.Fatalf("POST returned %d, want %d: %s", rec.Code, want, rec.Body.String())
		}
		switch want {
		case http.StatusSeeOther:
			if rec.Header().Get("Location") != thread+"?submitted=1" || rec.Body.Len() != 0 {
				t.Fatalf("submission response leaked state or used an unexpected redirect: %v %q", rec.Header(), rec.Body.String())
			}
		case http.StatusTooManyRequests:
			seconds, err := strconv.Atoi(rec.Header().Get("Retry-After"))
			if err != nil || seconds < 1 || seconds > 600 {
				t.Fatalf("invalid Retry-After header: %v", rec.Header())
			}
		}
	}

	const privateText = "Pending <visitor text>"
	comment := form(firstSite, "", privateText)
	assertPost(post(firstSite, comment, "https://other.example.test", ""), http.StatusForbidden)
	created := post(firstSite, comment, origin, "")
	assertPost(created, http.StatusSeeOther)
	assertPost(post(secondSite, comment, origin, ""), http.StatusSeeOther)
	comment.Set("body", "Changed retry")
	assertPost(post(secondSite, comment, origin, ""), http.StatusConflict)
	comment.Set("body", privateText)
	duplicate := form(secondSite, "", privateText)
	assertPost(post(secondSite, duplicate, origin, ""), http.StatusConflict)

	pendingQuery := storage.DiscussionQuery{SiteID: site, ContentID: draft.ContentID, Status: storage.DiscussionPending}
	pending, err := second.ListDiscussion(ctx, pendingQuery)
	check(err)
	if len(pending.Comments) != 1 || pending.Comments[0].Body != privateText {
		t.Fatalf("moderation queue after cross-instance replay: %+v", pending.Comments)
	}
	parent := pending.Comments[0]
	parentPath := thread + "/comments/" + parent.ID.String()
	feedPath := thread + "/feed.rss"
	get(firstSite, parentPath, http.StatusNotFound)
	readFeed := func() []string {
		t.Helper()
		var document struct {
			Links []string `xml:"channel>item>link"`
		}
		check(xml.Unmarshal([]byte(get(secondSite, feedPath, http.StatusOK)), &document))
		return document.Links
	}
	if links := readFeed(); len(links) != 0 {
		t.Fatalf("pending comment appeared in the RSS feed: %v", links)
	}
	confirmation := get(secondSite, created.Header().Get("Location"), http.StatusOK)
	if !strings.Contains(confirmation, "Your comment is awaiting moderation.") ||
		strings.Contains(confirmation, "Visitor Name") || strings.Contains(confirmation, "visitor text") ||
		strings.Contains(confirmation, parent.ID.String()) {
		t.Fatal("pending confirmation omitted its message or exposed pending visitor data")
	}
	_, err = second.ModerateDiscussion(ctx, storage.DiscussionModeration{SiteID: site, ContentID: draft.ContentID, ID: parent.ID,
		ActorID: actor, Status: storage.DiscussionApproved, ExpectedVersion: parent.Version})
	check(err)
	if public := get(firstSite, thread, http.StatusOK); !strings.Contains(public, "Pending &lt;visitor text&gt;") {
		t.Fatal("approved comment did not appear as escaped plain text")
	}
	if links := readFeed(); len(links) != 1 || links[0] != origin+parentPath {
		t.Fatalf("feed did not link to the approved comment: %v", links)
	}
	single := get(secondSite, parentPath, http.StatusOK)
	if !strings.Contains(single, "Pending &lt;visitor text&gt;") || !strings.Contains(single, `name="parent_id" value="`+parent.ID.String()+`"`) {
		t.Fatal("approved permalink did not offer a reply to its comment")
	}
	reply := form(firstSite, parent.ID.String(), "Native reply")
	assertPost(post(secondSite, reply, origin, ""), http.StatusSeeOther)
	pending, err = first.ListDiscussion(ctx, pendingQuery)
	check(err)
	if len(pending.Comments) != 1 || pending.Comments[0].ParentID != parent.ID || pending.Comments[0].Body != "Native reply" {
		t.Fatalf("moderation queue after reply: %+v", pending.Comments)
	}

	rateLimited := form(firstSite, "", "New comment over the client limit")
	assertPost(post(firstSite, rateLimited, origin, "203.0.113.1"), http.StatusTooManyRequests)
	assertPost(post(secondSite, rateLimited, origin, "198.51.100.2"), http.StatusTooManyRequests)
	assertPost(post(secondSite, comment, origin, ""), http.StatusSeeOther)
	assertPost(post(proxiedSite, rateLimited, origin, "192.0.2.10"), http.StatusTooManyRequests)

	// The rightmost untrusted hop is the visitor. Try additional addresses if
	// one shares a rate bucket with an already limited address.
	nextIP := 1
	for slot := 1; slot <= 3; slot++ {
		data := form(secondSite, "", fmt.Sprintf("Trusted proxy visitor %d", slot))
		for {
			if nextIP > 32 {
				t.Fatal("trusted proxy visitors did not get separate allowances")
			}
			forwarded := "198.51.100.55, 203.0.113." + strconv.Itoa(nextIP)
			nextIP++
			rec := post(proxiedSite, data, origin, forwarded)
			if rec.Code == http.StatusTooManyRequests {
				assertPost(rec, http.StatusTooManyRequests)
				continue
			}
			assertPost(rec, http.StatusSeeOther)
			break
		}
	}
	assertPost(post(proxiedSite, rateLimited, origin, "203.0.113.90"), http.StatusTooManyRequests)

	stale := form(firstSite, "", "Saved form after closure")
	policyChange.CommentsOpen = false
	policyChange.ExpectedVersion = policy.Version
	_, err = second.SetDiscussionPolicy(ctx, policyChange)
	check(err)
	assertPost(post(firstSite, stale, origin, ""), http.StatusNotFound)
	closed := get(firstSite, thread, http.StatusOK)
	if formInputs.MatchString(closed) || !strings.Contains(closed, "Discussion is closed.") || !strings.Contains(closed, "Pending &lt;visitor text&gt;") {
		t.Fatal("closing discussion did not keep approved content and remove the forms")
	}
	pending, err = second.ListDiscussion(ctx, pendingQuery)
	check(err)
	if len(pending.Comments) != 4 {
		t.Fatalf("moderation queue after five accepted submissions and one approval: %+v", pending.Comments)
	}
	single = get(firstSite, parentPath, http.StatusOK)
	if strings.Contains(single, "<form") || !strings.Contains(single, "Pending &lt;visitor text&gt;") {
		t.Fatal("closing the thread changed the approved permalink or left it open for replies")
	}
	_, err = second.ModerateDiscussion(ctx, storage.DiscussionModeration{
		SiteID: site, ContentID: draft.ContentID, ActorID: actor, ID: parent.ID, Status: storage.DiscussionPending,
		ExpectedVersion: parent.Version + 1,
	})
	check(err)
	get(firstSite, parentPath, http.StatusNotFound)
	get(firstSite, feedPath, http.StatusNotFound)
}
