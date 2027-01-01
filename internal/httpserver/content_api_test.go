package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type contentAPIFixture struct {
	page      storage.PublicPage
	err       error
	epoch     uuid.UUID
	items     []storage.PublicContentSummary
	types     []storage.PublicContentType
	lastQuery storage.PublicContentQuery
	// off names the built-in modules that are off.
	off map[string]bool
}

func (f *contentAPIFixture) ModuleOn(_ context.Context, id string) bool { return !f.off[id] }

func (f *contentAPIFixture) RuntimeEpoch(context.Context) (uuid.UUID, error) { return f.epoch, nil }
func (f *contentAPIFixture) PublicContentLocales(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error) {
	return storage.LanguageLayout{Default: "en", Locales: []string{"en", "ar"}}, f.err
}
func (f *contentAPIFixture) ListPublicContentTypes(context.Context, storage.PublicContentQuery, uuid.UUID) ([]storage.PublicContentType, error) {
	return f.types, f.err
}
func (f *contentAPIFixture) ListPublicContent(_ context.Context, q storage.PublicContentQuery) ([]storage.PublicContentSummary, error) {
	f.lastQuery = q
	return f.items, f.err
}
func (f *contentAPIFixture) ReadPublicContent(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicRenderGate, storage.PublicPage, error) {
	return storage.PublicRenderGate{}, f.page, f.err
}

func TestContentAPIProjectionDoesNotExposeRawRevision(t *testing.T) {
	id, approved, unapproved := uuid.New(), uuid.New(), uuid.New()
	body := `{"format":"pressprout.blocks","version":1,"excerpt":"Public excerpt","blocks":[` +
		`{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"Public paragraph"}},` +
		`{"id":"` + uuid.NewString() + `","type":"plugin.secret","version":1,"attrs":{"token":"PRIVATE-MODULE-PAYLOAD"}},` +
		`{"id":"` + uuid.NewString() + `","type":"core.image","version":1,"attrs":{"version_id":"` + approved.String() + `","alt":"Public alt","caption":""}},` +
		`{"id":"` + uuid.NewString() + `","type":"core.image","version":1,"attrs":{"version_id":"` + unapproved.String() + `","alt":"UNAPPROVED-IMAGE","caption":""}}]}`
	fixture := &contentAPIFixture{page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{ContentID: id, Locale: "en", Title: "Public title", Path: "/guide", Revision: 999}, Body: json.RawMessage(body)}, TypeNamespace: "core", TypeKey: "post", TypeLabel: "Post", InlineImages: map[uuid.UUID]storage.FeaturedRendition{approved: {Width: 320, Height: 200}}, Fields: content.ThemeFields{"rich": {Kind: "text", State: "scalar", RichText: true, Value: `<p>Hello</p><script>PRIVATE-SCRIPT</script>`}, "amount": {Kind: "price", State: "scalar", Value: content.ThemePrice{Amount: "123.0001", Currency: "UAH"}}, "empty": {Kind: "text", State: "null"}}}}
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", fixture, true, "")
	if err != nil {
		t.Fatal(err)
	}
	dto := api.detail(fixture.page)
	encoded, err := json.Marshal(dto)
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	for _, secret := range []string{"PRIVATE-MODULE-PAYLOAD", "PRIVATE-IMPORT-PAYLOAD", "PRIVATE-SCRIPT", "UNAPPROVED-IMAGE", "schema_version", "module_overrides", "version_id", unapproved.String()} {
		if strings.Contains(text, secret) {
			t.Fatalf("public DTO leaked %s", secret)
		}
	}
	if !dto.Body.Incomplete || len(dto.Body.Blocks) != 2 || dto.Body.Blocks[0].Text != "Public paragraph" || dto.Body.Blocks[1].Image == nil || dto.Fields["rich"].Value != "" || dto.Fields["empty"].Value != nil {
		t.Fatalf("incorrect safe core projection: %s", text)
	}
	api.images = false
	dto = api.detail(fixture.page)
	if len(dto.Body.Blocks) != 1 || dto.FeaturedImage != nil {
		t.Fatal("API advertised media without a file store")
	}
}

