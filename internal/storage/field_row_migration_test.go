package storage

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestFieldRowBlockMigrationContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, kind := uuid.New(), uuid.New()
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "upgrade", Key: "field-row", Label: "Field row"}))
	actor, err := store.CreateSiteUser(ctx, site, "legacy-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	check(err)
	// A historical core type or a nested source attribute must stay inert.
	block := uuid.NewString()
	historical := fmt.Sprintf(`{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":%q,"type":"core.field-row","version":1,"attrs":{"field_row_blocks":[]}}]}`, block)
	active := fmt.Sprintf(`{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":%q,"type":"core.field-row","version":1,"attrs":{"field_id":%q,"row_id":%q}}],"field_row_blocks":[%q]}`,
		block, uuid.NewString(), uuid.NewString(), block)
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Retained draft", Slug: "retained-draft", Body: []byte(historical)})
	check(err)
	migrateUpgradeFixture(t, ctx, engine, dsn, 213)
	check(Migrate(ctx, engine, dsn))
	after, err := store.GetRevision(ctx, draft.ContentID, kind, draft.Revision)
	check(err)
	if string(after.Body) != string(draft.Body) {
		t.Fatal("format upgrade changed an older opaque block")
	}

	db, err := openPool(engine, dsn, true)
	check(err)
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	check(err)
	defer driver.Close()
	source, err := newCoreMigrationSource(engine)
	check(err)
	defer source.Close()
	checkGuard := func(retained string) {
		t.Helper()
		down, _, err := source.ReadDown(214)
		check(err)
		// Exercise the exact guard without intentionally dirtying the journal.
		blocked := driver.Run(down)
		check(down.Close())
		if retained == "" {
			check(blocked)
			return
		}
		if blocked == nil || !strings.Contains(blocked.Error(), "retained native field-row blocks") {
			t.Fatalf("downgrade did not guard %s: %v", retained, blocked)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), args...)
		check(err)
	}
	next, err := store.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: draft.Version, Title: draft.Title, Slug: draft.Slug, Body: []byte(active)})
	check(err)
	_, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: draft.ContentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: next.Version, Title: draft.Title, Slug: draft.Slug, Body: []byte(historical)})
	check(err)
	checkGuard("an unpublished historical revision")
	exec(`UPDATE article_revisions SET body=? WHERE content_id=? AND revision=?`, historical, store.id(draft.ContentID), next.Revision)

	sourceSite, sourceContent := store.id(uuid.New()), store.id(uuid.New())
	siteID, target, operator := store.id(site), store.id(draft.ContentID), store.id(actor)
	exec(`INSERT INTO content_promotion_links (site_id,source_site_id,source_content_id,target_content_id,source_revision,source_document,override_paths)
		VALUES (?,?,?,?,1,?,'[]')`, siteID, sourceSite, sourceContent, target, fmt.Sprintf(`{"body":%s}`, historical))
	checkGuard("")
	exec(`UPDATE content_promotion_links SET source_document=? WHERE site_id=? AND target_content_id=?`,
		fmt.Sprintf(`{"body":%s}`, active), siteID, target)
	checkGuard("a stored promotion baseline")
	exec(`UPDATE content_promotion_links SET source_document=? WHERE site_id=? AND target_content_id=?`,
		fmt.Sprintf(`{"body":%s}`, historical), siteID, target)

	exec(`INSERT INTO content_syndication_subscriptions
		(site_id,content_id,source_site_id,source_content_id,source_locale,source_public_key,state,version,latest_generation,accepted_generation,consented_by)
		VALUES (?,?,?,?,'en',?,'active',1,1,1,?)`, siteID, target, sourceSite, sourceContent, strings.Repeat("0", 64), operator)
	packet := func(document, base string) string {
		return fmt.Sprintf(`{"package":{"entries":[{"document":{"body":%s},"base":{"body":%s}}]}}`, document, base)
	}
	exec(`INSERT INTO content_syndication_updates (site_id,content_id,source_generation,source_revision,kind,state,payload,fingerprint,submitted_by)
		VALUES (?,?,1,1,'content','pending',?,?,?)`, siteID, target, packet(historical, historical), strings.Repeat("0", 64), operator)
	checkGuard("")
	for _, item := range []struct{ scope, payload string }{
		{"a queued syndication document", packet(active, historical)},
		{"a queued syndication baseline", packet(historical, active)},
	} {
		exec(`UPDATE content_syndication_updates SET payload=? WHERE site_id=? AND content_id=?`, item.payload, siteID, target)
		checkGuard(item.scope)
	}
	check(store.CheckSchema(ctx))
	t.Log("213 upgrade and empty rollback preserve opaque blocks; retained revisions, promotion baselines and syndication documents guard downgrade")
}
