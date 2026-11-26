package storage

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestWordPressEventFeedDowngradeGuard(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(Migrate(ctx, engine, dsn))
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	actor, err := store.CreateSiteUser(ctx, site, "event-upgrade", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "events", Key: "event", Label: "Event"}))
	const sourceKey = "upgrade-fixture"
	_, err = store.ImportWordPressItem(ctx, WordPressImportInput{SourceKey: sourceKey, ExternalID: 1,
		Fingerprint: sha256.Sum256([]byte("event")), HostID: host, PublishPath: "/en/event",
		Draft: CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: "en", Slug: "event", Title: "Event", Body: []byte("[]")},
	})
	must(err)
	// Existing content must survive adding and removing unconfigured Event feeds.
	for _, version := range []uint{215, 217, 215, coreSchemaVersion} {
		migrateUpgradeFixture(t, ctx, engine, dsn, version)
	}
	must(store.ImportWordPressEventFeed(ctx, WordPressFeedImport{SiteID: site, HostID: host, TypeID: kind,
		SourceKey: sourceKey, AtomFeedID: "urn:test:event-feed", Items: []WordPressFeedIdentity{
			{ExternalID: 1, RSSGUID: "test-event", AtomID: "urn:test:event"},
		}}, WordPressEventFeedMapping{}))
	db, err := openPool(engine, dsn, true)
	must(err)
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	must(err)
	defer driver.Close()
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	// Use the exact down statements without intentionally dirtying the journal.
	for _, version := range []uint{217, 216} {
		down, _, err := source.ReadDown(version)
		must(err)
		err = driver.Run(down)
		must(down.Close())
		if err == nil || !strings.Contains(err.Error(), "retained WordPress Event feed data") {
			t.Fatalf("migration %d downgrade did not guard Event feeds: %v", version, err)
		}
	}
	must(store.CheckSchema(ctx))
	must(store.verifyWordPressEventFeed(ctx))
	t.Log("schema 215 content survived unconfigured rollback and both configured downgrade guards")
}
