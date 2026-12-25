package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type editorialReadFunc func([]byte) (int, error)

func (f editorialReadFunc) Read(p []byte) (int, error) { return f(p) }

func TestEditorialAuthorityHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	identity := access.New(store)
	password := uuid.NewString()
	first := true
	login := func(name string, role access.Role, locale string) (uuid.UUID, string, access.Principal) {
		t.Helper()
		id, err := identity.CreateUser(ctx, site, name, password, role, locale, first)
		must(err)
		first = false
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		p, err := identity.Authenticate(ctx, site, session.Token)
		must(err)
		return id, session.Token, p
	}
	admin, operator, _ := login("authority-http-admin", access.Admin, "")
	_, editor, editorPrincipal := login("authority-http-editor", access.Translator, "en")
	_, uk, _ := login("authority-http-uk", access.Translator, "uk")
	_, publisher, _ := login("authority-http-publisher", access.Publisher, "")
	hidden := uuid.New()
	definition := storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "authority", Key: "article", Label: "Article", Fields: []storage.FieldDefinition{{ID: hidden, Key: "private", Kind: "text"}}}
	must(store.ProvisionType(ctx, definition))
	secret := "never-release-this-private-field"
	snap, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: admin, EditorID: admin, Locale: "en", Title: "Authority article", Body: []byte(`[]`), Values: []storage.FieldValue{{ID: uuid.New(), FieldID: hidden, Kind: "text", State: "scalar", Text: &secret}}})
	must(err)
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	path := "/api/v1/content/" + snap.ContentID.String()
	request("GET", path, "", "", nil, 401)
	request("GET", path, uk, "", nil, 404)
	response := request("GET", path, editor, "", nil, 200)
	if response.Header().Get("ETag") != versionTag(1) || response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("private GET projection/header changed")
	}
	request("PUT", path, publisher, versionTag(1), nil, 403)
	body := map[string]any{"title": "Saved by translator", "slug": "saved", "body": json.RawMessage(`[]`), "values": []any{}}
	request("PUT", path, editor, "", body, 428)
	response = request("PUT", path, editor, versionTag(0), body, 412)
	if response.Header().Get("ETag") != versionTag(1) {
		t.Fatal("authorized stale ETag lost")
	}
	response = request("PUT", path, editor, versionTag(1), body, 200)
	if response.Header().Get("ETag") != versionTag(2) || strings.Contains(response.Body.String(), secret) {
		t.Fatal("save receipt leaked restricted value")
	}
	head := httptest.NewRequest(http.MethodHead, origin.String()+path, nil)
	head.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: editor})
	out := httptest.NewRecorder()
	api.ServeHTTP(out, head)
	if out.Code != 200 || out.Body.Len() != 0 || out.Header().Get("ETag") != versionTag(2) {
		t.Fatal("HEAD did not apply private release behavior", out.Code)
	}
	// Revoke during JSON decoding, after authorized status/CAS preflight. Saving
	// must recheck and neither return the old private body nor an ETag.
	raw, err := json.Marshal(body)
	must(err)
	input := bytes.NewReader(raw)
	revoke := true
	reader := editorialReadFunc(func(p []byte) (int, error) {
		if revoke {
			revoke = false
			must(identity.Revoke(ctx, site, editor))
		}
		return input.Read(p)
	})
	req := httptest.NewRequest(http.MethodPut, origin.String()+path, reader)
	req.Header.Set("Origin", origin.String())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", versionTag(2))
	req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: editor})
	out = httptest.NewRecorder()
	api.ServeHTTP(out, req)
	if out.Code != 401 || out.Header().Get("ETag") != "" || strings.Contains(out.Body.String(), secret) {
		t.Fatal("revoked save released status/data", out.Code, out.Header())
	}
	status, err := store.ContentStatus(ctx, site, snap.ContentID)
	must(err)
	if status.Version != 2 {
		t.Fatal("revoked save committed")
	}
	// An entry principal can be stale even when middleware ran successfully.
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut} {
		for _, tag := range []string{"", versionTag(1)} {
			req := httptest.NewRequest(method, origin.String()+path, strings.NewReader(string(raw)))
			req.SetPathValue("id", snap.ContentID.String())
			req.Header.Set("Content-Type", "application/json")
			if tag != "" {
				req.Header.Set("If-Match", tag)
			}
			req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: editor})
			out := httptest.NewRecorder()
			api.content(out, req, editorPrincipal)
			if out.Code != 401 || out.Header().Get("ETag") != "" || strings.Contains(out.Body.String(), secret) || method == http.MethodHead && out.Body.Len() != 0 {
				t.Fatalf("stale principal %s %q leaked: %d %v", method, tag, out.Code, out.Header())
			}
		}
	}
	// Layout preflight must not release its outcome after session loss during
	// a deployment-owned theme lookup. It uses the already scoped snapshot.
	_, layoutCookie, _ := login("authority-http-layout", access.Translator, "en")
	api.currentTheme = func(context.Context) (*rendering.Renderer, error) {
		must(identity.Revoke(ctx, site, layoutCookie))
		return nil, errors.New("theme lookup interrupted")
	}
	layoutBody := map[string]any{"title": "Layout", "body": json.RawMessage(`[]`), "values": []any{}, "layout_key": "missing-layout"}
	response = request("PUT", path, layoutCookie, versionTag(2), layoutBody, 401)
	if response.Header().Get("ETag") != "" || strings.Contains(response.Body.String(), "invalid-layout") {
		t.Fatal("layout result escaped revoked authority")
	}
	api.currentTheme = nil
	// Final release must also refuse a previously prepared private operator view.
	operatorPrincipal, err := identity.Authenticate(ctx, site, operator)
	must(err)
	req = httptest.NewRequest(http.MethodGet, origin.String()+path, nil)
	req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: operator})
	authority, ok := api.draftAuthority(httptest.NewRecorder(), req, operatorPrincipal)
	if !ok {
		t.Fatal("authority missing")
	}
	prepared, err := store.ReadEditorialDraft(ctx, authority, snap.ContentID)
	must(err)
	definition.Fields[0].Instructions = "Changed policy version"
	_, err = store.UpdateTypeSchema(ctx, definition, 1)
	must(err)
	out = httptest.NewRecorder()
	api.releaseDraft(out, req, prepared)
	if out.Code != 409 || out.Header().Get("ETag") != "" || strings.Contains(out.Body.String(), secret) {
		t.Fatal("changed-schema release leaked data", out.Code)
	}
	prepared, err = store.ReadEditorialDraft(ctx, authority, snap.ContentID)
	must(err)
	must(identity.Revoke(ctx, site, operator))
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req = httptest.NewRequest(method, origin.String()+path, nil)
		out = httptest.NewRecorder()
		api.releaseDraft(out, req, prepared)
		if out.Code != 401 || out.Header().Get("ETag") != "" || strings.Contains(out.Body.String(), secret) || method == http.MethodHead && out.Body.Len() != 0 {
			t.Fatal("revoked buffered release leaked data", method, out.Code)
		}
	}
	// The callback reader is a normal bounded io.Reader, not a transport bypass.
	var _ io.Reader = editorialReadFunc(nil)

	t.Run("HiddenRichTextFieldNotice", func(t *testing.T) {
		richAdmin, richCookie, _ := login("authority-http-rich-admin", access.Admin, "")
		richType := uuid.New()
		fPublic, fPrivate, fEmpty := uuid.New(), uuid.New(), uuid.New()
		must(store.ProvisionType(ctx, storage.TypeDefinition{
			SiteID: site, TypeID: richType, Namespace: "authority", Key: "richnotice", Label: "Rich Notice",
			Fields: []storage.FieldDefinition{
				{ID: fPublic, Key: "intro", Label: "Introduction", Kind: "text", TextEditor: "html_source", Public: true},
				{ID: fPrivate, Key: "secret_html", Label: "Secret HTML", Kind: "text", TextEditor: "html_source", Public: false},
				{ID: fEmpty, Key: "empty_html", Label: "Empty HTML", Kind: "text", TextEditor: "html_source", Public: true},
			},
		}))
		pubValID, privValID, emptyValID := uuid.New(), uuid.New(), uuid.New()
		hiddenHTML, privHTML, emptyHTML := `<p class="unsupported">Hidden</p>`, `<p class="unsupported">Private</p>`, "   "
		doc, err := store.CreateDraft(ctx, storage.CreateDraftInput{
			SiteID: site, TypeID: richType, OwnerID: richAdmin, EditorID: richAdmin,
			Locale: "en", Title: "Rich notice", Slug: "rich-notice", Body: []byte(`[]`),
			Values: []storage.FieldValue{
				{ID: pubValID, FieldID: fPublic, Ordinal: 0, State: "scalar", Kind: "text", Text: &hiddenHTML},
				{ID: privValID, FieldID: fPrivate, Ordinal: 1, State: "scalar", Kind: "text", Text: &privHTML},
				{ID: emptyValID, FieldID: fEmpty, Ordinal: 2, State: "scalar", Kind: "text", Text: &emptyHTML},
			},
		})
		must(err)
		docPath := "/api/v1/content/" + doc.ContentID.String()

		// Reading reports only the hidden public rich field (not private, not empty).
		readResp := request("GET", docPath, richCookie, "", nil, 200)
		var loaded struct {
			HiddenRichTextFields []struct {
				ValueID  uuid.UUID `json:"value_id"`
				FieldKey string    `json:"field_key"`
			} `json:"hidden_rich_text_fields"`
		}
		must(json.Unmarshal(readResp.Body.Bytes(), &loaded))
		if len(loaded.HiddenRichTextFields) != 1 || loaded.HiddenRichTextFields[0].ValueID != pubValID || loaded.HiddenRichTextFields[0].FieldKey != "intro" {
			t.Fatalf("unexpected hidden_rich_text_fields on GET: %+v", loaded.HiddenRichTextFields)
		}

		// Saving with a valid heading id clears hidden_rich_text_fields.
		fixedHTML := `<h3 id="details">Details</h3><p>Visible</p>`
		saveResp := request("PUT", docPath, richCookie, versionTag(1), map[string]any{
			"title": "Rich notice", "slug": "rich-notice", "body": json.RawMessage(`[]`),
			"values": []storage.FieldValue{
				{ID: pubValID, FieldID: fPublic, Ordinal: 0, State: "scalar", Kind: "text", Text: &fixedHTML},
				{ID: privValID, FieldID: fPrivate, Ordinal: 1, State: "scalar", Kind: "text", Text: &privHTML},
				{ID: emptyValID, FieldID: fEmpty, Ordinal: 2, State: "scalar", Kind: "text", Text: &emptyHTML},
			},
		}, 200)
		loaded.HiddenRichTextFields = nil
		must(json.Unmarshal(saveResp.Body.Bytes(), &loaded))
		if len(loaded.HiddenRichTextFields) != 0 {
			t.Fatalf("expected no hidden_rich_text_fields after valid heading id, got %+v", loaded.HiddenRichTextFields)
		}
	})
}
