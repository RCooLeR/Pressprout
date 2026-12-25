package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type visibilityContentAPIReader struct {
	page        storage.PublicPage
	collections []storage.PublishedItem
	lastQuery   storage.ArchiveQuery
}

func (r *visibilityContentAPIReader) ModuleOn(context.Context, string) bool { return true }
func (r *visibilityContentAPIReader) RuntimeEpoch(context.Context) (uuid.UUID, error) {
	return uuid.MustParse("10000000-0000-4000-8000-000000000001"), nil
}
func (r *visibilityContentAPIReader) PublicContentLocales(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error) {
	return storage.LanguageLayout{Default: "en", Locales: []string{"en"}}, nil
}
func (r *visibilityContentAPIReader) ListPublicContentTypes(context.Context, storage.PublicContentQuery, uuid.UUID) ([]storage.PublicContentType, error) {
	return nil, nil
}
func (r *visibilityContentAPIReader) ListPublicContent(context.Context, storage.PublicContentQuery) ([]storage.PublicContentSummary, error) {
	return nil, nil
}
func (r *visibilityContentAPIReader) ReadPublicContent(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicRenderGate, storage.PublicPage, error) {
	return storage.PublicRenderGate{Item: r.page.PublishedItem}, r.page, nil
}
func (r *visibilityContentAPIReader) ListPublishedType(_ context.Context, q storage.ArchiveQuery, _, _ string) (string, []storage.PublishedItem, error) {
	r.lastQuery = q
	return "Items", r.collections, nil
}

