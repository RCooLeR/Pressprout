package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/editorialai"
	"pressprout/internal/storage"
)

type writingGuideAssistant struct {
	capture func(string)
}

func (f writingGuideAssistant) Suggest(_ context.Context, input editorialai.Input) ([]editorialai.Change, error) {
	f.capture(input.WritingGuide)
	return []editorialai.Change{{Field: "title", Value: "Edited title"}}, nil
}

func (f writingGuideAssistant) Compose(_ context.Context, input editorialai.CompositionInput) (editorialai.Composition, error) {
	f.capture(input.WritingGuide)
	return editorialai.Composition{Title: "Proposed title", Blocks: []editorialai.CompositionBlock{{Kind: "paragraph", Text: "Proposed text"}}}, nil
}

func (f writingGuideAssistant) ProposeInsertions(_ context.Context, input editorialai.CompositionInput) ([]editorialai.CompositionBlock, error) {
	f.capture(input.WritingGuide)
	return []editorialai.CompositionBlock{{Kind: "paragraph", Text: "Proposed text"}}, nil
}

func TestEditorialWritingGuideHTTPContract(t *testing.T) {
	store := editorialAITestStore(t)
	ctx := t.Context()
	site, foreign, typ := uuid.New(), uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "qa", Key: "guide", Label: "Guide"}))
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: foreign, TypeID: uuid.New(), Namespace: "qa", Key: "guide", Label: "Guide"}))
	identity, password := access.New(store), uuid.NewString()
	account := func(siteID uuid.UUID, username string, role access.Role, locale string, object uuid.UUID) (uuid.UUID, string) {
		t.Helper()
		id, err := identity.CreateUser(ctx, siteID, username, password, role, locale, object, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, siteID, username, password)
		must(err)
		return id, session.Token
	}
	operatorID, operator := account(site, "writing-guide-operator", access.Admin, "", uuid.Nil)
	foreignID, foreignToken := account(foreign, "writing-guide-foreign", access.Admin, "", uuid.Nil)
	_, editor := account(site, "writing-guide-editor", access.Translator, "uk", uuid.Nil)
	_, publisher := account(site, "writing-guide-publisher", access.Publisher, "", uuid.Nil)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: operatorID, EditorID: operatorID,
		Locale: "uk", Title: "Saved title", Slug: "writing-guide", Body: []byte(`[{"type":"paragraph","text":"Saved text"}]`)})
	must(err)
	_, objectEditor := account(site, "writing-guide-object-editor", access.Editor, "", draft.ContentID)
	_, missingEditor := account(site, "writing-guide-missing-editor", access.Editor, "", uuid.New())
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	config := Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: public}
	api, err := New(config)
	must(err)
	request := editorialAIRequest(t, &api, origin)
	base := "/api/v1/ai/writing-guides/"
	uk, en := base+"uk", base+"en"
	read := func(path, token, text string, expected int64) {
		t.Helper()
		response := request("GET", path, token, "", nil, 200)
		var guide writingGuideResponse
		must(json.Unmarshal(response.Body.Bytes(), &guide))
		if guide != (writingGuideResponse{Locale: strings.TrimPrefix(path, base), Instructions: text, Version: expected}) || response.Header().Get("ETag") != versionTag(expected) {
			t.Fatal("unexpected writing guide or version")
		}
	}
	write := func(path, token, tag, instructions string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return request("PUT", path, token, tag, map[string]string{"instructions": instructions}, status)
	}
	sessionFlags := func(token string, use, manage bool) {
		t.Helper()
		var flags struct {
			Use    bool `json:"ai_writing_guides"`
			Manage bool `json:"can_manage_writing_guides"`
		}
		response := request("GET", "/api/v1/session", token, "", nil, 200)
		must(json.Unmarshal(response.Body.Bytes(), &flags))
		if flags.Use != use || flags.Manage != manage {
			t.Fatal("incorrect writing guide permissions")
		}
	}
	const firstGuide = "Короткі речення.\nЗберігайте факти."
	sessionFlags(operator, true, true)
	sessionFlags(editor, false, false)
	request("GET", uk, editor, "", nil, 403)
	read(uk, operator, "", 0)
	read(en, operator, "", 0)
	request("GET", base+"invalid_locale", operator, "", nil, 422)
	request("GET", base+"und", operator, "", nil, 422)
	write(uk, operator, "", firstGuide, 428)
	write(uk, operator, versionTag(0), strings.Repeat("ї", 2049), 422)
	write(uk, operator, versionTag(0), firstGuide, 200)
	if response := write(uk, operator, versionTag(0), "stale", 412); !strings.Contains(response.Body.String(), "writing_guide_stale") {
		t.Fatal("expected writing guide conflict")
	}
	request("PUT", uk, operator, versionTag(1), map[string]any{}, 422)
	request("PUT", uk, operator, versionTag(1), map[string]any{"instructions": nil}, 422)
	read(uk, operator, firstGuide, 1)
	_, err = store.SetEditorialWritingGuide(ctx, foreign, foreignID, "en", "Foreign guide", 0)
	must(err)
	read(en, operator, "", 0)

	var sent []string
	var during func()
	config.TextAssistant = writingGuideAssistant{capture: func(guide string) {
		sent = append(sent, guide)
		if during != nil {
			during()
		}
	}}
	config.AssistantRoles = []string{"editor", "translator", "publisher"}
	api, err = New(config)
	must(err)
	sessionFlags(editor, true, false)
	sessionFlags(objectEditor, true, false)
	sessionFlags(publisher, false, false)
	request("GET", uk, "", "", nil, 401)
	request("GET", uk, foreignToken, "", nil, 401)
	request("GET", uk, publisher, "", nil, 403)
	request("GET", en, editor, "", nil, 403)
	request("GET", en, objectEditor, "", nil, 403)
	request("GET", uk, missingEditor, "", nil, 403)
	read(uk, editor, firstGuide, 1)
	read(uk, objectEditor, firstGuide, 1)
	read(base+"uk-UA", operator, "", 0)
	write(uk, editor, versionTag(1), "forbidden", 403)
	draftPath := "/api/v1/content/" + draft.ContentID.String()
	tag := request("GET", draftPath, objectEditor, "", nil, 200).Header().Get("ETag")
	version := int64(1)
	guide := firstGuide
	for _, operation := range []struct {
		path, token, tag string
		input            map[string]any
	}{
		{composePath, editor, "", map[string]any{"draft_id": uuid.New(), "type_id": typ, "locale": "uk", "brief": "Draft text"}},
		{draftPath + "/ai-suggestions", objectEditor, tag, map[string]any{"brief": "Edit title", "fields": []string{"title"}}},
		{draftPath + "/ai-insertions", objectEditor, tag, map[string]any{"brief": "Add a paragraph"}},
	} {
		call := func(status int) *httptest.ResponseRecorder {
			t.Helper()
			return request("POST", operation.path, operation.token, operation.tag, operation.input, status)
		}
		start := len(sent)
		call(200)
		operation.input["writing_guide_version"] = nil
		call(422)
		operation.input["writing_guide_version"] = version - 1
		call(412)
		operation.input["writing_guide_version"] = version
		call(200)
		if len(sent) != start+2 || sent[start] != "" || sent[start+1] != guide {
			t.Fatal("provider did not receive exactly the selected guide and legacy context")
		}
		during = func() {
			guide += "\nОновлено."
			_, err := store.SetEditorialWritingGuide(ctx, site, operatorID, "uk", guide, version)
			must(err)
		}
		if rejected := call(412); !strings.Contains(rejected.Body.String(), "writing_guide_stale") || strings.Contains(rejected.Body.String(), "Proposed text") {
			t.Fatal("the in-flight writing guide change did not withhold the proposal")
		}
		during = nil
		version++
	}
	write(uk, operator, versionTag(version), "", 200)
	read(uk, editor, "", version+1)
	request("POST", draftPath+"/ai-suggestions", objectEditor, tag,
		map[string]any{"brief": "Edit title", "fields": []string{"title"}, "writing_guide_version": version + 1}, 200)
	if sent[len(sent)-1] != "" {
		t.Fatal("provider received instructions for a cleared guide")
	}
}

