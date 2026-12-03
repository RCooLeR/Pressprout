package storage

import (
	"bytes"
	"github.com/google/uuid"
	"testing"
	"time"
)

func TestAnalyticsOperationsUpgrade(t *testing.T) {
	ctx, s, engine, dsn := openUpgradeFixture(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(Migrate(ctx, engine, dsn))
	s.now = func() time.Time { return sharedMCPClock }
	a := analyticsOperationSession(t, s, contractSite, "analytics-upgrade", UserGrant{Role: "admin"}, true)
	must(s.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "analytics", Key: "upgrade", Label: "Retained original"}))
	draft, err := s.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: a.ActorID, EditorID: a.ActorID, Locale: "en", Title: "Before exact operation sets", Body: []byte("[]")})
	must(err)
	issued, err := s.CreatePersonalKey(ctx, a, "article save history", PersonalKeyPolicy{Operations: []string{PersonalKeyArticle, PersonalKeySave, PersonalKeyHistory}, ExpiresAt: sharedMCPClock.Add(time.Hour)})
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := EditorialAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: a.ActorID, ExpectedEpoch: a.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: PersonalKeyArticle}
	read, err := s.ReadEditorialDraft(ctx, key, draft.ContentID)
	must(err)
	must(s.FenceEditorialDraftRelease(ctx, read.Release))
	// Construct the real schema295 shape with populated original credentials.
	migrateUpgradeFixture(t, ctx, engine, dsn, 295)
	drop, quote, family := "DROP CHECK ", quoteMigrationIdentifier, "mysql"
	if engine == PostgreSQL {
		drop = "DROP CONSTRAINT "
		quote = func(s string) string { return "\"" + s + "\"" }
		family = "postgres"
	}
	if engine == MariaDB {
		drop = "DROP CONSTRAINT "
	}
	_, err = s.db.ExecContext(ctx, "ALTER TABLE site_api_key_events "+drop+"site_api_key_event_actions_legacy, ADD CONSTRAINT restored_action_inventory CHECK(action IN ("+legacyPersonalKeyActions+"))")
	must(err)
	up, err := coreMigrations.ReadFile("migrations/" + family + "/000298_personal_key_operation_event_actions.up.sql")
	must(err)
	refuse := func() {
		t.Helper()
		delegate := &futureMigrationDriver{}
		driver := keyEventMigrationDriver{Driver: delegate, db: s.db, ctx: ctx, engine: engine}
		if err := driver.Run(bytes.NewReader(up)); err == nil || delegate.writes != 0 {
			t.Fatal("unowned action CHECK reached DDL")
		}
	}
	_, err = s.db.ExecContext(ctx, "ALTER TABLE site_api_key_events ADD CONSTRAINT ambiguous_action_inventory CHECK(action IN ("+legacyPersonalKeyActions+"))")
	must(err)
	refuse()
	_, err = s.db.ExecContext(ctx, "ALTER TABLE site_api_key_events "+drop+quote("ambiguous_action_inventory")+", "+drop+quote("restored_action_inventory"))
	must(err)
	refuse()
	_, err = s.db.ExecContext(ctx, "ALTER TABLE site_api_key_events ADD CONSTRAINT restored_action_inventory CHECK(action IN ("+legacyPersonalKeyActions+"))")
	must(err)
	must(Migrate(ctx, engine, dsn))
	read, err = s.ReadEditorialDraft(ctx, key, draft.ContentID)
	must(err)
	must(s.FenceEditorialDraftRelease(ctx, read.Release))
	for _, operation := range []string{PersonalKeyArticle, PersonalKeySave, PersonalKeyHistory} {
		record, err := s.readPersonalKey(ctx, s.db, contractSite, key.KeyID, "")
		must(err)
		if !record.policy.operations.Has(operation) || record.policy.operations.Versions()[operation] != 1 {
			t.Fatal("migration changed original key operation/version")
		}
	}
	generic := OperationAuthority(key)
	generic.Operation = "getAnalyticsSummary"
	if _, err := s.PrepareSiteOperation(ctx, generic, generic.Operation); err == nil {
		t.Fatal("migration silently expanded old key")
	}
	if engine == PostgreSQL {
		for _, table := range []string{"site_api_key_operations", "site_api_key_events", "remote_mcp_pending_operations", "remote_mcp_site_grant_operations"} {
			var collation string
			must(s.db.QueryRowContext(ctx, "SELECT c.collname FROM pg_attribute a JOIN pg_class t ON t.oid=a.attrelid JOIN pg_collation c ON c.oid=a.attcollation WHERE t.relname='"+table+"' AND a.attname='operation_id'").Scan(&collation))
			if collation != "C" {
				t.Fatal("operation IDs lack exact collation")
			}
		}
	}
	// A second empty-site-table down/up cycle exercises named table constraints.
	migrateUpgradeFixture(t, ctx, engine, dsn, 295)
	must(Migrate(ctx, engine, dsn))
	must(s.VerifyPersonalKeys(ctx))
	must(s.VerifyRemoteMCPState(ctx))
	newKey, err := s.CreatePersonalKey(ctx, a, "site reports", PersonalKeyPolicy{Operations: []string{"getAnalyticsSummary"}, ExpiresAt: sharedMCPClock.Add(time.Hour)})
	must(err)
	if newKey.Key.OperationVersions["getAnalyticsSummary"] != 1 {
		t.Fatal("new exact operation version missing")
	}
	checkGuardedDowngrade(t, s, "000296_personal_key_exact_operations", "verified pre-update backup")
	// A retained pending snapshot also guards removal before consent occurs.
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, [32]byte{1})
	must(err)
	_, err = s.CreateRemoteMCPPending(ctx, RemoteMCPPending{SiteID: contractSite, ID: uuid.New(), Generation: config.Generation, Configuration: config.Fingerprint, BrowserDigest: [32]byte{1}, ClientID: "upgrade-client", RedirectURI: "https://client.example/callback", Resource: "https://desk.example/mcp", Challenge: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", RequestedScopes: "admin:read"})
	must(err)
	checkGuardedDowngrade(t, s, "000299_remote_mcp_pending_operations", "verified pre-update backup")
}
