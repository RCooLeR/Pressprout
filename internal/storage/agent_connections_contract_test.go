package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

func agentContractSession(t *testing.T, s *Store, name string, grant UserGrant, bootstrap bool) EditorialAuthority {
	t.Helper()
	ctx := t.Context()
	actor, err := s.CreateSiteUser(ctx, contractSite, name, "fixture-verifier", grant, bootstrap)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("agent-session " + name))
	if err := s.CreateUserSession(ctx, contractSite, actor, 1, digest, s.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	epoch, err := s.RuntimeEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return EditorialAuthority{Kind: EditorialSession, SiteID: contractSite, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
}

type agentFixture struct {
	config RemoteMCPConfig
	client string
}

func (f agentFixture) pending(t *testing.T, ctx context.Context, s *Store, scopes string) (RemoteMCPPending, [32]byte) {
	t.Helper()
	browser := sha256.Sum256([]byte(uuid.NewString()))
	p, err := s.CreateRemoteMCPPending(ctx, RemoteMCPPending{SiteID: contractSite, ID: uuid.New(), Generation: f.config.Generation, Configuration: f.config.Fingerprint,
		BrowserDigest: browser, ClientID: f.client, RedirectURI: "http://127.0.0.1:49152/callback", Resource: "https://desk.example/mcp", Challenge: strings.Repeat("A", 43), RequestedScopes: scopes})
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != "agent" {
		t.Fatalf("pending kind = %q", p.Kind)
	}
	return p, browser
}

func (f agentFixture) approve(ctx context.Context, s *Store, a EditorialAuthority, p RemoteMCPPending, browser [32]byte, scopes ...string) ([32]byte, error) {
	code := sha256.Sum256([]byte(uuid.NewString()))
	_, err := s.ApproveAgentConnection(ctx, AgentApproval{SiteID: contractSite, PendingID: p.ID, ActorID: a.ActorID, SessionDigest: a.SessionDigest, BrowserDigest: browser,
		Configuration: f.config.Fingerprint, Generation: f.config.Generation, CodeDigest: code, ClientName: "Contract agent", Scopes: scopes})
	return code, err
}

func (f agentFixture) exchange(ctx context.Context, s *Store, p RemoteMCPPending, code [32]byte) (RemoteMCPAuthority, [32]byte, error) {
	access, refresh := sha256.Sum256([]byte(uuid.NewString())), sha256.Sum256([]byte(uuid.NewString()))
	_, err := s.ExchangeAgentCode(ctx, AgentExchange{SiteID: contractSite, Generation: f.config.Generation, Configuration: f.config.Fingerprint, CodeDigest: code,
		AccessDigest: access, RefreshHash: refresh, ClientID: p.ClientID, RedirectURI: p.RedirectURI, Resource: p.Resource, Challenge: p.Challenge})
	return RemoteMCPAuthority{SiteID: contractSite, TokenDigest: access, Configuration: f.config.Fingerprint, Generation: f.config.Generation, Resource: p.Resource}, refresh, err
}

func (f agentFixture) refresh(ctx context.Context, s *Store, client string, old [32]byte, scopes ...string) (RemoteMCPAuthority, [32]byte, error) {
	access, next := sha256.Sum256([]byte(uuid.NewString())), sha256.Sum256([]byte(uuid.NewString()))
	_, err := s.RefreshAgentConnection(ctx, AgentRefresh{SiteID: contractSite, Generation: f.config.Generation, Configuration: f.config.Fingerprint, RefreshHash: old,
		NewRefreshHash: next, AccessDigest: access, ClientID: client, Resource: "https://desk.example/mcp", Scopes: scopes})
	return RemoteMCPAuthority{SiteID: contractSite, TokenDigest: access, Configuration: f.config.Fingerprint, Generation: f.config.Generation, Resource: "https://desk.example/mcp"}, next, err
}

// TestAgentConnectionContract covers who may connect, token exchange and
// rotation, per-call intersection with the live role, revocation on sign-out
// everywhere, the client host allowlist and the approval gate for publication.
func TestAgentConnectionContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin := agentContractSession(t, s, "agent-admin", UserGrant{Role: "admin"}, true)
	editor := agentContractSession(t, s, "agent-editor", UserGrant{Role: "editor"}, false)
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("agent contract configuration")))
	must(err)
	f := agentFixture{config: config, client: "contract-agent"}

	// Agent connections need the agents module.
	_, err = s.SetModule(ctx, builtinmodules.Agents, false)
	must(err)
	p, browser := f.pending(t, ctx, s, "content analytics settings")
	if _, err := f.approve(ctx, s, admin, p, browser, "content"); !errors.Is(err, ErrAgentsDisabled) {
		t.Fatalf("approval with agents off: %v", err)
	}
	if _, err := s.SetAgentSettings(ctx, editor, 0, AgentSettings{ConnectionLifetimeHours: DefaultAgentConnectionHours}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("editor changed agent settings: %v", err)
	}
	_, err = s.SetModule(ctx, builtinmodules.Agents, true)
	must(err)
	settings, err := s.SetAgentSettings(ctx, admin, 0, AgentSettings{ConnectionLifetimeHours: DefaultAgentConnectionHours})
	must(err)
	// The editor role lacks the agents capability; scopes outside the request or the role are refused.
	ep, eb := f.pending(t, ctx, s, "content")
	if _, err := f.approve(ctx, s, editor, ep, eb, "content"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("editor without agents connected: %v", err)
	}
	if _, err := f.approve(ctx, s, admin, p, browser, "media"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unrequested scope approved: %v", err)
	}
	code, err := f.approve(ctx, s, admin, p, browser, "content", "analytics")
	must(err)
	bad := p
	bad.Challenge = strings.Repeat("C", 43)
	if _, _, err := f.exchange(ctx, s, bad, code); err == nil {
		t.Fatal("exchange with another PKCE challenge succeeded")
	}
	token, refresh, err := f.exchange(ctx, s, p, code)
	must(err)
	if _, _, err := f.exchange(ctx, s, p, code); err == nil {
		t.Fatal("authorization code replay succeeded")
	}
	if _, err := s.ReadAgentSession(ctx, token); err == nil {
		t.Fatal("a replayed authorization code left its connection usable")
	}
	p, browser = f.pending(t, ctx, s, "content analytics settings")
	code, err = f.approve(ctx, s, admin, p, browser, "content", "analytics")
	must(err)
	token, refresh, err = f.exchange(ctx, s, p, code)
	must(err)
	session, err := s.ReadAgentSession(ctx, token)
	must(err)
	if !session.Operations.Has("getAnalyticsSummary") || !session.Operations.Has("createDraft") || session.Operations.Has("setGeneralSettings") || session.Operations.Has("listMedia") {
		t.Fatalf("operations do not follow role and scopes: %v", session.Operations.IDs())
	}
	if session.ClientName != "Contract agent" || session.DirectPublication {
		t.Fatalf("session = %+v", session)
	}

	// Publication waits for approval unless a user manager allows it.
	authority, err := s.LookupRemoteMCPOperation(ctx, token, "createDraft")
	must(err)
	must(s.CheckSiteOperation(ctx, authority, "createDraft"))

	// Rotation: the old access token stops, a reused refresh token revokes the connection.
	rotated, next, err := f.refresh(ctx, s, f.client, refresh)
	must(err)
	if _, err := s.ReadAgentSession(ctx, token); err == nil {
		t.Fatal("replaced access token still works")
	}
	if _, err := s.ReadAgentSession(ctx, rotated); err != nil {
		t.Fatalf("rotated access token refused: %v", err)
	}
	if _, _, err := f.refresh(ctx, s, "another-client", next); err == nil {
		t.Fatal("refresh for another client succeeded")
	}
	if _, _, err := f.refresh(ctx, s, f.client, next, "media"); err == nil {
		t.Fatal("refresh widened the scopes")
	}
	narrowed, latest, err := f.refresh(ctx, s, f.client, next, "analytics")
	must(err)
	session, err = s.ReadAgentSession(ctx, narrowed)
	must(err)
	if session.Operations.Has("createDraft") || !session.Operations.Has("getAnalyticsSummary") {
		t.Fatal("refresh did not narrow the connection")
	}
	if _, _, err := f.refresh(ctx, s, f.client, refresh); err == nil {
		t.Fatal("used refresh token accepted")
	}
	if _, err := s.ReadAgentSession(ctx, narrowed); err == nil {
		t.Fatal("refresh token reuse did not revoke the connection")
	}
	if _, _, err := f.refresh(ctx, s, f.client, latest); err == nil {
		t.Fatal("a revoked connection refreshed")
	}

	// Turning the agents module off ends live connections for good.
	p, browser = f.pending(t, ctx, s, "content publish")
	code, err = f.approve(ctx, s, admin, p, browser, "content", "publish")
	must(err)
	token, _, err = f.exchange(ctx, s, p, code)
	must(err)
	_, err = s.SetModule(ctx, builtinmodules.Agents, false)
	must(err)
	if _, err := s.ReadAgentSession(ctx, token); err == nil {
		t.Fatal("connection worked with agents off")
	}
	_, err = s.SetModule(ctx, builtinmodules.Agents, true)
	must(err)
	if _, err := s.ReadAgentSession(ctx, token); err == nil {
		t.Fatal("a connection ended by the switch came back")
	}
	p, browser = f.pending(t, ctx, s, "content publish")
	code, err = f.approve(ctx, s, admin, p, browser, "content", "publish")
	must(err)
	token, _, err = f.exchange(ctx, s, p, code)
	must(err)
	publish, err := s.LookupRemoteMCPOperation(ctx, token, "publish")
	must(err)
	if err := s.CheckSiteOperation(ctx, publish, "publish"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("agent publication ran without approval: %v", err)
	}
	connections, _, err := s.ListAgentConnections(ctx, admin, false, uuid.Nil, 50)
	must(err)
	var live uuid.UUID
	for _, item := range connections {
		if item.Status == "active" {
			live = item.ID
		}
	}
	if live == uuid.Nil {
		t.Fatal("no active connection listed")
	}
	if err := s.SetAgentDirectPublication(ctx, editor, live, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("editor allowed direct publication: %v", err)
	}
	must(s.SetAgentDirectPublication(ctx, admin, live, true))
	if err := s.CheckSiteOperation(ctx, publish, "publish"); err != nil {
		t.Fatalf("direct publication refused: %v", err)
	}

	// A client ID metadata document needs an allowed host.
	cimd := agentFixture{config: config, client: "https://agent.example.test/oauth/client.json"}
	p, browser = cimd.pending(t, ctx, s, "content")
	if _, err := cimd.approve(ctx, s, admin, p, browser, "content"); !errors.Is(err, ErrAgentClient) {
		t.Fatalf("unlisted metadata host connected: %v", err)
	}
	settings, err = s.SetAgentSettings(ctx, admin, settings.Version, AgentSettings{ClientDomains: []string{"agent.example.test"}, ConnectionLifetimeHours: DefaultAgentConnectionHours})
	must(err)
	if _, err := s.SetAgentSettings(ctx, admin, settings.Version, AgentSettings{ClientDomains: []string{"127.0.0.1"}, ConnectionLifetimeHours: DefaultAgentConnectionHours}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an IP address was accepted as an agent host: %v", err)
	}
	code, err = cimd.approve(ctx, s, admin, p, browser, "content")
	must(err)
	cimdToken, _, err := cimd.exchange(ctx, s, p, code)
	must(err)
	_, err = s.SetAgentSettings(ctx, admin, settings.Version, AgentSettings{ConnectionLifetimeHours: DefaultAgentConnectionHours})
	must(err)
	if _, err := s.ReadAgentSession(ctx, cimdToken); err == nil {
		t.Fatal("connection survived removal of its host")
	}

	// A desk sign-out ends only that browser session; signing out everywhere
	// ends every connection of the user.
	other := sha256.Sum256([]byte("agent-session agent-admin elsewhere"))
	must(s.CreateUserSession(ctx, contractSite, admin.ActorID, 1, other, s.now().Add(time.Hour)))
	must(s.RevokeUserSession(ctx, contractSite, other))
	if _, err := s.ReadAgentSession(ctx, token); err != nil {
		t.Fatalf("a desk sign-out ended the connection: %v", err)
	}
	_, err = s.RevokeOtherUserSessions(ctx, contractSite, admin.ActorID, admin.SessionDigest)
	must(err)
	if _, err := s.ReadAgentSession(ctx, token); err == nil {
		t.Fatal("connection survived signing out everywhere")
	}

	// A role change applies at once: a custom role losing a capability ends the connection.
	_, err = s.SetSiteRole(ctx, contractSite, "custom:agent-writer", "Agent writer", []string{"content", "agents"}, 0)
	must(err)
	writer := agentContractSession(t, s, "agent-writer", UserGrant{Role: "custom:agent-writer"}, false)
	manager := agentContractSession(t, s, "agent-manager", UserGrant{Role: "admin"}, false)
	p, browser = f.pending(t, ctx, s, "content analytics")
	if _, err := f.approve(ctx, s, writer, p, browser, "content", "analytics"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a scope beyond the role was approved: %v", err)
	}
	code, err = f.approve(ctx, s, writer, p, browser, "content")
	must(err)
	token, _, err = f.exchange(ctx, s, p, code)
	must(err)
	if _, err := s.ReadAgentSession(ctx, token); err != nil {
		t.Fatalf("custom role connection refused: %v", err)
	}
	_, err = s.SetSiteRole(ctx, contractSite, "custom:agent-writer", "Agent writer", []string{"content"}, 1)
	must(err)
	if _, err := s.ReadAgentSession(ctx, token); err == nil {
		t.Fatal("connection survived the loss of the agents capability")
	}
	if _, _, err := s.ListAgentConnections(ctx, manager, true, uuid.Nil, 50); err != nil {
		t.Fatalf("user manager list refused: %v", err)
	}
}

