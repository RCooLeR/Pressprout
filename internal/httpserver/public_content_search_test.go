package httpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type publicSearchFixture struct {
	contentAPIFixture
	selected   storage.PublicSearchType
	query      storage.ArchiveQuery
	subject    bool
	hits       []storage.PublishedItem
	drop       bool
	filters    []storage.PublicFieldFilter
	fieldAfter *storage.ArchiveCursor
}

func (f *publicSearchFixture) SearchPublishedPage(_ context.Context, q storage.ArchiveQuery, _ string, subject bool) ([]storage.PublishedItem, bool, error) {
	f.query = q
	f.subject = subject
	return f.hits, true, nil
}
func (f *publicSearchFixture) ResolvePublicSearchType(_ context.Context, _ storage.PublicContentQuery) (storage.PublicSearchType, error) {
	return f.selected, nil
}
func (f *publicSearchFixture) RecheckPublicSearch(_ context.Context, _ storage.PublicContentQuery, _ uuid.UUID, _ storage.PublicSearchType, hits []storage.PublishedItem) ([]storage.PublicContentSummary, error) {
	if f.drop {
		return []storage.PublicContentSummary{}, nil
	}
	out := make([]storage.PublicContentSummary, 0, len(hits))
	for _, hit := range hits {
		out = append(out, storage.PublicContentSummary{PublishedItem: hit, Type: storage.PublicContentType{Namespace: "site", Key: "documentation"}})
	}
	return out, nil
}

func (f *publicSearchFixture) SearchPublicFilteredPage(_ context.Context, q storage.PublicContentQuery, filters []storage.PublicFieldFilter, _ string, subject bool, policy string) ([]storage.PublishedItem, bool, storage.PublicSearchType, error) {
	f.filters = filters
	f.fieldAfter = q.After
	f.subject = subject
	return f.hits, true, f.selected, nil
}
func (f *publicSearchFixture) RecheckPublicFilteredSearch(ctx context.Context, q storage.PublicContentQuery, epoch uuid.UUID, selected storage.PublicSearchType, hits []storage.PublishedItem, _ []storage.PublicFieldFilter, _ string, _ bool) ([]storage.PublicContentSummary, error) {
	return f.RecheckPublicSearch(ctx, q, epoch, selected, hits)
}

type publicSearchHybridFixture struct {
	ranked bool
	hits   []storage.PublishedItem
}

