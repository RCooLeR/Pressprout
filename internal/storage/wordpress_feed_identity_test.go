package storage

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestWordPressFeedIdentityValidation(t *testing.T) {
	id := uuid.New()
	for _, tc := range []struct {
		value string
		rss   bool
		atom  bool
	}{
		{"tag:site.example,2020:文章", true, true},
		{"https://例え.example/%23?q=a#part", true, true},
		{id.URN(), true, true},
		{WordPressNativeFeedID(id), false, false},
		{"  opaque GUID with spaces  ", true, false},
		{"../relative", true, false},
		{"tag:example.com,2024:bad%xy", true, false},
		{"https://example.com/#bad#fragment", true, false},
		{"https://[2001:db8::1]/atom", true, true},
		{"https://example.com/path[1]", true, false},
		{"https://example.com/\uE000", true, false},
		{"https://example.com/?value=\uE000", true, true},
		{"  ", false, false},
		{"tag:bad\x00", false, false},
		{"bad\xff", false, false},
		{strings.Repeat("é", 1024), true, false},
		{strings.Repeat("é", 1025), false, false},
	} {
		if rss, atom := ValidWordPressRSSGUID(tc.value), ValidWordPressAtomID(tc.value); rss != tc.rss || atom != tc.atom {
			t.Errorf("%q returned valid RSS=%t Atom=%t, want %t/%t", tc.value, rss, atom, tc.rss, tc.atom)
		}
	}
}

func TestWordPressFeedIdentityUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, 168)
	site, host, post, page, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	const source = "legacy"
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), args...)
		must(err)
	}
	for key, kind := range map[string]uuid.UUID{"post": post, "page": page} {
		exec("INSERT INTO content_types(type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state) VALUES (?,?,'core',?,?,1,'active')",
			store.id(kind), store.id(site), key, key)
		exec("INSERT INTO schema_versions(type_id,schema_version,definition) VALUES (?,1,'[]')", store.id(kind))
	}
	exec(`INSERT INTO reading_settings(site_id,host_id,version,default_locale,locales) VALUES (?,?,1,'en','[{"locale":"en"}]')`,
		store.id(site), store.id(host))
	var published []uuid.UUID
	now := store.now().UTC().Truncate(time.Microsecond)
	for externalID, kind := range []uuid.UUID{post, post, post, post, page, post} {
		externalID++
		slug := fmt.Sprintf("legacy-%d", externalID)
		snap := seedLegacyDraft(t, ctx, store, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor,
			EditorID: actor, Locale: "en", Slug: slug, Title: slug, Body: []byte("[]")})
		seedLegacyPublication(t, ctx, store, site, host, snap, "/en/"+slug, now)
		exec("UPDATE published_items SET updated_at=published_at,noimageindex=FALSE WHERE content_id=?", store.id(snap.ContentID))
		published = append(published, snap.ContentID)
		if externalID == 6 {
			continue
		}
		hash := sha256.Sum256([]byte(slug))
		exec(`INSERT INTO wordpress_import_items(site_id,source_key,external_id,group_key,content_id,fingerprint,draft_revision,content_version)
			VALUES (?, ?, ?, '', ?, ?, 1, 2)`, store.id(site), source, externalID, store.id(snap.ContentID), hash[:])
	}
	for _, version := range []uint{coreSchemaVersion, 168, coreSchemaVersion} {
		migrateUpgradeFixture(t, ctx, engine, dsn, version)
	}
	member := func(post int, expected bool) {
		t.Helper()
		var current bool
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT wordpress_feed_member FROM published_items WHERE content_id=?`),
			store.id(published[post-1])).Scan(&current))
		if current != expected {
			t.Fatalf("publication %d membership = %t, want %t", post, current, expected)
		}
	}
	member(1, false)
	member(6, true)

	capture := WordPressFeedImport{SiteID: site, HostID: host, TypeID: post, SourceKey: source,
		AtomFeedID: "https://legacy.example/atom/"}
	first := WordPressFeedIdentity{1, "legacy-é", true, "tag:legacy.example,2020:É"}
	second := WordPressFeedIdentity{2, "legacy-é ", false, "tag:legacy.example,2020:é"}
	third := WordPressFeedIdentity{3, "third", false, "urn:uuid:8fb2fc75-235d-4c9e-ad45-aaa27f5be318"}
	apply := func(items ...WordPressFeedIdentity) error {
		batch := capture
		batch.Items = items
		return store.ImportWordPressFeed(ctx, batch)
	}
	wantError := func(err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	count := func(table string, want int) {
		t.Helper()
		var got int
		must(store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&got))
		if got != want {
			t.Fatalf("%s has %d rows, want %d", table, got, want)
		}
	}
	wrongType := third
	wrongType.ExternalID = 5
	wantError(apply(first, wrongType), ErrNotFound)
	count("wordpress_feed_imports", 0)
	member(1, false)

	concurrent := make(chan error, 2)
	for range 2 {
		go func() { concurrent <- apply(first, second) }()
	}
	must(<-concurrent)
	must(<-concurrent)
	count("wordpress_feed_identities", 2)
	member(1, true)
	member(2, true)
	var guid, atomID string
	var permalink bool
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT rss_guid,rss_permalink,atom_id FROM wordpress_feed_identities i
		JOIN wordpress_import_items m ON m.site_id=i.site_id AND m.content_id=i.content_id WHERE m.external_id=?`), 1).
		Scan(&guid, &permalink, &atomID))
	if guid != first.RSSGUID || permalink != first.RSSPermalink || atomID != first.AtomID {
		t.Fatal("captured identifiers or permalink bit changed in storage")
	}

	duplicateRSS := WordPressFeedIdentity{4, first.RSSGUID, false, "tag:legacy.example,2020:fourth"}
	wantError(apply(third, duplicateRSS), ErrConflict)
	duplicateAtom := WordPressFeedIdentity{4, "fourth", false, second.AtomID}
	wantError(apply(third, duplicateAtom), ErrConflict)
	count("wordpress_feed_identities", 2)
	member(3, false)
	must(apply(third))
	member(3, true)
	changed := first
	changed.RSSPermalink = false
	wantError(apply(changed), ErrConflict)
	wantError(apply(first, first), ErrConflict)
	count("wordpress_feed_identities", 3)
	for _, change := range []struct {
		edit func(*WordPressFeedImport)
		want error
	}{
		{func(in *WordPressFeedImport) { in.HostID = uuid.New() }, ErrNotFound},
		{func(in *WordPressFeedImport) { in.SiteID = uuid.New() }, ErrNotFound},
		{func(in *WordPressFeedImport) { in.TypeID = page }, ErrConflict},
		{func(in *WordPressFeedImport) { in.SourceKey = "other" }, ErrConflict},
		{func(in *WordPressFeedImport) { in.AtomFeedID += "different" }, ErrConflict},
	} {
		conflict := capture
		conflict.Items = []WordPressFeedIdentity{first}
		change.edit(&conflict)
		wantError(store.ImportWordPressFeed(ctx, conflict), change.want)
	}
	empty := capture
	empty.HostID = uuid.New()
	empty.AtomFeedID = "https://legacy.example/another-empty-feed"
	exec(`INSERT INTO reading_settings(site_id,host_id,version,default_locale,locales) VALUES (?,?,1,'en','[{"locale":"en"}]')`,
		store.id(site), store.id(empty.HostID))
	must(store.ImportWordPressFeed(ctx, empty))
	count("wordpress_feed_imports", 2)
	count("wordpress_feed_identities", 3)
	empty.Items = []WordPressFeedIdentity{second}
	must(store.ImportWordPressFeed(ctx, empty))

	src, err := newCoreMigrationSource(engine)
	must(err)
	defer src.Close()
	pool, err := openPool(engine, dsn, true)
	must(err)
	defer pool.Close()
	driver, err := newCoreMigrationDriver(ctx, pool, engine, DefaultMigrationStatementTimeout)
	must(err)
	defer driver.Close()
	for version, message := range map[uint]string{
		170: "retained WordPress feed bindings", 171: "retained WordPress feed identities",
		172: "retained WordPress feed identities", 173: "retained WordPress feed identities",
	} {
		down, _, err := src.ReadDown(version)
		must(err)
		err = driver.Run(down)
		down.Close()
		if err == nil || !strings.Contains(err.Error(), message) {
			t.Fatalf("v%d downgrade failed to protect the capture: %v", version, err)
		}
	}
	count("wordpress_feed_identities", 4)
	must(store.verifyWordPressFeedIdentities(ctx))
	exec("UPDATE published_items SET wordpress_feed_member=FALSE WHERE content_id=?", store.id(published[0]))
	if err := store.verifyWordPressFeedIdentities(ctx); err == nil || !strings.Contains(err.Error(), "invalid WordPress feed publication membership") {
		t.Fatalf("restore verification accepted an ineligible captured post: %v", err)
	}
	must(apply(first))
	must(store.verifyWordPressFeedIdentities(ctx))
	exec("UPDATE wordpress_feed_imports SET source_key=? WHERE site_id=? AND host_id=?",
		"unrelated", store.id(site), store.id(host))
	if err := store.verifyWordPressFeedIdentities(ctx); err == nil || !strings.Contains(err.Error(), "invalid WordPress feed identity or import ownership") {
		t.Fatalf("restore verification accepted an unrelated capture source: %v", err)
	}
}
