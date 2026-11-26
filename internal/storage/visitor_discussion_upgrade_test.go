package storage

import (
	"crypto/sha256"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestVisitorDiscussionUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	migrateUpgradeFixture(t, ctx, engine, dsn, 109)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), args...)
		must(err)
	}
	for _, key := range []string{hybridUpgradeKey, searchUpgradeKey} {
		exec("INSERT INTO storage_upgrades (upgrade_key,completed_at) VALUES (?,?)", key, store.now().UTC())
	}
	site, typ, actor, host := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO content_types (type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state)
		VALUES (?,?,'upgrade','article','Article',1,'active')`, store.id(typ), store.id(site))
	exec("INSERT INTO schema_versions (type_id,schema_version,definition) VALUES (?,1,'[]')", store.id(typ))
	item := WordPressImportInput{SourceKey: "legacy-visitor-discussion", ExternalID: 101,
		Fingerprint: sha256.Sum256([]byte("legacy article")), Draft: CreateDraftInput{SiteID: site, TypeID: typ,
			OwnerID: actor, EditorID: actor, Locale: "en", Title: "Legacy article", Slug: "legacy-article", Body: []byte("[]")}}
	draft := item.Draft
	draft.ContentID = WordPressContentID(site, item.SourceKey, item.ExternalID)
	article := seedLegacyDraft(t, ctx, store, draft)
	draft.ContentID, draft.Locale = uuid.New(), "fr"
	other := seedLegacyDraft(t, ctx, store, draft)
	seedLegacyPublication(t, ctx, store, site, host, article, "/en/legacy-article", store.now().UTC())
	exec("UPDATE published_items SET updated_at=published_at WHERE content_id=?", store.id(article.ContentID))
	exec(`INSERT INTO wordpress_import_items (site_id,source_key,external_id,group_key,content_id,fingerprint,draft_revision,content_version)
		VALUES (?,?,?,'',?,?,1,2)`, store.id(site), item.SourceKey, item.ExternalID, store.id(article.ContentID), item.Fingerprint[:])

	// Populate the shape written by schema 109 before the version and override
	// columns exist. The source columns reference the real importer checkpoint.
	const legacyBody = "Already approved source comment"
	const legacyExternalID = 501
	legacyID := discussionCommentID(article.ContentID, legacyExternalID)
	fingerprint := sha256.Sum256([]byte(legacyBody))
	exec("INSERT INTO discussion_policies (site_id,content_id,comments_open) VALUES (?,?,?)", store.id(site), store.id(article.ContentID), true)
	exec(`INSERT INTO discussion_comments (site_id,content_id,comment_id,status,kind,author_name,body,created_at,version,
		source_key,source_post_id,source_comment_id,source_fingerprint)
		VALUES (?,?,?,?,?,?,?,?,1,?,?,?,?)`, store.id(site), store.id(article.ContentID), store.id(legacyID),
		DiscussionApproved, DiscussionCommentKind, "Source author", legacyBody, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		item.SourceKey, item.ExternalID, legacyExternalID, fingerprint[:])

	checkJournal := func(boundary uint) {
		t.Helper()
		version, dirty, count, err := readCoreJournal(ctx, store.db)
		if err != nil || version != int64(boundary) || dirty || count != 1 {
			t.Fatalf("schema %d journal returned version=%d dirty=%v count=%d, error=%v", boundary, version, dirty, count, err)
		}
	}
	checkLegacy := func() {
		t.Helper()
		page, err := store.ReadPublicDiscussion(ctx, site, host, article.ContentID, nil, 20)
		if err != nil || !page.Open || len(page.Comments) != 1 || page.Comments[0].ID != legacyID || page.Comments[0].Body != legacyBody {
			t.Fatalf("legacy discussion changed: %+v, %v", page, err)
		}
	}
	checkJournal(109)
	checkLegacy()
	for _, boundary := range []uint{110, 111, 112, 113} {
		migrateUpgradeFixture(t, ctx, engine, dsn, boundary)
		checkJournal(boundary)
		checkLegacy()
		policy, err := store.GetDiscussionPolicy(ctx, site, article.ContentID)
		if err != nil || policy != (DiscussionPolicy{CommentsOpen: true, Version: 1}) {
			t.Fatalf("legacy policy at schema %d: %+v, %v", boundary, policy, err)
		}
		absent, err := store.GetDiscussionPolicy(ctx, site, other.ContentID)
		if err != nil || absent != (DiscussionPolicy{}) {
			t.Fatalf("missing policy at schema %d: %+v, %v", boundary, absent, err)
		}
	}

	// A downgrade is safe while all populated state is expressible in 109.
	migrateUpgradeFixture(t, ctx, engine, dsn, 109)
	checkJournal(109)
	checkLegacy()
	must(Migrate(ctx, engine, dsn))
	checkJournal(coreSchemaVersion)
	must(store.CheckSchema(ctx))
	checkLegacy()
	checkpoint, err := store.ImportWordPressItem(ctx, item)
	if err != nil || checkpoint.Action != "unchanged" || checkpoint.ContentID != article.ContentID || checkpoint.Revision != article.Revision {
		t.Fatalf("article checkpoint changed across upgrade and rollback: %+v, %v", checkpoint, err)
	}

	rates, err := store.SetDiscussionRatePolicy(ctx, site, 0, 1, 1)
	must(err)
	submission := DiscussionSubmission{SiteID: site, HostID: host, ContentID: article.ContentID,
		ParentID: legacyID, RequestID: uuid.New(), AuthorName: "Visitor", Body: "New pending reply", ClientIP: netip.MustParseAddr("192.0.2.10")}
	must(store.SubmitDiscussion(ctx, submission))
	must(store.Close())
	store, err = Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { store.Close() })
	must(store.CheckSchema(ctx))
	savedRates, err := store.GetDiscussionRatePolicy(ctx, site)
	if err != nil || savedRates != rates {
		t.Fatalf("rate settings after restart: %+v, %v", savedRates, err)
	}
	must(store.SubmitDiscussion(ctx, submission))
	distinct := submission
	distinct.RequestID, distinct.Body = uuid.New(), "Second reply in the same window"
	if err := store.SubmitDiscussion(ctx, distinct); !errors.Is(err, ErrDiscussionRateLimited) {
		t.Fatalf("rate usage after restart: %v", err)
	}
	pending, err := store.ListDiscussion(ctx, DiscussionQuery{SiteID: site, ContentID: article.ContentID, Status: DiscussionPending})
	if err != nil || len(pending.Comments) != 1 || pending.Comments[0].ParentID != legacyID || pending.Comments[0].Body != submission.Body {
		t.Fatalf("pending reply after restart and replay: %+v, %v", pending, err)
	}
	checkLegacy()

	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	pool, err := openPool(engine, dsn, true)
	must(err)
	defer pool.Close()
	driver, err := newCoreMigrationDriver(ctx, pool, engine, DefaultMigrationStatementTimeout)
	must(err)
	defer driver.Close()
	// Probe the version 113 guard directly so an expected rejection leaves the
	// migration journal clean and the live state can be checked again.
	down, _, err := source.ReadDown(113)
	must(err)
	defer down.Close()
	if err := driver.Run(down); err == nil || !strings.Contains(err.Error(), "discussion state requires a verified pre-update backup") {
		t.Fatalf("downgrade did not protect visitor discussion state: %v", err)
	}
	checkJournal(coreSchemaVersion)
	must(store.SubmitDiscussion(ctx, submission))
}
