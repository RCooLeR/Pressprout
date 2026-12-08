package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestTypeFieldRequestsCheckAccessFirst(t *testing.T) {
	a := &API{siteID: uuid.New()}
	editor := access.Principal{SiteID: a.siteID, UserID: uuid.New(), Role: access.Editor}
	operator := access.Principal{SiteID: a.siteID, UserID: uuid.New(), Role: access.Admin}
	for _, tc := range []struct {
		name, method string
		call         authenticated
		values       map[string]string
		role         access.Principal
		want         int
	}{
		{"type settings need an operator", "GET", a.typeSettings, map[string]string{"id": uuid.NewString()}, editor, 403},
		{"saving type settings needs an operator", "PUT", a.typeSettings, map[string]string{"id": uuid.NewString()}, editor, 403},
		{"type settings need a version", "PUT", a.typeSettings, map[string]string{"id": uuid.NewString()}, operator, 428},
		{"field groups need an operator", "GET", a.fieldGroup, map[string]string{"location": "options", "key": "brand"}, editor, 403},
		{"unknown locations do not exist", "GET", a.fieldGroup, map[string]string{"location": "type", "key": "brand"}, operator, 404},
		{"keys follow the field group rule", "GET", a.fieldGroup, map[string]string{"location": "users", "key": "Brand"}, operator, 404},
		{"field groups need a version", "PUT", a.fieldGroup, map[string]string{"location": "tag", "key": "brand"}, operator, 428},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, "/", nil)
		for name, value := range tc.values {
			r.SetPathValue(name, value)
		}
		tc.call(w, r, tc.role)
		if w.Code != tc.want {
			t.Fatalf("%s: got %d, want %d", tc.name, w.Code, tc.want)
		}
	}
}

func TestTypeFieldsHTTPContract(t *testing.T) {
	store := editorialAITestStore(t)
	ctx := t.Context()
	site, host := uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	identity, password := access.New(store), uuid.NewString()
	_, err := identity.CreateUser(ctx, site, "types-operator", password, access.Admin, "", true)
	must(err)
	_, err = identity.CreateUser(ctx, site, "types-editor", password, access.Editor, "", false)
	must(err)
	book := storage.TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "library", Key: "book", Label: "Book", Fields: []storage.FieldDefinition{}}
	must(store.CreateType(ctx, book))
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: public})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	signIn := func(username string) string {
		t.Helper()
		res := request("POST", "/api/v1/session", "", "", map[string]string{"username": username, "password": password}, 200)
		for _, cookie := range res.Result().Cookies() {
			if cookie.Name == "__Host-pressprout" && cookie.Value != "" {
				return cookie.Value
			}
		}
		t.Fatal("sign-in did not set the session cookie")
		return ""
	}
	operator, editor := signIn("types-operator"), signIn("types-editor")
	decodeBody := func(res *httptest.ResponseRecorder, into any) {
		t.Helper()
		must(json.Unmarshal(res.Body.Bytes(), into))
	}

	settingsPath := "/api/v1/types/" + book.TypeID.String() + "/settings"
	request("GET", settingsPath, editor, "", nil, 403)
	res := request("GET", settingsPath, operator, "", nil, 200)
	if res.Header().Get("ETag") != `"0"` {
		t.Fatalf("unsaved settings tag %q", res.Header().Get("ETag"))
	}
	settings := map[string]any{"plural_label": "Books", "menu_label": "Library", "menu_position": 8, "supports": []string{"editor", "tags"}}
	request("PUT", settingsPath, operator, "", settings, 428)
	request("PUT", settingsPath, editor, `"0"`, settings, 403)
	request("PUT", settingsPath, operator, `"0"`, map[string]any{"supports": []string{"excerpt"}}, 422)
	request("PUT", settingsPath, operator, `"0"`, map[string]any{"slug": "books"}, 400)
	res = request("PUT", settingsPath, operator, `"0"`, settings, 200)
	var saved storage.TypeSettingsStatus
	decodeBody(res, &saved)
	if saved.Version != 1 || saved.Settings.PluralLabel != "Books" || res.Header().Get("ETag") != `"1"` {
		t.Fatalf("saved settings %+v", saved)
	}
	res = request("PUT", settingsPath, operator, `"0"`, settings, 412)
	if res.Header().Get("ETag") != `"1"` {
		t.Fatalf("stale settings tag %q", res.Header().Get("ETag"))
	}
	request("GET", "/api/v1/types/"+uuid.NewString()+"/settings", operator, "", nil, 404)
	var types struct {
		Items []storage.TypeSummary `json:"items"`
	}
	decodeBody(request("GET", "/api/v1/types", editor, "", nil, 200), &types)
	if len(types.Items) != 1 || types.Items[0].Namespace != "library" || types.Items[0].Settings == nil ||
		types.Items[0].Settings.MenuLabel != "Library" || len(types.Items[0].Settings.Supports) != 2 {
		t.Fatalf("type listing %+v", types.Items)
	}

	groupPath := "/api/v1/field-groups/options/brand"
	group := map[string]any{"title": "Brand", "fields": []map[string]any{
		{"id": "01900000-0000-7000-8000-000000000101", "key": "tagline", "label": "Tagline", "kind": "text"},
	}}
	request("GET", groupPath, operator, "", nil, 404)
	request("GET", groupPath, editor, "", nil, 403)
	request("PUT", groupPath, operator, `"1"`, group, 412)
	res = request("PUT", groupPath, operator, `"0"`, group, 200)
	var document fieldGroupDocument
	decodeBody(res, &document)
	if document.Version != 1 || document.Location != "options" || len(document.Fields) != 1 || res.Header().Get("ETag") != `"1"` {
		t.Fatalf("defined group %+v", document)
	}
	res = request("PUT", groupPath, operator, `"0"`, group, 412)
	if res.Header().Get("ETag") != `"1"` {
		t.Fatalf("stale group tag %q", res.Header().Get("ETag"))
	}
	decodeBody(request("GET", groupPath, operator, "", nil, 200), &document)
	if document.Title != "Brand" || document.Fields[0].Key != "tagline" {
		t.Fatalf("read group %+v", document)
	}
	// Private definitions keep their policies: no public theme fields.
	publicField := map[string]any{"title": "Brand", "fields": []map[string]any{
		{"id": "01900000-0000-7000-8000-000000000101", "key": "tagline", "kind": "text", "public": true},
	}}
	request("PUT", groupPath, operator, `"1"`, publicField, 422)
	for _, location := range []string{"category", "tag", "users"} {
		res = request("PUT", "/api/v1/field-groups/"+location+"/brand", operator, `"0"`, group, 200)
		decodeBody(res, &document)
		if document.Location != location || document.Version != 1 {
			t.Fatalf("%s group %+v", location, document)
		}
	}
	var listed struct {
		Items []storage.TaxonomyFieldGroupSummary `json:"items"`
	}
	decodeBody(request("GET", "/api/v1/taxonomy/field-groups/tag", operator, "", nil, 200), &listed)
	if len(listed.Items) != 1 || listed.Items[0].Key != "brand" {
		t.Fatalf("tag groups %+v", listed.Items)
	}
}
