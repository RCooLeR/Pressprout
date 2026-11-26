package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/editorialai"
	"pressprout/internal/storage"
)

// Each contract owns a disposable database. Running them independently catches
// driver-specific differences in the JSON document loaded from a revision.
type savedBlocksFixture struct {
	api      *API
	config   Config
	call     func(string, string, string, string, any, int) *httptest.ResponseRecorder
	identity *access.Service
	draft    storage.Snapshot
	body     json.RawMessage

	path, tag, rich string
	password        string
	editor          string
	otherLocale     string
	denied          string
}

func newSavedBlocksFixture(t *testing.T, assistant TextAssistant) *savedBlocksFixture {
	t.Helper()
	ctx, store := t.Context(), editorialAITestStore(t)
	site, typ := uuid.New(), uuid.New()
	f := &savedBlocksFixture{identity: access.New(store), rich: uuid.NewString(), password: uuid.NewString()}
	if err := store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "desk", Key: "article", Label: "Article"}); err != nil {
		t.Fatal(err)
	}
	create := func(name string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		id, err := f.identity.CreateUser(ctx, site, name, f.password, role, locale, uuid.Nil, role == access.Admin)
		if err != nil {
			t.Fatal(err)
		}
		session, err := f.identity.SignIn(ctx, site, name, f.password)
		if err != nil {
			t.Fatal(err)
		}
		return id, session.Token
	}
	create("operator", access.Admin, "")
	editorID, token := create("draft-translator", access.Translator, "uk")
	f.editor = token
	_, f.otherLocale = create("english-translator", access.Translator, "en")
	_, f.denied = create("copy-editor", access.Editor, "")
	f.body = json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{
		"id":"` + f.rich + `","type":"core.rich-text","version":1,
		"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[
			{"type":"text","text":"Private neighbor","marks":[{"type":"bold"}]},
			{"type":"hardBreak"},
			{"type":"text","text":"\u00a0слово ","marks":[{"type":"link","attrs":{"href":"https://private.example/reference"}}]}
		]}]}}
	}]}`)
	var err error
	f.draft, err = store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: editorID, EditorID: editorID, Locale: "uk", Slug: "example", Title: "Private draft title", Body: f.body})
	if err != nil {
		t.Fatal(err)
	}
	f.path, f.tag = "/api/v1/content/"+f.draft.ContentID.String(), versionTag(f.draft.Version)
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	f.config = Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: public, TextAssistant: assistant, AssistantRoles: []string{"translator"}}
	f.api, err = New(f.config)
	if err != nil {
		t.Fatal(err)
	}
	f.call = editorialAIRequest(t, &f.api, origin)
	return f
}

type insertionTestAssistant struct {
	editorialAIComposeTestAssistant
	propose func(editorialai.CompositionInput) ([]editorialai.CompositionBlock, error)
}

func (p insertionTestAssistant) ProposeInsertions(_ context.Context, in editorialai.CompositionInput) ([]editorialai.CompositionBlock, error) {
	return p.propose(in)
}

func TestSavedAIInsertionHTTPContract(t *testing.T) {
	var input editorialai.CompositionInput
	calls := 0
	var during func()
	var providerErr error
	blocks := []editorialai.CompositionBlock{{Kind: "heading", Text: "Години роботи"}, {Kind: "paragraph", Text: "Перевірте розклад."}}
	f := newSavedBlocksFixture(t, insertionTestAssistant{propose: func(in editorialai.CompositionInput) ([]editorialai.CompositionBlock, error) {
		input, calls = in, calls+1
		if during != nil {
			during()
		}
		return blocks, providerErr
	}})
	endpoint := f.path + "/ai-insertions"
	brief := map[string]string{"brief": "Додай примітку про розклад"}
	f.call("POST", endpoint, "", f.tag, brief, 401)
	f.call("POST", endpoint, f.denied, f.tag, brief, 403)
	f.call("POST", endpoint, f.otherLocale, f.tag, brief, 404)
	f.call("POST", endpoint, f.editor, "", brief, 428)
	f.call("POST", endpoint, f.editor, versionTag(f.draft.Version+1), brief, 412)
	f.call("POST", endpoint, f.editor, f.tag, map[string]string{"brief": " "}, 422)
	f.call("POST", endpoint, f.editor, f.tag, map[string]string{"brief": "Write", "locale": "en"}, 400)
	// These are the same permits held by a composition or text review.
	f.api.assistantSlots <- struct{}{}
	f.api.assistantSlots <- struct{}{}
	if res := f.call("POST", endpoint, f.editor, f.tag, brief, 429); res.Header().Get("Retry-After") == "" {
		t.Fatal("no capacity retry hint")
	}
	<-f.api.assistantSlots
	<-f.api.assistantSlots
	if calls != 0 {
		t.Fatal("disallowed request reached provider")
	}

	// An object grant permits proposing more text for this one article even
	// though it cannot compose an entirely new article.
	grant := func(id uuid.UUID) string {
		t.Helper()
		if err := f.identity.ChangeGrant(t.Context(), f.config.SiteID, "english-translator", access.Translator, "uk", id); err != nil {
			t.Fatal(err)
		}
		s, err := f.identity.SignIn(t.Context(), f.config.SiteID, "english-translator", f.password)
		if err != nil {
			t.Fatal(err)
		}
		return s.Token
	}
	f.call("POST", endpoint, grant(uuid.New()), f.tag, brief, 404)
	scoped := grant(f.draft.ContentID)
	var session struct {
		Insertions bool `json:"ai_insertions"`
		Compose    bool `json:"ai_composition"`
	}
	if err := json.Unmarshal(f.call("GET", "/api/v1/session", scoped, "", nil, 200).Body.Bytes(), &session); err != nil || !session.Insertions || session.Compose {
		t.Fatal("incorrect object-scoped session capability", err)
	}
	before := f.call("GET", f.path, scoped, "", nil, 200)
	res := f.call("POST", endpoint, scoped, f.tag, brief, 200)
	var reply struct {
		Revision int64
		Blocks   []editorialai.CompositionBlock
	}
	if err := json.Unmarshal(res.Body.Bytes(), &reply); err != nil || reply.Revision != f.draft.Revision || res.Header().Get("ETag") != f.tag || !reflect.DeepEqual(reply.Blocks, blocks) {
		t.Fatal("unexpected proposal", err)
	}
	if calls != 1 || input != (editorialai.CompositionInput{Locale: "uk", Brief: brief["brief"]}) {
		t.Fatal("unexpected inference input")
	}
	after := f.call("GET", f.path, scoped, "", nil, 200)
	if !bytes.Equal(before.Body.Bytes(), after.Body.Bytes()) || after.Header().Get("ETag") != f.tag {
		t.Fatal("proposal changed the article")
	}
	valid := blocks
	blocks = []editorialai.CompositionBlock{{Kind: "image", Text: "private model content"}}
	if r := f.call("POST", endpoint, scoped, f.tag, brief, 502); bytes.Contains(r.Body.Bytes(), []byte("private model")) {
		t.Fatal("private model output disclosed")
	}
	blocks, providerErr = valid, errors.New("private model failure")
	if r := f.call("POST", endpoint, scoped, f.tag, brief, 502); bytes.Contains(r.Body.Bytes(), []byte("private model")) {
		t.Fatal("private model failure disclosed")
	}
	providerErr = context.DeadlineExceeded
	f.call("POST", endpoint, scoped, f.tag, brief, 504)
	providerErr = nil
	during = func() {
		if err := f.identity.Revoke(t.Context(), f.config.SiteID, scoped); err != nil {
			t.Fatal(err)
		}
	}
	f.call("POST", endpoint, scoped, f.tag, brief, 401)
	during = func() {
		f.call("PUT", f.path, f.editor, f.tag, map[string]any{"title": "Concurrent edit", "slug": "example", "body": f.body}, 200)
	}
	f.call("POST", endpoint, f.editor, f.tag, brief, 412)
	f.config.TextAssistant = editorialAITestAssistant(nil)
	var err error
	f.api, err = New(f.config)
	if err != nil {
		t.Fatal(err)
	}
	current := f.call("GET", f.path, f.editor, "", nil, 200)
	f.call("POST", endpoint, f.editor, current.Header().Get("ETag"), brief, 403)
}

func TestEditorialRichTextHTTPContract(t *testing.T) {
	var selected string
	var received editorialai.Input
	value, calls := "нове слово", 0
	f := newSavedBlocksFixture(t, editorialAITestAssistant(func(_ context.Context, in editorialai.Input) ([]editorialai.Change, error) {
		received, calls = in, calls+1
		return []editorialai.Change{{Field: selected, Value: value}}, nil
	}))
	base := "block:" + f.rich
	selected = base + ":rich:0:2"
	endpoint := f.path + "/ai-suggestions"
	propose := func(status int, fields ...string) *httptest.ResponseRecorder {
		t.Helper()
		return f.call("POST", endpoint, f.editor, f.tag, map[string]any{"brief": "Відредагуй текст", "fields": fields}, status)
	}
	for _, key := range []string{base, base + ":alt", base + ":rich:0:1", base + ":rich:0:02", base + ":rich:1:2", base + ":rich:0:3"} {
		propose(422, key)
	}
	propose(422, selected, selected)
	if calls != 0 {
		t.Fatal("invalid rich-text selection reached provider")
	}
	before := f.call("GET", f.path, f.editor, "", nil, 200)
	res := propose(200, selected)
	var out struct {
		Revision int64
		Changes  []editorialai.Change
	}
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Revision != f.draft.Revision || res.Header().Get("ETag") != f.tag || !reflect.DeepEqual(out.Changes, []editorialai.Change{{Field: selected, Value: "\u00a0нове слово "}}) {
		t.Fatal("reviewed text lost boundary whitespace or version")
	}
	if received.Locale != "uk" || received.Brief != "Відредагуй текст" || !reflect.DeepEqual(received.Fields, map[string]string{selected: "\u00a0слово "}) {
		t.Fatal("rich-text selection disclosed neighboring or non-text content")
	}
	value = "зміна\nрядка"
	propose(502, selected)
	after := f.call("GET", f.path, f.editor, "", nil, 200)
	if !bytes.Equal(before.Body.Bytes(), after.Body.Bytes()) || after.Header().Get("ETag") != f.tag {
		t.Fatal("reviewing text altered the revision")
	}
}
