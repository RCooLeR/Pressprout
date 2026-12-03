package app

import (
	"context"
	"crypto/sha256"
	"github.com/google/uuid"
	"pressprout/internal/storage"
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
			issued, err := current.CreatePersonalKey(ctx, a, "analytics backup authority", storage.PersonalKeyPolicy{Operations: []string{"getAnalyticsSummary", "setAnalyticsSettings", "exportAnalytics"}, ExpiresAt: time.Now().Add(time.Hour)})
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
			browser, code, token := sha256.Sum256([]byte(uuid.NewString())), sha256.Sum256([]byte(uuid.NewString())), sha256.Sum256([]byte(uuid.NewString()))
			p, err := current.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: o.site, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: browser, ClientID: "analytics-backup-client", RedirectURI: "https://client.example/callback", Resource: "https://desk.example/mcp", Challenge: strings.Repeat("A", 43), RequestedScopes: "admin:read admin:write admin:transfer"})
			must(err)
			id, err := current.ApproveRemoteMCP(ctx, storage.RemoteMCPApproval{SiteID: o.site, PendingID: p.ID, ActorID: o.actor, SessionDigest: session, ExpectedEpoch: epoch, BrowserDigest: browser, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: code, Operations: []string{"getAnalyticsSummary", "setAnalyticsSettings", "exportAnalytics"}})
			must(err)
			_, err = current.ExchangeRemoteMCP(ctx, storage.RemoteMCPExchange{SiteID: o.site, Generation: config.Generation, Configuration: config.Fingerprint, CodeDigest: code, TokenDigest: token, ClientID: p.ClientID, RedirectURI: p.RedirectURI, Resource: p.Resource, Challenge: p.Challenge})
			must(err)
			oauth := storage.RemoteMCPAuthority{SiteID: o.site, Generation: config.Generation, Configuration: config.Fingerprint, TokenDigest: token, Resource: p.Resource}
			permissions, err := current.RemoteMCPSitePermissions(ctx, oauth)
			must(err)
			if len(permissions.IDs()) != 3 {
				t.Fatal("backup OAuth exact subset changed")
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
					t.Fatal("command restore revived a site OAuth token")
				}
				config, err := restored.ReadRemoteMCPConfig(ctx, copy.owner.site)
				must(err)
				if config.Enabled || config.Generation <= copy.generation {
					t.Fatal("command restore retained site OAuth admission")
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
						if key.Status != "restore_disarmed" || len(key.Policy.Operations) != 3 || key.OperationVersions["getAnalyticsSummary"] != 1 || key.OperationVersions["setAnalyticsSettings"] != 1 || key.OperationVersions["exportAnalytics"] != 1 {
							t.Fatal("command restore changed exact site key policy")
						}
					}
				}
				if !found {
					t.Fatal("command restore lost generic key tombstone")
				}
				connections, _, err := restored.ListRemoteMCPConnections(ctx, copy.owner.site, copy.owner.actor, fresh, uuid.Nil, 50)
				must(err)
				found = false
				for _, connection := range connections {
					if connection.ID == copy.id {
						found = true
						if connection.Kind != "site_operations" || connection.ContentID != uuid.Nil || len(connection.Operations) != 3 {
							t.Fatal("command restore changed general grant shape")
						}
						for _, entry := range connection.Operations {
							if entry.SemanticVersion != 1 || entry.ID != "getAnalyticsSummary" && entry.ID != "setAnalyticsSettings" && entry.ID != "exportAnalytics" {
								t.Fatal("command restore expanded frozen operations")
							}
						}
					}
				}
				if !found {
					t.Fatal("command restore lost format4 grant")
				}
				must(restored.RevokeUserSession(ctx, copy.owner.site, fresh))
			}
		}
	}
	return seed(source), seed
}
