package storage

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestWordPressFeedReaderContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, emptyHost, otherHost := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	kind, page := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "cutover", Key: "story", Label: "Story"}))
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: page, Namespace: "core", Key: "page", Label: "Page"}))
	must(store.EnableReusableSections(ctx, site))
	actor, err := store.CreateSiteUser(ctx, site, "wordpress-feed-editor", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	now := time.Date(2026, 11, 25, 18, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	paragraph := func(text string) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":%q}}]}`, uuid.New(), text)
	}
	draft := func(typ uuid.UUID, locale, title string, body []byte) CreateDraftInput {
		return CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: locale, Title: title, Body: body}
	}
	change := func(id uuid.UUID) PublicationChange {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, id)
		must(err)
		return PublicationChange{SiteID: site, ContentID: id, ActorID: actor, ExpectedVersion: status.Version}
	}
	publish := func(typ, on uuid.UUID, locale, slug, visibility string) uuid.UUID {
		t.Helper()
		now = now.Add(time.Minute)
		item, err := store.CreateDraft(ctx, draft(typ, locale, slug, paragraph(slug)))
		must(err)
		_, err = store.Publish(ctx, PublishInput{PublicationChange: change(item.ContentID), HostID: on,
			Revision: item.Revision, Path: "/" + locale + "/" + slug, Visibility: visibility})
		must(err)
		return item.ContentID
	}
	const source = "original"
	importPost := func(key string, externalID int64, locale, slug string, body []byte) uuid.UUID {
		t.Helper()
		now = now.Add(time.Minute)
		result, err := store.ImportWordPressItem(ctx, WordPressImportInput{SourceKey: key, ExternalID: externalID,
			Fingerprint: sha256.Sum256(body), Draft: draft(kind, locale, slug, body),
			HostID: host, PublishPath: "/" + locale + "/" + slug})
		must(err)
		return result.ContentID
	}
	fragment, err := store.CreateDraft(ctx, draft(SectionTypeID(site), "uk", "Pinned", paragraph("approved Ukrainian section")))
	must(err)
	must(store.ApproveReusableSection(ctx, change(fragment.ContentID), fragment.Revision))
	manual := strings.Repeat("Авторський уривок ", 70) + "останнє слово"
	pin := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"excerpt":%q,"blocks":[{"id":%q,"type":"core.section","version":1,"attrs":{"section_id":%q,"revision":%d}}]}`,
		manual, uuid.New(), fragment.ContentID, fragment.Revision)
	publish(kind, host, "en", "oldest", "public")
	captured := importPost(source, 2, "uk", "captured", pin)
	native := publish(kind, host, "en", "native", "public")
	importPost(source, 3, "uk", "pending", paragraph("pending"))
	importPost("other", 2, "en", "foreign", paragraph("foreign"))
	publish(kind, host, "en", "private", "private")
	publish(page, host, "en", "other-type", "public")
	publish(kind, otherHost, "en", "other-host", "public")

	const feedID = "tag:example.org,2026:original-feed"
	const itemGUID = "https://example.org/?p=2&locale=uk"
	const itemAtom = "tag:example.org,2026:post-2"
	_, err = store.SetReadingSettings(ctx, site, emptyHost, 0, defaultReadingSettings())
	must(err)
	capture := WordPressFeedImport{SiteID: site, HostID: host, TypeID: kind, SourceKey: source, AtomFeedID: feedID,
		Items: []WordPressFeedIdentity{{ExternalID: 2, RSSGUID: itemGUID, RSSPermalink: true, AtomID: itemAtom}}}
	must(store.ImportWordPressFeed(ctx, capture))
	emptyCapture := capture
	emptyCapture.HostID, emptyCapture.Items = emptyHost, nil
	must(store.ImportWordPressFeed(ctx, emptyCapture))
	// Replacing the captured publication on a new host clears membership for
	// that host, then restoring the original host makes its identity eligible.
	for _, target := range []struct {
		host   uuid.UUID
		member bool
	}{{otherHost, false}, {host, true}} {
		_, err := store.Publish(ctx, PublishInput{PublicationChange: change(captured), HostID: target.host,
			Revision: 1, Path: "/uk/captured", Visibility: "public"})
		must(err)
		var member bool
		must(store.db.QueryRowContext(ctx, store.bind("SELECT wordpress_feed_member FROM published_items WHERE content_id=?"),
			store.id(captured)).Scan(&member))
		if member != target.member {
			t.Fatalf("republishing captured entry to host %s set membership to %t", target.host, member)
		}
	}
	settings := defaultReadingSettings()
	settings.FeedItems, settings.FeedContent = 2, FeedContentFull
	_, err = store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)

	var entries []FeedEntry
	calls := 0
	must(store.WalkWordPressFeed(ctx, site, host, source, func(id string) error {
		calls++
		if id != feedID {
			t.Fatalf("feed identity = %q", id)
		}
		// Once the reader has selected the editions, withdraw one through a
		// different transaction. The body must remain available in its snapshot.
		return store.Unpublish(ctx, change(captured))
	}, func(mode string, entry FeedEntry) error {
		if calls != 1 || mode != FeedContentFull {
			t.Fatalf("unexpected begin calls %d or mode %s", calls, mode)
		}
		entries = append(entries, entry)
		return nil
	}))
	// Republishing the captured entry kept its first publication date, so the later native one leads.
	if len(entries) != 2 || entries[0].ContentID != native || entries[1].ContentID != captured {
		t.Fatalf("expected two eligible editions in cross-locale publication order, got %+v", entries)
	}
	if entries[0].RSSGUID != "" || entries[0].RSSPermalink || entries[0].AtomID != "" {
		t.Fatalf("native entry supplied legacy identity: %+v", entries[0])
	}
	got := entries[1]
	if got.RSSGUID != itemGUID || !got.RSSPermalink || got.AtomID != itemAtom || got.Locale != "uk" || got.Summary != manual ||
		!strings.Contains(got.Text, "approved Ukrainian section") {
		t.Fatalf("legacy identity, locale or section was not preserved: %+v", got)
	}
	calls = 0
	begin := func(id string) error {
		calls++
		if id != feedID {
			t.Fatalf("empty feed identity = %q", id)
		}
		return nil
	}
	emit := func(string, FeedEntry) error {
		t.Fatal("unexpected entry")
		return nil
	}
	must(store.WalkWordPressFeed(ctx, site, emptyHost, source, begin, emit))
	if calls != 1 {
		t.Fatalf("empty feed began %d times", calls)
	}
	if err := store.WalkWordPressFeed(ctx, site, host, "other", begin, emit); !errors.Is(err, ErrNotFound) || calls != 1 {
		t.Fatalf("unconfigured source returned %v with %d begin calls", err, calls)
	}
}

func TestWordPressFeedArchivePlan(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	site, host, otherHost, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	number, container, year := uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: number, Key: "number", Kind: "integer", Filterable: true},
		{ID: container, Key: "rows", Kind: "container", Layout: "repeater"},
		{ID: year, ParentID: container, Key: "year", Kind: "integer", Filterable: true},
	}
	posts := TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "core", Key: "post", Label: "Post", Fields: fields}
	pages := TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "core", Key: "page", Label: "Page", Fields: fields}
	for _, definition := range []TypeDefinition{posts, pages} {
		if err := store.ProvisionType(ctx, definition); err != nil {
			t.Fatal(err)
		}
	}
	scaleLoadType(t, ctx, store, pages, 1400, 0, actor, host, number, container, year, coreSchemaVersion)
	scaleLoadType(t, ctx, store, posts, 3000, 1, actor, host, number, container, year, coreSchemaVersion)
	scaleLoadType(t, ctx, store, posts, 1600, 2, actor, otherHost, number, container, year, coreSchemaVersion)
	var fingerprint [32]byte
	if _, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO wordpress_import_items
		(site_id,source_key,external_id,group_key,content_id,fingerprint,draft_revision,content_version)
		SELECT p.site_id,?,ROW_NUMBER() OVER (ORDER BY p.published_at DESC,p.content_id DESC),?,p.content_id,?,c.draft_revision,c.concurrency_version
		FROM published_items p JOIN content_items c ON c.content_id=p.content_id
		WHERE p.site_id=? AND p.host_id=? AND p.type_id=? AND p.visibility='public'`),
		"original", "", fingerprint[:], store.id(site), store.id(host), store.id(posts.TypeID)); err != nil {
		t.Fatal(err)
	}
	// The scale loader writes raw rows. Mark the selected host's imported
	// publications as the importer does, then capture only the five oldest.
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE published_items SET wordpress_feed_member=FALSE
		WHERE site_id=? AND host_id=? AND type_id=? AND visibility='public'`),
		store.id(site), store.id(host), store.id(posts.TypeID)); err != nil {
		t.Fatal(err)
	}
	capture := WordPressFeedImport{SiteID: site, HostID: host, TypeID: posts.TypeID, SourceKey: "original", AtomFeedID: "tag:example.org,2026:feed"}
	for id := int64(2696); id <= 2700; id++ {
		capture.Items = append(capture.Items, WordPressFeedIdentity{ExternalID: id,
			RSSGUID: fmt.Sprintf("guid:%d", id), AtomID: fmt.Sprintf("tag:example.org,2026:%d", id)})
	}
	if err := store.ImportWordPressFeed(ctx, capture); err != nil {
		t.Fatal(err)
	}
	scaleAnalyze(t, ctx, store)

	explain := "EXPLAIN ANALYZE "
	switch engine {
	case PostgreSQL:
		explain = "EXPLAIN (ANALYZE) "
	case MariaDB:
		explain = "ANALYZE FORMAT=JSON "
	}
	rows, err := store.db.QueryContext(ctx, store.bind(explain+wordpressFeedItemsSQL),
		store.id(site), store.id(host), store.id(posts.TypeID), 5)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(line)
		plan.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	t.Logf("WordPress feed plan with 2,695 newer uncaptured imports before 5 results:\n%s", plan.String())
	if !regexp.MustCompile(`(?i)(using |"key"\s*:\s*")published_wordpress_feed_idx`).MatchString(plan.String()) {
		t.Error("feed selection did not use the ordered cross-locale host/type index")
	}
}
