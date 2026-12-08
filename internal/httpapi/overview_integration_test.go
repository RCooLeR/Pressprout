package httpapi

import (
	"encoding/json"
	"net/url"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestOverviewHTTPContract covers the overview's summary endpoints: content
// counts, recent edits and site health, with the grants of the lists they
// summarize.
func TestOverviewHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "desk", Key: "post", Label: "Posts"}))
	identity := access.New(store)
	login := func(name string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		password := uuid.NewString()
		id, err := identity.CreateUser(ctx, site, name, password, role, locale, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return id, session.Token
	}
	actor, operator := login("overview-admin", access.Admin, "")
	_, editor := login("overview-editor", access.Editor, "en")
	draft := func(locale, title string) {
		t.Helper()
		_, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: locale, Title: title, Body: []byte(`[]`)})
		must(err)
	}
	draft("en", "Saving tomato seeds")
	draft("uk", "Зимове укриття троянд")
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	decode := func(path, token string, value any) {
		t.Helper()
		must(json.Unmarshal(request("GET", path, token, "", nil, 200).Body.Bytes(), value))
	}

	t.Run("content counts", func(t *testing.T) {
		const path = "/api/v1/content/counts"
		request("GET", path, "", "", nil, 401)
		request("GET", path+"?locale=uk", operator, "", nil, 400)
		var all storage.ContentCounts
		decode(path, operator, &all)
		if len(all.Types) != 1 || all.Types[0].TypeID != kind || all.Types[0].Key != "post" || all.Types[0].Counts.All != 2 ||
			all.Types[0].Counts.Drafts != 2 || all.Types[0].Counts.Trash == nil || *all.Types[0].Counts.Trash != 0 {
			t.Fatalf("operator counts: %+v", all.Types)
		}
		want := []storage.TranslationGap{{Locale: "en", Missing: 1}, {Locale: "uk", Missing: 1}}
		if !slices.Equal(all.Locales, []string{"en", "uk"}) || !slices.Equal(all.MissingTranslations, want) {
			t.Fatalf("operator locales: %+v", all)
		}
		var english storage.ContentCounts
		decode(path, editor, &english)
		if len(english.Types) != 1 || english.Types[0].Counts.All != 1 || !slices.Equal(english.Locales, []string{"en"}) ||
			english.MissingTranslations != nil {
			t.Fatalf("English editor counts: %+v", english)
		}
	})

	t.Run("recent edits", func(t *testing.T) {
		const path = "/api/v1/content/recent-edits"
		request("GET", path, "", "", nil, 401)
		request("GET", path+"?limit=21", operator, "", nil, 400)
		var page struct {
			Items []storage.RecentEdit `json:"items"`
		}
		decode(path+"?limit=1", operator, &page)
		if len(page.Items) != 1 || page.Items[0].Title != "Зимове укриття троянд" || page.Items[0].Editor != "overview-admin" {
			t.Fatalf("operator recent edits: %+v", page.Items)
		}
		decode(path, editor, &page)
		if len(page.Items) != 1 || page.Items[0].Locale != "en" || page.Items[0].TypeKey != "post" {
			t.Fatalf("English editor recent edits: %+v", page.Items)
		}
	})

	t.Run("site health", func(t *testing.T) {
		const path = "/api/v1/site/health"
		request("GET", path, "", "", nil, 401)
		request("GET", path, editor, "", nil, 403)
		request("GET", path+"?verbose=1", operator, "", nil, 400)
		var health storage.DatabaseHealth
		decode(path, operator, &health)
		if health.Schema.Version != int64(storage.RequiredSchemaVersion()) || health.Schema.Required != int64(storage.RequiredSchemaVersion()) ||
			health.Schema.Dirty || health.Database.Engine == "" || health.Database.ServerVersion == "" {
			t.Fatalf("site health: %+v", health)
		}
	})

	t.Run("quick draft", func(t *testing.T) {
		// The overview's Quick draft sends paragraph blocks, an empty slug and no field values.
		draft := map[string]any{"type_id": kind, "locale": "en", "title": "Quick draft from the overview", "slug": "", "values": []any{},
			"body": map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{
				map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": "First paragraph."}},
				map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": "Second paragraph."}},
			}}}
		request("POST", "/api/v1/content", editor, "", draft, 201)
		var page struct {
			Items []storage.RecentEdit `json:"items"`
		}
		decode("/api/v1/content/recent-edits?limit=1", operator, &page)
		if len(page.Items) != 1 || page.Items[0].Title != "Quick draft from the overview" || page.Items[0].Editor != "overview-editor" {
			t.Fatalf("the quick draft is not the latest edit: %+v", page.Items)
		}
	})
}
