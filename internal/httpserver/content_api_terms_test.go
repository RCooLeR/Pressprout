package httpserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type publicTermFixture struct {
	*contentAPIFixture
	terms  []storage.PublicTerm
	calls  int
	change bool
}

func (f *publicTermFixture) ListPublicTerms(_ context.Context, q storage.PublicContentQuery, kind string, after uuid.UUID) ([]storage.PublicTerm, error) {
	f.calls++
	if q.Locale != "en" {
		return nil, storage.ErrNotFound
	}
	rows := []storage.PublicTerm{}
	for _, term := range f.terms {
		if term.Kind == kind && strings.Compare(term.ID.String(), after.String()) > 0 {
			rows = append(rows, term)
		}
	}
	if f.change && f.calls%2 == 0 && len(rows) > 0 {
		rows[0].PublishedCount++
	}
	if len(rows) > q.Limit {
		rows = rows[:q.Limit]
	}
	return rows, nil
}
func TestPublicTermHTTPContract(t *testing.T) {
	first := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	second := uuid.MustParse("22222222-2222-4222-8222-222222222222")
	fixture := &publicTermFixture{contentAPIFixture: &contentAPIFixture{epoch: uuid.New()}, terms: []storage.PublicTerm{{ID: first, Kind: "category", Locale: "en", Label: "Coffee", Slug: "кава", PublishedCount: 2}, {ID: second, Kind: "category", Locale: "en", Label: "Food", Slug: "food", PublishedCount: 1}}}
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", fixture, false, "", "https://reader.example")
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://public.example"+ContentAPIPath+path, nil)
		r.Header.Set("Origin", "https://reader.example")
		r.Header.Set("If-None-Match", `"old"`)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: HTTP %d %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	firstPage := request("GET", "/terms?locale=en&kind=category&limit=1", 200)
	if firstPage.Header().Get("Cache-Control") != "no-store" || firstPage.Header().Get("ETag") != "" || firstPage.Header().Get("Access-Control-Allow-Origin") != "https://reader.example" {
		t.Fatal("wrong public term caching or CORS")
	}
	var page struct {
		Items []publicTermItem `json:"items"`
		Next  string           `json:"next_cursor"`
	}
	if err = json.Unmarshal(firstPage.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != first || page.Items[0].PublishedCount != 2 || !strings.Contains(page.Items[0].CanonicalURL, "%D0%BA%D0%B0%D0%B2%D0%B0") || page.Next == "" {
		t.Fatal("wrong term projection")
	}
	head := request("HEAD", "/terms?locale=en&kind=category&limit=1", 200)
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != firstPage.Header().Get("Content-Length") {
		t.Fatal("HEAD changed page")
	}
	raw := url.QueryEscape(page.Next)
	next := request("GET", "/terms?locale=en&kind=category&limit=1&after="+raw, 200)
	page.Items, page.Next = nil, ""
	if err = json.Unmarshal(next.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != second || page.Next != "" {
		t.Fatal("wrong continuation")
	}
	for _, path := range []string{"/terms?locale=en&kind=tag&after=" + raw, "/terms?locale=uk&kind=category&after=" + raw, "/terms?locale=en&kind=category&kind=tag", "/terms?locale=en&kind=category&limit=01", "/terms?locale=en&kind=other"} {
		request("GET", path, 400)
	}
	request("GET", "/terms?locale=uk&kind=category", 404)
	fixture.epoch = uuid.New()
	request("GET", "/terms?locale=en&kind=category&after="+raw, 400)
	fixture.change = true
	fixture.calls = 0
	changed := request("GET", "/terms?locale=en&kind=category", 503)
	if strings.Contains(changed.Body.String(), "Coffee") {
		t.Fatal("released stale result")
	}
}
