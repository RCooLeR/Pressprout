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

type fieldContentFixture struct {
	contentAPIFixture
	got    storage.PublicFieldQuery
	policy string
}

func (f *fieldContentFixture) ListPublicFieldContent(_ context.Context, q storage.PublicFieldQuery) (storage.PublicFieldPage, error) {
	f.got = q
	if q.After != nil && q.After.Policy != f.policy {
		return storage.PublicFieldPage{}, storage.ErrInvalid
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return storage.PublicFieldPage{Policy: f.policy, Items: []storage.PublicFieldItem{{PublicContentSummary: storage.PublicContentSummary{PublishedItem: storage.PublishedItem{ContentID: uuid.MustParse("019ab080-0000-7000-8000-000000000001"), PublishedAt: at, Title: "First"}, Type: storage.PublicContentType{Namespace: "site", Key: "documentation"}}}, {PublicContentSummary: storage.PublicContentSummary{PublishedItem: storage.PublishedItem{ContentID: uuid.MustParse("019ab080-0000-7000-8000-000000000002"), PublishedAt: at, Title: "Second"}, Type: storage.PublicContentType{Namespace: "site", Key: "documentation"}}}}}, nil
}
func TestPublicFieldContentAPI(t *testing.T) {
	f := &fieldContentFixture{policy: strings.Repeat("a", 64)}
	a, err := NewContentAPI(uuid.New(), uuid.New(), "https://public.example", f, false, "")
	if err != nil {
		t.Fatal(err)
	}
	request := func(path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", "https://public.example"+ContentAPIPath+path, nil))
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w
	}
	path := "/content?locale=en&type=site%2Fdocumentation&filter.release=v1&sort=position&limit=1"
	first := request(path, 200)
	if len(f.got.Filters) != 1 || f.got.Filters[0].Key != "release" || f.got.Sort != "position" {
		t.Fatal("query not passed through")
	}
	head := httptest.NewRecorder()
	a.ServeHTTP(head, httptest.NewRequest("HEAD", "https://public.example"+ContentAPIPath+path, nil))
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("ETag") != first.Header().Get("ETag") {
		t.Fatal("HEAD differs from GET")
	}
	var data struct {
		Next string `json:"next_cursor"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &data); err != nil || data.Next == "" {
		t.Fatal("missing cursor")
	}
	request(path+"&after="+data.Next, 200)
	for _, value := range []string{strings.Repeat("x", 975), strings.Repeat("я", storage.MaxPublicFieldFilterBytes/2)} {
		params := url.Values{"locale": {"en"}, "type": {"site/documentation"}, "limit": {"1"}}
		for _, field := range []string{"a", "b", "c", "d"} {
			params.Set("filter."+field, value)
		}
		page := request("/content?"+params.Encode(), 200)
		var continuation struct {
			Next string `json:"next_cursor"`
		}
		if err := json.Unmarshal(page.Body.Bytes(), &continuation); err != nil || continuation.Next == "" {
			t.Fatalf("missing cursor with %d-byte values: %v", len(value), err)
		}
		params.Set("after", continuation.Next)
		request("/content?"+params.Encode(), 200)
		if f.got.After == nil || len(f.got.Filters) != 4 || f.got.Filters[3].Value != value {
			t.Fatal("continuation did not preserve the cursor and all four values")
		}
	}
	request("/content?locale=en&type=site%2Fdocumentation&filter.a="+strings.Repeat("x", maxContentQueryBytes("content")), 400)
	f.epoch = uuid.New()
	request(path+"&after="+data.Next, 400)
	f.epoch = uuid.Nil
	request(path+"&after=not-a-cursor", 400)
	request(strings.Replace(path, "filter.release=v1", "filter.release=v2", 1)+"&after="+data.Next, 400)
	request("/content?locale=en&type=Library%252FTeam%2FGuide%2520Part&filter.release=v1", 200)
	if f.got.Base.Namespace != "Library/Team" || f.got.Base.TypeKey != "Guide Part" {
		t.Fatal("escaped type selector changed")
	}
	f.policy = strings.Repeat("b", 64)
	request(path+"&after="+data.Next, 400)
	for _, bad := range []string{"/content?locale=en&filter.release=v1", "/content?locale=en&type=site%2Fdocumentation&filter.=x", "/content?locale=en&type=site%2Fdocumentation&filter.a=x&filter.a=y", "/content?locale=en&type=site%2Fdocumentation&filter.a=x&filter.b=x&filter.c=x&filter.d=x&filter.e=x", "/content?locale=en&type=site%2Fdocumentation&sort=x&software_release=v1.0.0"} {
		request(bad, 400)
	}
}
