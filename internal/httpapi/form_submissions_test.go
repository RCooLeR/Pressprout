package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestFormSubmissionRoutesProtectPrivateReceipts(t *testing.T) {
	origin := &url.URL{Scheme: "https", Host: "desk.example"}
	api, err := New(Config{SiteID: uuid.New(), HostID: uuid.New(), Store: &storage.Store{},
		AdminOrigin: origin, PublicOrigin: origin})
	if err != nil {
		t.Fatal(err)
	}
	item := formSubmissionsPath + "/trail/" + uuid.NewString()
	for _, check := range []struct {
		method, path, origin string
		status               int
	}{
		{http.MethodGet, formSubmissionsPath, "", http.StatusUnauthorized},
		{http.MethodGet, formSubmissionsPath + ".csv", "", http.StatusUnauthorized},
		{http.MethodGet, item, "", http.StatusUnauthorized},
		{http.MethodPost, item + "/draft", origin.String(), http.StatusUnauthorized},
		{http.MethodPost, item + "/draft", "https://other.example", http.StatusForbidden},
	} {
		req := httptest.NewRequest(check.method, origin.String()+check.path, nil)
		req.Header.Set("Origin", check.origin)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != check.status || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s %s returned %d, cache policy %q", check.method, check.path, w.Code, w.Header().Get("Cache-Control"))
		}
	}
}

func TestFormSubmissionIntegerJSONPreservesPrecision(t *testing.T) {
	const exact = 9007199254740993
	number := int64(exact)
	wire, err := json.Marshal(formReceiptValue(storage.FieldValue{Kind: "integer", Integer: &number}))
	if err != nil {
		t.Fatal(err)
	}
	// Decode into an untyped value, as the desk does in the browser.
	var parsed any
	if err = json.Unmarshal(wire, &parsed); err != nil || parsed != "9007199254740993" {
		t.Fatalf("decoded receipt value = %v (%T), error = %v", parsed, parsed, err)
	}
}