func TestContentAPIHeadersCursorsAndLiveReads(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	fixture := &contentAPIFixture{page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{ContentID: uuid.New(), Locale: "en", Title: "Public", Path: "/guide", PublishedAt: now, UpdatedAt: now}, Body: json.RawMessage(`[]`)}}}
	for range 2 {
		fixture.items = append(fixture.items, storage.PublicContentSummary{PublishedItem: storage.PublishedItem{ContentID: uuid.New(), Locale: "en", Title: "Public", Path: "/guide", PublishedAt: now, UpdatedAt: now}, Type: storage.PublicContentType{Namespace: "core", Key: "post", Label: "Post"}})
	}
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", fixture, false, "")
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, target, tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://public.example"+ContentAPIPath+target, nil)
		if tag != "" {
			r.Header.Set("If-None-Match", tag)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, target, w.Code, w.Body)
		}
		return w
	}
	first := request("GET", "/content/resolve?path=%2Fguide", "", 200)
	tag := first.Header().Get("ETag")
	if tag == "" || first.Header().Get("Cache-Control") != "no-cache" || first.Header().Get("Content-Language") != "en" {
		t.Fatal("missing validators")
	}
	head := request("HEAD", "/content/resolve?path=%2Fguide", "", 200)
	if head.Body.Len() != 0 || head.Header().Get("ETag") != tag || head.Header().Get("Content-Length") != first.Header().Get("Content-Length") {
		t.Fatal("HEAD differs from GET")
	}
	request("GET", "/content/resolve?path=%2Fguide", "W/"+tag, 304)
	fixture.page.Fields = content.ThemeFields{"second": {Kind: "text", State: "scalar", Value: "B"}, "first": {Kind: "text", State: "scalar", Value: "A"}}
	stable := request("GET", "/content/resolve?path=%2Fguide", "", 200).Header().Get("ETag")
	for range 10 {
		request("GET", "/content/resolve?path=%2Fguide", stable, 304)
	}
	fixture.page.Fields = nil
	fixture.err = storage.ErrNotFound
	missing := request("GET", "/content/resolve?path=%2Fguide", tag, 404)
	if missing.Header().Get("ETag") != "" || missing.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("withdrawal returned a cached validator")
	}
	fixture.err = nil
	fixture.epoch = uuid.New()
	if request("GET", "/content/resolve?path=%2Fguide", tag, 200).Header().Get("ETag") == tag {
		t.Fatal("restore epoch did not rotate validator")
	}
	listed := request("GET", "/content?locale=en&limit=1", "", 200)
	var page struct {
		Next string `json:"next_cursor"`
	}
	if err = json.Unmarshal(listed.Body.Bytes(), &page); err != nil || page.Next == "" {
		t.Fatal("missing cursor")
	}
	request("GET", "/content?locale=ar&limit=1&after="+url.QueryEscape(page.Next), "", 400)
	request("GET", "/types?locale=en&after="+url.QueryEscape(page.Next), "", 400)
	request("GET", "/content?locale=en&type=core/post&after="+url.QueryEscape(page.Next), "", 400)
	sinceStr := now.Add(-time.Minute).Format(time.RFC3339Nano)
	sinceListed := request("GET", "/content?locale=en&limit=1&updated_since="+url.QueryEscape(sinceStr), "", 200)
	if !fixture.lastQuery.UpdatedSince.Equal(now.Add(-time.Minute)) {
		t.Fatalf("updated_since query = %v, want %v", fixture.lastQuery.UpdatedSince, now.Add(-time.Minute))
	}
	var sincePage struct {
		Next string `json:"next_cursor"`
	}
	if err = json.Unmarshal(sinceListed.Body.Bytes(), &sincePage); err != nil || sincePage.Next == "" {
		t.Fatal("missing updated_since cursor")
	}
	// Cursor bound to updated_since must fail without the same watermark, and succeed with it.
	request("GET", "/content?locale=en&limit=1&after="+url.QueryEscape(sincePage.Next), "", 400)
	request("GET", "/content?locale=en&limit=1&updated_since="+url.QueryEscape(sinceStr)+"&after="+url.QueryEscape(sincePage.Next), "", 200)
	for _, target := range []string{"/locales?q=secret", "/content?locale=en&locale=ar", "/content?locale=EN", "/content?locale=en&release=latest", "/content?locale=en&limit=51", "/content?locale=en&updated_since=not-a-date", "/content?locale=en&updated_since=0001-01-01T00:00:00Z", "/content?locale=en&type=core/post&filter.tag=a&updated_since=" + url.QueryEscape(sinceStr), "/types?locale=en&updated_since=" + url.QueryEscape(sinceStr), "/content/resolve?path=https%3A%2F%2Fother.example"} {
		request("GET", target, "", 400)
	}
	request("POST", "/locales", "", 405)
	fixture.err = errors.New("private database detail")
	failed := request("GET", "/locales", "", 503)
	if strings.Contains(failed.Body.String(), "private database") {
		t.Fatal("error exposed storage detail")
	}
}

func TestContentAPIBoundedResponse(t *testing.T) {
	fixture := &contentAPIFixture{page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{Path: "/guide", Locale: "en"}}, Fields: content.ThemeFields{"large": {Kind: "text", State: "scalar", Value: strings.Repeat("x", maxContentAPIBytes)}}}}
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", fixture, false, "")
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	api.ServeHTTP(response, httptest.NewRequest("GET", "https://public.example"+ContentAPIPath+"/content/resolve?path=%2Fguide", nil))
	if response.Code != 503 || strings.Contains(response.Body.String(), "large") || response.Header().Get("ETag") != "" {
		t.Fatal("oversize response committed partial content")
	}
}

func TestContentAPISelectorAndEscapedLinks(t *testing.T) {
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", &contentAPIFixture{}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/uk/Україна", "/ar/العربية", "/space here", "/" + strings.Repeat("я", 250)} {
		link, err := url.Parse(api.detailURL(path))
		if err != nil {
			t.Fatal(err)
		}
		if link.Query().Get("path") != (&url.URL{Path: path}).EscapedPath() {
			t.Fatal("detail link lost canonical escaped path")
		}
		fixture := &contentAPIFixture{page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{Path: path, Locale: "en"}}}}
		api.reader = fixture
		out := httptest.NewRecorder()
		api.ServeHTTP(out, httptest.NewRequest("GET", link.String(), nil))
		if out.Code != 200 {
			t.Fatal("generated canonical API address did not resolve")
		}
	}
	kind := apiType("Library/Team", "Guide Part", "Guide")
	selector := kind.Selector
	namespace, key, ok := strings.Cut(selector, "/")
	if !ok {
		t.Fatal("missing selector delimiter")
	}
	namespace, err = url.PathUnescape(namespace)
	if err != nil {
		t.Fatal(err)
	}
	key, err = url.PathUnescape(key)
	if err != nil || namespace != kind.Namespace || key != kind.Key {
		t.Fatal("portable registry identity did not round trip")
	}
	first := storage.PublicContentQuery{Locale: "en", Namespace: "Library/Team", TypeKey: "Guide"}
	second := storage.PublicContentQuery{Locale: "en", Namespace: "Library", TypeKey: "Team/Guide"}
	if api.cursorScope("content", first) == api.cursorScope("content", second) {
		t.Fatal("cursor scope is ambiguous for portable registry identities")
	}
}
