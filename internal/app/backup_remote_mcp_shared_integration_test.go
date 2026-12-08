package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type sharedMCPBackupCheck func(*storage.Store)

// Both the installed site and a retained manually configured site must lose
// copied native write authority in each actual backup/restore command cycle.
func prepareSharedMCPBackup(t *testing.T, ctx context.Context, source *storage.Store, site, actor uuid.UUID) (sharedMCPBackupCheck, func(*storage.Store) sharedMCPBackupCheck) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	secondary := uuid.New()
	secondaryActor, err := source.CreateSiteUser(ctx, secondary, "shared-mcp-backup-secondary", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	type owner struct {
		site, actor, content uuid.UUID
		username             string
		history              bool
	}
	owners := []owner{{site, actor, uuid.Nil, "restored-grant-operator", false}, {site, actor, uuid.Nil, "restored-grant-operator", true}, {secondary, secondaryActor, uuid.Nil, "shared-mcp-backup-secondary", false}, {secondary, secondaryActor, uuid.Nil, "shared-mcp-backup-secondary", true}}
	for i := range owners {
		kind := uuid.New()
		key := "article"
		if owners[i].history {
			key = "history"
		}
		must(source.ProvisionType(ctx, storage.TypeDefinition{SiteID: owners[i].site, TypeID: kind, Namespace: "mcpbackup", Key: key, Label: "Native MCP restore"}))
		draft, err := source.CreateDraft(ctx, storage.CreateDraftInput{SiteID: owners[i].site, TypeID: kind, OwnerID: owners[i].actor, EditorID: owners[i].actor, Locale: "en", Title: "Native MCP retained draft", Body: []byte("[]")})
		must(err)
		owners[i].content = draft.ContentID
	}
	seed := func(current *storage.Store) sharedMCPBackupCheck {
		t.Helper()
		type retained struct {
			owner                         owner
			authority                     storage.RemoteMCPAuthority
			session                       storage.EditorialAuthority
			version, revision, generation int64
		}
		held := make([]retained, 0, len(owners))
		for _, o := range owners {
			credential, err := current.SiteUserCredential(ctx, o.site, o.username)
			must(err)
			if credential.UserID != o.actor {
				t.Fatal("native MCP backup owner changed")
			}
			session := sha256.Sum256([]byte(uuid.NewString()))
			must(current.CreateUserSession(ctx, o.site, o.actor, credential.Version, session, time.Now().Add(time.Hour)))
			old, err := current.ReadRemoteMCPConfig(ctx, o.site)
			must(err)
			fingerprint := sha256.Sum256([]byte("shared-mcp-command-backup"))
			config := old
			if !old.Enabled || old.Fingerprint != fingerprint {
				config, err = current.ConfigureRemoteMCP(ctx, o.site, old.Generation, true, fingerprint)
				must(err)
			}
			browser, code, token := sha256.Sum256([]byte(uuid.NewString())), sha256.Sum256([]byte(uuid.NewString())), sha256.Sum256([]byte(uuid.NewString()))
			requested := "article:full-read article:save"
			if o.history {
				requested += " article:history"
			}
			pending, err := current.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{SiteID: o.site, ID: uuid.New(), Configuration: fingerprint, Generation: config.Generation, BrowserDigest: browser, ClientID: "backup-client", RedirectURI: "https://client.example/callback", Resource: "https://desk.example/mcp", Challenge: strings.Repeat("A", 43), RequestedScopes: requested})
			must(err)
			status, err := current.ContentStatus(ctx, o.site, o.content)
			must(err)
			_, err = current.ApproveRemoteMCP(ctx, storage.RemoteMCPApproval{SiteID: o.site, PendingID: pending.ID, ActorID: o.actor, ContentID: o.content, SessionDigest: session, BrowserDigest: browser, Configuration: fingerprint, Generation: config.Generation, CodeDigest: code, ContentVersion: status.Version, DraftRevision: status.DraftRevision, Scope: storage.EditorialMCPScope{ShareFullRead: true, ShareSave: true, ShareHistory: o.history}})
			must(err)
			_, err = current.ExchangeRemoteMCP(ctx, storage.RemoteMCPExchange{SiteID: o.site, Configuration: fingerprint, Generation: config.Generation, CodeDigest: code, TokenDigest: token, ClientID: pending.ClientID, RedirectURI: pending.RedirectURI, Resource: pending.Resource, Challenge: pending.Challenge})
			must(err)
			remote := storage.RemoteMCPAuthority{SiteID: o.site, TokenDigest: token, Configuration: fingerprint, Generation: config.Generation, Resource: pending.Resource}
			authority, selected, err := current.LookupRemoteMCPEditorial(ctx, remote, storage.PersonalKeySave)
			must(err)
			if selected != o.content {
				t.Fatal("native MCP backup selected another article")
			}
			read, err := current.ReadEditorialDraft(ctx, authority, o.content)
			must(err)
			saved, err := current.SaveEditorialDraft(ctx, authority, storage.EditorialDraftChange{ContentID: o.content, ExpectedVersion: read.Status.Version, Title: read.Snapshot.Title, Body: read.Snapshot.Body, Values: read.Snapshot.Values})
			must(err)
			must(current.FenceEditorialDraftRelease(ctx, saved.Release))
			historyAuthority, _, err := current.LookupRemoteMCPEditorial(ctx, remote, storage.PersonalKeyHistory)
			must(err)
			history, historyErr := current.ReadEditorialRevision(ctx, historyAuthority, o.content, saved.Snapshot.Revision)
			if o.history {
				must(historyErr)
				must(current.FenceEditorialDraftRelease(ctx, history.Release))
			} else if !errors.Is(historyErr, storage.ErrEditorialCredentials) {
				t.Fatal("original native backup grant gained history")
			}
			held = append(held, retained{o, remote, storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: o.site, ActorID: o.actor, SessionDigest: session, ExpectedEpoch: authority.ExpectedEpoch}, saved.Status.Version, saved.Status.DraftRevision, config.Generation})
		}
		must(current.VerifyRemoteMCPState(ctx))
		return func(restored *storage.Store) {
			t.Helper()
			must(restored.VerifyRemoteMCPState(ctx))
			for _, copy := range held {
				config, err := restored.ReadRemoteMCPConfig(ctx, copy.owner.site)
				must(err)
				if config.Enabled || config.Generation <= copy.generation || config.Fingerprint != [32]byte{} {
					t.Fatal("command restore retained native OAuth configuration")
				}
				if _, err := restored.RemoteMCPPermissions(ctx, copy.authority); err == nil {
					t.Fatal("command restore revived copied native write token")
				}
				epoch, err := restored.RuntimeEpoch(ctx)
				must(err)
				copiedSession := copy.session
				copiedSession.ExpectedEpoch = epoch
				if _, err := restored.ReadEditorialDraft(ctx, copiedSession, copy.owner.content); err == nil {
					t.Fatal("command restore retained copied OAuth issuing session")
				}
				status, err := restored.ContentStatus(ctx, copy.owner.site, copy.owner.content)
				must(err)
				if status.Version < copy.version || status.DraftRevision < copy.revision {
					t.Fatal("command restore lost native committed snapshot")
				}
				credential, err := restored.SiteUserCredential(ctx, copy.owner.site, copy.owner.username)
				must(err)
				fresh := sha256.Sum256([]byte(uuid.NewString()))
				must(restored.CreateUserSession(ctx, copy.owner.site, copy.owner.actor, credential.Version, fresh, time.Now().Add(time.Hour)))
				connections, _, err := restored.ListRemoteMCPConnections(ctx, copy.owner.site, copy.owner.actor, fresh, uuid.Nil, 50)
				must(err)
				found := false
				for _, connection := range connections {
					if connection.ContentID == copy.owner.content && connection.Scope == (storage.EditorialMCPScope{ShareFullRead: true, ShareSave: true, ShareHistory: copy.owner.history}) {
						found = true
					}
				}
				if !found {
					t.Fatal("command restore lost bounded native grant metadata")
				}
				must(restored.RevokeUserSession(ctx, copy.owner.site, fresh))
			}
		}
	}
	return seed(source), seed
}