// TestAgentRequestContract covers the approval inbox: an agent's publication
// becomes a request that only a person holding publish may decide.
func TestAgentRequestContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin := agentContractSession(t, s, "request-admin", UserGrant{Role: "admin"}, true)
	editor := agentContractSession(t, s, "request-editor", UserGrant{Role: "editor"}, false)
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("agent request configuration")))
	must(err)
	_, err = s.SetAgentSettings(ctx, admin, 0, AgentSettings{ConnectionLifetimeHours: DefaultAgentConnectionHours})
	must(err)
	typ := uuid.New()
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: typ, Namespace: "agents", Key: "request", Label: "Agent request"}))
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: typ, OwnerID: admin.ActorID, EditorID: admin.ActorID, Locale: "en", Title: "Requested article", Body: []byte("[]")})
	must(err)
	f := agentFixture{config: config, client: "request-agent"}
	p, browser := f.pending(t, ctx, s, "content publish")
	code, err := f.approve(ctx, s, admin, p, browser, "content", "publish")
	must(err)
	token, _, err := f.exchange(ctx, s, p, code)
	must(err)
	arguments := []byte(`{"content_id":"` + draft.ContentID.String() + `","if_match":"\"1\"","revision":1,"path":"/requested","visibility":"public"}`)
	if _, err := s.CreateAgentRequest(ctx, token, "createDraft", draft.ContentID, arguments); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a non-publication request was queued: %v", err)
	}
	stale := []byte(`{"content_id":"` + draft.ContentID.String() + `","if_match":"\"1\"","revision":2,"path":"/requested","visibility":"public"}`)
	if _, err := s.CreateAgentRequest(ctx, token, "publish", draft.ContentID, stale); !errors.Is(err, ErrAgentDraftChanged) {
		t.Fatalf("a request for another revision than the draft was queued: %v", err)
	}
	request, err := s.CreateAgentRequest(ctx, token, "publish", draft.ContentID, arguments)
	must(err)
	if request.Status != "pending" || request.Locale != "en" {
		t.Fatalf("request = %+v", request)
	}
	if read, err := s.AgentRequestForConnection(ctx, token, request.ID); err != nil || read.Status != "pending" {
		t.Fatalf("agent cannot read its request: %+v %v", read, err)
	}
	if _, err := s.ReadAgentRequestDecision(ctx, editor, request.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("an editor without publish may decide: %v", err)
	}
	items, _, err := s.ListAgentRequests(ctx, admin, "pending", uuid.Nil, 50)
	must(err)
	if len(items) != 1 || !items[0].CanDecide || items[0].Title != "Requested article" || items[0].Account != "request-admin" {
		t.Fatalf("inbox = %+v", items)
	}
	must(s.DecideAgentRequest(ctx, admin, request.ID, "rejected", "not today"))
	if err := s.DecideAgentRequest(ctx, admin, request.ID, "approved", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("a decided request was decided again: %v", err)
	}
	read, err := s.AgentRequestForConnection(ctx, token, request.ID)
	must(err)
	if read.Status != "rejected" || read.Outcome != "not today" || read.DecidedBy != "request-admin" {
		t.Fatalf("decision = %+v", read)
	}
	claimed, err := s.CreateAgentRequest(ctx, token, "publish", draft.ContentID, arguments)
	must(err)
	must(s.DecideAgentRequest(ctx, admin, claimed.ID, "approved", ""))
	inFlight, err := s.AgentRequestForConnection(ctx, token, claimed.ID)
	must(err)
	if err := s.DecideAgentRequest(ctx, admin, claimed.ID, "approved", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("unconfirmed publication could run twice: %v", err)
	}
	if inFlight.Status != "unconfirmed" || inFlight.Outcome != PublicationUnconfirmed {
		t.Fatalf("missing outcome reported as %q", inFlight.Status)
	}
	must(s.FinishAgentRequest(ctx, admin, claimed.ID, true, ""))
	if err := s.FinishAgentRequest(ctx, admin, claimed.ID, false, "late"); !errors.Is(err, ErrConflict) {
		t.Fatalf("receipt could be overwritten: %v", err)
	}
	finished, err := s.AgentRequestForConnection(ctx, token, claimed.ID)
	must(err)
	if finished.Status != "approved" || finished.Outcome == "" {
		t.Fatalf("missing confirmation: %q", finished.Status)
	}
	// Revoking the connection expires what it left waiting.
	waiting, err := s.CreateAgentRequest(ctx, token, "publish", draft.ContentID, arguments)
	must(err)
	for i := 1; i < DefaultLimitsSettings().AgentInboxPerConnection; i++ {
		_, err = s.CreateAgentRequest(ctx, token, "publish", draft.ContentID, arguments)
		must(err)
	}
	if _, err := s.CreateAgentRequest(ctx, token, "publish", draft.ContentID, arguments); !errors.Is(err, ErrAgentInboxFull) {
		t.Fatalf("full inbox: %v", err)
	}
	connections, _, err := s.ListAgentConnections(ctx, admin, false, uuid.Nil, 10)
	must(err)
	must(s.RevokeAgentConnection(ctx, admin, connections[0].ID))
	if _, err := s.ReadAgentRequestDecision(ctx, admin, waiting.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("a revoked connection's request stayed approvable: %v", err)
	}
	all, _, err := s.ListAgentRequests(ctx, admin, "", uuid.Nil, agentRequestConnectionLimit+2)
	must(err)
	for _, item := range all {
		if item.ID == waiting.ID && (item.Status != "expired" || item.Outcome != "connection_revoked") {
			t.Fatalf("revoked request = %+v", item)
		}
	}
}

