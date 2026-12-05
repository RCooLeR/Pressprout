package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"github.com/google/uuid"
	"strings"
	"testing"
	"time"
)

func analyticsOperationSession(t *testing.T, s *Store, site uuid.UUID, name string, grant UserGrant, bootstrap bool) EditorialAuthority {
	t.Helper()
	ctx := t.Context()
	actor, err := s.CreateSiteUser(ctx, site, name, "fixture-verifier", grant, bootstrap)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(name + site.String()))
	if err := s.CreateUserSession(ctx, site, actor, 1, digest, s.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	epoch, err := s.RuntimeEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return EditorialAuthority{Kind: EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest, ExpectedEpoch: epoch}
}

type analyticsOAuthFixture struct {
	id        uuid.UUID
	authority RemoteMCPAuthority
	access    [32]byte
	pending   RemoteMCPPending
	tokens    AgentTokens
}

// agentRole is a custom role holding a built-in role's capabilities and the
// agents capability, for users who connect agents.
func agentRole(t *testing.T, s *Store, site uuid.UUID, base string) string {
	t.Helper()
	id := "custom:agent-" + base
	if _, err := s.SetSiteRole(t.Context(), site, id, "Agent "+base, append(BuiltInRoleCapabilities(base), "agents"), 0); err != nil && !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	return id
}

