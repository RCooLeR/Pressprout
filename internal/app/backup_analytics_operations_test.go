package app

import (
	"context"
	"crypto/sha256"
	"github.com/google/uuid"
	"pressprout/internal/storage"
	"slices"
	"strings"
	"testing"
	"time"
)

// Add exact site authority to the real two-command restore rehearsal while the
// existing helpers retain all original article credentials and grant formats.
func prepareAnalyticsOperationsBackup(t *testing.T, ctx context.Context, source *storage.Store, site, actor uuid.UUID) (sharedMCPBackupCheck, func(*storage.Store) sharedMCPBackupCheck) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	secondary := uuid.New()
	secondaryActor, err := source.CreateSiteUser(ctx, secondary, "analytics-backup-secondary", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	type owner struct {
		site, actor uuid.UUID
		name        string
	}
	owners := []owner{{site, actor, "restored-grant-operator"}, {secondary, secondaryActor, "analytics-backup-secondary"}}
	seed := func(current *storage.Store) sharedMCPBackupCheck {
		t.Helper()
		epoch, err := current.RuntimeEpoch(ctx)
		must(err)
		type retained struct {
			owner      owner
			key        storage.OperationAuthority
			oauth      storage.RemoteMCPAuthority
			id         uuid.UUID
			generation int64
		}
		held := []retained{}
		for _, o := range owners {
			credential, err := current.SiteUserCredential(ctx, o.site, o.name)
			must(err)
			session := sha256.Sum256([]byte(uuid.NewString()))
			must(current.CreateUserSession(ctx, o.site, o.actor, credential.Version, session, time.Now().Add(time.Hour)))
			a := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: o.site, ActorID: o.actor, SessionDigest: session, ExpectedEpoch: epoch}
			issued, err := current.CreatePersonalKey(ctx, a, "analytics backup authority", storage.PersonalKeyPolicy{Capabilities: keyCapabilities([]string{"getAnalyticsSummary", "setAnalyticsSettings", "exportAnalytics"}), ExpiresAt: time.Now().Add(time.Hour)})
			must(err)
			_, digest, err := storage.ParsePersonalKeyCredential(issued.Credential)
			must(err)
			key := storage.OperationAuthority{Kind: storage.EditorialPersonalKey, SiteID: o.site, ActorID: o.actor, ExpectedEpoch: epoch, KeyID: issued.Key.ID, KeyVersion: issued.Key.Version, KeyDigest: digest, Operation: "getAnalyticsSummary"}
			release, err := current.PrepareSiteOperation(ctx, key, key.Operation)
			must(err)
			must(current.FenceOperationRelease(ctx, release))
			setting, err := current.GetAnalyticsSetting(ctx, o.site)
			must(err)
			key.Operation = "setAnalyticsSettings"
			saved, err := current.WriteOperationAnalyticsSettings(ctx, key, setting.Version, storage.AnalyticsSetting{Enabled: setting.Enabled, NotFoundMonitor: setting.NotFoundMonitor})
			must(err)
			must(current.FenceOperationRelease(ctx, saved.Release))
			key.Operation = "getAnalyticsSummary"
			config, err := current.ReadRemoteMCPConfig(ctx, o.site)
			must(err)
			if !config.Enabled {
				config, err = current.ConfigureRemoteMCP(ctx, o.site, config.Generation, true, sha256.Sum256([]byte("analytics backup config")))
				must(err)
			}
			settings, err := current.AgentSettings(ctx, o.site)
			must(err)
			if !settings.ConnectionsEnabled {
				_, err = current.SetAgentSettings(ctx, a, settings.Version, storage.AgentSettings{ConnectionsEnabled: true})
				must(err)
			}
			browser, code := sha256.Sum256([]byte(uuid.NewString())), sha256.Sum256([]byte(uuid.NewString()))
			access, refresh := sha256.Sum256([]byte(uuid.NewString())), sha256.Sum256([]byte(uuid.NewString()))
			challenge := strings.Repeat("A", 43)
			p, err := current.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: o.site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser, ClientID: "analytics-backup-client", RedirectURI: "https://client.example/callback", Resource: "https://desk.example/mcp", Challenge: challenge, RequestedScopes: strings.Join(storage.AgentScopeNames(), " ")})
			must(err)
			id, err := current.ApproveAgentConnection(ctx, storage.AgentApproval{SiteID: o.site, PendingID: p.ID, ActorID: o.actor, SessionDigest: session, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: code, ClientName: "Analytics backup client", Scopes: []string{"analytics"}})
			must(err)
			_, err = current.ExchangeAgentCode(ctx, storage.AgentExchange{SiteID: o.site, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: code, AccessDigest: access, RefreshHash: refresh, ClientID: p.ClientID, RedirectURI: p.RedirectURI, Resource: p.Resource, Challenge: p.Challenge})
			must(err)
			oauth := storage.RemoteMCPAuthority{SiteID: o.site, Generation: config.Generation, Configuration: config.Fingerprint, TokenDigest: access, Resource: p.Resource}
			permissions, err := current.RemoteMCPSitePermissions(ctx, oauth)
			must(err)
			if !permissions.Has("getAnalyticsSummary") || !permissions.Has("setAnalyticsSettings") || !permissions.Has("exportAnalytics") {
				t.Fatal("backup agent connection lost its analytics operations")
			}
			held = append(held, retained{o, key, oauth, id, config.Generation})
		}
		must(current.VerifyRemoteMCPState(ctx))
		must(current.VerifyPersonalKeys(ctx))
		return func(restored *storage.Store) {
			t.Helper()
			must(restored.VerifyRemoteMCPState(ctx))
			must(restored.VerifyPersonalKeys(ctx))
			for _, copy := range held {
				if _, err := restored.PrepareSiteOperation(ctx, copy.key, copy.key.Operation); err == nil {
					t.Fatal("command restore revived a site key")
				}
				if _, err := restored.RemoteMCPSitePermissions(ctx, copy.oauth); err == nil {
					t.Fatal("command restore revived a agent token")
				}
				config, err := restored.ReadRemoteMCPConfig(ctx, copy.owner.site)
				must(err)
				if config.Enabled || config.Generation <= copy.generation {
					t.Fatal("command restore retained OAuth admission")
				}
				credential, err := restored.SiteUserCredential(ctx, copy.owner.site, copy.owner.name)
				must(err)
				fresh := sha256.Sum256([]byte(uuid.NewString()))
				must(restored.CreateUserSession(ctx, copy.owner.site, copy.owner.actor, credential.Version, fresh, time.Now().Add(time.Hour)))
				epoch, err := restored.RuntimeEpoch(ctx)
				must(err)
				a := storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: copy.owner.site, ActorID: copy.owner.actor, SessionDigest: fresh, ExpectedEpoch: epoch}
				keys, err := restored.ListOwnPersonalKeys(ctx, a, uuid.Nil, 100)
				must(err)
				found := false
				for _, key := range keys.Items {
					if key.ID == copy.key.KeyID {
						found = true
						if key.Status != "restore_disarmed" || !slices.Equal(key.Policy.Capabilities, []string{"analytics"}) {
							t.Fatal("command restore changed exact site key policy")
						}
					}
				}
				if !found {
					t.Fatal("command restore lost generic key tombstone")
				}
				connections, _, err := restored.ListAgentConnections(ctx, a, false, uuid.Nil, 50)
				must(err)
				found = false
				for _, connection := range connections {
					if connection.ID == copy.id {
						found = true
						if connection.Status != "revoked" || connection.RevokedReason != storage.AgentRevokedRestore || !slices.Equal(connection.Scopes, []string{"analytics"}) {
							t.Fatal("command restore left an agent connection usable")
						}
					}
				}
				if !found {
					t.Fatal("command restore lost the agent connection record")
				}
				must(restored.RevokeUserSession(ctx, copy.owner.site, fresh))
			}
		}
	}
	return seed(source), seed
}
