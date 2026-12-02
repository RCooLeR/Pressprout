package storage

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRemoteMCPSharedDraftUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(Migrate(ctx, engine, dsn))
	store.now = func() time.Time { return sharedMCPClock }
	actor, err := store.CreateSiteUser(ctx, contractSite, "shared-upgrade", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "shared", Key: "article", Label: "Upgrade article"}))
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Retained legacy article", Body: []byte("[]")})
	must(err)
	digest := sha256.Sum256([]byte("shared upgrade session"))
	must(store.CreateUserSession(ctx, contractSite, actor, 1, digest, sharedMCPClock.Add(time.Hour)))
	session := EditorialAuthority{Kind: EditorialSession, SiteID: contractSite, ActorID: actor, SessionDigest: digest}
	config, err := store.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("shared upgrade configuration")))
	must(err)
	legacy := issueSharedMCPFixture(t, ctx, store, session, draft.ContentID, config, EditorialMCPScope{ShareText: true}, [32]byte{})
	// Removing unused optional columns constructs the exact prior legacy row
	// shape while retaining its real native article, session, token and expiry.
	migrateUpgradeFixture(t, ctx, engine, dsn, 289)
	quote := quoteMigrationIdentifier
	drop := "DROP CHECK "
	if engine == PostgreSQL {
		quote = func(name string) string {
			return string(rune(34)) + strings.ReplaceAll(name, string(rune(34)), strings.Repeat(string(rune(34)), 2)) + string(rune(34))
		}
		drop = "DROP CONSTRAINT "
	} else if engine == MariaDB {
		drop = "DROP CONSTRAINT "
	}
	oldName := "remote_mcp_legacy_scopes"
	const renamed = "renamed_remote_mcp_legacy_scopes"
	const clause = "CHECK (share_text OR share_seo OR share_media)"
	_, err = store.db.ExecContext(ctx, "ALTER TABLE remote_mcp_grants "+drop+quote(oldName)+", ADD CONSTRAINT "+quote(renamed)+" "+clause)
	must(err)
	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	}
	up, err := coreMigrations.ReadFile("migrations/" + family + "/000290_remote_mcp_shared_scopes.up.sql")
	must(err)
	refused := func() {
		t.Helper()
		if engine == PostgreSQL {
			if _, err := store.db.ExecContext(ctx, string(up)); err == nil {
				t.Fatal("ambiguous/missing owned constraint executed migration")
			}
		} else {
			delegate := &futureMigrationDriver{}
			driver := mysqlMigrationDriver{Driver: delegate, db: store.db, ctx: ctx, engine: engine}
			if err := driver.Run(bytes.NewReader(up)); err == nil || delegate.writes != 0 {
				t.Fatal("ambiguous/missing CHECK reached DDL")
			}
		}
	}
	_, err = store.db.ExecContext(ctx, "ALTER TABLE remote_mcp_grants ADD CONSTRAINT duplicated_remote_mcp_scopes "+clause)
	must(err)
	refused()
	_, err = store.db.ExecContext(ctx, "ALTER TABLE remote_mcp_grants "+drop+"duplicated_remote_mcp_scopes, "+drop+quote(renamed))
	must(err)
	refused()
	_, err = store.db.ExecContext(ctx, "ALTER TABLE remote_mcp_grants ADD CONSTRAINT "+quote(renamed)+" "+clause)
	must(err)
	must(Migrate(ctx, engine, dsn))
	read, err := store.ReadRemoteMCP(ctx, legacy.authority)
	must(err)
	if read.Title != draft.Title || read.Scope.ShareFullRead || read.Scope.ShareSave {
		t.Fatal("migration changed legacy projection or elevated it")
	}
	var retainedDigest []byte
	var format int
	must(store.db.QueryRowContext(ctx, store.bind("SELECT token_digest,grant_format FROM remote_mcp_grants WHERE site_id=? AND grant_id=?"), store.id(contractSite), store.id(legacy.id)).Scan(&retainedDigest, &format))
	if !bytes.Equal(retainedDigest, legacy.authority.TokenDigest[:]) || format != remoteMCPLegacyGrantFormat {
		t.Fatal("migration rewrote legacy token identity")
	}
	native := sharedMCPNativeAuthority(t, store, legacy, PersonalKeyArticle)
	if _, err := store.ReadEditorialDraft(ctx, native, draft.ContentID); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("upgraded legacy token became native")
	}
	// A legacy-only populated installation can roll back and re-up without losing
	// any original token/session/article fact; native permission rows cannot.
	migrateUpgradeFixture(t, ctx, engine, dsn, 289)
	must(Migrate(ctx, engine, dsn))
	_, err = store.ReadRemoteMCP(ctx, legacy.authority)
	must(err)
	browser := sha256.Sum256([]byte("native upgrade browser"))
	pending, err := store.CreateRemoteMCPPending(ctx, RemoteMCPPending{SiteID: contractSite, ID: uuid.New(), Configuration: config.Fingerprint, Generation: config.Generation, BrowserDigest: browser, ClientID: "shared-desktop", RedirectURI: "https://client.example/callback", Resource: legacy.authority.Resource, Challenge: strings.Repeat("A", 43), RequestedScopes: "article:full-read article:save"})
	must(err)
	checkGuardedDowngrade(t, store, "000290_remote_mcp_shared_scopes", "verified pre-update backup")
	must(store.DenyRemoteMCPPending(ctx, contractSite, pending.ID, browser, config.Fingerprint, config.Generation))
	issueSharedMCPFixture(t, ctx, store, session, draft.ContentID, config, EditorialMCPScope{ShareFullRead: true, ShareSave: true}, [32]byte{})
	checkGuardedDowngrade(t, store, "000290_remote_mcp_shared_scopes", "verified pre-update backup")
	must(store.VerifyRemoteMCPState(ctx))
}
