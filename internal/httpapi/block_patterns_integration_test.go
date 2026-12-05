package httpapi

import (
	"encoding/json"
	"net/url"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
)

// TestBlockPatternsHTTPContract covers the saved pattern endpoints: who lists, saves, renames and
// deletes, the session flag, versions, validation problems and site isolation.
func TestBlockPatternsHTTPContract(t *testing.T) {
	store := editorialAITestStore(t)
	ctx := t.Context()
	site, foreign := uuid.New(), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	identity, password := access.New(store), uuid.NewString()
	account := func(siteID uuid.UUID, username string, role access.Role, locale string, object uuid.UUID) string {
		t.Helper()
		_, err := identity.CreateUser(ctx, siteID, username, password, role, locale, object, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, siteID, username, password)
		must(err)
		return session.Token
	}
	operator := account(site, "pattern-http-operator", access.Admin, "", uuid.Nil)
	editor := account(site, "pattern-http-editor", access.Editor, "", uuid.Nil)
	translator := account(site, "pattern-http-translator", access.Translator, "uk", uuid.Nil)
	publisher := account(site, "pattern-http-publisher", access.Publisher, "", uuid.Nil)
	scoped := account(site, "pattern-http-scoped", access.Editor, "", uuid.New())
	foreignOperator := account(foreign, "pattern-http-operator", access.Admin, "", uuid.Nil)
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	api, err := New(Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: public})
	must(err)
	foreignAPI, err := New(Config{SiteID: foreign, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: public})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	foreignRequest := editorialAIRequest(t, &foreignAPI, origin)

	for token, want := range map[string]bool{operator: true, editor: true, translator: true, publisher: false} {
		var session map[string]any
		must(json.Unmarshal(request("GET", "/api/v1/session", token, "", nil, 200).Body.Bytes(), &session))
		if got := slices.Contains(sessionCapabilityList(session), "content"); got != want {
			t.Fatalf("content capability = %v, want %v", got, want)
		}
	}
	document := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[` +
		`{"id":"10000000-0000-4000-8000-000000000001","type":"core.heading","version":1,"attrs":{"level":2,"text":"Steps"}},` +
		`{"id":"10000000-0000-4000-8000-000000000002","type":"core.list","version":1,"attrs":{"ordered":true,"items":[{"id":"10000000-0000-4000-8000-000000000003","content":[{"type":"text","text":"One"}]}]}}],` +
		`"list_blocks":["10000000-0000-4000-8000-000000000002"]}`)
	body := func(title string, doc json.RawMessage) map[string]any {
		return map[string]any{"title": title, "document": doc}
	}

	request("GET", "/api/v1/block-patterns", publisher, "", nil, 403)
	request("POST", "/api/v1/block-patterns", scoped, "", body("Scoped", document), 403)
	request("POST", "/api/v1/block-patterns", publisher, "", body("Publisher", document), 403)
	request("POST", "/api/v1/block-patterns", editor, "", body("No list registration",
		json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"10000000-0000-4000-8000-000000000002","type":"core.list","version":1,"attrs":{"ordered":false,"items":[]}}]}`)), 422)
	request("POST", "/api/v1/block-patterns", editor, "", body("", document), 422)

	created := request("POST", "/api/v1/block-patterns", editor, "", body("Numbered steps", document), 201)
	var pattern blockPatternResponse
	must(json.Unmarshal(created.Body.Bytes(), &pattern))
	if pattern.Title != "Numbered steps" || pattern.Version != 1 || !pattern.CanManage || len(pattern.BlockTypes) != 2 ||
		created.Header().Get("ETag") != `"1"` || created.Header().Get("Location") != "/api/v1/block-patterns/"+pattern.ID.String() {
		t.Fatalf("created pattern: %+v %v", pattern, created.Header())
	}
	path := "/api/v1/block-patterns/" + pattern.ID.String()

	// Every editor lists and reads it, including an editor limited to one article; only its creator manages it.
	for token, manage := range map[string]bool{translator: false, scoped: false, operator: true, editor: true} {
		var list struct {
			Items []blockPatternResponse `json:"items"`
		}
		must(json.Unmarshal(request("GET", "/api/v1/block-patterns", token, "", nil, 200).Body.Bytes(), &list))
		if len(list.Items) != 1 || list.Items[0].ID != pattern.ID || list.Items[0].Document != nil || list.Items[0].CanManage != manage {
			t.Fatalf("list: %+v", list.Items)
		}
	}
	var read blockPatternResponse
	must(json.Unmarshal(request("GET", path, translator, "", nil, 200).Body.Bytes(), &read))
	var stored, sent any
	must(json.Unmarshal(read.Document, &stored))
	must(json.Unmarshal(document, &sent))
	if read.ID != pattern.ID || !reflect.DeepEqual(stored, sent) {
		t.Fatalf("read: %+v", read)
	}
	request("GET", "/api/v1/block-patterns/not-a-pattern", editor, "", nil, 404)
	foreignRequest("GET", path, foreignOperator, "", nil, 404)

	request("PATCH", path, translator, `"1"`, map[string]string{"title": "Taken over"}, 403)
	request("PATCH", path, editor, "", map[string]string{"title": "No version"}, 428)
	request("PATCH", path, editor, `"7"`, map[string]string{"title": "Stale"}, 412)
	renamed := request("PATCH", path, editor, `"1"`, map[string]string{"title": "Steps in order"}, 200)
	if renamed.Header().Get("ETag") != `"2"` {
		t.Fatalf("rename ETag %q", renamed.Header().Get("ETag"))
	}
	request("DELETE", path, translator, `"2"`, nil, 403)
	request("DELETE", path, operator, `"1"`, nil, 412)
	request("DELETE", path, operator, `"2"`, nil, 204)
	request("GET", path, editor, "", nil, 404)
}
