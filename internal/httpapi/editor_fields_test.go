package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestEditorFieldsRequestsCheckAccessFirst(t *testing.T) {
	a := &API{siteID: uuid.New()}
	translator := testPrincipal(a.siteID, uuid.New(), access.Translator, "uk")
	for _, tc := range []struct {
		name, method string
		call         authenticated
		values       map[string]string
		role         access.Principal
		want         int
	}{
		{"preferences need a version", "PUT", a.editorPreferences, nil, translator, 428},
		{"thumbnails need a version ID", "GET", a.mediaThumbnail, map[string]string{"id": "cover"}, translator, 404},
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

func TestEditorFieldsHTTPContract(t *testing.T) {
	store := editorialAITestStore(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	installed, err := store.InstallSite(ctx, "fields-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site, host := installed.SiteID, installed.HostID
	identity, password := access.New(store), uuid.NewString()
	_, err = identity.CreateUser(ctx, site, "fields-operator", password, access.Admin, "", false)
	must(err)
	_, err = identity.CreateUser(ctx, site, "fields-editor", password, access.Editor, "", false)
	must(err)
	_, err = identity.CreateUser(ctx, site, "fields-publisher", password, access.Publisher, "", false)
	must(err)
	notes := uuid.New()
	book := storage.TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "library", Key: "book", Label: "Book",
		Fields: []storage.FieldDefinition{{ID: notes, Key: "notes", Kind: "text"}}}
	must(store.CreateType(ctx, book))
	files := t.TempDir()
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: public, PrivateFilesDir: files})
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
	operator, editor, publisher := signIn("fields-operator"), signIn("fields-editor"), signIn("fields-publisher")
	decodeBody := func(res *httptest.ResponseRecorder, into any) {
		t.Helper()
		must(json.Unmarshal(res.Body.Bytes(), into))
	}

	// Field groups and instructions travel with the schema.
	schemaPath := "/api/v1/types/" + book.TypeID.String()
	grouped := book
	grouped.Fields = []storage.FieldDefinition{{ID: notes, Key: "notes", Kind: "text", Group: "side", Instructions: "For other editors."}}
	grouped.Groups = []storage.FieldGroup{{Key: "main"}, {Key: "side", Title: "Notes", Position: "side", Collapsed: true}}
	invalid := grouped
	invalid.Groups = grouped.Groups[:1]
	request("PUT", schemaPath, operator, `"1"`, invalid, 422)
	request("PUT", schemaPath, operator, `"1"`, grouped, 200)
	var schema storage.TypeSchemaStatus
	decodeBody(request("GET", schemaPath, editor, "", nil, 200), &schema)
	if schema.Version != 2 || len(schema.Definition.Groups) != 2 || schema.Definition.Groups[1].Position != "side" ||
		schema.Definition.Fields[0].Group != "side" || schema.Definition.Fields[0].Instructions != "For other editors." {
		t.Fatalf("grouped schema %+v", schema)
	}

	// Each account reads and writes only its own editor preferences.
	prefsPath := "/api/v1/session/preferences/editor"
	res := request("GET", prefsPath, editor, "", nil, 200)
	if res.Header().Get("ETag") != `"0"` {
		t.Fatalf("unsaved preferences tag %q", res.Header().Get("ETag"))
	}
	article := uuid.New()
	prefs := map[string]any{"boxes": map[string]any{"default": map[string]any{"order": []string{"seo", "fields:main"}, "opened": []string{"fields:side"}}},
		"editors": []map[string]any{{"content_id": article, "editor": "block"}}}
	request("PUT", prefsPath, editor, "", prefs, 428)
	request("PUT", prefsPath, editor, `"0"`, map[string]any{"boxes": map[string]any{"Book": map[string]any{}}}, 422)
	request("PUT", prefsPath, editor, `"0"`, map[string]any{"layout": "wide"}, 400)
	res = request("PUT", prefsPath, editor, `"0"`, prefs, 200)
	var saved storage.UserPreferencesStatus[storage.EditorPreferences]
	decodeBody(res, &saved)
	if saved.Version != 1 || res.Header().Get("ETag") != `"1"` || saved.Preferences.Editors[0].ContentID != article {
		t.Fatalf("saved preferences %+v", saved)
	}
	res = request("PUT", prefsPath, editor, `"0"`, prefs, 412)
	if res.Header().Get("ETag") != `"1"` {
		t.Fatalf("stale preferences tag %q", res.Header().Get("ETag"))
	}
	var others storage.UserPreferencesStatus[storage.EditorPreferences]
	decodeBody(request("GET", prefsPath, operator, "", nil, 200), &others)
	if others.Version != 0 || others.Preferences.Boxes != nil || others.Preferences.Editors != nil {
		t.Fatalf("operator saw another account's preferences: %+v", others)
	}

	// A new library version starts with the previous version's texts.
	upload := func(path, name string, body string) storage.PrivateFileVersion {
		t.Helper()
		req := httptest.NewRequest("POST", origin.String()+path+"?name="+url.QueryEscape(name), strings.NewReader(body))
		req.Header.Set("Origin", origin.String())
		req.Header.Set("Content-Type", "application/octet-stream")
		req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: operator})
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		if res.Code != http.StatusCreated {
			t.Fatalf("upload %s = HTTP %d: %s", name, res.Code, res.Body)
		}
		var version storage.PrivateFileVersion
		must(json.Unmarshal(res.Body.Bytes(), &version))
		return version
	}
	first := upload("/api/v1/media/files", "notes.txt", "first notes")
	request("PUT", "/api/v1/media/versions/"+first.ID.String()+"/texts?locale=en", operator, `"0"`,
		map[string]string{"alt": "Reading notes", "caption": "Kept for the archive."}, 200)
	second := upload("/api/v1/media/files/"+first.FileID.String()+"/versions", "notes-2.txt", "second notes")
	var texts storage.MediaTexts
	decodeBody(request("GET", "/api/v1/media/versions/"+second.ID.String()+"/texts?locale=en", operator, "", nil, 200), &texts)
	if second.FileID != first.FileID || texts.Alt != "Reading notes" || texts.Caption != "Kept for the archive." || texts.Revision != 1 {
		t.Fatalf("replacement texts %+v (%+v)", texts, second)
	}

	// Picker thumbnails serve approved renditions of shared versions, never the original.
	blob, err := downloads.Import(ctx, files, store, site, uuid.Nil, "rendition.bin", "", bytes.NewReader([]byte("approved rendition bytes")))
	must(err)
	image, err := store.RegisterPrivateFileVersion(ctx, site, storage.PrivateFileVersion{
		Checksum: strings.Repeat("a", 64), Size: 2048, ContentType: "image/jpeg", Name: "cover.jpg"})
	must(err)
	must(store.SetFeaturedRendition(ctx, site, image.ID, &storage.FeaturedRendition{Checksum: blob.Checksum, Size: blob.Size, Width: 64, Height: 48, MediaType: "image/jpeg"}))
	thumbnail := "/api/v1/media/versions/" + image.ID.String() + "/thumbnail"
	request("GET", thumbnail, publisher, "", nil, 404)
	res = request("GET", thumbnail, operator, "", nil, 200)
	if res.Body.String() != "approved rendition bytes" || res.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("operator thumbnail %q %q", res.Body.String(), res.Header().Get("Content-Type"))
	}
	must(store.SetMediaEditorial(ctx, site, image.ID, true))
	if res = request("GET", thumbnail, publisher, "", nil, 200); res.Body.String() != "approved rendition bytes" {
		t.Fatalf("publisher thumbnail %q", res.Body.String())
	}
	request("GET", "/api/v1/media/versions/"+first.ID.String()+"/thumbnail", operator, "", nil, 404)
}
