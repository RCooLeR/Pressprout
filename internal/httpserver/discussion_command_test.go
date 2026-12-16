package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

func TestPublicDiscussionCommandBoundary(t *testing.T) {
	const native, reader = "https://public.example", "https://reader.example"
	site, host, article, requestID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	writes := 0
	var writeErr, readErr error
	fixture := publicDiscussionSubmitFixture{publicDiscussionFixture: func(uuid.UUID, uuid.UUID, uuid.UUID, *storage.DiscussionCursor, int) (storage.PublicDiscussionPage, error) {
		return storage.PublicDiscussionPage{Title: "Thread", Locale: "en", Path: "/thread", Open: true}, readErr
	}, submit: func(in storage.DiscussionSubmission) error {
		writes++
		if in.SiteID != site || in.HostID != host || in.ContentID != article || in.RequestID != requestID || in.ClientIP != netip.MustParseAddr("192.0.2.30") {
			t.Fatal("visitor command lost server-bound target/client identity")
		}
		return writeErr
	}}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	h, err := newDiscussionWithThemes(site, host, native, fixture, func(context.Context) (*rendering.Renderer, error) { return theme, nil }, reader)
	if err != nil {
		t.Fatal(err)
	}
	body := url.Values{"request_id": {requestID.String()}, "parent_id": {""}, "author_name": {"PRIVATE-AUTHOR"}, "body": {"PRIVATE-BODY"}}.Encode()
	call := func(method, path string, headers http.Header) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, native+path, strings.NewReader(body))
		r.Header = headers.Clone()
		r.RemoteAddr = "192.0.2.30:3456"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	base := http.Header{"Origin": {reader}, "Accept": {discussionResultMediaType}, "Content-Type": {"application/x-www-form-urlencoded"}}
	for _, pair := range [][2]string{{"Origin", ""}, {"Origin", "https://evil.example"}, {"Origin", "null"}, {"Origin", "https://READER.example"}, {"Accept", "text/html"}, {"Cookie", "session=ignored"}, {"Authorization", "Bearer ignored"}} {
		headers := base.Clone()
		headers.Set(pair[0], pair[1])
		if w := call("POST", discussionPath(article), headers); w.Code != 403 || writes != 0 || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatal("refused origin/credentials reached storage or granted CORS")
		}
	}
	preflight := http.Header{"Origin": {reader}, "Access-Control-Request-Method": {"POST"}, "Access-Control-Request-Headers": {"Accept, Content-Type"}}
	if w := call("OPTIONS", discussionPath(article), preflight); w.Code != 204 || writes != 0 || w.Body.Len() != 0 || w.Header().Get("Access-Control-Allow-Methods") != "POST" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("command preflight changed state or expanded authority")
	}
	preflight.Set("Access-Control-Request-Headers", "Authorization")
	if w := call("OPTIONS", discussionPath(article), preflight); w.Code != 403 {
		t.Fatal("credential preflight admitted")
	}
	for _, query := range []string{"?", "?submitted=1"} {
		if w := call("POST", discussionPath(article)+query, base); w.Code != 404 || writes != 0 {
			t.Fatal("queried command reached storage")
		}
	}
	for _, result := range []struct {
		err    error
		status int
	}{{storage.ErrInvalid, 422}, {storage.ErrConflict, 409}, {storage.ErrDiscussionDuplicate, 409}, {storage.ErrDiscussionParentUnavailable, 422}, {storage.ErrNotFound, 404}, {&storage.DiscussionRateLimitError{RetryAfter: 45}, 429}, {errors.New("commit acknowledgment lost"), 503}, {nil, 200}} {
		writeErr = result.err
		w := call("POST", discussionPath(article), base)
		if w.Code != result.status || w.Header().Get("Content-Type") != discussionResultMediaType || w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("Access-Control-Allow-Origin") != reader || strings.Contains(w.Body.String(), "PRIVATE-") || w.Header().Get("ETag") != "" {
			t.Fatalf("JSON result changed status/privacy: %d %s", w.Code, w.Body)
		}
		if result.status == 409 {
			var dto struct {
				Restart *bool `json:"restart"`
			}
			if json.Unmarshal(w.Body.Bytes(), &dto) != nil || dto.Restart == nil || *dto.Restart != (result.err == storage.ErrConflict) {
				t.Fatalf("wrong recovery advice: %s", w.Body)
			}
		}
		if result.status == 429 && w.Header().Get("Retry-After") != "45" {
			t.Fatal("rate delay missing")
		}
		if result.status == 200 {
			var dto map[string]any
			if json.Unmarshal(w.Body.Bytes(), &dto) != nil || len(dto) != 2 || dto["accepted"] != true || dto["request_id"] != requestID.String() {
				t.Fatal("success disclosed state beyond acceptance/request identity")
			}
		} else if strings.Contains(w.Body.String(), requestID.String()) {
			t.Fatal("failed/uncertain command falsely confirmed identity")
		}
	}
	writeErr = storage.ErrInvalid
	readErr = storage.ErrNotFound
	if w := call("POST", discussionPath(article), base); w.Code != 404 {
		t.Fatal("invalid input on unavailable thread diverged from native eligibility")
	}
	// A successful receipt and an uncertain result must not be replaced by a
	// later thread read: both carry no private target data.
	writeErr = nil
	if w := call("POST", discussionPath(article), base); w.Code != 200 {
		t.Fatal("successful receipt was replaced after commit")
	}
	writeErr = errors.New("outcome unknown")
	if w := call("POST", discussionPath(article), base); w.Code != 503 {
		t.Fatal("uncertain commit was replaced by current availability")
	}
	writeErr = nil
	readErr = nil
	nativeHeaders := base.Clone()
	nativeHeaders.Set("Origin", native)
	nativeHeaders.Set("Accept", "text/html")
	nativeHeaders.Set("Cookie", "session=ignored")
	if w := call("POST", discussionPath(article), nativeHeaders); w.Code != 303 || w.Header().Get("Location") != discussionPath(article)+"?submitted=1" || w.Body.Len() != 0 {
		t.Fatal("native fallback changed")
	}
}
