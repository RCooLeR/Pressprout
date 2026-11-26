package storage

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestPatternRedirectMigrationContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "core", Key: "post", Label: "Post"}))
	actor, err := store.CreateSiteUser(ctx, site, "legacy-editor", "fixture-verifier", UserGrant{Role: "admin"}, true)
	check(err)
	const body = `{"format":"pressprout.blocks","version":1,"blocks":[]}`
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Legacy publication", Slug: "legacy-publication", Body: []byte(body)})
	check(err)
	state, err := store.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	change := PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: state.Version}
	const publishedPath = "/en/legacy-publication"
	_, err = store.Publish(ctx, PublishInput{PublicationChange: change, HostID: host, Revision: draft.Revision, Path: publishedPath, Visibility: "public"})
	check(err)

	// The legacy publication uses only tables present at version 201.
	// Bring its populated database back to that version before rehearsal.
	migrateUpgradeFixture(t, ctx, engine, dsn, 201)
	migrateUpgradeFixture(t, ctx, engine, dsn, 203)
	check(store.VerifyPatternRedirects(ctx))
	migrateUpgradeFixture(t, ctx, engine, dsn, 201)
	migrateUpgradeFixture(t, ctx, engine, dsn, 203)
	check(Migrate(ctx, engine, dsn))
	delivered, _, err := store.ResolvePublic(ctx, site, host, publishedPath)
	check(err)
	if delivered.ContentID != draft.ContentID {
		t.Fatal("the empty downgrade changed a preexisting route")
	}
	rule, err := store.SetPatternRedirect(ctx, site, host, 0, PatternRedirect{Source: "/en/earlier/*", Target: "/en/*", Status: 301})
	check(err)
	target, status, err := store.ResolvePatternRedirect(ctx, site, host, "/en/earlier/legacy-publication")
	check(err)
	if target != publishedPath || status != 301 {
		t.Fatalf("preexisting publication failed to resolve after upgrade: %q, %d", target, status)
	}
	check(store.RemovePatternRedirect(ctx, site, host, rule.Source, rule.Version))
	state, err = store.ContentStatus(ctx, site, draft.ContentID)
	check(err)
	change.ExpectedVersion = state.Version
	check(store.Unpublish(ctx, change))

	db, err := openPool(engine, dsn, true)
	check(err)
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	check(err)
	defer driver.Close()
	source, err := newCoreMigrationSource(engine)
	check(err)
	defer source.Close()
	// Running each embedded rollback directly leaves the test journal clean
	// when it rejects the retained data.
	for _, limit := range []struct {
		version uint
		message string
	}{{203, "retained pattern redirect withdrawals"}, {202, "retained pattern redirect versions"}} {
		down, _, err := source.ReadDown(limit.version)
		check(err)
		blocked := driver.Run(down)
		check(down.Close())
		if blocked == nil || !strings.Contains(blocked.Error(), limit.message) {
			t.Fatalf("migration %d failed to guard retained data: %v", limit.version, blocked)
		}
	}
	check(store.VerifyPatternRedirects(ctx))
	check(store.CheckSchema(ctx))
	t.Log("populated schema 201 upgraded; empty rollback preserved the legacy publication; guards rejected retained tombstones and withdrawals")
}
