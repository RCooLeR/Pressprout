package storage

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// v91–102 stored one local publication clock. These fixtures deliberately
// use that schema even when the current binary writes additional metadata.
func seedLegacyPublication(t *testing.T, ctx context.Context, s *Store, site, host uuid.UUID, snap Snapshot, path string, published time.Time) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, s.bind(query), args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE content_items SET publication_generation=1,concurrency_version=2 WHERE content_id=?", s.id(snap.ContentID))
	exec(`INSERT INTO published_items(content_id,site_id,type_id,locale,revision,title,host_id,canonical_path,visibility,published_at,publication_generation)
		SELECT content_id,site_id,type_id,locale,draft_revision,?,?,?,'public',?,1 FROM content_items WHERE content_id=?`,
		snap.Title, s.id(host), path, published, s.id(snap.ContentID))
	exec("INSERT INTO routes(site_id,host_id,normalized_path,content_id,kind) VALUES (?,?,?,?,'canonical')", s.id(site), s.id(host), path, s.id(snap.ContentID))
}

func seedLegacyDraft(t *testing.T, ctx context.Context, s *Store, in CreateDraftInput) Snapshot {
	t.Helper()
	if in.ContentID == uuid.Nil {
		in.ContentID = uuid.New()
	}
	group := uuid.New()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, s.bind(query), args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO translation_groups(translation_group_id,site_id,type_id,source_content_id) VALUES (?,?,?,?)",
		s.id(group), s.id(in.SiteID), s.id(in.TypeID), s.id(in.ContentID))
	exec("INSERT INTO content_items(content_id,site_id,type_id,locale,translation_group_id,owner_id,draft_revision) VALUES (?,?,?,?,?,?,1)",
		s.id(in.ContentID), s.id(in.SiteID), s.id(in.TypeID), in.Locale, s.id(group), s.id(in.OwnerID))
	fields, err := encodeFieldValues(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO article_revisions(content_id,revision,type_id,schema_version,title,slug,body,fields,editor_id,created_at) VALUES (?,1,?,1,?,?,?,?,?,?)",
		s.id(in.ContentID), s.id(in.TypeID), in.Title, in.Slug, string(in.Body), string(fields), s.id(in.EditorID), s.now().UTC())
	return Snapshot{ContentID: in.ContentID, TypeID: in.TypeID, Revision: 1, Title: in.Title}
}

func TestWordPressAttributionUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	migrateUpgradeFixture(t, ctx, engine, dsn, 102)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, typ, host, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), args...)
		check(err)
	}
	exec("INSERT INTO content_types(type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state) VALUES (?,?,'legacy','guide','Guide',1,'active')", store.id(typ), store.id(site))
	exec("INSERT INTO schema_versions(type_id,schema_version,definition) VALUES (?,1,'[]')", store.id(typ))
	const path = "/en/early-guide"
	input := WordPressImportInput{SourceKey: "upgrade", ExternalID: 12, Fingerprint: sha256.Sum256([]byte("original")),
		Draft: CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Slug: "early-guide", Title: "Early guide", Body: []byte("[]")}}
	legacy := input.Draft
	legacy.ContentID = WordPressContentID(site, input.SourceKey, input.ExternalID)
	snap := seedLegacyDraft(t, ctx, store, legacy)
	oldTime := time.Date(2024, 3, 6, 9, 10, 11, 0, time.UTC)
	seedLegacyPublication(t, ctx, store, site, host, snap, path, oldTime)
	exec("INSERT INTO wordpress_import_items(site_id,source_key,external_id,group_key,content_id,fingerprint,draft_revision,content_version) VALUES (?, ?, ?, '', ?, ?, 1, 2)",
		store.id(site), input.SourceKey, input.ExternalID, store.id(snap.ContentID), input.Fingerprint[:])
	for _, version := range []uint{104, 102, coreSchemaVersion} {
		migrateUpgradeFixture(t, ctx, engine, dsn, version)
	}
	read := func() PublishedItem {
		t.Helper()
		page, _, err := store.ResolvePublic(ctx, site, host, path)
		check(err)
		return page
	}
	if legacy := read(); !legacy.PublishedAt.Equal(oldTime) || !legacy.UpdatedAt.Equal(oldTime) {
		t.Fatalf("legacy publication clocks after upgrade: %+v", legacy)
	}
	// Identical WXR bytes can now supply a historical timestamp for the
	// first time. The operator must explicitly publish the repaired revision.
	input.Attribution.PublishedAt = time.Date(1999, 9, 2, 12, 5, 0, 0, time.UTC)
	repaired, err := store.ImportWordPressItem(ctx, input)
	check(err)
	if repaired.Action != "updated" || repaired.Revision != 2 || read().Revision != 1 || !read().PublishedAt.Equal(oldTime) {
		t.Fatalf("draft-only repair changed historical selection or failed to advance: %+v", repaired)
	}
	input.HostID, input.PublishPath = host, path
	published, err := store.ImportWordPressItem(ctx, input)
	check(err)
	nowPublic := read()
	if !published.Published || published.Revision != 2 || !nowPublic.PublishedAt.Equal(input.Attribution.PublishedAt) || !nowPublic.UpdatedAt.After(oldTime) {
		t.Fatalf("approved legacy repair did not split publication clocks: %+v, %+v", published, nowPublic)
	}
	replay, err := store.ImportWordPressItem(ctx, input)
	check(err)
	if replay.Action != "unchanged" || replay.Published || read().UpdatedAt != nowPublic.UpdatedAt {
		t.Fatal("unchanged replay rewrote the public revision or its last modification")
	}
	// Inspect each production down guard without dirtying the migration ledger.
	src, err := newCoreMigrationSource(engine)
	check(err)
	defer src.Close()
	pool, err := openPool(engine, dsn, true)
	check(err)
	defer pool.Close()
	driver, err := newCoreMigrationDriver(ctx, pool, engine, DefaultMigrationStatementTimeout)
	check(err)
	defer driver.Close()
	for _, guard := range []struct {
		version uint
		message string
	}{
		{104, "retained WordPress publication update times"}, {103, "retained WordPress revision attribution"},
	} {
		down, _, err := src.ReadDown(guard.version)
		check(err)
		err = driver.Run(down)
		down.Close()
		if err == nil || !strings.Contains(err.Error(), guard.message) {
			t.Fatalf("v%d down did not protect historic data: %v", guard.version, err)
		}
	}
}
