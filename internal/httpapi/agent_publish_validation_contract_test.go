package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestAgentPublishRequestValidationContract asks for publications and schedules
// that cannot work. Each is refused with the field and the reason, and nothing
// waits in the inbox. A request that can work is queued without changing the
// article, and approval checks everything again.
func TestAgentPublishRequestValidationContract(t *testing.T) {
	ctx := t.Context()
	engine, dsn := editorialTestDatabase(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { _ = store.Close() })

	mods := builtinmodules.Defaults().With(builtinmodules.APIKeys, true).With(builtinmodules.Agents, true)
	installed, err := store.InstallSite(ctx, "bug44-owner", "fixture-verifier", mods)
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID

	// Provision a content type with a required text field ("summary").
	reqTypeID := uuid.New()
	summaryFieldID := uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{
		SiteID: site, TypeID: reqTypeID, Namespace: "bug44", Key: "report", Label: "Report",
		Fields: []storage.FieldDefinition{
			{ID: summaryFieldID, Key: "summary", Kind: "text", Required: true},
		},
	}))

	pubOrigin, _ := url.Parse("https://public.example")
	deskOrigin, _ := url.Parse("https://desk.example")
	identity := access.New(store)
	adminPwd := "admin-pass-bug44-12345"
	adminID, err := identity.CreateUser(ctx, site, "bug44-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug44-admin", adminPwd)
	must(err)
	adminDigest, err := sessionDigest(adminSess.Token)
	must(err)

	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	adminAuth := storage.EditorialAuthority{
		Kind: storage.EditorialSession, SiteID: site, ActorID: adminID,
		SessionDigest: adminDigest, ExpectedEpoch: epoch,
	}

	protocol, err := oauthserver.New(oauthserver.Config{
		Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp",
		Scopes: append(storage.AgentScopeNames(), "article:full-read"), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "client", Name: "Bug44 client", RedirectURIs: []string{"https://client.example/cb"}}},
	})
	must(err)
	mcpCfg, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(store, site, protocol, mcpCfg.Generation, "https://desk.example", mainHost)
	must(err)
	must(enableAgents(ctx, store, adminAuth))

	api, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOrigin, PublicOrigin: pubOrigin,
		RemoteMCP: remote,
	})
	must(err)
	desk := editorialAIRequest(t, &api, deskOrigin)

	// Connect an agent WITHOUT direct_publication (goes through the approval inbox).
	browser := sha256.Sum256([]byte(uuid.NewString()))
	verifier := strings.Repeat("D", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)
	scopes := []string{"content", "seo", "publish", "settings"}
	pending, err := store.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{
		SiteID: site, ID: uuid.New(), Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
		BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb",
		Resource: "https://desk.example/mcp", Challenge: challenge,
		RequestedScopes: strings.Join(scopes, " "),
	})
	must(err)
	code, codeDigest, err := oauthserver.NewSecret(nil)
	must(err)
	_, err = approveAgentScopes(ctx, store, adminAuth, storage.AgentApproval{
		SiteID: site, PendingID: pending.ID, ActorID: adminID, SessionDigest: adminDigest,
		BrowserDigest: browser, Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
		CodeDigest: codeDigest, ClientName: "Bug44 Inbox Agent",
	}, scopes)
	must(err)
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"},
		"redirect_uri": {"https://client.example/cb"}, "resource": {"https://desk.example/mcp"},
		"code_verifier": {verifier},
	}
	tokReq := httptest.NewRequest(http.MethodPost, "https://desk.example/oauth/token", strings.NewReader(form.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokRec := httptest.NewRecorder()
	remote.TokenHandler().ServeHTTP(tokRec, tokReq)
	if tokRec.Code != 200 {
		t.Fatalf("token exchange = HTTP %d: %s", tokRec.Code, tokRec.Body.String())
	}
	var tokOut struct {
		AccessToken string `json:"access_token"`
	}
	must(json.Unmarshal(tokRec.Body.Bytes(), &tokOut))
	bearer := tokOut.AccessToken

	mcpCall := func(name string, args map[string]any, wantErr bool) string {
		t.Helper()
		b, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		r := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		w := httptest.NewRecorder()
		remote.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("MCP %s HTTP %d: %s", name, w.Code, w.Body.String())
		}
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
			Error json.RawMessage `json:"error"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &out))
		if len(out.Error) != 0 {
			t.Fatalf("MCP %s protocol error: %s", name, out.Error)
		}
		text := ""
		if len(out.Result.Content) > 0 {
			text = out.Result.Content[0].Text
		}
		if out.Result.IsError != wantErr {
			t.Fatalf("MCP %s isError=%v want %v; text=%s", name, out.Result.IsError, wantErr, text)
		}
		return text
	}

	// Initialize MCP session.
	initBytes, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "bug44", "version": "1"}},
	})
	initReq := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(initBytes))
	initReq.Header.Set("Authorization", "Bearer "+bearer)
	initReq.Header.Set("Content-Type", "application/json")
	initReq.Header.Set("Accept", "application/json, text/event-stream")
	initReq.Header.Set("MCP-Protocol-Version", "2025-11-25")
	initRec := httptest.NewRecorder()
	remote.Handler().ServeHTTP(initRec, initReq)
	if initRec.Code != http.StatusOK {
		t.Fatalf("initialize = HTTP %d: %s", initRec.Code, initRec.Body.String())
	}

	assertInboxCount := func(want int) {
		t.Helper()
		items, _, err := store.ListAgentRequests(ctx, adminAuth, "pending", uuid.Nil, 50)
		must(err)
		if len(items) != want {
			t.Fatalf("pending agent requests = %d, want %d: %+v", len(items), want, items)
		}
	}

	// Seed an unpublished draft to use as an offline canonical target, and a live page at /taken.
	offlineTarget, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: mainHost, TypeID: installed.PageTypeID, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Offline Target", Slug: "offline-target", Body: []byte(`[]`),
	})
	must(err)
	takenPage, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: mainHost, TypeID: installed.PageTypeID, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Taken Page", Slug: "taken", Body: []byte(`[]`),
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: takenPage.ContentID, ActorID: adminID, ExpectedVersion: takenPage.Version},
		HostID:            mainHost, Revision: takenPage.Revision, Path: "/taken", Visibility: "public",
	})
	must(err)

	// === 1. Offline canonical address is refused immediately with field and reason ===
	canonBody, err := json.Marshal(map[string]any{
		"format": "pressprout.blocks", "version": 1, "blocks": []any{},
		"seo": map[string]any{"canonical_content_id": offlineTarget.ContentID.String()},
	})
	must(err)
	canonDraft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: mainHost, TypeID: installed.PageTypeID, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Has Offline Canonical", Slug: "has-offline-canonical", Body: canonBody,
	})
	must(err)
	errText := mcpCall("publish", map[string]any{
		"content_id": canonDraft.ContentID.String(), "if_match": `"1"`,
		"revision": 1, "path": "/has-offline-canonical", "visibility": "public",
	}, true)
	if !strings.Contains(errText, "seo.canonical_content_id: canonical target must be a published public page") {
		t.Fatalf("offline canonical refusal missing field/reason: %s", errText)
	}
	assertInboxCount(0)

	// === 2. Empty required text field is refused immediately with field key and reason ===
	emptyText := ""
	missingReqDraft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: mainHost, TypeID: reqTypeID, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Missing Summary", Slug: "missing-summary", Body: []byte(`[]`),
		Values: []storage.FieldValue{{ID: uuid.New(), FieldID: summaryFieldID, Kind: "text", State: "scalar", Text: &emptyText}},
	})
	must(err)
	errText = mcpCall("publish", map[string]any{
		"content_id": missingReqDraft.ContentID.String(), "if_match": `"1"`,
		"revision": 1, "path": "/missing-summary", "visibility": "public",
	}, true)
	if !strings.Contains(errText, "summary: ") {
		t.Fatalf("empty required field refusal missing field 'summary': %s", errText)
	}
	assertInboxCount(0)

	// === 3. Already-taken path is refused immediately with field 'path' and reason ===
	goodSummary := "Ready report summary"
	readyDraft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: mainHost, TypeID: reqTypeID, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Ready Report", Slug: "ready-report", Body: []byte(`[]`),
		Values: []storage.FieldValue{{ID: uuid.New(), FieldID: summaryFieldID, Kind: "text", State: "scalar", Text: &goodSummary}},
	})
	must(err)
	errText = mcpCall("publish", map[string]any{
		"content_id": readyDraft.ContentID.String(), "if_match": `"1"`,
		"revision": 1, "path": "/taken", "visibility": "public",
	}, true)
	if errText != "path: another page uses /taken" {
		t.Fatalf("taken path refusal missing field/reason: %s", errText)
	}
	assertInboxCount(0)

	// === 4. Reserved path is refused immediately with field 'path' ===
	errText = mcpCall("publish", map[string]any{
		"content_id": readyDraft.ContentID.String(), "if_match": `"1"`,
		"revision": 1, "path": "/admin", "visibility": "public",
	}, true)
	if errText != "path: "+storage.ReservedPathMessage {
		t.Fatalf("reserved path refusal missing field 'path': %s", errText)
	}
	assertInboxCount(0)

	// === 5. Once canonical target is published, request is accepted; if target goes offline before human approves, approval re-validates and fails ===
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: offlineTarget.ContentID, ActorID: adminID, ExpectedVersion: offlineTarget.Version},
		HostID:            mainHost, Revision: offlineTarget.Revision, Path: "/canonical-target", Visibility: "public",
	})
	must(err)
	okText := mcpCall("publish", map[string]any{
		"content_id": canonDraft.ContentID.String(), "if_match": `"1"`,
		"revision": 1, "path": "/has-offline-canonical", "visibility": "public",
	}, false)
	var queued struct {
		Status    string    `json:"status"`
		RequestID uuid.UUID `json:"request_id"`
	}
	must(json.Unmarshal([]byte(okText), &queued))
	if queued.Status != "pending" || queued.RequestID == uuid.Nil {
		t.Fatalf("valid publish request response = %s", okText)
	}
	assertInboxCount(1)
	waiting, err := store.ContentStatus(ctx, site, canonDraft.ContentID)
	must(err)
	if waiting.Version != 1 || waiting.Generation != 0 || waiting.PublishedRevision != nil {
		t.Fatalf("the request changed the article: %+v", waiting)
	}
	if _, _, err := store.ResolvePublic(ctx, site, mainHost, "/has-offline-canonical"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("the request opened an address: %v", err)
	}

	// Take the canonical target offline before the human approves.
	targetStatus, err := store.ContentStatus(ctx, site, offlineTarget.ContentID)
	must(err)
	must(store.Unpublish(ctx, storage.PublicationChange{
		SiteID: site, ContentID: offlineTarget.ContentID, ActorID: adminID, ExpectedVersion: targetStatus.Version,
	}))
	approveRec := desk(http.MethodPost, "/api/v1/agents/requests/"+queued.RequestID.String()+"/approve", adminSess.Token, "", map[string]any{}, 200)
	var approved struct {
		Status  string `json:"status"`
		Outcome string `json:"outcome"`
	}
	must(json.Unmarshal(approveRec.Body.Bytes(), &approved))
	if approved.Status != "failed" || !strings.Contains(approved.Outcome, "canonical target must be a published public page") {
		t.Fatalf("human approval did not re-validate offline canonical: %+v", approved)
	}

	// === 6. A private publication needs no published canonical target, as in the desk ===
	mcpCall("publish", map[string]any{
		"content_id": canonDraft.ContentID.String(), "if_match": `"1"`,
		"revision": 1, "path": "/has-offline-canonical", "visibility": "private",
	}, false)
	assertInboxCount(1)

	// === 7. An address of another garden, an open review and a stale etag ===
	north, err := store.CreateGarden(ctx, storage.CreateGardenInput{
		SiteID: site, ActorID: adminID, Key: "north", Name: "North", Address: "north", AllTypes: true,
	})
	must(err)
	ready := map[string]any{
		"content_id": readyDraft.ContentID.String(), "if_match": `"1"`,
		"revision": 1, "path": "/north/report", "visibility": "public",
	}
	if errText = mcpCall("publish", ready, true); !strings.HasPrefix(errText, "path: ") || !strings.Contains(errText, "belongs to garden") {
		t.Fatalf("address of another garden: %s", errText)
	}
	ready["path"], ready["if_match"] = "/ready-report", `"2"`
	if errText = mcpCall("publish", ready, true); !strings.Contains(errText, "etag") {
		t.Fatalf("stale etag: %s", errText)
	}
	reviewed, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: mainHost, TypeID: installed.PageTypeID, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "In Review", Slug: "in-review", Body: []byte(`[]`),
	})
	must(err)
	reviewerID, err := identity.CreateUser(ctx, site, "bug44-reviewer", adminPwd, access.Admin, "", false)
	must(err)
	_, err = store.SubmitEditorialReview(ctx, storage.EditorialReviewRequest{
		SiteID: site, ContentID: reviewed.ContentID, Revision: 1, ActorID: adminID, ReviewerID: reviewerID, ExpectedVersion: 1,
	})
	must(err)
	reviewedStatus, err := store.ContentStatus(ctx, site, reviewed.ContentID)
	must(err)
	errText = mcpCall("publish", map[string]any{
		"content_id": reviewed.ContentID.String(), "if_match": fmt.Sprintf(`"%d"`, reviewedStatus.Version),
		"revision": 1, "path": "/in-review", "visibility": "public",
	}, true)
	if !strings.Contains(errText, "review") {
		t.Fatalf("open review: %s", errText)
	}

	// === 8. A schedule is checked by the rules of a schedule ===
	due := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	plan := func(id uuid.UUID, path string) map[string]any {
		return map[string]any{"content_id": id.String(), "if_match": `"1"`, "revision": 1, "path": path,
			"visibility": "public", "due_at": due, "expected_generation": 0}
	}
	if errText = mcpCall("schedule", plan(missingReqDraft.ContentID, "/missing-summary"), true); !strings.Contains(errText, "summary: ") {
		t.Fatalf("schedule without a required text: %s", errText)
	}
	if errText = mcpCall("schedule", plan(readyDraft.ContentID, "/admin"), true); !strings.HasPrefix(errText, "path: ") {
		t.Fatalf("schedule at a reserved path: %s", errText)
	}
	if errText = mcpCall("schedule", plan(readyDraft.ContentID, "/north/report"), true); errText != "path: path /north/report belongs to garden /north" {
		t.Fatalf("schedule at an address of another garden: %s", errText)
	}
	assertInboxCount(1)
	// The canonical target may go live before the due time.
	mcpCall("schedule", plan(canonDraft.ContentID, "/has-offline-canonical"), false)
	if _, err := store.PublicationSchedule(ctx, site, canonDraft.ContentID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("the request made a schedule: %v", err)
	}

	// === 9. A page of another garden is scheduled and published in its garden ===
	northPage, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: north.GardenID, TypeID: installed.PageTypeID, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "North Page", Slug: "news", Body: []byte(`[]`),
	})
	must(err)
	must(json.Unmarshal([]byte(mcpCall("schedule", plan(northPage.ContentID, "/news"), false)), &queued))
	approveRec = desk(http.MethodPost, "/api/v1/agents/requests/"+queued.RequestID.String()+"/approve", adminSess.Token, "", map[string]any{}, 200)
	must(json.Unmarshal(approveRec.Body.Bytes(), &approved))
	planned, err := store.PublicationSchedule(ctx, site, northPage.ContentID)
	must(err)
	if approved.Status != "approved" || planned.HostID != north.GardenID {
		t.Fatalf("schedule in another garden: %+v host=%s", approved, planned.HostID)
	}

	// === 9a. Taking offline, trashing and canceling are tried as well ===
	inbox := func() int {
		t.Helper()
		items, _, err := store.ListAgentRequests(ctx, adminAuth, "pending", uuid.Nil, 50)
		must(err)
		return len(items)
	}
	before := inbox()
	if errText = mcpCall("unpublish", map[string]any{"content_id": readyDraft.ContentID.String(), "if_match": `"1"`}, true); errText != "this article is not published" {
		t.Fatalf("unpublish without a publication: %s", errText)
	}
	if errText = mcpCall("unpublish", map[string]any{"content_id": takenPage.ContentID.String(), "if_match": `"1"`}, true); !strings.Contains(errText, "etag") {
		t.Fatalf("unpublish with a stale etag: %s", errText)
	}
	if errText = mcpCall("trashArticle", map[string]any{"content_id": takenPage.ContentID.String(), "if_match": `"1"`}, true); !strings.Contains(errText, "etag") {
		t.Fatalf("trash with a stale etag: %s", errText)
	}
	if errText = mcpCall("cancelSchedule", map[string]any{"content_id": readyDraft.ContentID.String(), "expected_generation": 1}, true); errText != "this article has no waiting schedule" {
		t.Fatalf("cancel without a schedule: %s", errText)
	}
	if errText = mcpCall("cancelSchedule", map[string]any{"content_id": northPage.ContentID.String(), "expected_generation": planned.Generation + 1}, true); !strings.Contains(errText, "generation") {
		t.Fatalf("cancel with a stale generation: %s", errText)
	}
	if after := inbox(); after != before {
		t.Fatalf("refused requests wait in the inbox: %d, before %d", after, before)
	}
	taken, err := store.ContentStatus(ctx, site, takenPage.ContentID)
	must(err)
	tag := fmt.Sprintf(`"%d"`, taken.Version)
	for _, op := range []string{"unpublish", "trashArticle"} {
		var asked struct {
			RequestID uuid.UUID `json:"request_id"`
		}
		must(json.Unmarshal([]byte(mcpCall(op, map[string]any{"content_id": takenPage.ContentID.String(), "if_match": tag}, false)), &asked))
		must(store.DecideAgentRequest(ctx, adminAuth, asked.RequestID, "rejected", ""))
	}
	mcpCall("cancelSchedule", map[string]any{"content_id": northPage.ContentID.String(), "expected_generation": planned.Generation}, false)
	unchanged, err := store.ContentStatus(ctx, site, takenPage.ContentID)
	must(err)
	stillPlanned, err := store.PublicationSchedule(ctx, site, northPage.ContentID)
	must(err)
	if unchanged.Version != taken.Version || unchanged.Generation != taken.Generation || unchanged.Trashed || unchanged.PublishedRevision == nil ||
		stillPlanned.State != "pending" || stillPlanned.Generation != planned.Generation {
		t.Fatalf("a request changed the article or the schedule: %+v %+v", unchanged, stillPlanned)
	}

	// === 9b. A change of a type names the field that stands in the way ===
	extra := map[string]any{"id": uuid.NewString(), "key": "author_note", "kind": "text", "required": true}
	summary := map[string]any{"id": summaryFieldID.String(), "key": "summary", "kind": "text", "required": true}
	change := func(version int, fields ...any) map[string]any {
		return map[string]any{"type_id": reqTypeID.String(), "expected_version": version,
			"definition": map[string]any{"site_id": site.String(), "type_id": reqTypeID.String(), "namespace": "bug44", "key": "report", "label": "Report", "fields": fields}}
	}
	before = inbox()
	if errText = mcpCall("update_content_type_schema", change(1, summary, extra), true); !strings.Contains(errText, "author_note") {
		t.Fatalf("new required field: %s", errText)
	}
	if errText = mcpCall("update_content_type_schema", change(1), true); !strings.Contains(errText, "summary") {
		t.Fatalf("removed field: %s", errText)
	}
	if errText = mcpCall("update_content_type_schema", change(7, summary), true); !strings.Contains(errText, "current version is 1") {
		t.Fatalf("stale type version: %s", errText)
	}
	if errText = mcpCall("create_content_type", map[string]any{"definition": map[string]any{"namespace": "bug44", "key": "report", "label": "Again", "fields": []any{}}}, true); !strings.Contains(errText, "namespace and key") {
		t.Fatalf("type that exists: %s", errText)
	}
	if after := inbox(); after != before {
		t.Fatalf("refused type changes wait in the inbox: %d, before %d", after, before)
	}
	extra["required"] = false
	mcpCall("update_content_type_schema", change(1, summary, extra), false)
	if status, err := store.TypeSchemaStatus(ctx, site, reqTypeID); err != nil || status.Version != 1 || status.Update != nil {
		t.Fatalf("the request changed the type: %+v %v", status, err)
	}

	// === 10. An address that is lost while a request waits is named at approval ===
	approve := func(id uuid.UUID) {
		t.Helper()
		approved.Status, approved.Outcome = "", ""
		rec := desk(http.MethodPost, "/api/v1/agents/requests/"+id.String()+"/approve", adminSess.Token, "", map[string]any{}, 200)
		must(json.Unmarshal(rec.Body.Bytes(), &approved))
	}
	page := func(slug string) storage.Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
			SiteID: site, GardenID: mainHost, TypeID: installed.PageTypeID, OwnerID: adminID, EditorID: adminID,
			Locale: "en", Title: "Page " + slug, Slug: slug, Body: []byte(`[]`),
		})
		must(err)
		return draft
	}
	must(json.Unmarshal([]byte(mcpCall("publish", map[string]any{
		"content_id": page("wanted").ContentID.String(), "if_match": `"1"`,
		"revision": 1, "path": "/wanted", "visibility": "public",
	}, false)), &queued))
	faster := page("faster")
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: faster.ContentID, ActorID: adminID, ExpectedVersion: faster.Version},
		HostID:            mainHost, Revision: faster.Revision, Path: "/wanted", Visibility: "public",
	})
	must(err)
	if approve(queued.RequestID); approved.Status != "failed" || approved.Outcome != "path: another page uses /wanted" {
		t.Fatalf("approval at a taken address: %+v", approved)
	}
	// A new main language puts the addresses of the other languages under a prefix.
	must(json.Unmarshal([]byte(mcpCall("schedule", plan(page("later").ContentID, "/later"), false)), &queued))
	reading, err := store.ReadingSettings(ctx, site, mainHost)
	must(err)
	reading.DefaultLocale, reading.Locales = "uk", []storage.HomepageLocale{{Locale: "uk"}, {Locale: "en"}}
	_, err = store.SetReadingSettings(ctx, site, mainHost, reading.Version, reading)
	must(err)
	if approve(queued.RequestID); approved.Status != "failed" || approved.Outcome != "path: a path in en must start with /en/" {
		t.Fatalf("approval of a schedule after the main language changed: %+v", approved)
	}
}