// agentOperator is a desk session of a site administrator who turns agent
// connections on and decides direct publication.
func agentOperator(t *testing.T, ctx context.Context, s *Store, site uuid.UUID) EditorialAuthority {
	t.Helper()
	credential, err := s.SiteUserCredential(ctx, site, "agent-operator")
	if err != nil {
		return analyticsOperationSession(t, s, site, "agent-operator", UserGrant{Role: "admin"}, false)
	}
	digest := sha256.Sum256([]byte(uuid.NewString()))
	if err := s.CreateUserSession(ctx, site, credential.UserID, credential.Version, digest, s.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	epoch, err := s.RuntimeEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return EditorialAuthority{Kind: EditorialSession, SiteID: site, ActorID: credential.UserID, SessionDigest: digest, ExpectedEpoch: epoch}
}

// enableAgentConnections turns the site switch on once.
func enableAgentConnections(t *testing.T, ctx context.Context, s *Store, operator EditorialAuthority) {
	t.Helper()
	current, err := s.AgentSettings(ctx, operator.SiteID)
	if err != nil {
		t.Fatal(err)
	}
	if current.ConnectionsEnabled {
		return
	}
	if _, err := s.SetAgentSettings(ctx, operator, current.Version, AgentSettings{ConnectionsEnabled: true}); err != nil {
		t.Fatal(err)
	}
}

// approveAnalyticsAgent approves and exchanges one agent connection for the
// given scopes. It returns the connection without checking what it may do.
func approveAnalyticsAgent(t *testing.T, ctx context.Context, s *Store, session EditorialAuthority, config RemoteMCPConfig, scopes []string) (analyticsOAuthFixture, error) {
	t.Helper()
	enableAgentConnections(t, ctx, s, agentOperator(t, ctx, s, session.SiteID))
	browser := sha256.Sum256([]byte(uuid.NewString()))
	p, err := s.CreateRemoteMCPPending(ctx, RemoteMCPPending{SiteID: session.SiteID, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser, ClientID: "analytics-client", RedirectURI: "https://client.example/callback", Resource: "https://desk.example/mcp", Challenge: strings.Repeat("A", 43), RequestedScopes: strings.Join(AgentScopeNames(), " ")})
	if err != nil {
		t.Fatal(err)
	}
	code := sha256.Sum256([]byte(uuid.NewString()))
	id, err := s.ApproveAgentConnection(ctx, AgentApproval{SiteID: session.SiteID, PendingID: p.ID, ActorID: session.ActorID, SessionDigest: session.SessionDigest, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: code, ClientName: "Analytics client", Scopes: scopes})
	if err != nil {
		return analyticsOAuthFixture{}, err
	}
	access, refresh := sha256.Sum256([]byte(uuid.NewString())), sha256.Sum256([]byte(uuid.NewString()))
	exchange := AgentExchange{SiteID: session.SiteID, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: code, AccessDigest: access, RefreshHash: refresh, ClientID: p.ClientID, RedirectURI: p.RedirectURI, Resource: p.Resource, Challenge: p.Challenge}
	tokens, err := s.ExchangeAgentCode(ctx, exchange)
	if err != nil {
		t.Fatal(err)
	}
	if tokens.ConnectionID != id {
		t.Fatal("exchange returned another connection")
	}
	// A replayed code would revoke this connection; TestAgentConnectionContract covers it.
	return analyticsOAuthFixture{id, RemoteMCPAuthority{SiteID: session.SiteID, TokenDigest: access, Configuration: config.Fingerprint, Generation: config.Generation, Resource: p.Resource}, access, p, tokens}, nil
}

// issueAnalyticsOAuth connects an agent holding the capability scopes the
// operations need. Operations that change what the public sees run directly.
func issueAnalyticsOAuth(t *testing.T, ctx context.Context, s *Store, session EditorialAuthority, config RemoteMCPConfig, operations ...string) analyticsOAuthFixture {
	t.Helper()
	fixture, err := approveAnalyticsAgent(t, ctx, s, session, config, keyCapabilities(operations))
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range operations {
		if AgentNeedsApproval(operation) {
			if err := s.SetAgentDirectPublication(ctx, agentOperator(t, ctx, s, session.SiteID), fixture.id, true); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	return fixture
}

func TestAnalyticsOperationsContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	s.now = func() time.Time { return sharedMCPClock }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	denied := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("authority unexpectedly accepted")
		}
	}
	admin := analyticsOperationSession(t, s, contractSite, "analytics-admin", UserGrant{Role: "admin"}, true)
	if _, err := s.SetSiteRole(ctx, contractSite, "custom:analyst", "Analyst", []string{"analytics", "agents"}, 0); err != nil {
		t.Fatal(err)
	}
	reader := analyticsOperationSession(t, s, contractSite, "analytics-reader", UserGrant{Role: "custom:analyst"}, false)
	for _, tc := range []struct {
		name           string
		grant          UserGrant
		read, settings bool
	}{
		{"publisher", UserGrant{Role: "publisher"}, false, false}, {"editor", UserGrant{Role: "editor"}, false, false}, {"scoped", UserGrant{Role: "editor", Locale: "en"}, false, false}, {"translator", UserGrant{Role: "translator", Locale: "uk"}, false, false}, {"operator", UserGrant{Role: "admin"}, true, true},
	} {
		a := analyticsOperationSession(t, s, contractSite, tc.name, tc.grant, false)
		for _, op := range []string{"getAnalyticsSummary", "getAnalyticsSettings", "setAnalyticsSettings", "exportAnalytics"} {
			_, err := s.PrepareSiteOperation(ctx, OperationAuthority(a), op)
			allowed := tc.read
			if strings.HasSuffix(op, "Settings") {
				allowed = tc.settings
			}
			if (err == nil) != allowed {
				t.Fatalf("%s %s permission=%t error=%v", tc.name, op, allowed, err)
			}
		}
	}
	policy := PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"getAnalyticsSummary", "getAnalyticsOverview", "exportAnalytics"}), ExpiresAt: sharedMCPClock.Add(time.Hour)}
	for _, scope := range []string{"en"} {
		bad := policy
		bad.Locale = scope
		_, err := s.CreatePersonalKey(ctx, reader, "scoped reports", bad)
		denied(err)
	}
	issued, err := s.CreatePersonalKey(ctx, reader, "site reports", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: reader.ActorID, ExpectedEpoch: reader.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "getAnalyticsSummary"}
	release, err := s.PrepareSiteOperation(ctx, key, key.Operation)
	must(err)
	must(s.FenceOperationRelease(ctx, release))
	// The analytics capability covers its settings too.
	key.Operation = "getAnalyticsSettings"
	_, err = s.PrepareSiteOperation(ctx, key, key.Operation)
	must(err)
	key.Operation = "getAnalyticsSummary"
	_, err = s.SetManagedSiteUserGrant(ctx, contractSite, admin.ActorID, reader.ActorID, 1, UserGrant{Role: "custom:analyst", Locale: "en"})
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	_, err = s.SetManagedSiteUserGrant(ctx, contractSite, admin.ActorID, reader.ActorID, 2, UserGrant{Role: "custom:analyst"})
	must(err)
	// Restoring a role cannot revive the old credential generation or session.
	denied(s.FenceOperationRelease(ctx, release))
	credential, err := s.SiteUserCredential(ctx, contractSite, "analytics-reader")
	must(err)
	reader.SessionDigest = sha256.Sum256([]byte("fresh analytics reader session"))
	must(s.CreateUserSession(ctx, contractSite, reader.ActorID, credential.Version, reader.SessionDigest, sharedMCPClock.Add(time.Hour)))
	issued, err = s.CreatePersonalKey(ctx, reader, "fresh site reports", policy)
	must(err)
	_, key.KeyDigest, err = ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key.KeyID = issued.Key.ID
	key.KeyVersion = issued.Key.Version

	release, err = s.PrepareSiteOperation(ctx, key, key.Operation)
	must(err)
	policy.ExpiresAt = policy.ExpiresAt.Add(-time.Minute)
	reduced, err := s.ReducePersonalKey(ctx, reader, key.KeyID, 1, policy)
	must(err)
	if reduced.Key.Version != 2 || len(reduced.Key.Policy.Capabilities) != 1 || reduced.Key.Policy.Capabilities[0] != "analytics" {
		t.Fatal("exact reduction changed")
	}
	denied(s.FenceOperationRelease(ctx, release))
	key.KeyVersion = 2
	key.Operation = "getAnalyticsOverview"
	release, err = s.PrepareSiteOperation(ctx, key, key.Operation)
	must(err)
	rotated, err := s.RotatePersonalKey(ctx, reader, key.KeyID, 2)
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	_, key.KeyDigest, err = ParsePersonalKeyCredential(rotated.Credential)
	must(err)
	key.KeyVersion = 3
	release, err = s.PrepareSiteOperation(ctx, key, key.Operation)
	must(err)
	s.now = func() time.Time { return sharedMCPClock.Add(time.Hour) }
	denied(s.FenceOperationRelease(ctx, release))
	s.now = func() time.Time { return sharedMCPClock }
	_, err = s.RevokePersonalKey(ctx, reader, key.KeyID, 3)
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	settings, err := s.WriteOperationAnalyticsSettings(ctx, OperationAuthority(admin), 0, AnalyticsSetting{Enabled: false, NotFoundMonitor: true})
	must(err)
	if settings.Conflict || settings.Setting.Version != 1 || !settings.Release.Committed() {
		t.Fatal("settings CAS did not commit")
	}
	must(s.FenceOperationRelease(ctx, settings.Release))
	stale, err := s.WriteOperationAnalyticsSettings(ctx, OperationAuthority(admin), 0, AnalyticsSetting{Enabled: true})
	must(err)
	if !stale.Conflict || stale.Release.Committed() || stale.Setting.Version != 1 || stale.Setting.Enabled {
		t.Fatal("stale settings leaked a current body or committed")
	}
	must(s.FenceOperationRelease(ctx, stale.Release))
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("analytics config")))
	must(err)
	oauth := issueAnalyticsOAuth(t, ctx, s, reader, config, "getAnalyticsSummary", "exportAnalytics")
	// The analytics scope covers every analytics operation the role allows.
	permissions, err := s.RemoteMCPSitePermissions(ctx, oauth.authority)
	must(err)
	for _, operation := range []string{"getAnalyticsSummary", "getAnalyticsOverview", "exportAnalytics", "getAnalyticsSettings", "setAnalyticsSettings"} {
		if !permissions.Has(operation) {
			t.Fatalf("analytics scope lost %s", operation)
		}
	}
	if permissions.Has("listArticles") || permissions.Has("getGeneralSettings") {
		t.Fatal("analytics scope reached another capability")
	}
	if len(oauth.tokens.Scopes) != 1 || oauth.tokens.Scopes[0] != "analytics" {
		t.Fatal("exchange changed the granted scopes")
	}
	a, err := s.LookupRemoteMCPOperation(ctx, oauth.authority, "getAnalyticsSummary")
	must(err)
	release, err = s.PrepareSiteOperation(ctx, a, "getAnalyticsSummary")
	must(err)
	// A scope the user's role does not hold cannot be granted.
	_, err = approveAnalyticsAgent(t, ctx, s, reader, config, []string{"content"})
	denied(err)
	wrong := oauth.authority
	wrong.Resource = "https://other.example/mcp"
	_, err = s.RemoteMCPSitePermissions(ctx, wrong)
	denied(err)
	list, _, err := s.ListAgentConnections(ctx, reader, false, uuid.Nil, 50)
	must(err)
	if len(list) != 1 || list[0].ID != oauth.id || list[0].Status != "active" || len(list[0].Scopes) != 1 || list[0].Scopes[0] != "analytics" {
		t.Fatal("agent connection metadata changed")
	}
	// Shared-article grants never list agent connections.
	shared, _, err := s.ListRemoteMCPConnections(ctx, contractSite, reader.ActorID, reader.SessionDigest, uuid.Nil, 50)
	must(err)
	if len(shared) != 0 {
		t.Fatal("agent connection listed as a shared-article grant")
	}
	must(s.VerifyRemoteMCPState(ctx))
	must(s.VerifyPersonalKeys(ctx))
	must(s.RevokeAgentConnection(ctx, reader, oauth.id))
	denied(s.FenceOperationRelease(ctx, release))
	// Shared schema downgrade guards refuse persisted exact policies.
	for _, migration := range []string{"000297_personal_key_exact_event_operations", "000298_personal_key_operation_event_actions"} {
		checkGuardedDowngrade(t, s, migration, "verified pre-update backup")
	}
	// A connection without the analytics scope never gets analytics operations,
	// even for an administrator whose role holds them.
	unscoped, err := approveAnalyticsAgent(t, ctx, s, admin, config, []string{"content"})
	must(err)
	_, err = s.LookupRemoteMCPOperation(ctx, unscoped.authority, "setAnalyticsSettings")
	denied(err)
	_, err = s.LookupRemoteMCPOperation(ctx, unscoped.authority, "getAnalyticsSummary")
	denied(err)
	_, _, err = s.LookupRemoteMCPEditorial(ctx, unscoped.authority, PersonalKeyArticle)
	if err == nil {
		t.Fatal("site token entered selected-article binding")
	}
	must(s.SignOutUserSession(ctx, contractSite, admin.SessionDigest))
	_, err = s.RemoteMCPSitePermissions(ctx, unscoped.authority)
	denied(err)
	if !errors.Is(s.FenceOperationRelease(ctx, release), ErrEditorialCredentials) {
		t.Fatal("revoked OAuth release not fenced")
	}
}

