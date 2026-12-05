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
	code      [32]byte
	pending   RemoteMCPPending
}

func issueAnalyticsOAuth(t *testing.T, ctx context.Context, s *Store, session EditorialAuthority, config RemoteMCPConfig, scopes string, operations ...string) analyticsOAuthFixture {
	t.Helper()
	browser := sha256.Sum256([]byte(uuid.NewString()))
	p, err := s.CreateRemoteMCPPending(ctx, RemoteMCPPending{SiteID: session.SiteID, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser, ClientID: "analytics-client", RedirectURI: "https://client.example/callback", Resource: "https://desk.example/mcp", Challenge: strings.Repeat("A", 43), RequestedScopes: scopes})
	if err != nil {
		t.Fatal(err)
	}
	code := sha256.Sum256([]byte(uuid.NewString()))
	id, err := s.ApproveRemoteMCP(ctx, RemoteMCPApproval{SiteID: session.SiteID, PendingID: p.ID, ActorID: session.ActorID, SessionDigest: session.SessionDigest, ExpectedEpoch: session.ExpectedEpoch, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: code, Operations: operations})
	if err != nil {
		t.Fatal(err)
	}
	token := sha256.Sum256([]byte(uuid.NewString()))
	exchange := RemoteMCPExchange{SiteID: session.SiteID, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: code, TokenDigest: token, ClientID: p.ClientID, RedirectURI: p.RedirectURI, Resource: p.Resource, Challenge: p.Challenge}
	result, err := s.ExchangeRemoteMCP(ctx, exchange)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Operations) != len(operations) {
		t.Fatal("approval subset changed")
	}
	if _, err := s.ExchangeRemoteMCP(ctx, exchange); err == nil {
		t.Fatal("site code replay accepted")
	}
	return analyticsOAuthFixture{id, RemoteMCPAuthority{SiteID: session.SiteID, TokenDigest: token, Configuration: config.Fingerprint, Generation: config.Generation, Resource: p.Resource}, code, p}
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
	if _, err := s.SetSiteRole(ctx, contractSite, "custom:analyst", "Analyst", []string{"analytics"}, 0); err != nil {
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
	policy := PersonalKeyPolicy{Operations: []string{"getAnalyticsSummary", "getAnalyticsOverview", "exportAnalytics"}, ExpiresAt: sharedMCPClock.Add(time.Hour)}
	locale := "en"
	typ, article := uuid.New(), uuid.New()
	for _, scope := range []PersonalKeyScope{{Locale: locale}, {TypeID: &typ}, {ContentID: &article}} {
		bad := policy
		bad.Scope = scope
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
	key.Operation = "getAnalyticsSettings"
	_, err = s.PrepareSiteOperation(ctx, key, key.Operation)
	denied(err)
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
	policy.Operations = []string{"getAnalyticsOverview"}
	reduced, err := s.ReducePersonalKey(ctx, reader, key.KeyID, 1, policy)
	must(err)
	if reduced.Key.Version != 2 || reduced.Key.OperationVersions["getAnalyticsOverview"] != 1 {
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
	oauth := issueAnalyticsOAuth(t, ctx, s, reader, config, "admin:read admin:transfer", "getAnalyticsSummary", "exportAnalytics")
	permissions, err := s.RemoteMCPSitePermissions(ctx, oauth.authority)
	must(err)
	if !permissions.Has("getAnalyticsSummary") || permissions.Has("getAnalyticsOverview") || permissions.Has("getAnalyticsSettings") {
		t.Fatal("site preset expanded selected approval")
	}
	a, err := s.LookupRemoteMCPOperation(ctx, oauth.authority, "getAnalyticsSummary")
	must(err)
	release, err = s.PrepareSiteOperation(ctx, a, "getAnalyticsSummary")
	must(err)
	_, err = s.LookupRemoteMCPOperation(ctx, oauth.authority, "setAnalyticsSettings")
	denied(err)
	wrong := oauth.authority
	wrong.Resource = "https://other.example/mcp"
	_, err = s.RemoteMCPSitePermissions(ctx, wrong)
	denied(err)
	list, _, err := s.ListRemoteMCPConnections(ctx, contractSite, reader.ActorID, reader.SessionDigest, uuid.Nil, 50)
	must(err)
	if len(list) != 1 || list[0].Kind != "site_operations" || list[0].ContentID != uuid.Nil || len(list[0].Operations) != 2 {
		t.Fatal("site connection metadata manufactured an article binding")
	}
	must(s.VerifyRemoteMCPState(ctx))
	must(s.VerifyPersonalKeys(ctx))
	must(s.RevokeRemoteMCP(ctx, contractSite, reader.ActorID, oauth.id, reader.SessionDigest))
	denied(s.FenceOperationRelease(ctx, release))
	// Shared schema downgrade guards refuse persisted site grants/exact policies.
	for _, migration := range []string{"000296_personal_key_exact_operations", "000297_personal_key_exact_event_operations", "000298_personal_key_operation_event_actions", "000300_remote_mcp_site_grants", "000301_remote_mcp_site_grant_operations"} {
		checkGuardedDowngrade(t, s, migration, "verified pre-update backup")
	}
	// Explicitly read-only OAuth never gets the operator's settings write.
	readOnly := issueAnalyticsOAuth(t, ctx, s, admin, config, "admin:read", "getAnalyticsSettings")
	_, err = s.LookupRemoteMCPOperation(ctx, readOnly.authority, "setAnalyticsSettings")
	denied(err)
	_, _, err = s.LookupRemoteMCPEditorial(ctx, readOnly.authority, PersonalKeyArticle)
	if err == nil {
		t.Fatal("site token entered selected-article binding")
	}
	must(s.RevokeUserSession(ctx, contractSite, admin.SessionDigest))
	_, err = s.RemoteMCPSitePermissions(ctx, readOnly.authority)
	denied(err)
	if !errors.Is(s.FenceOperationRelease(ctx, release), ErrEditorialCredentials) {
		t.Fatal("revoked OAuth release not fenced")
	}
}

// The approving session can outlive its delegated grant. The earlier expiry
// must fence a settings transaction even after its authority lock succeeded.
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
	delegated := issueAnalyticsOAuth(t, ctx, s, owner, config, "admin:write", "setAnalyticsSettings")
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
		t.Fatal("expired delegated grant committed analytics settings")
	}
	after, err := s.GetAnalyticsSetting(ctx, contractSite)
	must(err)
	if after != before {
		t.Fatal("expired analytics settings mutation was not rolled back")
	}
}
