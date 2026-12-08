package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicDiscussionOriginFlagsFailBeforeDatabase(t *testing.T) {
	for _, value := range []string{"*", "null", "https://reader.example/path", "http://reader.example"} {
		var output bytes.Buffer
		if err := Run(t.Context(), []string{"pressprout", "serve", "--public-discussion-origin", value}, &output); err == nil || !strings.Contains(err.Error(), "public-discussion-origin") {
			t.Fatalf("invalid origin did not fail before database: %v", err)
		}
	}
}

func TestPublicDiscussionHeadlessHTTPContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	other, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer other.Close()
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	const cms, reader = "https://discussion.example", "https://reader.example"
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "visitor", Key: "thread", Label: "Thread"}))
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Thread", Slug: "thread", Body: []byte("[]")})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: "/thread", Visibility: "public"})
	must(err)
	policy, err := store.SetDiscussionPolicy(ctx, storage.DiscussionPolicyChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, CommentsOpen: true})
	must(err)
	path := httpserver.DiscussionPrefix + draft.ContentID.String()
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	config := siteConfig{public: cms, themesDir: t.TempDir(), publicContentAPIOrigins: []string{reader}, publicFormOrigins: []string{reader}}
	readOnly, err := siteHandler(ctx, site, host, store, config)
	must(err)
	const media = "application/vnd.pressprout.discussion+json"
	input := func(id, parent uuid.UUID, body string) url.Values {
		parentID := ""
		if parent != uuid.Nil {
			parentID = parent.String()
		}
		return url.Values{"request_id": {id.String()}, "parent_id": {parentID}, "author_name": {"Visitor"}, "body": {body}}
	}
	request := func(h http.Handler, method, target, origin, accept string, values url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, cms+target, strings.NewReader(values.Encode())).WithContext(ctx)
		r.RemoteAddr = "192.0.2.30:3456"
		r.Header.Set("X-Forwarded-For", "198.51.100.99")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if accept != "" {
			r.Header.Set("Accept", accept)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	id := uuid.New()
	original := input(id, uuid.Nil, " First line\r\nSecond line ")
	if w := request(readOnly, "POST", path, reader, media, original); w.Code != 403 || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("read/form origins granted discussion command authority")
	}
	config.publicDiscussionOrigins = []string{reader}
	h, err := siteHandler(ctx, site, host, other, config)
	must(err)
	if w := request(h, "POST", path, cms, "text/html", original); w.Code != 303 || w.Header().Get("Location") != path+"?submitted=1" {
		t.Fatal("native submission changed")
	}
	assertAccepted := func(w *httptest.ResponseRecorder, id uuid.UUID) {
		t.Helper()
		var result map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result) != 2 || result["accepted"] != true || result["request_id"] != id.String() || strings.Contains(w.Body.String(), "Visitor") || w.Header().Get("Access-Control-Allow-Origin") != reader || w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("acceptance leaked state or changed identity: %d %s", w.Code, w.Body)
		}
	}
	assertAccepted(request(h, "POST", path, reader, media, original), id)
	pending, err := store.ListDiscussion(ctx, storage.DiscussionQuery{SiteID: site, ContentID: draft.ContentID, Status: storage.DiscussionPending})
	must(err)
	if len(pending.Comments) != 1 || pending.Comments[0].Body != "First line\nSecond line" {
		t.Fatal("native/external replay changed normalized pending data")
	}
	parent := pending.Comments[0]
	read := func(after string) struct {
		Open  bool
		Items []struct {
			ID           uuid.UUID
			Body         string
			ParentID     *uuid.UUID `json:"parent_id"`
			ParentAuthor string     `json:"parent_author"`
		}
		Next string `json:"next_cursor"`
	} {
		t.Helper()
		var result struct {
			Open  bool
			Items []struct {
				ID           uuid.UUID
				Body         string
				ParentID     *uuid.UUID `json:"parent_id"`
				ParentAuthor string     `json:"parent_author"`
			}
			Next string `json:"next_cursor"`
		}
		query := httpserver.ContentAPIPath + "/discussion?content_id=" + draft.ContentID.String() + "&limit=1"
		if after != "" {
			query += "&after=" + after
		}
		w := request(h, "GET", query, reader, "", nil)
		if w.Code != 200 {
			t.Fatalf("public discussion read failed: %d %s", w.Code, w.Body)
		}
		must(json.Unmarshal(w.Body.Bytes(), &result))
		return result
	}
	if page := read(""); len(page.Items) != 0 {
		t.Fatal("pending comment appeared in reader API")
	}
	if w := request(h, "POST", path, reader, media, input(uuid.New(), parent.ID, "Reply to pending")); w.Code != 422 {
		t.Fatal("pending parent accepted as reply target")
	}
	_, err = store.ModerateDiscussion(ctx, storage.DiscussionModeration{SiteID: site, ContentID: draft.ContentID, ID: parent.ID, ActorID: actor, Status: storage.DiscussionApproved, ExpectedVersion: parent.Version})
	must(err)
	// Replaying an approved submission reports acceptance, never pending status.
	assertAccepted(request(h, "POST", path, reader, media, original), id)
	if page := read(""); len(page.Items) != 1 || page.Items[0].Body != "First line\nSecond line" {
		t.Fatal("approved text not visible")
	}
	replyID := uuid.New()
	reply := input(replyID, parent.ID, "<b>Plain reply</b>")
	assertAccepted(request(h, "POST", path, reader, media, reply), replyID)
	if page := read(""); len(page.Items) != 1 || page.Items[0].ID != parent.ID {
		t.Fatal("pending reply disclosed")
	}
	pending, err = store.ListDiscussion(ctx, storage.DiscussionQuery{SiteID: site, ContentID: draft.ContentID, Status: storage.DiscussionPending})
	must(err)
	if len(pending.Comments) != 1 {
		t.Fatal("reply missing from moderation queue")
	}
	child := pending.Comments[0]
	_, err = store.ModerateDiscussion(ctx, storage.DiscussionModeration{SiteID: site, ContentID: draft.ContentID, ID: child.ID, ActorID: actor, Status: storage.DiscussionApproved, ExpectedVersion: child.Version})
	must(err)
	page := read("")
	if len(page.Items) != 1 || page.Items[0].ID != child.ID || page.Items[0].ParentID == nil || *page.Items[0].ParentID != parent.ID || page.Next == "" {
		t.Fatal("approved reply lost parent/cursor context")
	}
	if second := read(page.Next); len(second.Items) != 1 || second.Items[0].ID != parent.ID {
		t.Fatal("discussion continuation lost older parent")
	}
	_, err = store.ModerateDiscussion(ctx, storage.DiscussionModeration{SiteID: site, ContentID: draft.ContentID, ID: parent.ID, ActorID: actor, Status: storage.DiscussionSpam, ExpectedVersion: parent.Version + 1})
	must(err)
	if page := read(""); len(page.Items) != 1 || page.Items[0].ParentID != nil || page.Items[0].ParentAuthor != "" {
		t.Fatal("hidden parent leaked through reply")
	}
	if w := request(h, "POST", path, reader, media, input(uuid.New(), parent.ID, "New reply")); w.Code != 422 {
		t.Fatal("hidden parent accepted for new reply")
	}
	if w := request(h, "POST", path, reader, media, input(uuid.New(), uuid.Nil, "First line\nSecond line")); w.Code != 409 {
		t.Fatal("duplicate payload with new identity accepted")
	}
	if w := request(h, "POST", path, reader, media, input(id, uuid.Nil, "Changed retry")); w.Code != 409 {
		t.Fatal("conflicting request identity accepted")
	}
	// Drop an actual HTTP response after its handler committed. The client
	// receives no confirmation and retries the original identity on another pool.
	lostID := uuid.New()
	lostInput := input(lostID, uuid.Nil, "Lost HTTP response")
	server := httptest.NewUnstartedServer(nil)
	networkConfig := config
	networkConfig.public = "http://" + server.Listener.Addr().String()
	network, err := siteHandler(ctx, site, host, store, networkConfig)
	must(err)
	committed := make(chan int, 1)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorded := httptest.NewRecorder()
		network.ServeHTTP(recorded, r)
		committed <- recorded.Code
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	})
	server.Start()
	defer server.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", server.URL+path, strings.NewReader(lostInput.Encode()))
	must(err)
	req.Header.Set("Origin", reader)
	req.Header.Set("Accept", media)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := server.Client().Do(req)
	if response != nil {
		response.Body.Close()
	}
	if err == nil || <-committed != 200 {
		t.Fatal("fixture did not lose an acknowledged durable HTTP result")
	}
	assertAccepted(request(h, "POST", path, reader, media, lostInput), lostID)
	pending, err = store.ListDiscussion(ctx, storage.DiscussionQuery{SiteID: site, ContentID: draft.ContentID, Status: storage.DiscussionPending})
	must(err)
	if len(pending.Comments) != 1 || pending.Comments[0].Body != "Lost HTTP response" {
		t.Fatal("lost response duplicated pending comment")
	}
	_, err = store.SetDiscussionRatePolicy(ctx, site, 0, 2, 3)
	must(err)
	w := request(h, "POST", path, reader, media, input(uuid.New(), uuid.Nil, "Over quota"))
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("shared client/site throttling lost delay")
	}
	assertAccepted(request(h, "POST", path, reader, media, original), id)
	_, err = store.SetDiscussionPolicy(ctx, storage.DiscussionPolicyChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, CommentsOpen: false, ExpectedVersion: policy.Version})
	must(err)
	if page := read(""); page.Open || len(page.Items) != 1 {
		t.Fatal("closing discussion removed approved history")
	}
	if w := request(h, "POST", path, reader, media, original); w.Code != 404 {
		t.Fatal("old receipt bypassed current closed policy")
	}
	status, err := store.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	must(store.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: status.Version}))
	if w := request(h, "GET", httpserver.ContentAPIPath+"/discussion?content_id="+draft.ContentID.String(), reader, "", nil); w.Code != 404 || w.Header().Get("ETag") != "" {
		t.Fatal("withdrawn discussion remained readable")
	}
	// Invalid text must not bypass native unavailable-target status masking.
	if w := request(h, "POST", path, reader, media, input(uuid.New(), uuid.Nil, "")); w.Code != 404 {
		t.Fatal("invalid text on withdrawn target diverged from native eligibility")
	}

}
