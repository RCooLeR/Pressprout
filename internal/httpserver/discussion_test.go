package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type publicDiscussionFixture func(uuid.UUID, uuid.UUID, uuid.UUID, *storage.DiscussionCursor, int) (storage.PublicDiscussionPage, error)

func (f publicDiscussionFixture) ReadPublicDiscussionComment(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) (storage.PublicDiscussion, error) {
	return storage.PublicDiscussion{}, storage.ErrNotFound
}

func (f publicDiscussionFixture) ReadPublicDiscussion(_ context.Context, site, host, id uuid.UUID, after *storage.DiscussionCursor, limit int) (storage.PublicDiscussionPage, error) {
	return f(site, host, id, after, limit)
}

func TestPublicDiscussionRoute(t *testing.T) {
	site, host, article, parent, reply := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	when := time.Date(2020, 2, 1, 9, 0, 0, 123456000, time.UTC)
	const origin = "https://public.example:8443"
	path := discussionPath(article)
	cursor := encodeArchiveCursor(storage.PublishedItem{ContentID: reply, PublishedAt: when})
	requests := 0
	fixture := publicDiscussionFixture(func(gotSite, gotHost, id uuid.UUID, after *storage.DiscussionCursor, limit int) (storage.PublicDiscussionPage, error) {
		requests++
		if gotSite != site || gotHost != host || limit != discussionPageSize {
			t.Fatalf("unexpected discussion scope %v %v %d", gotSite, gotHost, limit)
		}
		if id != article {
			return storage.PublicDiscussionPage{}, storage.ErrNotFound
		}
		page := storage.PublicDiscussionPage{Title: "A & B", Locale: "uk", Path: "/uk/story", Open: false}
		if after == nil {
			page.Comments = []storage.PublicDiscussionComment{{ID: reply, ParentID: parent, ParentAuthor: "<Parent>",
				AuthorName: "Reader", Body: "<b>WordPress markup</b>", Kind: storage.DiscussionPingback, CreatedAt: when}}
			page.Next = &storage.DiscussionCursor{ID: reply, CreatedAt: when}
		} else {
			if after.ID != reply || !after.CreatedAt.Equal(when) {
				t.Fatalf("unexpected cursor: %+v", after)
			}
			page.Comments = []storage.PublicDiscussionComment{{ID: parent, AuthorName: "<Parent>", Body: "Original comment",
				Kind: storage.DiscussionCommentKind, CreatedAt: when.Add(-time.Hour)}}
		}
		return page, nil
	})
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	handler, err := newDiscussionWithThemes(site, host, origin, fixture, func(context.Context) (*rendering.Renderer, error) {
		return theme, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	first := publicRequest(handler, http.MethodGet, path, http.Header{"If-None-Match": {"*"}})
	if first.Code != http.StatusOK || first.Header().Get("Cache-Control") != "no-store" || first.Header().Get("ETag") != "" ||
		first.Header().Get("Content-Language") != "uk" || first.Header().Get("X-Robots-Tag") != "noindex, nofollow" {
		t.Fatalf("discussion response = %d %v", first.Code, first.Header())
	}
	for _, expected := range []string{"Обговорення закрито.", "До статті", "A &amp; B", `href="` + origin + `/uk/story"`,
		`rel="alternate" type="application/rss+xml" href="` + origin + path + discussionFeedSuffix + `"`,
		`href="` + discussionCommentPath(article, parent) + `"`,
		`href="` + origin + path + "?after=" + cursor + `" rel="next"`, "&lt;b&gt;WordPress markup&lt;/b&gt;", "&lt;Parent&gt;"} {
		if !strings.Contains(first.Body.String(), expected) {
			t.Errorf("discussion response lacks %q", expected)
		}
	}
	if strings.Contains(first.Body.String(), "<b>WordPress markup</b>") {
		t.Fatal("discussion presented the source body as HTML")
	}
	head := publicRequest(handler, http.MethodHead, path, nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(first.Body.Len()) ||
		head.Header().Get("X-Robots-Tag") != "noindex, nofollow" {
		t.Fatalf("discussion HEAD = %d %v %q", head.Code, head.Header(), head.Body.String())
	}
	next := publicRequest(handler, http.MethodGet, path+"?after="+cursor, nil)
	if next.Code != http.StatusOK || !strings.Contains(next.Body.String(), "Original comment") ||
		!strings.Contains(next.Body.String(), `rel="canonical" href="`+origin+path+"?after="+cursor+`"`) ||
		strings.Contains(next.Body.String(), `rel="next"`) {
		t.Fatalf("discussion continuation = %d %s", next.Code, next.Body.String())
	}
	for _, tc := range []struct {
		method, target string
		status         int
	}{
		{http.MethodGet, path + "?after=bad", http.StatusBadRequest},
		{http.MethodGet, path + "?after=" + cursor + "&after=" + cursor, http.StatusBadRequest},
		{http.MethodGet, path + "/", http.StatusNotFound},
		{http.MethodGet, DiscussionPrefix + uuid.NewString(), http.StatusNotFound},
		{http.MethodPut, path, http.StatusMethodNotAllowed},
	} {
		res := publicRequest(handler, tc.method, tc.target, nil)
		if res.Code != tc.status || res.Header().Get("Cache-Control") != "no-store" || res.Header().Get("X-Robots-Tag") != "noindex, nofollow" {
			t.Fatalf("discussion %s %s: %d %v", tc.method, tc.target, res.Code, res.Header())
		}
	}
	wrongHost := httptest.NewRecorder()
	handler.ServeHTTP(wrongHost, httptest.NewRequest(http.MethodGet, "https://other.example"+path, nil))
	if wrongHost.Code != http.StatusNotFound || wrongHost.Header().Get("X-Robots-Tag") != "noindex, nofollow" || requests != 4 {
		t.Fatalf("discussion host response %d with %d reads", wrongHost.Code, requests)
	}
	theme, err = rendering.LoadEntries(map[string]string{
		"discussion.html": `<head>{{.Head}}</head><h1>Custom {{.Content.Title}}</h1>{{range .Discussion.Items}}<p>{{.Body}}</p>{{end}}`,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	custom := publicRequest(handler, http.MethodGet, path, nil)
	if custom.Code != http.StatusOK || !strings.Contains(custom.Body.String(), "<h1>Custom A &amp; B</h1>") ||
		!strings.Contains(custom.Body.String(), "&lt;b&gt;WordPress markup&lt;/b&gt;") {
		t.Fatalf("custom discussion response = %d %s", custom.Code, custom.Body.String())
	}
}

type publicDiscussionSubmitFixture struct {
	publicDiscussionFixture
	submit func(storage.DiscussionSubmission) error
}

func (f publicDiscussionSubmitFixture) SubmitDiscussion(_ context.Context, sub storage.DiscussionSubmission) error {
	return f.submit(sub)
}

func TestPublicDiscussionSubmission(t *testing.T) {
	const origin = "https://public.example:8443"
	site, host, article, parent := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	path := discussionPath(article)
	open := true
	var submissions []storage.DiscussionSubmission
	var writeError error
	fixture := publicDiscussionSubmitFixture{
		publicDiscussionFixture: func(uuid.UUID, uuid.UUID, uuid.UUID, *storage.DiscussionCursor, int) (storage.PublicDiscussionPage, error) {
			return storage.PublicDiscussionPage{Title: "Story", Locale: "uk", Path: "/uk/story", Open: open,
				Comments: []storage.PublicDiscussionComment{{ID: parent, AuthorName: "Published author", Kind: storage.DiscussionCommentKind}}}, nil
		},
		submit: func(sub storage.DiscussionSubmission) error {
			submissions = append(submissions, sub)
			return writeError
		},
	}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	handler, err := newDiscussionWithThemes(site, host, origin, fixture, func(context.Context) (*rendering.Renderer, error) {
		return theme, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	page := publicRequest(handler, http.MethodGet, path, nil)
	tokenPattern := regexp.MustCompile(`name="request_id" value="([a-f0-9-]+)"`)
	tokens := tokenPattern.FindAllStringSubmatch(page.Body.String(), -1)
	if page.Code != http.StatusOK || len(tokens) != 2 || tokens[0][1] == tokens[1][1] ||
		!strings.Contains(page.Body.String(), `name="parent_id" value="`+parent.String()+`"`) ||
		!strings.Contains(page.Body.String(), `action="`+path+`"`) {
		t.Fatalf("open discussion = %d %s", page.Code, page.Body.String())
	}
	head := publicRequest(handler, http.MethodHead, path, nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(page.Body.Len()) {
		t.Fatalf("open discussion HEAD = %d %v %s", head.Code, head.Header(), head.Body.String())
	}
	values := url.Values{"request_id": {tokens[0][1]}, "parent_id": {parent.String()}, "author_name": {"Private name"}, "body": {"<em>Pending private text</em>"}}
	post := func(target, requestOrigin, contentType, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
		req.RemoteAddr = "[::ffff:192.0.2.30]:64321"
		if requestOrigin != "" {
			req.Header.Set("Origin", requestOrigin)
		}
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("X-Forwarded-For", "203.0.113.1")
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		return resp
	}
	const contentType = "application/x-www-form-urlencoded"
	for _, tc := range []struct {
		target, requestOrigin, contentType, body string
		want                                     int
	}{
		{"https://other.example" + path, origin, contentType, values.Encode(), http.StatusNotFound},
		{origin + path, "", contentType, values.Encode(), http.StatusForbidden},
		{origin + path, "https://other.example", contentType, values.Encode(), http.StatusForbidden},
		{origin + path + "?submitted=1", origin, contentType, values.Encode(), http.StatusNotFound},
		{origin + path, origin, "text/plain", values.Encode(), http.StatusUnsupportedMediaType},
		{origin + path, origin, contentType, values.Encode() + "&body=second", http.StatusBadRequest},
		{origin + path, origin, contentType, strings.Repeat("a", discussionMaxBodyBytes+1), http.StatusRequestEntityTooLarge},
	} {
		res := post(tc.target, tc.requestOrigin, tc.contentType, tc.body)
		if res.Code != tc.want || len(submissions) != 0 {
			t.Fatalf("rejected POST = %d, want %d, writes %d", res.Code, tc.want, len(submissions))
		}
	}

	for range 2 {
		res := post(origin+path, origin, contentType, values.Encode())
		if res.Code != http.StatusSeeOther || res.Header().Get("Location") != path+"?submitted=1" || res.Body.Len() != 0 {
			t.Fatalf("POST = %d %v %s", res.Code, res.Header(), res.Body.String())
		}
	}
	if got := submissions[0]; got != submissions[1] || got.SiteID != site || got.HostID != host || got.ContentID != article ||
		got.ParentID != parent || got.RequestID.String() != tokens[0][1] || got.ClientIP != netip.MustParseAddr("192.0.2.30") {
		t.Fatalf("submission scope or replay = %+v", got)
	}
	confirmation := publicRequest(handler, http.MethodGet, path+"?submitted=1", nil)
	if confirmation.Code != http.StatusOK || !strings.Contains(confirmation.Body.String(), "Ваш коментар очікує на модерацію") ||
		strings.Contains(confirmation.Body.String(), "Private") || strings.Contains(confirmation.Body.String(), "Pending private") {
		t.Fatalf("confirmation = %d %s", confirmation.Code, confirmation.Body.String())
	}

	writeError = &storage.DiscussionRateLimitError{RetryAfter: 45}
	limited := post(origin+path, origin, contentType, values.Encode())
	if limited.Code != http.StatusTooManyRequests || limited.Header().Get("Retry-After") != "45" ||
		!strings.Contains(limited.Body.String(), tokens[0][1]) || !strings.Contains(limited.Body.String(), "&lt;em&gt;Pending private text&lt;/em&gt;") {
		t.Fatalf("rate limited POST = %d %v %s", limited.Code, limited.Header(), limited.Body.String())
	}
	writeError = storage.ErrDiscussionParentUnavailable
	before := len(submissions)
	unavailable := post(origin+path, origin, contentType, values.Encode())
	html := unavailable.Body.String()
	if unavailable.Code != 422 || len(submissions) != before+1 || strings.Contains(html, tokens[0][1]) ||
		!strings.Contains(html, `name="parent_id" value=""`) || !strings.Contains(html, "Private name") ||
		!strings.Contains(html, "&lt;em&gt;Pending private text&lt;/em&gt;") || !strings.Contains(html, "окремий коментар") ||
		!tokenPattern.MatchString(html) {
		t.Fatalf("missing separate draft: %d %s", unavailable.Code, html)
	}
	writeError = storage.ErrDiscussionDuplicate
	duplicate := post(origin+path, origin, contentType, values.Encode())
	if duplicate.Code != 409 || !strings.Contains(duplicate.Body.String(), "вже отримали") || strings.Contains(duplicate.Body.String(), "Pending private") {
		t.Fatalf("duplicate notice: %d %s", duplicate.Code, duplicate.Body.String())
	}
	writeError = storage.ErrConflict
	conflict := post(origin+path, origin, contentType, values.Encode())
	if conflict.Code != http.StatusConflict || strings.Contains(conflict.Body.String(), tokens[0][1]) || strings.Contains(conflict.Body.String(), "Pending private") {
		t.Fatalf("conflicting POST = %d %s", conflict.Code, conflict.Body.String())
	}
	open = false
	writeError = storage.ErrNotFound
	closed := publicRequest(handler, http.MethodGet, path, nil)
	if closed.Code != http.StatusOK || tokenPattern.MatchString(closed.Body.String()) {
		t.Fatalf("closed discussion = %d %s", closed.Code, closed.Body.String())
	}
	stale := post(origin+path, origin, contentType, values.Encode())
	if stale.Code != http.StatusNotFound {
		t.Fatalf("stale POST = %d %s", stale.Code, stale.Body.String())
	}

	theme, err = rendering.LoadEntries(map[string]string{"discussion.html": `
{{with .Discussion.Form}}<form action="{{.Action}}"><input name="request_id" value="{{.RequestID}}"></form>{{end}}
{{range .Discussion.Items}}{{with .ReplyForm}}<form action="{{.Action}}"><input name="parent_id" value="{{.ParentID}}"></form>{{end}}{{end}}
`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	open = true
	custom := publicRequest(handler, http.MethodGet, path, nil)
	if custom.Code != http.StatusOK || !tokenPattern.MatchString(custom.Body.String()) ||
		!strings.Contains(custom.Body.String(), `name="parent_id" value="`+parent.String()+`"`) {
		t.Fatalf("custom form view = %d %s", custom.Code, custom.Body.String())
	}
}

func TestArticleLinksToDiscussionWhenAvailable(t *testing.T) {
	id := uuid.New()
	item := storage.PublishedItem{ContentID: id, Locale: "en", Title: "Story", Path: "/en/story", Revision: 1}
	for _, available := range []bool{false, true} {
		reader := lookupPublicFunc(func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
			return storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: item}, HasDiscussion: available}, nil
		})
		result := publicRequest(newTestPublic(t, uuid.New(), uuid.New(), reader), http.MethodGet, item.Path, nil)
		if result.Code != http.StatusOK || strings.Contains(result.Body.String(), `href="`+discussionPath(id)+`"`) != available {
			t.Fatalf("availability %t: article response = %d %s", available, result.Code, result.Body.String())
		}
	}
}
