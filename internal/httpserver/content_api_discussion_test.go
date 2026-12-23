package httpserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type publicDiscussionAPIFixture struct {
	contentAPIFixture
	page  storage.PublicDiscussionPage
	calls int
	read  func(int, *storage.DiscussionCursor) error
}

func (f *publicDiscussionAPIFixture) ReadPublicDiscussion(_ context.Context, _, _, _ uuid.UUID, after *storage.DiscussionCursor, _ int) (storage.PublicDiscussionPage, error) {
	f.calls++
	if f.read != nil {
		if err := f.read(f.calls, after); err != nil {
			return storage.PublicDiscussionPage{}, err
		}
	}
	return f.page, nil
}

func TestContentAPIPublicDiscussionContract(t *testing.T) {
	id, comment := uuid.MustParse("abcdef00-abcd-4abc-8abc-abcdefabcdef"), uuid.New()
	now := time.Now().UTC().Truncate(time.Microsecond)
	f := &publicDiscussionAPIFixture{page: storage.PublicDiscussionPage{Title: "Thread", Locale: "fr", Path: "/fr/thread", Open: true,
		Comments: []storage.PublicDiscussionComment{{ID: comment, AuthorName: "Reader", Body: "<b>plain text</b>", Kind: storage.DiscussionCommentKind, CreatedAt: now, ParentAuthor: "PRIVATE-HIDDEN-PARENT"}},
		Next:     &storage.DiscussionCursor{CreatedAt: now, ID: comment}}}
	a, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", f, false, "", "https://reader.example")
	if err != nil {
		t.Fatal(err)
	}
	base := "?content_id=" + id.String() + "&limit=1"
	request := func(method, query, tag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://public.example"+ContentAPIPath+"/discussion"+query, nil)
		r.Header.Set("Origin", "https://reader.example")
		r.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	first := request("GET", base, "")
	if first.Code != 200 || first.Header().Get("Content-Language") != "fr" || strings.Contains(first.Body.String(), "PRIVATE-HIDDEN") {
		t.Fatalf("public discussion: %d %s", first.Code, first.Body)
	}
	var dto struct {
		Next  string `json:"next_cursor"`
		Items []map[string]any
	}
	if err := json.Unmarshal(first.Body.Bytes(), &dto); err != nil || len(dto.Items) != 1 || dto.Next == "" || dto.Items[0]["body"] != "<b>plain text</b>" || dto.Items[0]["parent_id"] != nil || dto.Items[0]["parent_author"] != nil {
		t.Fatal("plain-text/hidden-parent/cursor projection changed")
	}
	tag := first.Header().Get("ETag")
	if tag == "" || strings.HasPrefix(tag, "W/") {
		t.Fatal("strong validator missing")
	}
	if w := request("HEAD", base, ""); w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("ETag") != tag || w.Header().Get("Content-Length") != first.Header().Get("Content-Length") {
		t.Fatal("HEAD differs from current GET")
	}
	if w := request("GET", base, tag); w.Code != 304 {
		t.Fatal("current validator not honored")
	}
	f.read = func(_ int, after *storage.DiscussionCursor) error {
		if after == nil || after.ID != comment || !after.CreatedAt.Equal(now) {
			t.Fatal("cursor lost position")
		}
		return nil
	}
	if w := request("GET", base+"&after="+dto.Next, ""); w.Code != 200 {
		t.Fatal("valid continuation failed")
	}
	f.read = nil
	for _, query := range []string{"", "?", "?content_id=" + strings.ToUpper(id.String()), base + "&content_id=" + id.String(), base + "&locale=fr", "?content_id=" + id.String() + "&limit=01", "?content_id=" + id.String() + "&limit=101", base + "&after=bad", "?content_id=" + uuid.NewString() + "&limit=1&after=" + dto.Next, "?content_id=" + id.String() + "&limit=2&after=" + dto.Next} {
		if w := request("GET", query, ""); w.Code != 400 {
			t.Fatalf("accepted invalid cursor/query %q: %d", query, w.Code)
		}
	}
	f.epoch = uuid.New()
	if w := request("GET", base+"&after="+dto.Next, ""); w.Code != 400 {
		t.Fatal("continuation survived restore epoch")
	}
	if w := request("POST", base, ""); w.Code != 405 {
		t.Fatal("reader route granted command authority")
	}
	for _, method := range []string{"GET", "HEAD"} {
		for _, change := range []string{"withdrawal", "moderation", "policy", "epoch"} {
			t.Run(method+"/"+change, func(t *testing.T) {
				f.calls = 0
				f.page.Comments = []storage.PublicDiscussionComment{{ID: comment, AuthorName: "Reader", Body: "<b>plain text</b>", Kind: storage.DiscussionCommentKind, CreatedAt: now}}
				f.read = func(call int, _ *storage.DiscussionCursor) error {
					if call == 2 {
						switch change {
						case "withdrawal":
							return storage.ErrNotFound
						case "moderation":
							f.page.Comments = nil
						case "policy":
							f.page.Open = !f.page.Open
						case "epoch":
							f.epoch = uuid.New()
						}
					}
					return nil
				}
				w := request(method, base, tag)
				want := 503
				if change == "withdrawal" {
					want = 404
				}
				if w.Code != want || w.Header().Get("ETag") != "" || strings.Contains(w.Body.String(), "plain text") {
					t.Fatalf("released stale snapshot: %d", w.Code)
				}
			})
		}
	}
	t.Run("module off", func(t *testing.T) {
		f.read = nil
		f.off = nil
		tag := request("GET", base, "").Header().Get("ETag")
		f.off = map[string]bool{builtinmodules.Discussion: true}
		for _, method := range []string{"GET", "HEAD"} {
			w := request(method, base, tag)
			if w.Code != 404 || w.Header().Get("ETag") != "" || w.Header().Get("Cache-Control") != "no-store" || (method == "GET") != strings.Contains(w.Body.String(), "module_disabled") {
				t.Fatalf("%s with the module off: %d %s", method, w.Code, w.Body)
			}
		}
		f.off = nil
		if w := request("GET", base, ""); w.Code != 200 {
			t.Fatalf("module back on: %d", w.Code)
		}
		// Switched off while the response was being prepared.
		f.calls = 0
		f.read = func(call int, _ *storage.DiscussionCursor) error {
			if call == 2 {
				f.off = map[string]bool{builtinmodules.Discussion: true}
			}
			return nil
		}
		if w := request("GET", base, tag); w.Code != 404 || w.Header().Get("ETag") != "" || !strings.Contains(w.Body.String(), "module_disabled") {
			t.Fatalf("released a response after switch-off: %d %s", w.Code, w.Body)
		}
	})
}
