package storage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNewsSitemapShardCapacity(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const total = 2*newsSitemapShardSize + 2
	site, host, post, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: post, Namespace: "core", Key: "post", Label: "Post"}))
	now := time.Now().UTC().Truncate(time.Microsecond)
	store.now = func() time.Time { return now }
	id := func(position int) uuid.UUID {
		result := uuid.UUID{0x42}
		binary.BigEndian.PutUint64(result[8:], uint64(position+1))
		return result
	}
	path := func(position int) string { return fmt.Sprintf("/en/news-%04d", position+1) }
	// Use bounded bulk writes to seed real current public selections, including
	// their type, revision, canonical route and durable News date joins.
	for start := 0; start < total; start += 200 {
		tx, err := store.db.BeginTx(ctx, nil)
		check(err)
		defer tx.Rollback()
		end := min(start+200, total)
		type seedTable struct {
			columns string
			values  func(int) []any
		}
		for _, table := range []seedTable{
			{"translation_groups (translation_group_id,site_id,type_id,source_content_id)", func(i int) []any {
				return []any{store.id(id(i)), store.id(site), store.id(post), store.id(id(i))}
			}},
			{"content_items (content_id,site_id,type_id,locale,translation_group_id,owner_id,draft_revision,publication_generation)", func(i int) []any {
				return []any{store.id(id(i)), store.id(site), store.id(post), "en", store.id(id(i)), store.id(actor), 1, 1}
			}},
			{"article_revisions (content_id,revision,type_id,schema_version,title,slug,body,fields,editor_id,created_at)", func(i int) []any {
				return []any{store.id(id(i)), 1, store.id(post), 1, "News article", path(i)[4:], "[]", "[]", store.id(actor), now}
			}},
			{"published_items (content_id,site_id,type_id,locale,revision,title,host_id,canonical_path,visibility,published_at,publication_generation,noimageindex)", func(i int) []any {
				return []any{store.id(id(i)), store.id(site), store.id(post), "en", 1, "News article", store.id(host), path(i), "public", now, 1, false}
			}},
			{"routes (site_id,host_id,normalized_path,content_id,kind)", func(i int) []any {
				return []any{store.id(site), store.id(host), path(i), store.id(id(i)), "canonical"}
			}},
			{"news_publication_dates (site_id,content_id,first_public_at)", func(i int) []any {
				return []any{store.id(site), store.id(id(i)), now}
			}},
		} {
			width := len(table.values(start))
			row := "(" + strings.Repeat("?,", width-1) + "?)"
			query := "INSERT INTO " + table.columns + " VALUES " + strings.Repeat(row+",", end-start-1) + row
			args := make([]any, 0, width*(end-start))
			for i := start; i < end; i++ {
				args = append(args, table.values(i)...)
			}
			_, err := tx.ExecContext(ctx, store.bind(query), args...)
			check(err)
		}
		check(tx.Commit())
	}
	anchors, err := store.NewsSitemapAnchors(ctx, site, host)
	check(err)
	if !slices.Equal(anchors, []uuid.UUID{id(0), id(newsSitemapShardSize), id(2 * newsSitemapShardSize)}) {
		t.Fatalf("incorrect News shard starts: %v", anchors)
	}
	for index, anchor := range anchors {
		end := uuid.Nil
		if index+1 < len(anchors) {
			end = anchors[index+1]
		}
		entries, err := store.NewsSitemapEntries(ctx, site, host, anchor, end)
		check(err)
		start := index * newsSitemapShardSize
		if want := min(newsSitemapShardSize, total-start); len(entries) != want {
			t.Fatalf("shard %d returned %d rows, want %d", index, len(entries), want)
		}
		for position, entry := range entries {
			if entry.Path != path(start+position) || !entry.PublishedAt.Equal(now) {
				t.Fatalf("shard %d at row %d returned %+v", index, position, entry)
			}
		}
	}
	entries, err := store.NewsSitemapEntries(ctx, site, host, uuid.Nil, uuid.Nil)
	check(err)
	if len(entries) != MaxNewsSitemapRows+1 {
		t.Fatalf("overflow probe returned %d rows, want %d", len(entries), MaxNewsSitemapRows+1)
	}
}

func TestNewsSitemapContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const body = `{"format":"pressprout.blocks","version":1,"blocks":[]}`
	const noIndex = `{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"noindex":true}}`
	now := time.Now().UTC().Truncate(time.Microsecond)
	clock := now
	store.now = func() time.Time { return clock }
	site, otherSite, host, otherHost := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	post, page, custom, foreignPost := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, def := range []TypeDefinition{
		{SiteID: site, TypeID: post, Namespace: "core", Key: "post", Label: "Post"},
		{SiteID: site, TypeID: page, Namespace: "core", Key: "page", Label: "Page"},
		{SiteID: site, TypeID: custom, Namespace: "custom", Key: "post", Label: "Custom Post"},
		{SiteID: otherSite, TypeID: foreignPost, Namespace: "core", Key: "post", Label: "Foreign Post"},
	} {
		must(store.ProvisionType(ctx, def))
	}
	actor, err := store.CreateSiteUser(ctx, site, "news", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	foreignActor, err := store.CreateSiteUser(ctx, otherSite, "news", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	input := func(site, kind, user uuid.UUID, slug, document string) CreateDraftInput {
		return CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: user, EditorID: user, Locale: "en",
			Title: slug, Slug: slug, Body: []byte(document)}
	}
	draft := func(kind uuid.UUID, slug, document string) Snapshot {
		t.Helper()
		result, err := store.CreateDraft(ctx, input(site, kind, actor, slug, document))
		must(err)
		return result
	}
	change := func(site, user uuid.UUID, snap Snapshot) PublicationChange {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, snap.ContentID)
		must(err)
		return PublicationChange{SiteID: site, ActorID: user, ContentID: snap.ContentID, ExpectedVersion: status.Version}
	}
	publish := func(site, user, host uuid.UUID, snap Snapshot, path, visibility string) {
		t.Helper()
		_, err := store.Publish(ctx, PublishInput{PublicationChange: change(site, user, snap), HostID: host,
			Revision: snap.Revision, Path: path, Visibility: visibility})
		must(err)
	}
	assertEntries := func(site, host uuid.UUID, expected map[string]time.Time) {
		t.Helper()
		entries, err := store.NewsSitemapEntries(ctx, site, host, uuid.Nil, uuid.Nil)
		must(err)
		if len(entries) != len(expected) {
			t.Fatalf("News entries got %+v, want %v", entries, expected)
		}
		for _, row := range entries {
			if want, exists := expected[row.Path]; !exists || row.Locale != "en" || row.Title == "" ||
				row.PublishedAt.Location() != time.UTC || !row.PublishedAt.Equal(want) {
				t.Fatalf("News entry %+v has incorrect date or public fields", row)
			}
		}
	}

	current := draft(post, "historic-first", body)
	ambiguous := draft(post, "historic-republish", body)
	migrateUpgradeFixture(t, ctx, engine, dsn, 196)
	initial := now.Add(-time.Hour)
	seedLegacyPublication(t, ctx, store, site, host, current, "/en/historic-first", initial)
	seedLegacyPublication(t, ctx, store, site, host, ambiguous, "/en/historic-republish", initial)
	for _, query := range []string{
		"UPDATE content_items SET publication_generation=2 WHERE content_id=?",
		"UPDATE published_items SET publication_generation=2 WHERE content_id=?",
	} {
		_, err := store.db.ExecContext(ctx, store.bind(query), store.id(ambiguous.ContentID))
		must(err)
	}
	must(Migrate(ctx, engine, dsn))
	assertEntries(site, host, map[string]time.Time{"/en/historic-first": initial})
	publish(site, actor, host, ambiguous, "/en/historic-republish", "public")
	publish(site, actor, host, current, "/en/historic-first", "public")
	must(Migrate(ctx, engine, dsn))
	assertEntries(site, host, map[string]time.Time{"/en/historic-first": initial})

	running := draft(post, "rolling", body)
	clock = now.Add(-newsSitemapWindow)
	publish(site, actor, host, running, "/en/rolling", "public")
	clock = now
	publish(site, actor, host, running, "/en/rolling", "private")
	must(store.Unpublish(ctx, change(site, actor, running)))
	publish(site, actor, otherHost, running, "/en/rolling-moved", "public")
	assertEntries(site, otherHost, map[string]time.Time{"/en/rolling-moved": now.Add(-newsSitemapWindow)})
	clock = now.Add(time.Microsecond)
	assertEntries(site, otherHost, nil)
	clock = now

	for _, tc := range []struct {
		kind   uuid.UUID
		slug   string
		body   string
		access string
	}{
		{page, "page", body, "public"},
		{custom, "custom", body, "public"},
		{post, "noindex", noIndex, "public"},
		{post, "private", body, "private"},
	} {
		publish(site, actor, host, draft(tc.kind, tc.slug, tc.body), "/en/"+tc.slug, tc.access)
	}
	future := draft(post, "future", body)
	clock = now.Add(time.Hour)
	publish(site, actor, host, future, "/en/future", "public")
	clock = now
	foreign, err := store.CreateDraft(ctx, input(otherSite, foreignPost, foreignActor, "foreign", body))
	must(err)
	publish(otherSite, foreignActor, host, foreign, "/en/foreign", "public")
	assertEntries(otherSite, host, map[string]time.Time{"/en/foreign": now})
	assertEntries(site, host, map[string]time.Time{"/en/historic-first": initial})

	private := draft(post, "private-first", body)
	clock = now.Add(-2 * time.Hour)
	publish(site, actor, host, private, "/en/private-first", "private")
	clock = now
	publish(site, actor, host, private, "/en/private-first", "public")
	discarded := draft(post, "trash-first", body)
	_, err = store.Trash(ctx, change(site, actor, discarded))
	must(err)
	_, err = store.RestoreTrash(ctx, change(site, actor, discarded))
	must(err)
	publish(site, actor, host, discarded, "/en/trash-first", "public")
	original := now.Add(-36 * time.Hour)
	imported := WordPressImportInput{SourceKey: "fixture-news", ExternalID: 1, Fingerprint: [32]byte{1},
		Draft: input(site, post, actor, "imported", body), Attribution: WordPressAttribution{PublishedAt: original},
		HostID: host, PublishPath: "/en/imported"}
	_, err = store.ImportWordPressItem(ctx, imported)
	must(err)
	imported.Fingerprint, imported.Attribution.PublishedAt = [32]byte{2}, now.Add(-time.Hour)
	_, err = store.ImportWordPressItem(ctx, imported)
	must(err)
	imported.ExternalID, imported.Fingerprint, imported.Attribution = 2, [32]byte{3}, WordPressAttribution{}
	imported.PublishPath, imported.Draft.Slug = "/en/undated-import", "undated-import"
	_, err = store.ImportWordPressItem(ctx, imported)
	must(err)
	assertEntries(site, host, map[string]time.Time{
		"/en/historic-first": initial, "/en/private-first": now, "/en/trash-first": now, "/en/imported": original,
	})
	anchors, err := store.NewsSitemapAnchors(ctx, site, host)
	must(err)
	if len(anchors) != 1 {
		t.Fatalf("small News sitemap anchors: %v", anchors)
	}
	rows, err := store.NewsSitemapEntries(ctx, site, host, anchors[0], uuid.Nil)
	must(err)
	if len(rows) != 4 {
		t.Fatal("the News anchor did not include its first article")
	}
	if _, err := store.NewsSitemapEntries(ctx, site, host, anchors[0], anchors[0]); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an empty keyset range returned %v", err)
	}
}