func TestContentAPIOmitsThemeOnlyFieldsAndRows(t *testing.T) {
	site, host, articleID, flexFieldID, rowPublicID, rowThemeID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	now := time.Now().UTC().Truncate(time.Second)

	publicRow := content.ThemeRow{
		Layout: "flexible",
		Fields: content.ThemeFields{
			"public_title": {Kind: "text", State: "scalar", Value: "Public Banner"},
			"internal_css": {Kind: "text", State: "scalar", Value: "theme-grid-3", ThemeOnly: true},
		},
		Order: []string{"public_title", "internal_css"},
		Flexible: &content.FlexibleRow{
			Key:   "hero",
			Label: "Hero",
			Fields: content.ThemeFields{
				"public_title": {Kind: "text", State: "scalar", Value: "Public Banner"},
				"internal_css": {Kind: "text", State: "scalar", Value: "theme-grid-3", ThemeOnly: true},
			},
			Order: []string{"public_title", "internal_css"},
		},
	}
	publicRow.BindRootFlexible(flexFieldID, rowPublicID)

	themeOnlyRow := content.ThemeRow{
		Layout: "flexible",
		Fields: content.ThemeFields{
			"secret_layout": {Kind: "text", State: "scalar", Value: "Theme-only module", ThemeOnly: true},
		},
		Order: []string{"secret_layout"},
		Flexible: &content.FlexibleRow{
			Key:   "theme_widget",
			Label: "Theme Widget",
			Fields: content.ThemeFields{
				"secret_layout": {Kind: "text", State: "scalar", Value: "Theme-only module", ThemeOnly: true},
			},
			Order:     []string{"secret_layout"},
			ThemeOnly: true,
		},
	}
	themeOnlyRow.BindRootFlexible(flexFieldID, rowThemeID)

	block1ID, block2ID := uuid.NewString(), uuid.NewString()
	body, err := json.Marshal(map[string]any{
		"format":           "pressprout.blocks",
		"version":          1,
		"field_row_blocks": []string{block1ID, block2ID},
		"blocks": []map[string]any{
			{"id": block1ID, "type": "core.field-row", "version": 1, "attrs": map[string]any{"field_id": flexFieldID.String(), "row_id": rowPublicID.String()}},
			{"id": block2ID, "type": "core.field-row", "version": 1, "attrs": map[string]any{"field_id": flexFieldID.String(), "row_id": rowThemeID.String()}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	page := storage.PublicPage{
		PublishedArticle: storage.PublishedArticle{
			PublishedItem: storage.PublishedItem{
				SiteID: site, HostID: host, ContentID: articleID, TypeID: uuid.New(),
				Locale: "en", Path: "/en/visibility-demo", Title: "Visibility Demo",
				Revision: 1, PublishedAt: now,
			},
			Body: body,
		},
		TypeNamespace: "core",
		TypeKey:       "page",
		TypeLabel:     "Page",
		Fields: content.ThemeFields{
			"api_summary":      {Kind: "text", State: "scalar", Value: "Visible everywhere"},
			"theme_badge":      {Kind: "text", State: "scalar", Value: "Theme only badge", ThemeOnly: true},
			"sections":         {Kind: "container", State: "container", Value: []content.ThemeRow{publicRow, themeOnlyRow}},
			"theme_container":  {Kind: "container", State: "container", Value: []content.ThemeRow{{Layout: "group", Fields: content.ThemeFields{"child": {Kind: "text", State: "scalar", Value: "nested"}}}}, ThemeOnly: true},
		},
	}

	reader := &visibilityContentAPIReader{page: page}
	api, err := NewContentAPI(site, host, "https://site.example", reader, true, "epoch")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "https://site.example"+ContentAPIPath+"/content/resolve?path=/en/visibility-demo", nil)
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var detail struct {
		Fields map[string]json.RawMessage `json:"fields"`
		Body   struct {
			Blocks []struct {
				Type string `json:"type"`
				Row  *struct {
					Layout string                     `json:"layout"`
					Fields map[string]json.RawMessage `json:"fields"`
				} `json:"row"`
			} `json:"blocks"`
		} `json:"body"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if _, ok := detail.Fields["api_summary"]; !ok {
		t.Fatal("public_api field api_summary missing from ContentAPI response")
	}
	if _, ok := detail.Fields["theme_badge"]; ok {
		t.Fatal("theme_only field theme_badge leaked into ContentAPI response")
	}
	if _, ok := detail.Fields["theme_container"]; ok {
		t.Fatal("theme_only container leaked into ContentAPI response")
	}
	if len(detail.Body.Blocks) != 1 || detail.Body.Blocks[0].Row == nil || detail.Body.Blocks[0].Row.Layout != "hero" {
		t.Fatalf("expected only public hero field-row block, got %+v", detail.Body.Blocks)
	}
	if _, ok := detail.Body.Blocks[0].Row.Fields["internal_css"]; ok {
		t.Fatal("theme_only child inside public flexible row leaked into ContentAPI field-row")
	}
	if _, ok := detail.Body.Blocks[0].Row.Fields["public_title"]; !ok {
		t.Fatal("public_api child missing from ContentAPI field-row")
	}

	// Collection cards also strip ThemeOnly fields.
	cardItem := storage.PublishedItem{
		SiteID: site, HostID: host, ContentID: uuid.New(), Locale: "en", Path: "/en/card", Title: "Card", PublishedAt: now,
		PublishedCard: &storage.PublishedCard{
			Fields: content.ThemeFields{
				"public_card": {Kind: "text", State: "scalar", Value: "shown"},
				"theme_card":  {Kind: "text", State: "scalar", Value: "hidden-in-api", ThemeOnly: true},
			},
		},
	}
	cards := api.collectionCards([]storage.PublishedItem{cardItem}, apiType("core", "post", "Post"))
	if len(cards) != 1 || cards[0].Fields["public_card"].Value != "shown" || cards[0].Fields["theme_card"].Kind != "" {
		t.Fatalf("unexpected collection card projection: %+v", cards)
	}

	// Related collection MatchField ignores ThemeOnly fields when serving ContentAPI.
	_, _, availableAPI, err := readArticleCollection(t.Context(), reader, site, host, page, rendering.NamedCollection{
		Name: "related", Namespace: "core", Type: "post", Limit: 3, MatchField: "theme_badge",
	}, true)
	if err != nil || availableAPI {
		t.Fatalf("ContentAPI related collection used a theme_only MatchField: available=%v err=%v", availableAPI, err)
	}
	_, _, availableTheme, err := readArticleCollection(t.Context(), reader, site, host, page, rendering.NamedCollection{
		Name: "related", Namespace: "core", Type: "post", Limit: 3, MatchField: "theme_badge",
	}, false)
	if err != nil || !availableTheme || reader.lastQuery.PublicAPIOnly {
		t.Fatalf("Theme related collection failed on theme_only MatchField: available=%v err=%v query=%+v", availableTheme, err, reader.lastQuery)
	}
}
