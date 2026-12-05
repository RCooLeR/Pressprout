package storage

import (
	"crypto/sha256"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDiscussionUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	migrateUpgradeFixture(t, ctx, engine, dsn, 105)
	site, typ, actor := uuid.New(), uuid.New(), uuid.New()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := store.db.ExecContext(ctx, store.bind(query), args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO content_types(type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state)
		VALUES (?,?,'upgrade','discussion','Discussion',1,'active')`, store.id(typ), store.id(site))
	exec("INSERT INTO schema_versions(type_id,schema_version,definition) VALUES (?,1,'[]')", store.id(typ))
	for _, key := range []string{hybridUpgradeKey, searchUpgradeKey} {
		exec("INSERT INTO storage_upgrades(upgrade_key,completed_at) VALUES (?,?)", key, store.now().UTC())
	}
	item := WordPressImportInput{SourceKey: "legacy-discussion", ExternalID: 100, Fingerprint: sha256.Sum256([]byte("existing")),
		Draft: CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en",
			Title: "Already imported", Slug: "already-imported", Body: []byte("[]")}}
	draft := item.Draft
	draft.ContentID = WordPressContentID(site, item.SourceKey, item.ExternalID)
	before := seedLegacyDraft(t, ctx, store, draft)
	exec(`INSERT INTO wordpress_import_items(site_id,source_key,external_id,group_key,content_id,fingerprint,draft_revision,content_version)
		VALUES (?,?,?,'',?,?,1,1)`, store.id(site), item.SourceKey, item.ExternalID, store.id(before.ContentID), item.Fingerprint[:])
	const roleID = "custom:editors"
	// Schema 105 stores read and edit as bits 1 and 2; schema 312 reads them
	// as content and SEO.
	legacy := []string{"content", "seo"}
	exec("INSERT INTO site_roles(site_id,role_id,label,capabilities,version) VALUES (?,?,'Editors',3,1)", store.id(site), roleID)
	checkLegacy := func(t *testing.T) {
		t.Helper()
		role, err := store.SiteRole(ctx, site, roleID)
		if err != nil || role.Version != 1 || !slices.Equal(role.Capabilities, legacy) {
			t.Fatalf("upgraded existing custom role: %+v, %v", role, err)
		}
		revision, err := store.GetRevision(ctx, before.ContentID, typ, 1)
		if err != nil || revision.Title != draft.Title {
			t.Fatalf("upgraded existing article: %+v, %v", revision, err)
		}
	}
	tables := []string{"discussion_comments", "discussion_policies", "discussion_moderation_audit"}
	for i := range tables {
		boundary := uint(106 + i)
		t.Run("resume_from_"+strconv.FormatUint(uint64(boundary), 10), func(t *testing.T) {
			migrateUpgradeFixture(t, ctx, engine, dsn, boundary)
			version, dirty, count, err := readCoreJournal(ctx, store.db)
			if err != nil || version != int64(boundary) || dirty || count != 1 {
				t.Fatalf("migration stopped at version=%d dirty=%v count=%d, error=%v", version, dirty, count, err)
			}
			checkLegacy(t)
			for index, table := range tables {
				var rows int
				err := store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&rows)
				if index <= i && (err != nil || rows != 0) || index > i && !missingTable(err) {
					t.Fatalf("at version %d table %s has %d rows, error=%v", boundary, table, rows, err)
				}
			}
			if err := Migrate(ctx, engine, dsn); err != nil {
				t.Fatal(err)
			}
			if err := store.CheckSchema(ctx); err != nil {
				t.Fatal(err)
			}
			checkLegacy(t)
			if i < len(tables)-1 {
				migrateUpgradeFixture(t, ctx, engine, dsn, 105)
			}
		})
		if t.Failed() {
			return
		}
	}
	capabilities := append(legacy, "discussion")
	updated, err := store.SetSiteRole(ctx, site, roleID, "Editors", capabilities, 1)
	if err != nil || updated.Version != 2 || !slices.Equal(updated.Capabilities, capabilities) {
		t.Fatalf("granting discussion moderation after upgrade: %+v, %v", updated, err)
	}
	if open, err := store.DiscussionOpen(ctx, site, before.ContentID); err != nil || open {
		t.Fatalf("pre-upgrade article did not default to closed: %v, %v", open, err)
	}
	snapshot := DiscussionSnapshot{SiteID: site, SourceKey: item.SourceKey, ExternalID: item.ExternalID, CommentStatus: "closed",
		Comments: []DiscussionSourceComment{{ExternalID: 800, Status: DiscussionApproved, Kind: DiscussionCommentKind,
			AuthorName: "Reader", Body: "Existing discussion", CreatedAt: time.Date(2022, 1, 4, 10, 0, 0, 0, time.UTC)}}}
	if result, err := store.ImportDiscussion(ctx, snapshot); err != nil || result.Created != 1 {
		t.Fatalf("existing source checkpoint could not import discussion: %+v, %v", result, err)
	}
	id := discussionCommentID(before.ContentID, snapshot.Comments[0].ExternalID)
	if _, err := store.ModerateDiscussion(ctx, DiscussionModeration{SiteID: site, ContentID: before.ContentID, ID: id,
		ActorID: actor, Status: DiscussionPending, ExpectedVersion: 1}); err != nil {
		t.Fatal(err)
	}
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	pool, err := openPool(engine, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	driver, err := newCoreMigrationDriver(ctx, pool, engine, DefaultMigrationStatementTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	// Exercise each guard without asking the migration runner to dirty the journal.
	for _, version := range []uint{109, 108, 107, 106} {
		down, _, err := source.ReadDown(version)
		if err != nil {
			t.Fatal(err)
		}
		err = driver.Run(down)
		down.Close()
		if err == nil || !strings.Contains(err.Error(), "retained discussion state requires a verified pre-update backup") {
			t.Fatalf("downgrade of version %d did not protect discussion state: %v", version, err)
		}
	}
	if err := store.VerifyContentSelections(ctx); err != nil {
		t.Fatal(err)
	}
	if after, err := store.ImportWordPressItem(ctx, item); err != nil || after.Action != "unchanged" || after.Version != 1 ||
		after.Revision != before.Revision || after.ContentID != before.ContentID {
		t.Fatalf("discussion changed the article import checkpoint: %+v, %v", after, err)
	}
}