// TestAgentRoleManagementBound keeps an agent acting for an administrator
// within its scopes when it manages roles: it can never hand out more, nor
// the agents capability.
func TestAgentRoleManagementBound(t *testing.T) {
	admin := (UserGrant{Role: "admin"}).Access()
	if !manages(admin, "custom:x", capPublish|capAgents) || !manages(admin, "admin", allCapabilities) {
		t.Fatal("an administrator lost role management")
	}
	agent := (UserGrant{Role: "admin"}).Access().narrowCapabilities(capUsers)
	if manages(agent, "custom:x", capPublish) || manages(agent, "admin", 0) || manages(agent, "custom:x", capAgents) {
		t.Fatal("an administrator's agent escaped its scopes")
	}
	wider := (UserGrant{Role: "admin"}).Access().narrowCapabilities(capUsers | capPublish)
	if !manages(wider, "custom:x", capPublish) || manages(wider, "custom:x", capPublish|capAgents) {
		t.Fatal("scope bound applied wrongly")
	}
}

// TestPersonalKeyMCPSessionContract checks the static-header path: keys that
// live longer than thirty days are refused over MCP.
func TestPersonalKeyMCPSessionContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	admin := agentContractSession(t, s, "key-mcp-admin", UserGrant{Role: "admin"}, true)
	epoch, err := s.RuntimeEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	authority := func(issued IssuedPersonalKey) EditorialAuthority {
		id, digest, err := ParsePersonalKeyCredential(issued.Credential)
		if err != nil {
			t.Fatal(err)
		}
		return EditorialAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: admin.ActorID, KeyID: id, KeyDigest: digest, KeyVersion: issued.Key.Version, ExpectedEpoch: epoch, Operation: PersonalKeyArticle}
	}
	short, err := s.CreatePersonalKey(ctx, admin, "Static agent", PersonalKeyPolicy{Capabilities: []string{"content", "publish"}, ExpiresAt: s.now().Add(29 * 24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.ReadPersonalKeyMCPSession(ctx, authority(short))
	if err != nil || !session.Operations.Has("createDraft") || session.Account != "key-mcp-admin" {
		t.Fatalf("short key session = %+v %v", session, err)
	}
	long, err := s.CreatePersonalKey(ctx, admin, "Long agent", PersonalKeyPolicy{Capabilities: []string{"content"}, ExpiresAt: s.now().Add(31 * 24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadPersonalKeyMCPSession(ctx, authority(long)); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatalf("a key longer than 30 days was accepted over MCP: %v", err)
	}
	if _, err := s.CreatePersonalKey(ctx, admin, "Agent key", PersonalKeyPolicy{Capabilities: []string{"agents"}, ExpiresAt: s.now().Add(time.Hour)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a key held the agents capability: %v", err)
	}
}

// TestAgentConnectionLifetimeContract covers the per-site lifetime: one hour
// to 30 days, eight by default. Approval applies it, a shorter setting
// shortens live connections and holds at every call, and a downgrade to
// schema 337 waits until live connections fit the eight hours older binaries
// assume.
func TestAgentConnectionLifetimeContract(t *testing.T) {
	ctx, s, engine, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	clock := time.Now().UTC().Truncate(time.Second)
	s.now = func() time.Time { return clock }
	admin := agentContractSession(t, s, "lifetime-admin", UserGrant{Role: "admin"}, true)
	signIn := func() {
		t.Helper()
		admin.SessionDigest = sha256.Sum256([]byte(uuid.NewString()))
		must(s.CreateUserSession(ctx, contractSite, admin.ActorID, 1, admin.SessionDigest, clock.Add(time.Hour)))
	}
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("agent lifetime configuration")))
	must(err)
	f := agentFixture{config: config, client: "lifetime-agent"}
	settings, err := s.AgentSettings(ctx, contractSite)
	must(err)
	if settings.ConnectionLifetimeHours != DefaultAgentConnectionHours {
		t.Fatalf("default lifetime = %d hours", settings.ConnectionLifetimeHours)
	}
	for _, hours := range []int{0, -1, MaxAgentConnectionHours + 1} {
		if _, err := s.SetAgentSettings(ctx, admin, 0, AgentSettings{ConnectionLifetimeHours: hours}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("lifetime of %d hours: %v", hours, err)
		}
	}
	settings, err = s.SetAgentSettings(ctx, admin, 0, AgentSettings{ConnectionLifetimeHours: MaxAgentConnectionHours})
	must(err)
	connect := func() (uuid.UUID, [32]byte) {
		t.Helper()
		before := map[uuid.UUID]bool{}
		listed, _, err := s.ListAgentConnections(ctx, admin, false, uuid.Nil, 50)
		must(err)
		for _, item := range listed {
			before[item.ID] = true
		}
		p, browser := f.pending(t, ctx, s, "content")
		code, err := f.approve(ctx, s, admin, p, browser, "content")
		must(err)
		_, refresh, err := f.exchange(ctx, s, p, code)
		must(err)
		listed, _, err = s.ListAgentConnections(ctx, admin, false, uuid.Nil, 50)
		must(err)
		for _, item := range listed {
			if !before[item.ID] {
				return item.ID, refresh
			}
		}
		t.Fatal("the new connection is not listed")
		return uuid.Nil, refresh
	}
	lifetime := func(id uuid.UUID) (time.Duration, string) {
		t.Helper()
		listed, _, err := s.ListAgentConnections(ctx, admin, false, uuid.Nil, 50)
		must(err)
		for _, item := range listed {
			if item.ID == id {
				return item.ExpiresAt.Sub(item.ApprovedAt), item.Status
			}
		}
		t.Fatalf("connection %s is not listed", id)
		return 0, ""
	}
	monthID, refresh := connect()
	if got, _ := lifetime(monthID); got != time.Duration(MaxAgentConnectionHours)*time.Hour {
		t.Fatalf("a max-lifetime connection lives %s", got)
	}

	// Two hours later the connection still refreshes; then the lifetime drops
	// to one hour, which it has already passed.
	clock = clock.Add(2 * time.Hour)
	month, _, err := f.refresh(ctx, s, f.client, refresh)
	must(err)
	_, err = s.ReadAgentSession(ctx, month)
	must(err)
	signIn()
	settings, err = s.SetAgentSettings(ctx, admin, settings.Version, AgentSettings{ConnectionLifetimeHours: 1})
	must(err)
	if got, status := lifetime(monthID); got != time.Hour || status != "expired" {
		t.Fatalf("after shortening, the connection lives %s and is %s", got, status)
	}
	if _, err := s.ReadAgentSession(ctx, month); err == nil {
		t.Fatal("a connection outlived a shorter lifetime")
	}

	// A connection whose stored end missed the shorter setting still stops at it.
	hourID, refresh := connect()
	if got, _ := lifetime(hourID); got != time.Hour {
		t.Fatalf("a one-hour connection lives %s", got)
	}
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE agent_connections SET expires_at=? WHERE site_id=? AND connection_id=?"), clock.Add(720*time.Hour), s.id(contractSite), s.id(hourID))
	must(err)
	clock = clock.Add(50 * time.Minute)
	hour, _, err := f.refresh(ctx, s, f.client, refresh)
	must(err)
	_, err = s.ReadAgentSession(ctx, hour)
	must(err)
	clock = clock.Add(11 * time.Minute)
	if _, err := s.ReadAgentSession(ctx, hour); err == nil {
		t.Fatal("a connection outlived the lifetime set before its approval")
	}

	// A longer lifetime applies to new connections.
	signIn()
	settings, err = s.SetAgentSettings(ctx, admin, settings.Version, AgentSettings{ConnectionLifetimeHours: 48})
	must(err)
	twoDaysID, _ := connect()
	if got, _ := lifetime(twoDaysID); got != 48*time.Hour {
		t.Fatalf("a two-day connection lives %s", got)
	}

	// Schema 337 knows only eight hours.
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	run := func(version uint, read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(version)
		must(err)
		script, err := io.ReadAll(body)
		body.Close()
		must(err)
		if engine != PostgreSQL && strings.HasPrefix(string(script), "-- require") {
			return (mysqlMigrationDriver{db: s.db, ctx: ctx}).Run(strings.NewReader(string(script)))
		}
		_, err = s.db.ExecContext(ctx, string(script))
		return err
	}
	if err := run(338, source.ReadDown); err == nil || !strings.Contains(err.Error(), "eight hours") {
		t.Fatalf("downgraded while a two-day connection was live: %v", err)
	}
	_, err = s.SetAgentSettings(ctx, admin, settings.Version, AgentSettings{ConnectionLifetimeHours: DefaultAgentConnectionHours})
	must(err)
	if got, _ := lifetime(twoDaysID); got != 8*time.Hour {
		t.Fatalf("eight hours left a connection of %s", got)
	}
	must(run(338, source.ReadDown))
	must(run(338, source.ReadUp))
	settings, err = s.AgentSettings(ctx, contractSite)
	must(err)
	if settings.ConnectionLifetimeHours != DefaultAgentConnectionHours {
		t.Fatalf("after the upgrade the lifetime is %d hours", settings.ConnectionLifetimeHours)
	}
}

// TestAgentMigrationsContract unwinds the current schema through 321 and back. A
// downgrade refuses while agent data or an agents role remains.
func TestAgentMigrationsContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	run := func(version uint, read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(version)
		if err != nil {
			t.Fatal(err)
		}
		defer body.Close()
		statement, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		if engine != PostgreSQL && strings.HasPrefix(string(statement), "-- require") {
			return (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
		}
		_, err = store.db.ExecContext(ctx, string(statement))
		return err
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin := agentContractSession(t, store, "migration-admin", UserGrant{Role: "admin"}, true)
	_, err = store.SetSiteRole(ctx, contractSite, "custom:migration-agents", "Agents", []string{"content", "agents"}, 0)
	must(err)
	_, err = store.SetAgentSettings(ctx, admin, 0, AgentSettings{ClientDomains: []string{"agent.example.test"}, ConnectionLifetimeHours: DefaultAgentConnectionHours})
	must(err)
	_, err = store.SetModule(ctx, builtinmodules.Agents, false)
	must(err)
	_, err = store.SetModule(ctx, builtinmodules.Consent, false)
	must(err)
	for version := uint(coreSchemaVersion); version >= 327; version-- {
		must(run(version, source.ReadDown))
	}
	if err := run(326, source.ReadDown); err == nil {
		t.Fatal("agent settings were dropped while retained")
	}
	_, err = store.db.ExecContext(ctx, "DELETE FROM agent_settings")
	must(err)
	for version := uint(326); version >= 322; version-- {
		must(run(version, source.ReadDown))
	}
	if err := run(321, source.ReadDown); err == nil {
		t.Fatal("downgraded below schema 321 while a role holds agents")
	}
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE site_roles SET capabilities=1 WHERE site_id=? AND role_id=?"), store.id(contractSite), "custom:migration-agents")
	must(err)
	must(run(321, source.ReadDown))
	for version := uint(321); version <= uint(coreSchemaVersion); version++ {
		must(run(version, source.ReadUp))
	}
	_, err = store.SetSiteRole(ctx, contractSite, "custom:migration-agents", "Agents", []string{"content", "agents"}, 1)
	must(err)
}
