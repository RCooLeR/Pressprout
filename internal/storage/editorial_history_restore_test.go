package storage

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEditorialHistoryRestoreSource(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	store.now = func() time.Time { return sharedMCPClock }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, site := range []uuid.UUID{contractSite, sharedMCPSecondarySite} {
		actor, err := store.CreateSiteUser(ctx, site, "history-restore-owner", "fixture-verifier", UserGrant{Role: "admin"}, true)
		must(err)
		typ := uuid.New()
		must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: typ, Namespace: "history", Key: "restore", Label: "History restore"}))
		draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Retained history restore", Body: []byte("[]")})
		must(err)
		digest := sha256.Sum256([]byte("history restore session" + site.String()))
		must(store.CreateUserSession(ctx, site, actor, 1, digest, sharedMCPClock.Add(time.Hour)))
		session := EditorialAuthority{Kind: EditorialSession, SiteID: site, ActorID: actor, SessionDigest: digest}
		issued, err := store.CreatePersonalKey(ctx, session, "history restore key", PersonalKeyPolicy{Operations: []string{PersonalKeyHistory}, Scope: PersonalKeyScope{TypeID: &typ, ContentID: &draft.ContentID}, ExpiresAt: sharedMCPClock.Add(time.Hour)})
		must(err)
		_, keyDigest, err := ParsePersonalKeyCredential(issued.Credential)
		must(err)
		key := EditorialAuthority{Kind: EditorialPersonalKey, SiteID: site, ActorID: actor, KeyID: issued.Key.ID, KeyDigest: keyDigest, KeyVersion: 1, Operation: PersonalKeyHistory}
		read, err := store.ReadEditorialRevision(ctx, key, draft.ContentID, 1)
		must(err)
		must(store.FenceEditorialDraftRelease(ctx, read.Release))
		oldKey, err := store.CreatePersonalKey(ctx, session, "original restore key", PersonalKeyPolicy{Operations: []string{PersonalKeyArticle}, Scope: PersonalKeyScope{TypeID: &typ, ContentID: &draft.ContentID}, ExpiresAt: sharedMCPClock.Add(time.Hour)})
		must(err)
		_, oldDigest, err := ParsePersonalKeyCredential(oldKey.Credential)
		must(err)
		oldAuthority := EditorialAuthority{Kind: EditorialPersonalKey, SiteID: site, ActorID: actor, KeyID: oldKey.Key.ID, KeyDigest: oldDigest, KeyVersion: 1, Operation: PersonalKeyArticle}
		oldRead, err := store.ReadEditorialDraft(ctx, oldAuthority, draft.ContentID)
		must(err)
		must(store.FenceEditorialDraftRelease(ctx, oldRead.Release))
		oldAuthority.Operation = PersonalKeyHistory
		if _, err := store.ReadEditorialRevision(ctx, oldAuthority, draft.ContentID, 1); !errors.Is(err, ErrEditorialCredentials) {
			t.Fatal("original restore key gained history")
		}
		config, err := store.ConfigureRemoteMCP(ctx, site, 0, true, sha256.Sum256([]byte("history restore config")))
		must(err)
		fixture := issueSharedMCPFixture(t, ctx, store, session, draft.ContentID, config, EditorialMCPScope{ShareFullRead: true, ShareHistory: true}, sha256.Sum256([]byte("history restore token"+site.String())))
		oauthRead, err := store.ReadEditorialRevision(ctx, sharedMCPNativeAuthority(t, store, fixture, PersonalKeyHistory), draft.ContentID, 1)
		must(err)
		must(store.FenceEditorialDraftRelease(ctx, oauthRead.Release))
		for _, legacyScope := range []EditorialMCPScope{{ShareText: true}, {ShareFullRead: true, ShareSave: true}} {
			oldGrant := issueSharedMCPFixture(t, ctx, store, session, draft.ContentID, config, legacyScope, [32]byte{})
			permissions, err := store.RemoteMCPPermissions(ctx, oldGrant.authority)
			must(err)
			if permissions != legacyScope {
				t.Fatal("original restore grant changed scope")
			}
			oldAuthority, _, err := store.LookupRemoteMCPEditorial(ctx, oldGrant.authority, PersonalKeyHistory)
			must(err)
			if _, err := store.ReadEditorialRevision(ctx, oldAuthority, draft.ContentID, 1); !errors.Is(err, ErrEditorialCredentials) {
				t.Fatal("original restore grant gained history")
			}
		}
	}
	must(store.VerifyPersonalKeys(ctx))
	must(store.VerifyRemoteMCPState(ctx))
}

func TestEditorialHistoryRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	store.now = func() time.Time { return sharedMCPClock }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.VerifyPersonalKeys(ctx))
	must(store.VerifyRemoteMCPState(ctx))
	for _, query := range []string{
		"SELECT COUNT(*) FROM site_api_key_operations WHERE operation_id='history'",
		"SELECT COUNT(*) FROM site_api_key_operations WHERE operation_id='article'",
		"SELECT COUNT(*) FROM site_api_key_events WHERE operation_id='history'",
		"SELECT COUNT(*) FROM remote_mcp_grants WHERE grant_format=1 AND read_history=FALSE",
		"SELECT COUNT(*) FROM remote_mcp_grants WHERE grant_format=2 AND read_history=FALSE",
		"SELECT COUNT(*) FROM remote_mcp_grants WHERE grant_format=3 AND read_history=TRUE",
	} {
		var count int
		must(store.db.QueryRowContext(ctx, query).Scan(&count))
		if count < 2 {
			t.Fatal("native dump lost populated history authority or audit rows")
		}
	}
	epoch := uuid.New()
	_, err := store.db.ExecContext(ctx, store.bind("INSERT INTO "+store.restoreTable()+"(singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'restoring')"), contractSite.String(), epoch.String(), strings.Repeat("0", 64))
	must(err)
	must(store.ClearRestoredAccountAccess(ctx))
	must(store.changeRestorePhase(ctx, contractSite, "restoring", "verified"))
	_, err = store.FinishRestore(ctx, contractSite, [32]byte{}, func() error { return nil })
	must(err)
	var verifiers int
	must(store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_api_keys WHERE secret_digest IS NOT NULL").Scan(&verifiers))
	if verifiers != 0 {
		t.Fatal("restore retained history key verifiers")
	}
	for _, site := range []uuid.UUID{contractSite, sharedMCPSecondarySite} {
		config, err := store.ReadRemoteMCPConfig(ctx, site)
		must(err)
		if config.Enabled || config.Generation != 2 {
			t.Fatal("restore retained history OAuth configuration")
		}
		old := RemoteMCPAuthority{SiteID: site, TokenDigest: sha256.Sum256([]byte("history restore token" + site.String())), Configuration: sha256.Sum256([]byte("history restore config")), Generation: 1, Resource: "https://desk.example/mcp"}
		if _, err := store.RemoteMCPPermissions(ctx, old); err == nil {
			t.Fatal("restore revived history OAuth token")
		}
		credential, err := store.SiteUserCredential(ctx, site, "history-restore-owner")
		must(err)
		digest := sha256.Sum256([]byte("fresh history restore session" + site.String()))
		must(store.CreateUserSession(ctx, site, credential.UserID, credential.Version, digest, sharedMCPClock.Add(time.Hour)))
		var id uuid.UUID
		must(store.db.QueryRowContext(ctx, store.bind("SELECT content_id FROM content_items WHERE site_id=?"), store.id(site)).Scan(&id))
		session := EditorialAuthority{Kind: EditorialSession, SiteID: site, ActorID: credential.UserID, SessionDigest: digest, ExpectedEpoch: epoch}
		read, err := store.ReadEditorialRevision(ctx, session, id, 1)
		must(err)
		must(store.FenceEditorialDraftRelease(ctx, read.Release))
		if !read.Found || read.Snapshot.Title != "Retained history restore" {
			t.Fatal("restore lost retained native history")
		}
		keys, err := store.ListOwnPersonalKeys(ctx, session, uuid.Nil, 25)
		must(err)
		must(store.FencePersonalKeyRelease(ctx, keys.Release))
		oldKeys, historyKeys := 0, 0
		for _, key := range keys.Items {
			if key.Status != "restore_disarmed" || len(key.Policy.Operations) != 1 {
				t.Fatal("restore changed original/history key policy")
			}
			switch key.Policy.Operations[0] {
			case PersonalKeyArticle:
				oldKeys++
			case PersonalKeyHistory:
				historyKeys++
			default:
				t.Fatal("restore invented key operation")
			}
		}
		if oldKeys != 1 || historyKeys != 1 {
			t.Fatal("restore lost original/history key tombstones")
		}
		connections, _, err := store.ListRemoteMCPConnections(ctx, site, credential.UserID, digest, uuid.Nil, 50)
		must(err)
		if len(connections) != 3 {
			t.Fatal("restore lost original/history grant metadata")
		}
		seen := map[EditorialMCPScope]bool{}
		for _, connection := range connections {
			seen[connection.Scope] = true
		}
		for _, scope := range []EditorialMCPScope{{ShareText: true}, {ShareFullRead: true, ShareSave: true}, {ShareFullRead: true, ShareHistory: true}} {
			if !seen[scope] {
				t.Fatal("restore widened original/history scope")
			}
		}
	}
	must(store.VerifyPersonalKeys(ctx))
	must(store.VerifyRemoteMCPState(ctx))
}
