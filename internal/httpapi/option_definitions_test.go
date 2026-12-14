package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// A definition needs its fields array, as the operator CLI's options define does. The
// request is refused before any storage work, so no store is configured here.
func TestFieldGroupDefinitionNeedsFieldsArray(t *testing.T) {
	a := &API{siteID: uuid.New()}
	operator := access.Principal{SiteID: a.siteID, UserID: uuid.New(), Role: access.Admin}
	for _, body := range []string{`{"title":"Site options"}`, `{"title":"Site options","fields":null}`} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PUT", "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("If-Match", `"0"`)
		r.SetPathValue("location", "options")
		r.SetPathValue("key", "site")
		a.fieldGroup(w, r, operator)
		if w.Code != 400 {
			t.Fatalf("%s: got %d, want 400", body, w.Code)
		}
	}
}

// Remote site tooling defines a Site Options page over the Admin API the same way the
// operator CLI's options define does, then saves its language editions.
func TestSiteOptionDefinitionHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	identity := access.New(store)
	login := func(name string, role access.Role, locale string, bootstrap bool) string {
		password := uuid.NewString()
		_, err := identity.CreateUser(ctx, site, name, password, role, locale, bootstrap)
		check(err)
		session, err := identity.SignIn(ctx, site, name, password)
		check(err)
		return session.Token
	}
	operator := login("options-operator", access.Admin, "", true)
	editor := login("options-editor", access.Editor, "", false)
	origin, err := url.Parse("https://desk.example")
	check(err)
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	check(err)
	request := editorialAIRequest(t, &api, origin)
	read := func(res *httptest.ResponseRecorder, into any) {
		t.Helper()
		check(json.Unmarshal(res.Body.Bytes(), into))
	}

	const path = "/api/v1/field-groups/options/site"
	tagline := map[string]any{"id": "01900000-0000-7000-8000-000000000201", "key": "tagline", "label": "Tagline", "kind": "text"}
	phone := map[string]any{"id": "01900000-0000-7000-8000-000000000202", "key": "phone", "label": "Phone", "kind": "text"}
	definition := map[string]any{"title": "Site options", "fields": []any{tagline}}

	// Only a site-wide operator session may define options.
	request("PUT", path, "", `"0"`, definition, 401)
	request("PUT", path, editor, `"0"`, definition, 403)

	// A definition write names the version it replaces, zero to create.
	request("PUT", path, operator, "", definition, 428)
	for _, bad := range []string{`W/"0"`, `"00"`, `"-1"`, `0`, `"0","1"`} {
		request("PUT", path, operator, bad, definition, 412)
	}

	// The CLI's validation and private field rules hold; none of these creates the page.
	request("PUT", path, operator, `"0"`, json.RawMessage(`{"title":"Site options"}`), 400)
	request("PUT", path, operator, `"0"`, json.RawMessage(`{"title":"Site options","fields":[],"locale":"en"}`), 400)
	request("PUT", path, operator, `"0"`, map[string]any{"title": " ", "fields": []any{tagline}}, 422)
	request("PUT", path, operator, `"0"`, map[string]any{"title": "Site options", "fields": []any{
		map[string]any{"id": "01900000-0000-7000-8000-000000000201", "key": "tagline", "label": "Tagline", "kind": "text", "public": true}}}, 422)
	request("PUT", "/api/v1/field-groups/options/Site", operator, `"0"`, definition, 404)
	request("GET", path, operator, "", nil, 404)

	// Create: the answer is the definition, its new version is the ETag.
	res := request("PUT", path, operator, `"0"`, definition, 200)
	var document fieldGroupDocument
	read(res, &document)
	if res.Header().Get("ETag") != `"1"` || document.Version != 1 || document.Location != "options" || document.Key != "site" ||
		document.Title != "Site options" || len(document.Fields) != 1 || document.Fields[0].Key != "tagline" {
		t.Fatalf("created definition %+v, tag %q", document, res.Header().Get("ETag"))
	}
	var pages struct {
		Items []storage.OptionPageSummary `json:"items"`
	}
	read(request("GET", "/api/v1/options", operator, "", nil, 200), &pages)
	if len(pages.Items) != 1 || pages.Items[0].Key != "site" || pages.Items[0].Version != 1 {
		t.Fatalf("listed option pages %+v", pages.Items)
	}

	// The tooling then saves a language edition against the new definition.
	const edition = "/api/v1/options/site/en"
	res = request("GET", edition, operator, "", nil, 200)
	if res.Header().Get("ETag") != `"1.0"` {
		t.Fatalf("empty edition tag %q", res.Header().Get("ETag"))
	}
	text := "Independent reporting"
	value := storage.FieldValue{ID: uuid.New(), FieldID: uuid.MustParse(tagline["id"].(string)), State: "scalar", Kind: "text", Text: &text}
	res = request("PUT", edition, operator, `"1.0"`, map[string]any{"values": []storage.FieldValue{value}}, 200)
	if res.Header().Get("ETag") != `"1.1"` {
		t.Fatalf("saved edition tag %q", res.Header().Get("ETag"))
	}

	// Update with the current version adds a field and keeps the saved values.
	revised := map[string]any{"title": "Site options", "fields": []any{tagline, phone}}
	res = request("PUT", path, operator, `"1"`, revised, 200)
	read(res, &document)
	if res.Header().Get("ETag") != `"2"` || document.Version != 2 || len(document.Fields) != 2 {
		t.Fatalf("revised definition %+v, tag %q", document, res.Header().Get("ETag"))
	}
	var saved storage.OptionPageEdition
	res = request("GET", edition, operator, "", nil, 200)
	read(res, &saved)
	if res.Header().Get("ETag") != `"2.1"` || len(saved.Page.Fields) != 2 || len(saved.Values) != 1 ||
		saved.Values[0].Text == nil || *saved.Values[0].Text != text {
		t.Fatalf("edition after revision %+v, tag %q", saved, res.Header().Get("ETag"))
	}
	// The edition tag from before the revision no longer saves.
	request("PUT", edition, operator, `"1.1"`, map[string]any{"values": []storage.FieldValue{value}}, 409)

	// A stale or missing version is refused with the current one.
	for _, stale := range []string{`"1"`, `"0"`, `"3"`} {
		res = request("PUT", path, operator, stale, definition, 412)
		if res.Header().Get("ETag") != `"2"` {
			t.Fatalf("stale %s answered tag %q", stale, res.Header().Get("ETag"))
		}
	}
	res = request("PUT", "/api/v1/field-groups/options/missing", operator, `"1"`, definition, 412)
	if res.Header().Get("ETag") != `"0"` {
		t.Fatalf("missing page answered tag %q", res.Header().Get("ETag"))
	}

	// A revision that saved values no longer fit is refused and changes nothing.
	request("PUT", path, operator, `"2"`, map[string]any{"title": "Site options", "fields": []any{phone}}, 409)
	// Sending the current definition again keeps its version, as the CLI does.
	res = request("PUT", path, operator, `"2"`, revised, 200)
	read(res, &document)
	if res.Header().Get("ETag") != `"2"` || document.Version != 2 || len(document.Fields) != 2 {
		t.Fatalf("unchanged definition %+v, tag %q", document, res.Header().Get("ETag"))
	}
}
