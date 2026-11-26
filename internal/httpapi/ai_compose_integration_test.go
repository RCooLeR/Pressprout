package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/editorialai"
	"pressprout/internal/storage"
)

func TestEditorialAIComposeHTTPContract(t *testing.T) {
	ctx := t.Context()
	store := editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "qa", Key: "review", Label: "Review"}))
	identity := access.New(store)
	password := uuid.NewString()
	_, err := identity.CreateUser(ctx, site, "review-admin", password, access.Admin, "", uuid.Nil, true)
	must(err)
	create := func(username string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		id, err := identity.CreateUser(ctx, site, username, password, role, locale, uuid.Nil, false)
		must(err)
		session, err := identity.SignIn(ctx, site, username, password)
		must(err)
		return id, session.Token
	}
	_, authorCookie := create("compose-author", access.Translator, "en-US")
	_, deniedCookie := create("compose-publisher", access.Publisher, "")
	_, otherCookie := create("compose-other", access.Translator, "uk")
	_, adminCookie := create("compose-unlisted-admin", access.Admin, "")
	origin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	calls := 0
	var captured editorialai.CompositionInput
	var providerErr error
	var duringProvider func()
	composition := editorialai.Composition{Title: "Proposed title", Blocks: []editorialai.CompositionBlock{{Kind: "paragraph", Text: "Proposed paragraph"}, {Kind: "heading", Text: "Proposed heading"}}}
	assistant := editorialAIComposeTestAssistant{
		editorialAITestAssistant: func(context.Context, editorialai.Input) ([]editorialai.Change, error) {
			return nil, errors.New("unexpected suggestion call")
		},
		compose: func(_ context.Context, in editorialai.CompositionInput) (editorialai.Composition, error) {
			calls++
			captured = in
			if duringProvider != nil {
				duringProvider()
			}
			return composition, providerErr
		},
	}
	config := Config{TextAssistant: assistant, AssistantRoles: []string{"translator"}, SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: publicOrigin}
	api, err := New(config)
	must(err)
	requestWithTag := editorialAIRequest(t, &api, origin)
	request := func(method, path, token string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		return requestWithTag(method, path, token, "", body, status)
	}

	path := "/api/v1/content/ai-compose"
	draftID := uuid.New()
	input := map[string]any{"draft_id": draftID, "type_id": typ, "locale": "EN-us", "brief": "Write an opening and heading"}
	request(http.MethodPost, path, "", input, 401)
	request(http.MethodPost, path, deniedCookie, input, 403)
	request(http.MethodPost, path, adminCookie, input, 403)
	request(http.MethodPost, path, otherCookie, input, 403)
	bad := func(key string, value any) map[string]any {
		m := map[string]any{}
		for k, v := range input {
			m[k] = v
		}
		m[key] = value
		return m
	}
	for _, in := range []map[string]any{bad("locale", "invalid_locale_!"), bad("draft_id", uuid.Nil), bad("type_id", uuid.Nil), bad("brief", "")} {
		request(http.MethodPost, path, authorCookie, in, 422)
	}
	// A proposal cannot add commands or write/publication flags to the contract.
	for _, key := range []string{"publish", "title", "body", "fields"} {
		request(http.MethodPost, path, authorCookie, bad(key, true), 400)
	}
	request(http.MethodPost, path, authorCookie, bad("type_id", uuid.New()), 404)
	otherSite, otherType := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: otherSite, TypeID: otherType, Namespace: "qa", Key: "compose", Label: "Compose"}))
	request(http.MethodPost, path, authorCookie, bad("type_id", otherType), 404)
	_, err = identity.CreateUser(ctx, otherSite, "other-site-admin", password, access.Admin, "", uuid.Nil, true)
	must(err)
	foreign, err := identity.SignIn(ctx, otherSite, "other-site-admin", password)
	must(err)
	request(http.MethodPost, path, foreign.Token, input, 401)
	must(identity.ChangeGrant(ctx, site, "compose-other", access.Translator, "en-US", uuid.New()))
	objectSession, err := identity.SignIn(ctx, site, "compose-other", password)
	must(err)
	request(http.MethodPost, path, objectSession.Token, input, 403)
	if calls != 0 {
		t.Fatal("invalid or unauthorized compose request dispatched provider")
	}
	capability := func(token string) bool {
		t.Helper()
		var session map[string]json.RawMessage
		must(json.Unmarshal(request(http.MethodGet, "/api/v1/session", token, nil, 200).Body.Bytes(), &session))
		return len(session["ai_composition"]) > 0
	}
	if !capability(authorCookie) || capability(deniedCookie) || capability(objectSession.Token) {
		t.Fatal("composition capability ignored role or object restrictions")
	}
	var proposal struct {
		DraftID         uuid.UUID                      `json:"draft_id"`
		TypeID          uuid.UUID                      `json:"type_id"`
		Locale          string                         `json:"locale"`
		RequestedLocale string                         `json:"requested_locale"`
		Title           string                         `json:"title"`
		Blocks          []editorialai.CompositionBlock `json:"blocks"`
	}
	first := request(http.MethodPost, path, authorCookie, input, 200)
	must(json.Unmarshal(first.Body.Bytes(), &proposal))
	if proposal.DraftID != draftID || proposal.TypeID != typ || proposal.Locale != "en-US" || proposal.RequestedLocale != "EN-us" || proposal.Title != composition.Title || !reflect.DeepEqual(proposal.Blocks, composition.Blocks) {
		t.Fatalf("unexpected composition: %+v", proposal)
	}
	if captured.Locale != "en-US" || captured.Brief != "Write an opening and heading" {
		t.Fatalf("unexpected compose provider input: %+v", captured)
	}
	request(http.MethodPost, path, authorCookie, input, 200)
	items, err := store.EditorialList(ctx, storage.EditorialScope{SiteID: site}, uuid.Nil, 100)
	must(err)
	if len(items) != 0 {
		t.Fatal("composition requests created or published content")
	}
	providerErr = errors.New("private compose provider credential detail")
	failed := request(http.MethodPost, path, authorCookie, input, 502)
	if bytes.Contains(failed.Body.Bytes(), []byte("private compose")) {
		t.Fatal("compose provider error disclosed")
	}
	providerErr = context.DeadlineExceeded
	request(http.MethodPost, path, authorCookie, input, 504)
	providerErr = nil
	valid := composition
	for _, malformed := range []editorialai.Composition{{}, {Title: "Title", Blocks: []editorialai.CompositionBlock{{Kind: "image", Text: "Invalid kind"}}}} {
		composition = malformed
		request(http.MethodPost, path, authorCookie, input, 502)
	}
	composition = valid
	// A suggestions-only provider remains valid and does not expose composing.
	config.TextAssistant = assistant.editorialAITestAssistant
	api, err = New(config)
	must(err)
	if capability(authorCookie) {
		t.Fatal("suggestions-only provider advertised composition")
	}
	request(http.MethodPost, path, authorCookie, input, 403)
	config.TextAssistant = nil
	config.AssistantRoles = nil
	api, err = New(config)
	must(err)
	if capability(authorCookie) {
		t.Fatal("disabled provider advertised composition")
	}
	request(http.MethodPost, path, authorCookie, input, 403)
	config.TextAssistant = assistant
	config.AssistantRoles = []string{"translator"}
	api, err = New(config)
	must(err)
	// Select only title and paragraph from the proposal using ordinary creation.
	blockID := uuid.NewString()
	body := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + blockID + `","type":"core.paragraph","version":1,"attrs":{"text":"Proposed paragraph"}}]}`)
	created := request(http.MethodPost, "/api/v1/content", authorCookie, map[string]any{"type_id": typ, "locale": proposal.Locale, "title": proposal.Title, "slug": "selected-composition", "body": body}, 201)
	var saved article
	must(json.Unmarshal(created.Body.Bytes(), &saved))
	if saved.Title != proposal.Title || saved.PublishedRevision != nil || saved.DraftRevision != 1 || saved.ContentID == draftID {
		t.Fatalf("unexpected ordinary creation: %+v", saved)
	}
	var wantBody, gotBody any
	must(json.Unmarshal(body, &wantBody))
	must(json.Unmarshal(saved.Body, &gotBody))
	if !reflect.DeepEqual(wantBody, gotBody) {
		t.Fatal("creation included unselected proposal blocks")
	}
	duringProvider = func() { must(identity.ChangeGrant(ctx, site, "compose-author", access.Publisher, "", uuid.Nil)) }
	request(http.MethodPost, path, authorCookie, input, 401)
}

type editorialAIComposeTestAssistant struct {
	editorialAITestAssistant
	compose func(context.Context, editorialai.CompositionInput) (editorialai.Composition, error)
}

func (f editorialAIComposeTestAssistant) Compose(ctx context.Context, in editorialai.CompositionInput) (editorialai.Composition, error) {
	return f.compose(ctx, in)
}
