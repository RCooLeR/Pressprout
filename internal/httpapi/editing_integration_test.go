package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type liveEvent struct {
	name string
	data json.RawMessage
}

// openLive reads one article's live stream through a real HTTP server.
func openLive(t *testing.T, server *httptest.Server, desk *url.URL, article, token string) (<-chan liveEvent, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/content/"+article+"/live", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = desk.Host
	req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" || res.Header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("live stream = HTTP %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	events := make(chan liveEvent, 32)
	go func() {
		defer close(events)
		defer res.Body.Close()
		scanner := bufio.NewScanner(res.Body)
		var name string
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: ") && name != "":
				events <- liveEvent{name: name, data: json.RawMessage(strings.TrimPrefix(line, "data: "))}
				name = ""
			}
		}
	}()
	return events, cancel
}

func nextLive(t *testing.T, events <-chan liveEvent, name string, accept func(json.RawMessage) bool) json.RawMessage {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case event, open := <-events:
			if !open {
				t.Fatalf("stream ended while waiting for %s", name)
			}
			if event.name == name && (accept == nil || accept(event.data)) {
				return event.data
			}
		case <-deadline:
			t.Fatalf("no %s event", name)
		}
	}
}

func TestEditingPresenceHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "desk", Key: "article", Label: "Article"}))
	identity := access.New(store)
	password := uuid.NewString()
	login := func(name string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		user, err := identity.CreateUser(ctx, site, name, password, role, locale, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return user, session.Token
	}
	adminID, admin := login("presence-admin", access.Admin, "")
	_, editor := login("presence-editor", access.Editor, "")
	_, publisher := login("presence-publisher", access.Publisher, "")
	_, otherLocale := login("presence-uk", access.Translator, "uk")
	body := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: adminID, EditorID: adminID, Locale: "en",
		Slug: "presence", Title: "Presence", Body: body})
	must(err)
	desk, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://reader.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: desk, PublicOrigin: public})
	must(err)
	request := editorialAIRequest(t, &api, desk)
	article := "/api/v1/content/" + draft.ContentID.String()
	join := func(token string) string {
		t.Helper()
		var joined struct {
			PresenceID string `json:"presence_id"`
			Heartbeat  int    `json:"heartbeat_seconds"`
		}
		must(json.Unmarshal(request("POST", article+"/presence", token, "", nil, 201).Body.Bytes(), &joined))
		if joined.Heartbeat != 15 {
			t.Fatalf("heartbeat = %d", joined.Heartbeat)
		}
		return joined.PresenceID
	}

	if session := request("GET", "/api/v1/session", editor, "", nil, 200).Body.String(); !strings.Contains(session, `"live_editing":true`) {
		t.Fatalf("session does not offer live editing: %s", session)
	}
	request("POST", article+"/presence", "", "", nil, 401)
	request("POST", article+"/presence", otherLocale, "", nil, 404)
	request("GET", article+"/live", otherLocale, "", nil, 404)
	editorTab := join(editor)
	adminTab := join(admin)
	readerTab := join(publisher)
	request("PUT", article+"/presence/"+editorTab, admin, "", map[string]any{"focus": "title"}, 404)
	request("PUT", article+"/presence/"+editorTab, editor, "", map[string]any{"focus": "body text"}, 422)
	request("PUT", article+"/presence/"+editorTab, editor, "", map[string]any{"focus": "block:intro"}, 200)

	server := httptest.NewServer(api)
	defer server.Close()
	interval := liveAuthInterval
	liveAuthInterval = 0
	defer func() { liveAuthInterval = interval }()
	events, stop := openLive(t, server, desk, draft.ContentID.String(), admin)
	defer stop()
	var view editingPresenceEvent
	must(json.Unmarshal(nextLive(t, events, "presence", func(data json.RawMessage) bool {
		return strings.Contains(string(data), `"focus":"block:intro"`)
	}), &view))
	if len(view.Editors) != 3 || view.Exclusive {
		t.Fatalf("presence = %+v", view)
	}
	for _, e := range view.Editors {
		if e.Kind != storage.EditingDesk || e.Name == "" {
			t.Fatalf("editor = %+v", e)
		}
	}

	// Locks: held, refused with the holder, taken over; a reader cannot hold a place.
	request("PUT", article+"/presence/"+adminTab+"/locks/block:intro", admin, "", nil, 200)
	refused := request("PUT", article+"/presence/"+editorTab+"/locks/block:intro", editor, "", map[string]any{}, 409)
	if !strings.Contains(refused.Body.String(), `"name":"presence-admin"`) || !strings.Contains(refused.Body.String(), "lock-held") {
		t.Fatalf("held lock = %s", refused.Body)
	}
	request("PUT", article+"/presence/"+readerTab+"/locks/title", publisher, "", nil, 403)
	request("PUT", article+"/presence/"+editorTab+"/locks/bad%20path", editor, "", nil, 422)
	request("PUT", article+"/presence/"+editorTab+"/locks/block:intro", editor, "", map[string]any{"take_over": true}, 200)
	must(json.Unmarshal(nextLive(t, events, "presence", func(data json.RawMessage) bool {
		return strings.Contains(string(data), `"taken_from":"`+adminTab+`"`)
	}), &view))
	if len(view.Locks) != 1 || view.Locks[0].PresenceID.String() != editorTab {
		t.Fatalf("locks after take-over = %+v", view.Locks)
	}

	// A save reaches the stream with its actor.
	request("PUT", article, editor, versionTag(draft.Version), map[string]any{"title": "Presence two", "slug": "presence", "body": body}, 200)
	var saved editingSavedEvent
	must(json.Unmarshal(nextLive(t, events, "saved", nil), &saved))
	if saved.Revision != 2 || saved.Version != 2 || saved.Actor.Name != "presence-editor" || saved.Actor.Kind != "" {
		t.Fatalf("saved = %+v", saved)
	}

	// Exclusive editing: settings, then the server refuses other accounts while held.
	settings := request("GET", "/api/v1/site/editing", publisher, "", nil, 200)
	if settings.Header().Get("ETag") != versionTag(0) || !strings.Contains(settings.Body.String(), `"exclusive_editing":false`) {
		t.Fatalf("default settings = %s", settings.Body)
	}
	request("PUT", "/api/v1/site/editing", editor, versionTag(0), map[string]any{"exclusive_editing": true}, 403)
	request("PUT", "/api/v1/site/editing", admin, "", map[string]any{"exclusive_editing": true}, 428)
	request("PUT", "/api/v1/site/editing", admin, versionTag(0), map[string]any{}, 422)
	request("PUT", "/api/v1/site/editing", admin, versionTag(0), map[string]any{"exclusive_editing": true}, 200)
	request("PUT", "/api/v1/site/editing", admin, versionTag(0), map[string]any{"exclusive_editing": false}, 412)
	nextLive(t, events, "presence", func(data json.RawMessage) bool { return strings.Contains(string(data), `"exclusive":true`) })
	request("PUT", article+"/presence/"+adminTab+"/locks/article", admin, "", nil, 200)
	locked := request("PUT", article, editor, versionTag(2), map[string]any{"title": "Blocked", "slug": "presence", "body": body}, http.StatusLocked)
	if !strings.Contains(locked.Body.String(), "editing-locked") {
		t.Fatalf("locked save = %s", locked.Body)
	}
	request("PUT", article, admin, versionTag(2), map[string]any{"title": "Holder", "slug": "presence", "body": body}, 200)
	nextLive(t, events, "saved", nil)
	request("DELETE", article+"/presence/"+adminTab+"/locks/article", admin, "", nil, 204)
	request("PUT", article, editor, versionTag(3), map[string]any{"title": "Released", "slug": "presence", "body": body}, 200)
	request("DELETE", article+"/presence/"+editorTab, editor, "", nil, 204)
	request("PUT", article+"/presence/"+editorTab, editor, "", map[string]any{"focus": nil}, 404)

	// With collaboration off, the routes answer 404, the session offers nothing and saves need no hold.
	_, err = store.SetModule(ctx, builtinmodules.Collaboration, false)
	must(err)
	off, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: desk, PublicOrigin: public})
	must(err)
	offRequest := editorialAIRequest(t, &off, desk)
	if session := offRequest("GET", "/api/v1/session", editor, "", nil, 200).Body.String(); strings.Contains(session, "live_editing") {
		t.Fatalf("session offers live editing while collaboration is off: %s", session)
	}
	offRequest("GET", article+"/live", editor, "", nil, 404)
	offRequest("POST", article+"/presence", editor, "", nil, 404)
	offRequest("PUT", article+"/presence/"+readerTab, publisher, "", map[string]any{"focus": nil}, 404)
	offRequest("PUT", article+"/presence/"+readerTab+"/locks/title", publisher, "", nil, 404)
	offRequest("GET", "/api/v1/site/editing", admin, "", nil, 404)
	_, err = store.SetModule(ctx, builtinmodules.Collaboration, true)
	must(err)

	// Signing out closes the stream at the next change.
	request("DELETE", "/api/v1/session", admin, "", nil, 204)
	request("DELETE", article+"/presence/"+readerTab, publisher, "", nil, 204)
	closed := nextLive(t, events, "closed", nil)
	if !strings.Contains(string(closed), `"access"`) {
		t.Fatalf("closed = %s", closed)
	}
}
