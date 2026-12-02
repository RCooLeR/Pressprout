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

func TestEditorialHistoryUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(ctx, engine, dsn); err != nil {
		version, dirty, count, journalErr := readCoreJournal(ctx, store.db)
		t.Fatalf("history setup migration failed at version %d (dirty=%t, journal_rows=%d, journal_read_ok=%t): %v", version, dirty, count, journalErr == nil, err)
	}
	store.now = func() time.Time { return sharedMCPClock }
	actor, err := store.CreateSiteUser(ctx, contractSite, "history-upgrade", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "history", Key: "article", Label: "Article"}))
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Legacy history", Body: []byte("[]")})
	must(err)
	digest := sha256.Sum256([]byte("history upgrade session"))
	must(store.CreateUserSession(ctx, contractSite, actor, 1, digest, sharedMCPClock.Add(time.Hour)))
	session := EditorialAuthority{Kind: EditorialSession, SiteID: contractSite, ActorID: actor, SessionDigest: digest}
	issued, err := store.CreatePersonalKey(ctx, session, "legacy read", PersonalKeyPolicy{Operations: []string{PersonalKeyArticle}, ExpiresAt: sharedMCPClock.Add(time.Hour)})
	must(err)
	_, keyDigest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := EditorialAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: actor, KeyID: issued.Key.ID, KeyDigest: keyDigest, KeyVersion: 1, Operation: PersonalKeyArticle}
	oldRead, err := store.ReadEditorialDraft(ctx, key, draft.ContentID)
	must(err)
	must(store.FenceEditorialDraftRelease(ctx, oldRead.Release))
	config, err := store.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("history upgrade configuration")))
	must(err)
	legacy := issueSharedMCPFixture(t, ctx, store, session, draft.ContentID, config, EditorialMCPScope{ShareFullRead: true}, [32]byte{})
	migrateUpgradeFixture(t, ctx, engine, dsn, 292)
	if engine == MariaDB {
		up, err := coreMigrations.ReadFile("migrations/mysql/000293_personal_key_history_operations.up.sql")
		must(err)
		for _, definition := range []string{"VARBINARY(32) NOT NULL", "VARBINARY(16) NOT NULL DEFAULT 'article'", "VARBINARY(16) NOT NULL COMMENT 'retained metadata'"} {
			_, err = store.db.ExecContext(ctx, "ALTER TABLE site_api_key_operations DROP CONSTRAINT site_api_key_history_operations_legacy, MODIFY COLUMN operation_id "+definition+" CHECK(operation_id IN ('article','save'))")
			must(err)
			delegate := &futureMigrationDriver{}
			driver := mysqlMigrationDriver{Driver: delegate, db: store.db, ctx: ctx, engine: engine}
			if err := driver.Run(bytes.NewReader(up)); err == nil || delegate.writes != 0 {
				t.Fatal("unowned inline operation column reached DDL")
			}
			_, err = store.db.ExecContext(ctx, "ALTER TABLE site_api_key_operations MODIFY COLUMN operation_id VARBINARY(16) NOT NULL, ADD CONSTRAINT site_api_key_history_operations_legacy CHECK(operation_id IN ('article','save'))")
			must(err)
		}
	}
	// Restored CHECK names are not stable; only the exact owned expression may
	// be selected. Missing or ambiguous definitions must never reach DDL.
	family := "mysql"
	drop := "DROP CHECK "
	quote := quoteMigrationIdentifier
	if engine == PostgreSQL {
		family = "postgres"
		drop = "DROP CONSTRAINT "
		quote = func(name string) string { return "\"" + name + "\"" }
	}
	if engine == MariaDB {
		drop = "DROP CONSTRAINT "
	}
	for _, owned := range []struct{ table, migration, legacy, clause string }{
		{"site_api_key_operations", "000293_personal_key_history_operations", "site_api_key_history_operations_legacy", "CHECK(operation_id IN ('article','save'))"},
		{"site_api_key_events", "000294_personal_key_history_events", "site_api_key_history_events_legacy", "CHECK(operation_id IN ('','article','save','unsupported'))"},
	} {
		renamed := "restored_" + owned.table
		_, err := store.db.ExecContext(ctx, "ALTER TABLE "+owned.table+" "+drop+quote(owned.legacy)+", ADD CONSTRAINT "+quote(renamed)+" "+owned.clause)
		must(err)
		up, err := coreMigrations.ReadFile("migrations/" + family + "/" + owned.migration + ".up.sql")
		must(err)
		refuse := func() {
			t.Helper()
			if engine == PostgreSQL {
				if _, err := store.db.ExecContext(ctx, string(up)); err == nil {
					t.Fatal("ambiguous/missing CHECK executed migration")
				}
			} else {
				delegate := &futureMigrationDriver{}
				driver := mysqlMigrationDriver{Driver: delegate, db: store.db, ctx: ctx, engine: engine}
				if err := driver.Run(bytes.NewReader(up)); err == nil || delegate.writes != 0 {
					t.Fatal("ambiguous/missing CHECK reached driver")
				}
			}
		}
		_, err = store.db.ExecContext(ctx, "ALTER TABLE "+owned.table+" ADD CONSTRAINT duplicate_history_scopes "+owned.clause)
		must(err)
		refuse()
		_, err = store.db.ExecContext(ctx, "ALTER TABLE "+owned.table+" "+drop+"duplicate_history_scopes, "+drop+quote(renamed))
		must(err)
		refuse()
		_, err = store.db.ExecContext(ctx, "ALTER TABLE "+owned.table+" ADD CONSTRAINT "+quote(renamed)+" "+owned.clause)
		must(err)
	}
	must(Migrate(ctx, engine, dsn))
	if _, err := store.ReadEditorialDraft(ctx, key, draft.ContentID); err != nil {
		t.Fatal("upgrade changed original read key")
	}
	key.Operation = PersonalKeyHistory
	if _, err := store.ReadEditorialRevisions(ctx, key, draft.ContentID, 0, 20); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("upgrade elevated old key")
	}
	oldOAuth := sharedMCPNativeAuthority(t, store, legacy, PersonalKeyHistory)
	if _, err := store.ReadEditorialRevisions(ctx, oldOAuth, draft.ContentID, 0, 20); !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("upgrade elevated old native OAuth")
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, 292)
	must(Migrate(ctx, engine, dsn))
	pending, err := store.CreateRemoteMCPPending(ctx, RemoteMCPPending{SiteID: contractSite, ID: uuid.New(), Configuration: config.Fingerprint, Generation: config.Generation, BrowserDigest: sha256.Sum256([]byte("history pending")), ClientID: "history-client", RedirectURI: "https://client.example/callback", Resource: "https://desk.example/mcp", Challenge: strings.Repeat("A", 43), RequestedScopes: "article:full-read article:history"})
	must(err)
	checkGuardedDowngrade(t, store, "000295_remote_mcp_history", "verified pre-update backup")
	must(store.DenyRemoteMCPPending(ctx, contractSite, pending.ID, pending.BrowserDigest, config.Fingerprint, config.Generation))
	issueSharedMCPFixture(t, ctx, store, session, draft.ContentID, config, EditorialMCPScope{ShareFullRead: true, ShareHistory: true}, [32]byte{})
	checkGuardedDowngrade(t, store, "000295_remote_mcp_history", "verified pre-update backup")
	must(store.VerifyPersonalKeys(ctx))
	must(store.VerifyRemoteMCPState(ctx))
}
