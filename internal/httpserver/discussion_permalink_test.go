package httpserver

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type discussionPointFixture struct {
	publicDiscussionFixture
	lookup func(site, host, edition, comment uuid.UUID) (storage.PublicDiscussion, error)
}

func (f discussionPointFixture) ReadPublicDiscussionComment(_ context.Context, site, host, edition, comment uuid.UUID) (storage.PublicDiscussion, error) {
	return f.lookup(site, host, edition, comment)
}

func TestPublicDiscussionPermalink(t *testing.T) {
	site, host, edition, comment := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	const origin = "https://public.example:8443"
	path := discussionCommentPath(edition, comment)
	calls := 0
	reader := discussionPointFixture{lookup: func(s, h, e, c uuid.UUID) (storage.PublicDiscussion, error) {
		calls++
		if s != site || h != host || e != edition || c != comment {
			return storage.PublicDiscussion{}, storage.ErrNotFound
		}
		return storage.PublicDiscussion{Title: "Archive", Locale: "en", Path: "/en/archive",
			Comment: storage.PublicDiscussionComment{ID: c, AuthorName: "Reader", Body: "<plain text>"}}, nil
	}}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	handler, err := newDiscussionWithThemes(site, host, origin, reader, func(context.Context) (*rendering.Renderer, error) {
		return theme, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	page := publicRequest(handler, http.MethodGet, path, nil)
	if page.Code != http.StatusOK || page.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(page.Body.String(), "&lt;plain text&gt;") || !strings.Contains(page.Body.String(), origin+discussionPath(edition)) {
		t.Fatal("permalink lost its comment, thread URL or cache policy")
	}
	head := publicRequest(handler, http.MethodHead, path, nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != page.Header().Get("Content-Length") {
		t.Fatal("HEAD failed to describe the closed discussion permalink")
	}
	other := publicRequest(handler, http.MethodGet, discussionCommentPath(uuid.New(), comment), nil)
	if other.Code != http.StatusNotFound || calls != 3 {
		t.Fatal("comment was visible under the wrong edition")
	}
	for _, invalid := range []string{path + "?", path + "?submitted=1", path + "/", path + "/extra", discussionCommentPath(edition, uuid.Nil), path + "%2F"} {
		if result := publicRequest(handler, http.MethodGet, invalid, nil); result.Code != http.StatusNotFound || calls != 3 {
			t.Fatalf("malformed permalink reached the storage reader: %s", invalid)
		}
	}
	post := publicRequest(handler, http.MethodPost, path, nil)
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != "GET, HEAD" || calls != 3 {
		t.Fatal("permalink accepted an unsupported method")
	}
}
