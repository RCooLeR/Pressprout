package storage

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

func TestFeedBodyByteBatches(t *testing.T) {
	items := make([]PublishedItem, 6)
	for index := range items {
		items[index].ContentID = uuid.New()
	}
	sizes := map[uuid.UUID]int64{
		items[1].ContentID: feedBodyBatchBytes + 1,
		items[3].ContentID: feedBodyBatchBytes - 1,
		items[4].ContentID: 1,
		items[5].ContentID: 1,
	}
	consumed, keys := feedBodyBatch(items, sizes)
	if consumed != 3 || len(keys) != 1 || keys[0].ContentID != items[1].ContentID {
		t.Fatal("oversized body was not fetched alone")
	}
	consumed, keys = feedBodyBatch(items[3:], sizes)
	if consumed != 2 || len(keys) != 2 || keys[1].ContentID != items[4].ContentID {
		t.Fatal("exact byte budget did not fit before continuation")
	}
	consumed, keys = feedBodyBatch(items[:1], sizes)
	if consumed != 1 || len(keys) != 0 {
		t.Fatal("an entry without readable bodies reserved a body query")
	}
}

func TestSyndicationFeedContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, otherHost, post, page := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, def := range []TypeDefinition{
		{SiteID: site, TypeID: post, Namespace: "core", Key: "post", Label: "Post"},
		{SiteID: site, TypeID: page, Namespace: "core", Key: "page", Label: "Page"},
	} {
		must(store.ProvisionType(ctx, def))
	}
	must(store.EnableReusableSections(ctx, site))
	actor, err := store.CreateSiteUser(ctx, site, "feed-manager", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO reading_settings(site_id,host_id,version,default_locale,locales,posts_per_page)
		VALUES(?,?,7,'en','[{"locale":"en"}]',13)`), store.id(site), store.id(host))
	must(err)
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	if settings.Version != 7 || settings.FeedItems != 20 || settings.FeedContent != FeedContentLinks || settings.PostsPerPage != 13 {
		t.Fatalf("reading settings without feed columns did not get defaults: %+v", settings)
	}
	for _, bad := range []ReadingSettings{{FeedItems: -1}, {FeedItems: maxFeedItems + 1}, {FeedContent: "invalid"}} {
		bad.DefaultLocale, bad.Locales = settings.DefaultLocale, settings.Locales
		if _, err := store.SetReadingSettings(ctx, site, host, settings.Version, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid feed setting returned %v", err)
		}
	}
	now := time.Date(2026, 11, 25, 18, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	draft := func(kind uuid.UUID, locale, title string, body []byte) Snapshot {
		t.Helper()
		item, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor,
			Locale: locale, Title: title, Body: body})
		must(err)
		return item
	}
	change := func(item Snapshot) PublicationChange {
		t.Helper()
		status, err := store.ContentStatus(ctx, site, item.ContentID)
		must(err)
		return PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: status.Version}
	}
	publish := func(item Snapshot, on uuid.UUID, path, visibility string) {
		t.Helper()
		now = now.Add(time.Minute)
		_, err := store.Publish(ctx, PublishInput{PublicationChange: change(item), HostID: on, Path: path,
			Revision: item.Revision, Visibility: visibility})
		must(err)
	}
	legacy := func(text string) []byte {
		return fmt.Appendf(nil, `[{"type":"paragraph","text":%q}]`, text)
	}
	paragraph := func(text string) []byte {
		return fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":%q}}]}`, uuid.New(), text)
	}
	fragment := draft(SectionTypeID(site), "en", "Pinned fragment", paragraph("Approved text from the exact section revision"))
	must(store.ApproveReusableSection(ctx, change(fragment), fragment.Revision))
	pin := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"blocks":[{"id":%q,"type":"core.section","version":1,"attrs":{"section_id":%q,"revision":%d}}]}`,
		uuid.New(), fragment.ContentID, fragment.Revision)
	article := draft(post, "en", "Published article", pin)
	publish(article, host, "/en/published", "public")
	_, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: article.ContentID, TypeID: post, EditorID: actor,
		ExpectedVersion: change(article).ExpectedVersion, Title: article.Title, Body: legacy("UNPUBLISHED-ARTICLE-TEXT")})
	must(err)
	_, err = store.SaveDraft(ctx, SaveDraftInput{ContentID: fragment.ContentID, TypeID: fragment.TypeID, EditorID: actor,
		ExpectedVersion: change(fragment).ExpectedVersion, Title: fragment.Title, Body: paragraph("UNAPPROVED-SECTION-TEXT")})
	must(err)
	long := strings.Repeat("Довгий текст ", 53_000)
	firstLong := draft(post, "en", "Long public text one", legacy(long+"first-end"))
	publish(firstLong, host, "/en/long-one", "public")
	secondLong := draft(post, "en", "Long public text two", legacy(long+"second-end"))
	publish(secondLong, host, "/en/long-two", "public")
	postsPageBody := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"excerpt":"REPLACED-POSTS-PAGE-EXCERPT","blocks":[{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":"REPLACED-POSTS-PAGE-BODY"}}]}`, uuid.New())
	postsPage := draft(page, "en", "Posts page", postsPageBody)
	publish(postsPage, host, "/en/posts", "public")
	publish(draft(post, "en", "Private edition", legacy("PRIVATE-TEXT")), host, "/en/private", "private")
	publish(draft(post, "en", "Another host", legacy("OTHER-HOST-TEXT")), otherHost, "/en/other", "public")
	publish(draft(post, "uk", "Інша мова", legacy("OTHER-LOCALE-TEXT")), host, "/uk/other", "public")
	draft(post, "en", "Draft only", legacy("UNPUBLISHED-DRAFT-TEXT"))

	trace := func(scan func(context.Context) error) map[string]int {
		t.Helper()
		traces := diagnostics.NewStore(1, 0)
		traced, capture := traces.Begin(ctx, site, "GET", "/_pressprout/en/feed.rss")
		must(scan(traced))
		traces.Finish(capture)
		result := traces.Latest(site, 1)
		if len(result) != 1 {
			t.Fatal("missing feed trace")
		}
		out := make(map[string]int)
		for _, operation := range result[0].Operations {
			out[operation.Name]++
		}
		return out
	}
	links := 0
	ops := trace(func(traced context.Context) error {
		return store.WalkPublicFeed(traced, site, host, "en", func(mode string, entry FeedEntry) error {
			if mode != FeedContentLinks || entry.Text != "" || entry.Summary != "" || entry.Excerpt != "" {
				t.Fatal("default link feed emitted text")
			}
			links++
			return nil
		})
	})
	if links != 4 || !maps.Equal(ops, map[string]int{"public_feed_settings": 1, "public_archive_listing": 1}) {
		t.Fatalf("default feed links=%d SQL=%v", links, ops)
	}
	t.Logf("links mode statements: %v", ops)
	settings.FeedItems, settings.FeedContent = 4, FeedContentFull
	settings.Locales[0].PostsPageID = &postsPage.ContentID
	settings.Locales[0].SiteProfile = SiteProfile{SiteTitle: "Harbour journal", Tagline: "Letters from the coast"}
	settings, err = store.SetReadingSettings(ctx, site, host, settings.Version, settings)
	must(err)
	stale := settings
	stale.FeedItems = 2
	if _, err := store.SetReadingSettings(ctx, site, host, settings.Version-1, stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale feed settings returned %v", err)
	}
	var ordered []uuid.UUID
	total := 0
	ops = trace(func(traced context.Context) error {
		return store.WalkPublicFeedWithProfile(traced, site, host, "en", func(profile SiteProfile) error {
			if profile != settings.Locales[0].SiteProfile {
				t.Fatalf("edition profile = %+v, want %+v", profile, settings.Locales[0].SiteProfile)
			}
			return nil
		}, func(mode string, entry FeedEntry) error {
			if mode != FeedContentFull {
				t.Fatalf("full feed returned mode %q", mode)
			}
			ordered = append(ordered, entry.ContentID)
			switch entry.ContentID {
			case postsPage.ContentID:
				if entry.Text != "" || entry.Summary != "" {
					t.Fatal("feed exposed replaced Posts Page text")
				}
				// A concurrent removal must leave this in-progress snapshot intact.
				must(store.Unpublish(ctx, change(article)))
			case firstLong.ContentID, secondLong.ContentID:
				if entry.Text != long+"first-end" && entry.Text != long+"second-end" {
					t.Fatal("full feed lost or clipped long visible text")
				}
				total += len(entry.Text)
			case article.ContentID:
				if entry.Revision != article.Revision || entry.Text != "Approved text from the exact section revision" || entry.Summary != entry.Text {
					t.Fatalf("feed used a non-selected revision or section: %+v", entry)
				}
			default:
				t.Fatal("feed returned draft, private, foreign host or other locale")
			}
			return nil
		})
	})
	if len(ordered) != 4 || ordered[0] != postsPage.ContentID || ordered[1] != secondLong.ContentID ||
		ordered[2] != firstLong.ContentID || ordered[3] != article.ContentID || total <= 2<<20 {
		t.Fatalf("unexpected full-feed ordering or text byte count: %v, %d", ordered, total)
	}
	if !maps.Equal(ops, map[string]int{"public_feed_settings": 1, "public_archive_listing": 1, "public_feed_body_sizes": 1, "public_feed_bodies": 2, "section_pinned_revision": 1}) {
		t.Fatalf("full-feed statements: %v", ops)
	}
	t.Logf("full mode streamed %d visible bytes; statements: %v", total, ops)
	settings.FeedItems, settings.FeedContent = 2, FeedContentExcerpt
	settings, err = store.SetReadingSettings(ctx, site, host, settings.Version, settings)
	must(err)
	seen := 0
	must(store.WalkPublicFeed(ctx, site, host, "en", func(mode string, entry FeedEntry) error {
		seen++
		if mode != FeedContentExcerpt || (entry.ContentID != postsPage.ContentID && entry.ContentID != secondLong.ContentID) {
			t.Fatal("excerpt feed returned the wrong scope, order or mode")
		}
		if entry.Text != "" || (entry.ContentID == postsPage.ContentID && entry.Summary != "") {
			t.Fatal("excerpt feed exposed body text or the replaced Posts Page excerpt")
		}
		if entry.ContentID == secondLong.ContentID && (!strings.HasSuffix(entry.Summary, "…") || len(entry.Summary) > 800) {
			t.Fatal("excerpt did not bound the long publication")
		}
		return nil
	}))
	if seen != 2 {
		t.Fatalf("feed item preference returned %d entries", seen)
	}
	stop := errors.New("stop writer")
	seen = 0
	if err := store.WalkPublicFeed(ctx, site, host, "en", func(string, FeedEntry) error {
		seen++
		return stop
	}); err != stop || seen != 1 {
		t.Fatalf("callback failure was not propagated immediately: %v (%d callbacks)", err, seen)
	}
	manual := strings.Repeat("Довгий авторський уривок ", 60) + "кінець"
	pinnedWithSummary := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"excerpt":%q,"blocks":[{"id":%q,"type":"core.section","version":1,"attrs":{"section_id":%q,"revision":%d}}]}`,
		manual, uuid.New(), fragment.ContentID, fragment.Revision)
	withBody := draft(post, "en", "Authored excerpt and section", pinnedWithSummary)
	publish(withBody, host, "/en/authored", "public")
	withoutBody := draft(post, "en", "Excerpt only", fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"excerpt":%q,"blocks":[]}`, manual))
	publish(withoutBody, host, "/en/summary-only", "public")
	seen = 0
	ops = trace(func(traced context.Context) error {
		return store.WalkPublicFeed(traced, site, host, "en", func(mode string, entry FeedEntry) error {
			seen++
			if mode != FeedContentExcerpt || entry.Summary != manual || entry.Text != "" ||
				(entry.ContentID != withBody.ContentID && entry.ContentID != withoutBody.ContentID) {
				t.Fatal("excerpt mode changed authored text")
			}
			return nil
		})
	})
	if seen != 2 || !maps.Equal(ops, map[string]int{"public_feed_settings": 1, "public_archive_listing": 1}) {
		t.Fatalf("authored excerpt feed returned %d entries with SQL %v", seen, ops)
	}
	settings.FeedContent = FeedContentFull
	settings, err = store.SetReadingSettings(ctx, site, host, settings.Version, settings)
	must(err)
	seen = 0
	must(store.WalkPublicFeed(ctx, site, host, "en", func(mode string, entry FeedEntry) error {
		seen++
		if mode != FeedContentFull || entry.Summary != manual ||
			(entry.ContentID == withBody.ContentID && entry.Text != "Approved text from the exact section revision") ||
			(entry.ContentID == withoutBody.ContentID && entry.Text != "") ||
			(entry.ContentID != withBody.ContentID && entry.ContentID != withoutBody.ContentID) {
			t.Fatal("full feed changed authored summary or the published body")
		}
		return nil
	}))
	if seen != 2 {
		t.Fatalf("authored full feed returned %d entries", seen)
	}
	blank := fmt.Appendf(nil, `{"format":"pressprout.blocks","version":1,"excerpt":" \t\n ","blocks":[{"id":%q,"type":"core.paragraph","version":1,"attrs":{"text":"Body-derived summary"}}]}`, uuid.New())
	fallback := draft(post, "en", "Blank excerpt", blank)
	publish(fallback, host, "/en/fallback", "public")
	settings.FeedContent = FeedContentExcerpt
	settings, err = store.SetReadingSettings(ctx, site, host, settings.Version, settings)
	must(err)
	seen = 0
	ops = trace(func(traced context.Context) error {
		return store.WalkPublicFeed(traced, site, host, "en", func(mode string, entry FeedEntry) error {
			seen++
			if mode != FeedContentExcerpt || entry.Text != "" ||
				(entry.ContentID == fallback.ContentID && entry.Summary != "Body-derived summary") ||
				(entry.ContentID == withoutBody.ContentID && entry.Summary != manual) ||
				(entry.ContentID != fallback.ContentID && entry.ContentID != withoutBody.ContentID) {
				t.Fatal("mixed excerpt feed selected the wrong summary")
			}
			return nil
		})
	})
	if seen != 2 || !maps.Equal(ops, map[string]int{"public_feed_settings": 1, "public_archive_listing": 1, "public_feed_bodies": 1}) {
		t.Fatalf("mixed excerpt feed returned %d entries with SQL %v", seen, ops)
	}
	// The type filter precedes the site-wide item limit. Withdrawing the
	// only item must move the feed clock forward, even on an empty feed.
	grants := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: grants, Namespace: "office", Key: "grant", Label: "Grants"}))
	grant := draft(grants, "en", "Local grant", legacy("Apply now"))
	publish(grant, host, "/en/grant", "public")
	firstTime := now
	for i := range 3 {
		publish(draft(post, "en", "News", legacy("Update")), host, fmt.Sprintf("/en/new-%d", i), "public")
	}
	readGrants := func(want int, expected time.Time) {
		t.Helper()
		count := 0
		must(store.WalkArchiveFeed(ctx, site, host, "en", "office", "grant", func(meta FeedMetadata) error {
			if meta.TypeLabel != "Grants" || !meta.ChangedAt.Equal(expected) {
				t.Fatalf("metadata %+v, want %v", meta, expected)
			}
			return nil
		}, func(mode string, entry FeedEntry) error {
			if entry.ContentID != grant.ContentID {
				t.Fatal("another type displaced the grant")
			}
			count++
			return nil
		}))
		if count != want {
			t.Fatalf("grant count %d, want %d", count, want)
		}
	}
	readGrants(1, firstTime)
	now = now.Add(time.Minute)
	must(store.Unpublish(ctx, change(grant)))
	readGrants(0, now)
	readGrants(0, now)
	must(store.VerifyReadingSettings(ctx))
}
