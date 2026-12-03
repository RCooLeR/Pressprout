package storage

import (
	"crypto/sha256"
	"github.com/google/uuid"
	"strings"
	"testing"
	"time"
)

func TestAnalyticsOperationsRestoreSource(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	s.now = func() time.Time { return sharedMCPClock }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, site := range []uuid.UUID{contractSite, sharedMCPSecondarySite} {
		a := analyticsOperationSession(t, s, site, "analytics-restore-owner", UserGrant{Role: "admin"}, true)
		typ := uuid.New()
		must(s.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "analytics", Key: "restore", Label: "Retained analytics"}))
		draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: a.ActorID, EditorID: a.ActorID, Locale: "en", Title: "Original article authority", Body: []byte("[]")})
		must(err)
		for _, operations := range [][]string{{PersonalKeyArticle}, {PersonalKeyArticle, PersonalKeySave}, {PersonalKeyHistory}, {"getAnalyticsSummary", "exportAnalytics", "setAnalyticsSettings"}} {
			issued, err := s.CreatePersonalKey(ctx, a, strings.Join(operations, " "), PersonalKeyPolicy{Operations: operations, ExpiresAt: sharedMCPClock.Add(time.Hour)})
			must(err)
			if operations[0] == "getAnalyticsSummary" {
				_, digest, err := ParsePersonalKeyCredential(issued.Credential)
				must(err)
				key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: site, ActorID: a.ActorID, ExpectedEpoch: a.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "getAnalyticsSummary"}
				release, err := s.PrepareSiteOperation(ctx, key, key.Operation)
				must(err)
				must(s.FenceOperationRelease(ctx, release))
				key.Operation = "setAnalyticsSettings"
				saved, err := s.WriteOperationAnalyticsSettings(ctx, key, 0, AnalyticsSetting{Enabled: false, NotFoundMonitor: true})
				must(err)
				must(s.FenceOperationRelease(ctx, saved.Release))
			}
		}
		config, err := s.ConfigureRemoteMCP(ctx, site, 0, true, sha256.Sum256([]byte("analytics restore config")))
		must(err)
		for _, scope := range []EditorialMCPScope{{ShareText: true}, {ShareFullRead: true, ShareSave: true}, {ShareFullRead: true, ShareHistory: true}} {
			issueSharedMCPFixture(t, ctx, s, a, draft.ContentID, config, scope, [32]byte{})
		}
		issueAnalyticsOAuth(t, ctx, s, a, config, "admin:read admin:write admin:transfer", "getAnalyticsSummary", "setAnalyticsSettings", "exportAnalytics")
	}
	must(s.VerifyPersonalKeys(ctx))
	must(s.VerifyRemoteMCPState(ctx))
}

func TestAnalyticsOperationsRestored(t *testing.T) {
	ctx, s, _, _ := contractStore(t, true)
	s.now = func() time.Time { return sharedMCPClock }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.VerifyPersonalKeys(ctx))
	must(s.VerifyRemoteMCPState(ctx))
	for _, query := range []string{"SELECT COUNT(*) FROM remote_mcp_site_grants WHERE grant_format=4", "SELECT COUNT(*) FROM site_api_key_operations WHERE operation_id='exportAnalytics' AND semantic_version=1", "SELECT COUNT(*) FROM site_api_key_events WHERE action='operation_committed'", "SELECT COUNT(*) FROM remote_mcp_grants WHERE grant_format=1", "SELECT COUNT(*) FROM remote_mcp_grants WHERE grant_format=2", "SELECT COUNT(*) FROM remote_mcp_grants WHERE grant_format=3"} {
		var n int
		must(s.db.QueryRowContext(ctx, query).Scan(&n))
		if n < 2 {
			t.Fatal("native restore lost populated legacy/site authority or audit state")
		}
	}
	epoch := uuid.New()
	_, err := s.db.ExecContext(ctx, s.bind("INSERT INTO "+s.restoreTable()+"(singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'restoring')"), contractSite.String(), epoch.String(), strings.Repeat("0", 64))
	must(err)
	must(s.ClearRestoredAccountAccess(ctx))
	must(s.changeRestorePhase(ctx, contractSite, "restoring", "verified"))
	_, err = s.FinishRestore(ctx, contractSite, [32]byte{}, func() error { return nil })
	must(err)
	var n int
	must(s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_api_keys WHERE secret_digest IS NOT NULL").Scan(&n))
	if n != 0 {
		t.Fatal("restored generic key verifier survived disarm")
	}
	for _, site := range []uuid.UUID{contractSite, sharedMCPSecondarySite} {
		config, err := s.ReadRemoteMCPConfig(ctx, site)
		must(err)
		if config.Enabled || config.Generation != 2 {
			t.Fatal("copied site grant configuration stayed enabled")
		}
		credential, err := s.SiteUserCredential(ctx, site, "analytics-restore-owner")
		must(err)
		fresh := sha256.Sum256([]byte(uuid.NewString()))
		must(s.CreateUserSession(ctx, site, credential.UserID, credential.Version, fresh, sharedMCPClock.Add(time.Hour)))
		a := EditorialAuthority{Kind: EditorialSession, SiteID: site, ActorID: credential.UserID, SessionDigest: fresh, ExpectedEpoch: epoch}
		keys, err := s.ListOwnPersonalKeys(ctx, a, uuid.Nil, 25)
		must(err)
		must(s.FencePersonalKeyRelease(ctx, keys.Release))
		if len(keys.Items) != 4 {
			t.Fatal("restore lost original and generic key policies")
		}
		seen := map[string]bool{}
		for _, key := range keys.Items {
			if key.Status != "restore_disarmed" {
				t.Fatal("restored key was active")
			}
			seen[strings.Join(key.Policy.Operations, ",")] = true
			for _, op := range key.Policy.Operations {
				if key.OperationVersions[op] != 1 {
					t.Fatal("restore changed exact semantic version")
				}
			}
		}
		for _, policy := range []string{"article", "article,save", "history", "exportAnalytics,getAnalyticsSummary,setAnalyticsSettings"} {
			if !seen[policy] {
				t.Fatal("restore changed exact legacy/site policy")
			}
		}
		connections, _, err := s.ListRemoteMCPConnections(ctx, site, a.ActorID, fresh, uuid.Nil, 50)
		must(err)
		if len(connections) != 4 {
			t.Fatal("restore lost grant formats1/2/3/4")
		}
		for _, connection := range connections {
			if connection.Kind != "site_operations" {
				continue
			}
			if connection.ContentID != uuid.Nil || len(connection.Operations) != 3 {
				t.Fatal("site grant gained a dummy article binding")
			}
			var token []byte
			must(s.db.QueryRowContext(ctx, s.bind("SELECT token_digest FROM remote_mcp_site_grants WHERE site_id=? AND grant_id=?"), s.id(site), s.id(connection.ID)).Scan(&token))
			var digest [32]byte
			copy(digest[:], token)
			old := RemoteMCPAuthority{SiteID: site, TokenDigest: digest, Configuration: sha256.Sum256([]byte("analytics restore config")), Generation: 1, Resource: "https://desk.example/mcp"}
			if _, err := s.RemoteMCPSitePermissions(ctx, old); err == nil {
				t.Fatal("restore revived site OAuth token")
			}
		}
		setting, err := s.GetAnalyticsSetting(ctx, site)
		must(err)
		if setting.Enabled || setting.Version != 1 {
			t.Fatal("restore lost committed analytics setting")
		}
	}
	must(s.VerifyPersonalKeys(ctx))
	must(s.VerifyRemoteMCPState(ctx))
}