func TestEditorialWritingGuideLocaleHTTPContract(t *testing.T) {
	store := editorialAITestStore(t)
	ctx := t.Context()
	site, host := uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "qa", Key: "guides", Label: "Guides"}))
	identity, password := access.New(store), uuid.NewString()
	signIn := func(username string, role access.Role, locale string) string {
		t.Helper()
		_, err := identity.CreateUser(ctx, site, username, password, role, locale, uuid.Nil, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, username, password)
		must(err)
		return session.Token
	}
	operator := signIn("locale-guide-operator", access.Admin, "")
	editor := signIn("locale-guide-editor", access.Translator, "en-US")
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin,
		TextAssistant: writingGuideAssistant{}, AssistantRoles: []string{"translator"}})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	const base = "/api/v1/ai/writing-guides/"
	read := func(resp *httptest.ResponseRecorder, expected writingGuideResponse) {
		t.Helper()
		var actual writingGuideResponse
		must(json.Unmarshal(resp.Body.Bytes(), &actual))
		if actual != expected || resp.Header().Get("ETag") != versionTag(expected.Version) {
			t.Fatalf("writing guide locale or version mismatch: %+v", actual)
		}
	}
	const regional = "Use US spelling."
	read(request("PUT", base+"EN-us", operator, versionTag(0), map[string]string{"instructions": regional}, 200),
		writingGuideResponse{Locale: "en-US", RequestedLocale: "EN-us", Instructions: regional, Version: 1})
	request("PUT", base+"en", operator, versionTag(0), map[string]string{"instructions": "Base guide"}, 200)
	read(request("GET", base+"EN-us", editor, "", nil, 200),
		writingGuideResponse{Locale: "en-US", RequestedLocale: "EN-us", Instructions: regional, Version: 1})
	read(request("GET", base+"en-US", editor, "", nil, 200), writingGuideResponse{Locale: "en-US", Instructions: regional, Version: 1})
	request("PUT", base+"en-US", operator, versionTag(0), map[string]string{"instructions": "Conflict"}, 412)
	read(request("GET", base+"EN-gb", operator, "", nil, 200), writingGuideResponse{Locale: "en-GB", RequestedLocale: "EN-gb"})
	request("GET", base+"EN-gb", editor, "", nil, 403)
	request("GET", base+"EN", editor, "", nil, 403)
}