func (f publicSearchHybridFixture) SearchHybrid(_ context.Context, _ storage.ArchiveQuery, _ string) ([]storage.PublishedItem, bool, error) {
	return f.hits, f.ranked, nil
}
func TestPublicContentSearchAPI(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f := &publicSearchFixture{selected: storage.PublicSearchType{ID: uuid.New(), Policy: strings.Repeat("a", 64)}, hits: []storage.PublishedItem{{ContentID: uuid.New(), PublishedAt: at, Title: "First"}, {ContentID: uuid.New(), PublishedAt: at, Title: "Second"}}}
	a, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", f, false, "", "https://front.example")
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://public.example"+ContentAPIPath+path, nil)
		req.Header.Set("Origin", "https://front.example")
		req.Header.Set("If-None-Match", `"old"`)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w
	}
	path := "/search?locale=en&q=meaning&type=site%2Fdocumentation&limit=1"
	first := request("GET", path, 200)
	if first.Header().Get("Cache-Control") != "no-store" || first.Header().Get("ETag") != "" || first.Header().Get("Access-Control-Allow-Origin") != "https://front.example" || f.query.TypeID != f.selected.ID {
		t.Fatal("keyword response policy or type scope incorrect")
	}
	var page struct {
		Mode     string `json:"mode"`
		Fallback bool   `json:"fallback"`
		Next     string `json:"next_cursor"`
	}
	if json.Unmarshal(first.Body.Bytes(), &page) != nil || page.Mode != "keyword" || page.Fallback || page.Next == "" {
		t.Fatal("keyword response missing scoped continuation")
	}
	filteredPath := path + "&filter.position=1&filter.release=v1"
	filtered := request("GET", filteredPath, 200)
	var filteredPage struct {
		Next string `json:"next_cursor"`
	}
	if json.Unmarshal(filtered.Body.Bytes(), &filteredPage) != nil || filteredPage.Next == "" || len(f.filters) != 2 || f.filters[0].Key != "position" {
		t.Fatal("filtered selection or cursor missing")
	}
	request("GET", filteredPath+"&after="+url.QueryEscape(filteredPage.Next), 200)
	if f.fieldAfter == nil || !f.subject {
		t.Fatal("filtered continuation missing")
	}
	request("GET", strings.Replace(filteredPath, "filter.position=1", "filter.position=2", 1)+"&after="+url.QueryEscape(filteredPage.Next), 400)
	request("GET", filteredPath+"&filter.position=2", 400)
	request("GET", path+"&mode=hybrid&filter.release=v1", 400)
	encoded := url.Values{}
	for _, key := range []string{"a", "b", "c", "d"} {
		encoded.Set("filter."+key, strings.Repeat("я", storage.MaxPublicFieldFilterBytes/2))
	}
	longPath := path + "&" + encoded.Encode()
	longPage := request("GET", longPath, 200)
	var continuation struct {
		Next string `json:"next_cursor"`
	}
	if json.Unmarshal(longPage.Body.Bytes(), &continuation) != nil || continuation.Next == "" {
		t.Fatal("no search cursor for percent-encoded filters")
	}
	request("GET", longPath+"&after="+url.QueryEscape(continuation.Next), 200)
	if f.fieldAfter == nil || len(f.filters) != 4 || f.filters[3].Value != encoded.Get("filter.d") {
		t.Fatal("search continuation lost its cursor or filters")
	}
	f.drop = true
	shortened := request("GET", path, 200)
	var short struct {
		Items []any  `json:"items"`
		Next  string `json:"next_cursor"`
	}
	if json.Unmarshal(shortened.Body.Bytes(), &short) != nil || len(short.Items) != 0 || short.Next == "" {
		t.Fatal("recheck lost continuation")
	}
	f.drop = false
	decoded, err := base64.RawURLEncoding.DecodeString(page.Next)
	if err != nil || strings.Contains(string(decoded), "meaning") {
		t.Fatal("cursor exposed query text")
	}
	wrong := httptest.NewRecorder()
	a.ServeHTTP(wrong, httptest.NewRequest("GET", "https://wrong.example"+ContentAPIPath+path, nil))
	if wrong.Code != 404 {
		t.Fatal("wrong host accepted")
	}
	request("GET", path+"&after="+url.QueryEscape(page.Next), 200)
	if !f.subject || f.query.After == nil {
		t.Fatal("subject continuation missing")
	}
	request("GET", strings.Replace(path, "q=meaning", "q=other", 1)+"&after="+page.Next, 400)
	f.epoch = uuid.New()
	request("GET", path+"&after="+page.Next, 400)
	f.epoch = uuid.Nil
	f.selected.Policy = strings.Repeat("b", 64)
	request("GET", path+"&after="+page.Next, 400)
	head := request("HEAD", path, 200)
	if head.Body.Len() != 0 || head.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("HEAD exposed a body or cache")
	}
	a.SetPublicSearchHybrid(publicSearchHybridFixture{ranked: true, hits: f.hits[:1]})
	hybrid := request("GET", "/search?locale=en&q=meaning&mode=hybrid", 200)
	if !strings.Contains(hybrid.Body.String(), `"mode":"hybrid"`) || !strings.Contains(hybrid.Body.String(), `"title":"First"`) {
		t.Fatal("ranked mode not reported")
	}
	a.SetPublicSearchHybrid(publicSearchHybridFixture{})
	fallback := request("GET", "/search?locale=en&q=meaning&mode=hybrid", 200)
	if !strings.Contains(fallback.Body.String(), `"fallback":true`) || strings.Contains(fallback.Body.String(), "next_cursor") {
		t.Fatal("fallback not reported")
	}
	for _, bad := range []string{"/search?locale=en&q=", "/search?locale=EN&q=x", "/search?locale=en&q=x&q=y", "/search?locale=en&q=x&filter.release=v1", "/search?locale=en&q=x&mode=hybrid&type=site%2Fdocumentation", "/search?locale=en&q=x&mode=hybrid&after=x", "/search?locale=en&q=x&limit=51", "/search?locale=en&q=x&mode=unknown", "/search?locale=en&q=one+two+three+four+five+six+seven+eight+nine", "/search?locale=en&q=" + strings.Repeat("x", 257)} {
		request("GET", bad, 400)
	}
	pre := httptest.NewRequest("OPTIONS", "https://public.example"+ContentAPIPath+"/search?locale=en&q=x", nil)
	pre.Header.Set("Origin", "https://front.example")
	pre.Header.Set("Access-Control-Request-Method", "GET")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, pre)
	if w.Code != 204 {
		t.Fatalf("preflight %d", w.Code)
	}
}
