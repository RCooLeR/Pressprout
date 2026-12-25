package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type stubPublicThemeQueryStore struct {
	page  storage.PublicPage
	items []storage.PublishedItem
	byID  map[uuid.UUID]storage.PublishedItem
}

func (s *stubPublicThemeQueryStore) LookupPublicPage(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
	return s.page, nil
}
func (s *stubPublicThemeQueryStore) ListThemePublishedType(_ context.Context, _ storage.ThemeTypeQuery) ([]storage.PublishedItem, error) {
	return s.items, nil
}
func (s *stubPublicThemeQueryStore) CountThemePublishedType(_ context.Context, _ storage.ThemeTypeQuery) (int64, error) {
	return int64(len(s.items)), nil
}
func (s *stubPublicThemeQueryStore) LookupPublishedCardByPath(_ context.Context, _, _ uuid.UUID, path string) (storage.PublishedItem, error) {
	for _, it := range s.items {
		if it.Path == path {
			return it, nil
		}
	}
	return storage.PublishedItem{}, storage.ErrNotFound
}
func (s *stubPublicThemeQueryStore) LookupPublishedCardByID(_ context.Context, _, _, id uuid.UUID) (storage.PublishedItem, error) {
	it, ok := s.byID[id]
	if !ok {
		return storage.PublishedItem{}, storage.ErrNotFound
	}
	return it, nil
}

func TestPublicHandlerServesThemeQueriesAndBypassesSharedCache(t *testing.T) {
	site, host, articleID, targetID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	now := time.Now().UTC().Truncate(time.Second)

	target := storage.PublishedItem{
		SiteID: site, HostID: host, ContentID: targetID, Locale: "en",
		Title: "Live Event", Path: "/en/live-event", PublishedAt: now,
		PublishedCard: &storage.PublishedCard{
			Fields: content.ThemeFields{"venue": {Kind: "text", State: "scalar", Value: "Main Hall", ThemeOnly: true}},
		},
	}
	store := &stubPublicThemeQueryStore{
		page: storage.PublicPage{
			PublishedArticle: storage.PublishedArticle{
				PublishedItem: storage.PublishedItem{
					SiteID: site, HostID: host, ContentID: articleID, Locale: "en",
					Title: "Events Home", Path: "/en/events", PublishedAt: now, Revision: 1,
				},
				Body: json.RawMessage(`[]`),
			},
			TypeNamespace: "core", TypeKey: "page", TypeLabel: "Page",
		},
		items: []storage.PublishedItem{target},
		byID:  map[uuid.UUID]storage.PublishedItem{targetID: target},
	}
	theme, err := rendering.LoadEntries(map[string]string{
		"single.html": `<h1>{{.Content.Title}}</h1><p>Count:{{.Query.Count "studio/event"}}</p>{{range .Query.List "studio/event" 5}}<a href="{{.URL}}">{{.Title}} ({{(index .Fields "venue").Value}})</a>{{end}}`,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewPublic(site, host, "https://site.example", store, theme)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://site.example/en/events", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Count:1") || !strings.Contains(body, `Live Event (Main Hall)`) {
		t.Fatalf("theme queries did not render live published card: %s", body)
	}

	// Verify shared-cache render refuses dynamic .Query templates with errUnknownDependencies.
	ph, err := newPublicHandler(site, host, "https://site.example", store, PublicPageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ph.renderPage(t.Context(), store.page, "https://site.example/en/events", theme, "", "", true, false)
	if !errors.Is(err, errUnknownDependencies) {
		t.Fatalf("expected errUnknownDependencies for requireDeclared=true, got %v", err)
	}
}