// An access token can expire while a settings transaction runs. The expiry
// must fence it even after its authority lock succeeded.
func TestAnalyticsOperationGrantCommitExpiry(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner := analyticsOperationSession(t, s, contractSite, "analytics-commit-expiry", UserGrant{Role: "admin"}, true)
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("analytics-commit-expiry")))
	must(err)
	delegated := issueAnalyticsOAuth(t, ctx, s, owner, config, "setAnalyticsSettings")
	authority, err := s.LookupRemoteMCPOperation(ctx, delegated.authority, "setAnalyticsSettings")
	must(err)
	before, err := s.GetAnalyticsSetting(ctx, contractSite)
	must(err)
	s.provisionHook = func(point string) error {
		if point == "site-operation:settings-before-commit" {
			now = sharedMCPClock.Add(16 * time.Minute)
		}
		return nil
	}
	result, err := s.WriteOperationAnalyticsSettings(ctx, authority, before.Version, AnalyticsSetting{Enabled: !before.Enabled, NotFoundMonitor: !before.NotFoundMonitor})
	s.provisionHook = nil
	now = sharedMCPClock
	if !errors.Is(err, ErrEditorialCredentials) || result.Release.Committed() {
		t.Fatal("expired access token committed analytics settings")
	}
	after, err := s.GetAnalyticsSetting(ctx, contractSite)
	must(err)
	if after != before {
		t.Fatal("expired analytics settings mutation was not rolled back")
	}
}