func TestFormSubmissionHTTPContract(t *testing.T) {
	store := editorialAITestStore(t)
	ctx := t.Context()
	site, typ, fieldID := uuid.New(), uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "forms", Key: "trail", Label: "Trail",
		Fields: []storage.FieldDefinition{{ID: fieldID, Key: "count", Label: "Bird count", Kind: "integer", Required: true}}}))
	identity := access.New(store)
	password := uuid.NewString()
	account := func(username string, role access.Role, locale string) string {
		t.Helper()
		_, err := identity.CreateUser(ctx, site, username, password, role, locale, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, username, password)
		must(err)
		return session.Token
	}
	operator := account("operator", access.Admin, "")
	translator := account("translator", access.Translator, "en")
	const customRole = "custom:reviewer"
	_, err := store.SetSiteRole(ctx, site, customRole, "Reviewer", []string{"forms"}, 0)
	must(err)
	reviewer := account("reviewer", customRole, "en")
	enEditor := account("en-editor", access.Editor, "en")
	frEditor := account("fr-editor", access.Editor, "fr")
	submit := func(key, locale string) uuid.UUID {
		t.Helper()
		def := storage.FormDefinition{Key: key, Title: "Trail survey", Locale: locale, TypeID: typ, Enabled: true, FieldIDs: []uuid.UUID{fieldID},
			NotifyFrom: "mail@example.org", NotifyTo: "private-operator@example.org"}
		version, err := store.SaveForm(ctx, site, 0, def)
		must(err)
		id := uuid.New()
		_, err = store.SubmitForm(ctx, site, key, version, id, map[uuid.UUID]string{fieldID: "9007199254740993"})
		must(err)
		return id
	}
	en := submit("a-trail", "en")
	fr := submit("b-trail", "fr")
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	t.Run("form definitions follow the caller's language", func(t *testing.T) {
		for _, tc := range []struct {
			token, query string
			keys         []string
		}{
			{operator, "", []string{"a-trail", "b-trail"}},
			{reviewer, "", []string{"a-trail"}},
			{reviewer, "?after=a-trail", nil},
			{frEditor, "", []string{"b-trail"}},
		} {
			reply := request(http.MethodGet, "/api/v1/forms"+tc.query, tc.token, "", nil, http.StatusOK)
			var page storage.SiteFormsPage
			must(json.Unmarshal(reply.Body.Bytes(), &page))
			var keys []string
			for _, item := range page.Items {
				keys = append(keys, item.Key)
			}
			if !slices.Equal(keys, tc.keys) || page.NextCursor != "" {
				t.Errorf("visible forms = %v, want %v and no cursor", keys, tc.keys)
			}
		}
	})
	t.Run("form and schema managers read the types they choose from", func(t *testing.T) {
		const schemaRole = "custom:schemas"
		_, err := store.SetSiteRole(ctx, site, schemaRole, "Schemas", []string{"settings"}, 0)
		must(err)
		const mediaRole = "custom:pictures"
		_, err = store.SetSiteRole(ctx, site, mediaRole, "Pictures", []string{"media"}, 0)
		must(err)
		for _, tc := range []struct {
			name, token string
			status      int
		}{
			{"site-wide forms", account("form-manager", customRole, ""), http.StatusOK},
			{"settings", account("schema-manager", schemaRole, ""), http.StatusOK},
			{"editor", enEditor, http.StatusOK},
			{"forms in one language", reviewer, http.StatusForbidden},
			{"media", account("picture-editor", mediaRole, ""), http.StatusForbidden},
		} {
			for _, target := range []string{"/api/v1/types", "/api/v1/types/" + typ.String()} {
				reply := request(http.MethodGet, target, tc.token, "", nil, tc.status)
				if tc.status == http.StatusOK && !strings.Contains(reply.Body.String(), `"Trail"`) {
					t.Errorf("%s: %s = %s", tc.name, target, reply.Body.String())
				}
			}
		}
	})
	for _, check := range []struct {
		token string
		want  bool
	}{{operator, true}, {reviewer, true}, {enEditor, true}, {translator, false}} {
		response := request(http.MethodGet, "/api/v1/session", check.token, "", nil, http.StatusOK)
		var session struct {
			Capabilities []string `json:"capabilities"`
		}
		must(json.Unmarshal(response.Body.Bytes(), &session))
		if got := slices.Contains(session.Capabilities, "forms"); got != check.want {
			t.Errorf("session forms capability = %v, want %t", got, check.want)
		}
	}
	list := func(token, query string) ([]formReceiptView, string) {
		t.Helper()
		response := request(http.MethodGet, formSubmissionsPath+query, token, "", nil, http.StatusOK)
		var page struct {
			Items      []formReceiptView `json:"items"`
			NextCursor string            `json:"next_cursor"`
		}
		must(json.Unmarshal(response.Body.Bytes(), &page))
		return page.Items, page.NextCursor
	}
	first, cursor := list(operator, "?limit=1")
	if len(first) != 1 || first[0].SubmissionID != en || cursor == "" {
		t.Fatalf("first page = %+v, %q", first, cursor)
	}
	second, cursor := list(operator, "?limit=1&after="+url.QueryEscape(cursor))
	if len(second) != 1 || second[0].SubmissionID != fr || cursor != "" {
		t.Fatalf("second page = %+v, %q", second, cursor)
	}
	visible, cursor := list(reviewer, "?limit=1")
	if len(visible) != 1 || visible[0].SubmissionID != en || cursor != "" {
		t.Fatalf("scoped page = %+v, %q", visible, cursor)
	}
	request(http.MethodGet, formSubmissionsPath, translator, "", nil, http.StatusForbidden)
	request(http.MethodGet, formSubmissionsPath+"?after=%3D", operator, "", nil, http.StatusBadRequest)
	target := formSubmissionsPath + "/a-trail/" + en.String()
	request(http.MethodGet, target, frEditor, "", nil, http.StatusNotFound)
	detail := request(http.MethodGet, target, reviewer, "", nil, http.StatusOK)
	var receipt struct {
		Fields []struct {
			Label string `json:"label"`
			Value string `json:"value"`
		} `json:"fields"`
	}
	must(json.Unmarshal(detail.Body.Bytes(), &receipt))
	if len(receipt.Fields) != 1 || receipt.Fields[0].Label != "Bird count" || receipt.Fields[0].Value != "9007199254740993" ||
		strings.Contains(detail.Body.String(), "private-operator@example.org") || detail.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Fatalf("incorrect private receipt: %s", detail.Body.String())
	}
	body := map[string]string{"title": "Bird count", "slug": "bird-count"}
	request(http.MethodPost, target+"/draft", reviewer, "", body, http.StatusForbidden)
	created := request(http.MethodPost, target+"/draft", enEditor, "", body, http.StatusCreated)
	repeat := request(http.MethodPost, target+"/draft", enEditor, "", body, http.StatusOK)
	var draft struct {
		ContentID uuid.UUID `json:"content_id"`
	}
	must(json.Unmarshal(created.Body.Bytes(), &draft))
	if draft.ContentID == uuid.Nil || created.Body.String() != repeat.Body.String() {
		t.Fatalf("create returned %s, repeat returned %s", created.Body.String(), repeat.Body.String())
	}
	linked, _ := list(reviewer, "?limit=100")
	if len(linked) != 1 || linked[0].ContentID == nil || *linked[0].ContentID != draft.ContentID {
		t.Fatalf("linked page = %+v", linked)
	}

	conflict := request(http.MethodDelete, "/api/v1/forms/a-trail", operator, "", formRevision{ExpectedVersion: 1}, http.StatusConflict)
	if !strings.Contains(conflict.Body.String(), "form_has_submissions") {
		t.Fatal(conflict.Body.String())
	}
	request(http.MethodGet, target, reviewer, "", nil, http.StatusOK)
	action, err := store.DefineFormNotification(ctx, site, 0, storage.FormNotification{
		FormNotificationRef: storage.FormNotificationRef{Key: "counts"}, From: "forms@example.org", To: "desk@example.org", Subject: "New count",
	})
	must(err)
	_, err = store.SaveForm(ctx, site, 0, storage.FormDefinition{Key: "counts", Title: "Counts", Locale: "en", TypeID: typ, FieldIDs: []uuid.UUID{fieldID}, Enabled: true, Notification: &action.FormNotificationRef})
	must(err)
	edited := request(http.MethodPut, "/api/v1/forms/counts", operator, "", map[string]any{
		"expected_version": 1, "title": "New title", "locale": "en", "type_id": typ, "field_ids": []uuid.UUID{fieldID}, "enabled": true,
		"notify_from": "", "notify_to": "",
	}, http.StatusOK)
	var saved storage.SiteFormSummary
	must(json.Unmarshal(edited.Body.Bytes(), &saved))
	if ref := saved.Definition.Notification; ref == nil || *ref != action.FormNotificationRef {
		t.Fatal("lost notification action")
	}
	countReceipt, err := store.SubmitForm(ctx, site, "counts", saved.Version, uuid.New(), map[uuid.UUID]string{fieldID: "1"})
	must(err)
	const disable = "/api/v1/forms/counts/disable"
	request(http.MethodPost, disable, operator, "", formRevision{ExpectedVersion: 1}, http.StatusConflict)
	request(http.MethodDelete, "/api/v1/forms/counts", operator, "", formRevision{ExpectedVersion: 1}, http.StatusConflict)
	_, err = store.PublicForm(ctx, site, "counts")
	must(err)
	response := request(http.MethodPost, disable, operator, "", formRevision{ExpectedVersion: saved.Version}, http.StatusOK)
	var disabled storage.SiteFormSummary
	must(json.Unmarshal(response.Body.Bytes(), &disabled))
	if disabled.Version != saved.Version+1 || disabled.Definition.Enabled || disabled.Definition.Notification == nil ||
		*disabled.Definition.Notification != action.FormNotificationRef || len(disabled.Definition.FieldIDs) != 1 || disabled.Definition.FieldIDs[0] != fieldID {
		t.Fatalf("unexpected disabled form: %+v", disabled)
	}
	if _, err := store.PublicForm(ctx, site, "counts"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("disabled page: %v", err)
	}
	if _, err := store.SubmitForm(ctx, site, "counts", saved.Version, uuid.New(), map[uuid.UUID]string{fieldID: "2"}); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("disabled submit: %v", err)
	}
	request(http.MethodGet, formSubmissionsPath+"/counts/"+countReceipt.ID.String(), operator, "", nil, http.StatusOK)
}
