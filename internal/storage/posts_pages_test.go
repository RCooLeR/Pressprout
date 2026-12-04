package storage

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"pressprout/internal/content"
	"pressprout/internal/diagnostics"
)

func TestPostsPageContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	site, host, otherHost := uuid.New(), uuid.New(), uuid.New()
	pageType, postType, customPageType := uuid.New(), uuid.New(), uuid.New()
	for _, def := range []TypeDefinition{
		{SiteID: site, TypeID: pageType, Namespace: "core", Key: "page", Label: "Page"},
		{SiteID: site, TypeID: postType, Namespace: "core", Key: "post", Label: "Post"},
		{SiteID: site, TypeID: customPageType, Namespace: "custom", Key: "page", Label: "Custom page"},
	} {
		must(store.ProvisionType(ctx, def))
	}
	author, err := store.CreateSiteUser(ctx, site, "posts-manager", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	migrateUpgradeFixture(t, ctx, engine, dsn, 164)
	_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO reading_settings(site_id,host_id,version,default_locale,locales)
		VALUES(?,?,3,'uk',?)`), store.id(site), store.id(host), `[{"locale":"en"},{"locale":"uk"}]`)
	must(err)
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	if settings.Version != 3 || settings.PostsPerPage != 20 || settings.DefaultLocale != "uk" ||
		len(settings.Locales) != 2 || settings.Locales[1].PostsPageID != nil {
		t.Fatalf("upgrade altered earlier settings: %+v", settings)
	}
	size, err := store.ArchivePageSize(ctx, site, otherHost)
	must(err)
	if size != 20 {
		t.Fatal("unsaved host has the wrong archive page size")
	}

	now := time.Date(2026, 11, 25, 15, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	makeDraft := func(kind uuid.UUID, locale, slug string) uuid.UUID {
		t.Helper()
		body := []byte(`[{"type":"paragraph","text":"Fixture body"}]`)
		if kind == pageType && slug == "news" {
			body = []byte(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"019ab080-0000-8000-8000-00000000ed01","type":"core.paragraph","version":1,"attrs":{"text":"Fixture body"}}],"seo":{"title":"Localized news","description":"Own description"}}`)
		}
		item, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: author, EditorID: author,
			Locale: locale, Title: slug, Slug: slug, Body: body})
		must(err)
		return item.ContentID
	}
	change := func(id uuid.UUID) (PublicationChange, int64) {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, id)
		must(err)
		return PublicationChange{SiteID: site, ContentID: id, ActorID: author, ExpectedVersion: status.Version}, status.DraftRevision
	}
	publish := func(id, host uuid.UUID, path, visibility string) PublishedItem {
		t.Helper()
		now = now.Add(time.Minute)
		ch, revision := change(id)
		item, err := store.Publish(ctx, PublishInput{PublicationChange: ch, HostID: host, Path: path, Revision: revision, Visibility: visibility})
		must(err)
		return item
	}
	page := makeDraft(pageType, "uk", "news")
	selectedPath := "/uk/news"
	publish(page, host, selectedPath, "public")
	customPage := makeDraft(customPageType, "uk", "custom")
	publish(customPage, host, "/uk/custom", "public")
	privatePage := makeDraft(pageType, "uk", "private")
	publish(privatePage, host, "/uk/private", "private")
	enPage := makeDraft(pageType, "en", "english")
	publish(enPage, host, "/en/english", "public")
	otherPage := makeDraft(pageType, "uk", "other")
	publish(otherPage, otherHost, "/uk/other", "public")
	for _, bad := range []uuid.UUID{customPage, privatePage, enPage, otherPage, uuid.Nil} {
		input := ReadingSettings{DefaultLocale: "uk", PostsPerPage: 1, Locales: []HomepageLocale{{Locale: "uk", PostsPageID: &bad}}}
		_, err := store.SetReadingSettings(ctx, site, host, settings.Version, input)
		want(err, ErrInvalid)
	}
	_, err = store.SetReadingSettings(ctx, site, host, settings.Version, ReadingSettings{
		DefaultLocale: "uk", Locales: []HomepageLocale{{Locale: "uk", ContentID: &page, PostsPageID: &page}},
	})
	want(err, ErrInvalid)
	_, err = store.ReadPostsPage(ctx, site, host, selectedPath, nil)
	want(err, ErrNotFound)
	settings.Locales[1].PostsPageID = &page
	brand := SiteProfile{SiteTitle: "Місцеве видання", Tagline: "Новини & події"}
	settings.Locales[1].SiteProfile = brand
	settings.PostsPerPage = 1
	settings, err = store.SetReadingSettings(ctx, site, host, settings.Version, settings)
	must(err)
	stored, err := store.ReadingSettings(ctx, site, host)
	must(err)
	if stored.Version != 4 || !settings.sameSelection(stored) {
		t.Fatalf("posts settings did not round trip: %+v", stored)
	}
	size, err = store.ArchivePageSize(ctx, site, host)
	must(err)
	if size != 1 {
		t.Fatal("saved page size not scoped to this host")
	}
	must(store.VerifyReadingSettings(ctx))
	result, err := store.ReadPostsPage(ctx, site, host, selectedPath, nil)
	must(err)
	if result.Page.ContentID != page || result.PostsPerPage != 1 || result.Items == nil || len(result.Items) != 0 || result.SiteProfile != brand {
		t.Fatalf("empty posts page was not live: %+v", result)
	}
	if result.SEO.Title != "Localized news" || result.SEO.Description != "Own description" {
		t.Fatalf("assigned archive lost its Page's SEO metadata: %+v", result.SEO)
	}
	traces := diagnostics.NewStore(1, 0)
	traced, capture := traces.Begin(ctx, site, "GET", selectedPath)
	gate, public, err := store.ReadHTTPArticleRender(traced, site, host, selectedPath, true, nil)
	traces.Finish(capture)
	must(err)
	if !gate.IsPostsPage || !public.IsPostsPage || public.ContentID != page || len(public.Body) != 0 {
		t.Fatal("HTTP selected-page metadata did not omit the page body")
	}
	ops := traces.Latest(site, 1)
	if len(ops) != 1 || ops[0].SQLCalls != 1 || ops[0].Operations[0].Name != "public_route_gate" {
		t.Fatalf("HTTP selected-page entry point ran more than the route gate: %+v", ops)
	}
	t.Log("ReadHTTPArticleRender selected page: one public_route_gate call; no revision body or render dependencies")
	full, err := store.LookupPublicPage(ctx, site, host, selectedPath)
	must(err)
	if !full.IsPostsPage || !strings.Contains(string(full.Body), "Fixture body") {
		t.Fatal("full storage read lost the editable page body")
	}

	oldest := publish(makeDraft(postType, "uk", "oldest"), host, "/uk/oldest", "public")
	middle := publish(makeDraft(postType, "uk", "middle"), host, "/uk/middle", "public")
	cover := registerEditorialTestMedia(t, ctx, store, site, uuid.Nil, "posts page cover fixture", "image/jpeg").ID
	must(store.SetMediaEditorial(ctx, site, cover, true))
	must(store.SetFeaturedRendition(ctx, site, cover, &FeaturedRendition{
		Checksum: strings.Repeat("a", 64), Size: 32, Width: 64, Height: 48,
	}))
	newestDraft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: postType, OwnerID: author, EditorID: author,
		Locale: "uk", Title: "newest", Slug: "newest", Body: []byte("[]"),
		FeaturedImageVersionID: &cover, ReferenceScope: &EditorialScope{SiteID: site, Locale: "uk"}})
	must(err)
	newest := publish(newestDraft.ContentID, host, "/uk/newest", "public")
	nonpublic := publish(makeDraft(postType, "uk", "nonpublic"), host, "/uk/nonpublic", "private")
	offHost := publish(makeDraft(postType, "uk", "other-host"), otherHost, "/uk/other-host", "public")
	offLocale := publish(makeDraft(postType, "en", "other-language"), host, "/en/other-language", "public")
	result, err = store.ReadPostsPage(ctx, site, host, selectedPath, nil)
	must(err)
	if len(result.Items) != 2 || result.Items[0].ContentID != newest.ContentID || result.Items[1].ContentID != middle.ContentID {
		t.Fatalf("posts page did not use ordered post-only lookahead: %+v", result.Items)
	}
	if card := result.Items[0].PublishedCard; card == nil ||
		card.FeaturedImageURL != content.FeaturedImagePath(newest.ContentID, cover) ||
		card.FeaturedImageWidth != 64 || card.FeaturedImageHeight != 48 {
		t.Fatalf("Posts Page did not hydrate the approved cover: %+v", card)
	}
	explain := "EXPLAIN ANALYZE "
	if engine == PostgreSQL {
		explain = "EXPLAIN (ANALYZE) "
	} else if engine == MariaDB {
		explain = "ANALYZE FORMAT=JSON "
	}
	rows, err := store.db.QueryContext(ctx, store.bind(explain+archiveProjectionSQL+archiveHostSQL+" AND p.type_id=?"+archiveOrderSQL),
		store.id(site), "uk", store.id(host), store.id(postType), 2)
	must(err)
	t.Log("Posts listing plan for the mixed 11-publication fixture, 3 eligible Posts, configured size 1 and SQL take 2")
	for rows.Next() {
		var line string
		must(rows.Scan(&line))
		t.Log(line)
	}
	must(rows.Err())
	must(rows.Close())
	cursor := &ArchiveCursor{ContentID: result.Items[0].ContentID, PublishedAt: result.Items[0].PublishedAt}
	result, err = store.ReadPostsPage(ctx, site, host, selectedPath, cursor)
	must(err)
	if len(result.Items) != 2 || result.Items[0].ContentID != middle.ContentID || result.Items[1].ContentID != oldest.ContentID {
		t.Fatalf("posts cursor did not advance: %+v", result.Items)
	}
	t.Log("sticky pagination across old pins, timestamp ties, and withdrawal")
	{
		now = oldest.PublishedAt.Add(-time.Minute)
		tied := publish(makeDraft(postType, "uk", "oldest-tied"), host, "/uk/oldest-tied", "public")
		now = middle.PublishedAt.Add(-time.Minute)
		ordinaryTied := publish(makeDraft(postType, "uk", "middle-tied"), host, "/uk/middle-tied", "public")
		for _, item := range []PublishedItem{oldest, tied, nonpublic, offHost, offLocale} {
			_, err := store.db.ExecContext(ctx, store.bind("UPDATE published_items SET sticky=TRUE WHERE site_id=? AND content_id=?"),
				store.id(site), store.id(item.ContentID))
			must(err)
		}
		ordered := func(a, b PublishedItem) []uuid.UUID {
			pair := []uuid.UUID{a.ContentID, b.ContentID}
			if pair[0].String() < pair[1].String() {
				pair[0], pair[1] = pair[1], pair[0]
			}
			return pair
		}
		expected := ordered(oldest, tied)
		expected = append(expected, newest.ContentID)
		expected = append(expected, ordered(middle, ordinaryTied)...)
		next := func(row PublishedItem) *ArchiveCursor {
			return &ArchiveCursor{ContentID: row.ContentID, PublishedAt: row.PublishedAt, Sticky: row.Sticky}
		}
		var after *ArchiveCursor
		for i, wantID := range expected {
			page, err := store.ReadPostsPage(ctx, site, host, selectedPath, after)
			must(err)
			if len(page.Items) != min(2, len(expected)-i) || page.Items[0].ContentID != wantID || page.Items[0].Sticky != (i < 2) {
				t.Fatalf("posts page %d lost its phase, order, or lookahead: %+v", i+1, page.Items)
			}
			after = next(page.Items[0])
		}
		exhausted, err := store.ReadPostsPage(ctx, site, host, selectedPath, after)
		must(err)
		if len(exhausted.Items) != 0 {
			t.Fatalf("posts paging repeated rows after exhaustion: %+v", exhausted.Items)
		}
		archive := ArchiveQuery{SiteID: site, HostID: host, Locale: "uk", Limit: 5, StickyFirst: true}
		rows, err := store.ListPublished(ctx, archive)
		must(err)
		ids := make([]uuid.UUID, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ContentID)
		}
		if !slices.Equal(ids, expected) {
			t.Fatalf("latest archive ignored sticky phase or scope: %v", ids)
		}
		archive.Limit = 2
		archive.After = next(rows[1])
		rows, err = store.ListPublished(ctx, archive)
		must(err)
		if len(rows) != 2 || rows[0].ContentID != newest.ContentID || rows[0].Sticky {
			t.Fatalf("latest archive sticky boundary skipped ordinary rows: %+v", rows)
		}
		archive.StickyFirst, archive.After = false, nil
		_, chrono, err := store.ListPublishedType(ctx, archive, "core", "post")
		must(err)
		if len(chrono) != 2 || chrono[0].ContentID != newest.ContentID {
			t.Fatalf("typed archive lost chronological order: %+v", chrono)
		}
		ch, _ := change(oldest.ContentID)
		must(store.Unpublish(ctx, ch))
		page, err := store.ReadPostsPage(ctx, site, host, selectedPath, nil)
		must(err)
		if len(page.Items) != 2 || page.Items[0].ContentID != tied.ContentID || !page.Items[0].Sticky ||
			page.Items[1].ContentID != newest.ContentID {
			t.Fatalf("withdrawn sticky remained in the posts page: %+v", page.Items)
		}
	}
	_, err = store.ReadPostsPage(ctx, site, otherHost, selectedPath, nil)
	want(err, ErrNotFound)
	_, err = store.ReadPostsPage(ctx, uuid.New(), host, selectedPath, nil)
	want(err, ErrNotFound)
	ch, _ := change(page)
	must(store.Unpublish(ctx, ch))
	_, err = store.ReadPostsPage(ctx, site, host, selectedPath, nil)
	want(err, ErrNotFound)
	settings.PostsPerPage = 100
	settings, err = store.SetReadingSettings(ctx, site, host, settings.Version, settings)
	must(err)
	must(store.VerifyReadingSettings(ctx))
	publish(page, host, "/uk/news-renamed", "public")
	_, err = store.ReadPostsPage(ctx, site, host, selectedPath, nil)
	want(err, ErrNotFound)
	result, err = store.ReadPostsPage(ctx, site, host, "/uk/news-renamed", nil)
	must(err)
	if result.PostsPerPage != 100 || len(result.Items) != 4 {
		t.Fatal("retained selection did not resume with the maximum page size")
	}

	family := "mysql"
	if engine == PostgreSQL {
		family = "postgres"
	}
	for file, reason := range map[string]string{
		"000165_reading_posts_per_page": "saved posts page size",
		"000166_reading_posts_pages":    "saved posts pages",
	} {
		statement, err := coreMigrations.ReadFile("migrations/" + family + "/" + file + ".down.sql")
		must(err)
		if engine == PostgreSQL {
			_, err = store.db.ExecContext(ctx, string(statement))
		} else {
			err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
		}
		if err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("populated downgrade returned %v", err)
		}
	}
}
