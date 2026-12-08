package httpserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type termContentFixture struct {
	fieldContentFixture
	calls      int
	change     bool
	errorFirst bool
}

func (f *termContentFixture) ListPublicContent(_ context.Context, q storage.PublicContentQuery) ([]storage.PublicContentSummary, error) {
	f.calls++
	if f.errorFirst && f.calls%2 == 1 {
		return nil, storage.ErrNotFound
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rows := []storage.PublicContentSummary{{PublishedItem: storage.PublishedItem{ContentID: uuid.MustParse("11111111-1111-4111-8111-111111111111"), PublishedAt: at, Title: "First"}, Type: storage.PublicContentType{Namespace: "site", Key: "documentation"}}, {PublishedItem: storage.PublishedItem{ContentID: uuid.MustParse("22222222-2222-4222-8222-222222222222"), PublishedAt: at.Add(-time.Hour), Title: "Second"}, Type: storage.PublicContentType{Namespace: "site", Key: "documentation"}}}
	if q.After != nil {
		rows = rows[1:]
	}
	if f.change && f.calls%2 == 0 && len(rows) > 0 {
		rows = rows[1:] // A withdrawal or localization deletion removes a match.
	}
	return rows, nil
}
func (f *termContentFixture) ListPublicFieldContent(ctx context.Context, q storage.PublicFieldQuery) (storage.PublicFieldPage, error) {
	f.calls++
	page, err := f.fieldContentFixture.ListPublicFieldContent(ctx, q)
	if f.change && f.calls%2 == 0 {
		page.Policy = strings.Repeat("b", 64)
	}
	return page, err
}
func TestTermContentHTTPAndCursorFences(t *testing.T) {
	f := &termContentFixture{fieldContentFixture: fieldContentFixture{policy: strings.Repeat("a", 64)}}
	f.epoch = uuid.New()
	a, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", f, false, "", "https://reader.example")
	if err != nil {
		t.Fatal(err)
	}
	term, other := uuid.NewString(), uuid.NewString()
	request := func(method, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://public.example"+ContentAPIPath+path, nil)
		r.Header.Set("If-None-Match", `"old"`)
		r.Header.Set("Origin", "https://reader.example")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w
	}
	// Existing unfiltered requests still use their original validator behavior.
	unfiltered := request("GET", "/content?locale=en", 200)
	tag := unfiltered.Header().Get("ETag")
	if tag == "" || unfiltered.Header().Get("Cache-Control") != "no-cache" {
		t.Fatal("unfiltered cache contract changed")
	}
	conditional := httptest.NewRequest("GET", "https://public.example"+ContentAPIPath+"/content?locale=en", nil)
	conditional.Header.Set("If-None-Match", tag)
	confirmed := httptest.NewRecorder()
	a.ServeHTTP(confirmed, conditional)
	if confirmed.Code != 304 {
		t.Fatal("unfiltered conditional response changed")
	}
	base := "/content?locale=en&term_id=" + term + "&limit=1"
	first := request("GET", base, 200)
	if first.Header().Get("Cache-Control") != "no-store" || first.Header().Get("ETag") != "" || first.Header().Get("Access-Control-Allow-Origin") != "https://reader.example" {
		t.Fatal("term response cache/CORS changed")
	}
	var page struct {
		Next string `json:"next_cursor"`
	}
	if err = json.Unmarshal(first.Body.Bytes(), &page); err != nil || page.Next == "" {
		t.Fatal("missing term cursor")
	}
	cursor := url.QueryEscape(page.Next)
	request("GET", base+"&after="+cursor, 200)
	request("GET", strings.Replace(base, term, other, 1)+"&after="+cursor, 400)
	head := request("HEAD", base, 200)
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != first.Header().Get("Content-Length") {
		t.Fatal("HEAD mismatch")
	}
	old := f.epoch
	f.epoch = uuid.New()
	request("GET", base+"&after="+cursor, 400)
	f.epoch = old
	for _, path := range []string{"/content?locale=en&term_id=bad", "/content?locale=en&term_id=" + strings.ToUpper(term), "/content?locale=en&term_id=" + uuid.Nil.String(), base + "&term_id=" + other, "/search?locale=en&q=test&term_id=" + term} {
		request("GET", path, 400)
	}
	field := "/content?locale=en&type=site%2Fdocumentation&filter.release=v1&sort=position&term_id=" + term + "&limit=1"
	got := request("GET", field, 200)
	page.Next = ""
	if err = json.Unmarshal(got.Body.Bytes(), &page); err != nil || page.Next == "" {
		t.Fatal("missing field cursor")
	}
	fc := url.QueryEscape(page.Next)
	request("GET", field+"&after="+fc, 200)
	request("GET", strings.Replace(field, term, other, 1)+"&after="+fc, 400)
	f.errorFirst = true
	f.calls = 0
	request("GET", base, 503)
	f.errorFirst = false
	f.change = true
	f.calls = 0
	request("GET", base, 503)
	f.calls = 0
	request("GET", field, 503)
}
