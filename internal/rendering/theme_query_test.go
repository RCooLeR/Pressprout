package rendering

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

type stubThemeQueryBackend struct {
	listItems map[string][]ArchiveItem
	counts    map[string]int64
	byPath    map[string]ArchiveItem
	byID      map[uuid.UUID]ArchiveItem
	calls     int
}

func (s *stubThemeQueryBackend) List(_ context.Context, ns, key, locale string, limit int, filters map[string]string) ([]ArchiveItem, error) {
	s.calls++
	k := ns + "/" + key + ":" + locale
	if v := filters["topic"]; v != "" {
		k += ":topic=" + v
	}
	items, ok := s.listItems[k]
	if !ok {
		return nil, ErrThemeQueryNotFound
	}
	return items[:min(limit, len(items))], nil
}

func (s *stubThemeQueryBackend) Count(_ context.Context, ns, key, locale string, filters map[string]string) (int64, error) {
	s.calls++
	k := ns + "/" + key + ":" + locale
	if v := filters["topic"]; v != "" {
		k += ":topic=" + v
	}
	n, ok := s.counts[k]
	if !ok {
		return 0, ErrThemeQueryNotFound
	}
	return n, nil
}

func (s *stubThemeQueryBackend) ByPath(_ context.Context, path string) (*ArchiveItem, error) {
	s.calls++
	item, ok := s.byPath[path]
	if !ok {
		return nil, ErrThemeQueryNotFound
	}
	return &item, nil
}

func (s *stubThemeQueryBackend) ByID(_ context.Context, id uuid.UUID) (*ArchiveItem, error) {
	s.calls++
	item, ok := s.byID[id]
	if !ok {
		return nil, ErrThemeQueryNotFound
	}
	return &item, nil
}

func TestThemeQueriesInTemplateAndBudget(t *testing.T) {
	refID := uuid.New()
	entries := map[string]string{
		"single.html": `<h1>{{.Content.Title}}</h1>` +
			`{{template "partials/sidebar.html" .}}` +
			`<p>Total:{{.Query.Count "studio/event"}}</p>` +
			`<p>Filtered:{{.Query.CountWhere "studio/event" "topic" "go"}}</p>` +
			`{{range .Query.ListWhere "studio/event" 5 "topic" "go"}}<a href="{{.URL}}">{{.Title}}</a>{{end}}` +
			`{{with .Query.ByPath "/en/featured"}}<div class="feat">{{.Title}}</div>{{end}}` +
			`{{with .Query.ByPath "/en/missing"}}<span>NO</span>{{else}}<span>MISSING</span>{{end}}` +
			`{{with index .Content.Fields "ref_id"}}{{with $.Query.ByID .Value}}<div class="ref">{{.Title}}</div>{{end}}{{end}}`,
		"single-plain.html": `<h1>{{.Content.Title}}</h1>`,
	}
	partials := map[string]string{
		"sidebar.html": `{{range .Query.List "post" 2}}<aside>{{.Title}}</aside>{{end}}`,
	}
	renderer, err := LoadComposition(entries, partials, nil)
	if err != nil {
		t.Fatalf("compile theme with .Query failed: %v", err)
	}
	if !renderer.UsesThemeQueries("single.html") {
		t.Fatal("single.html should report UsesThemeQueries=true")
	}
	if renderer.UsesThemeQueries("single-plain.html") {
		t.Fatal("single-plain.html should report UsesThemeQueries=false")
	}

	backend := &stubThemeQueryBackend{
		listItems: map[string][]ArchiveItem{
			"core/post:en":             {{Title: "News One", URL: "/en/news-1"}},
			"studio/event:en:topic=go": {{Title: "Go Meetup", URL: "/en/go-meetup"}},
		},
		counts: map[string]int64{
			"studio/event:en":          4,
			"studio/event:en:topic=go": 1,
		},
		byPath: map[string]ArchiveItem{
			"/en/featured": {Title: "Featured Guide", URL: "/en/featured"},
		},
		byID: map[uuid.UUID]ArchiveItem{
			refID: {Title: "Referenced Item", URL: "/en/ref-item"},
		},
	}

	var out bytes.Buffer
	err = renderer.Render(&out, Page{
		Locale:  "en",
		Title:   "Landing",
		Body:    json.RawMessage("[]"),
		Queries: NewThemeQueries(t.Context(), "en", backend),
		Fields:  article.ThemeFields{"ref_id": {Kind: "text", State: "scalar", Value: refID.String()}},
	})
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	html := out.String()
	for _, want := range []string{"<aside>News One</aside>", "Total:4", "Filtered:1", `<a href="/en/go-meetup">Go Meetup</a>`, `<div class="feat">Featured Guide</div>`, "<span>MISSING</span>", `<div class="ref">Referenced Item</div>`} {
		if !strings.Contains(html, want) {
			t.Fatalf("missing %q in rendered HTML:\n%s", want, html)
		}
	}

	// Verify per-render query budget enforcement.
	q := NewThemeQueries(t.Context(), "en", backend)
	for range MaxThemeQueriesPerRender {
		if _, err := q.Count("studio/event"); err != nil {
			t.Fatalf("unexpected budget error before limit: %v", err)
		}
	}
	if _, err := q.Count("studio/event"); err == nil {
		t.Fatal("expected error when exceeding MaxThemeQueriesPerRender")
	}
}
