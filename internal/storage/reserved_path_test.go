package storage

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestReservedPaths(t *testing.T) {
	reserved := []string{
		"/_pressprout", "/_pressprout/api/v1/locales",
		"/_media", "/_media/thumb",
		"/admin", "/ADMIN/articles",
		"/api", "/API/v1/content",
		"/login", "/Login/reset",
		"/preview", "/PREVIEW/token",
		"/download", "/Download/brochure",
		"/theme-assets", "/Theme-Assets/site.css",
		"/robots.txt", "/ROBOTS.TXT",
		"/sitemap.xml", "/SITEMAP.XML",
		"/sitemap-posts.xml", "/SITEMAP-1.xml",
		"/llms.txt", "/LLMS.TXT",
		"/.well-known", "/.WELL-KNOWN/openid-configuration",
	}
	for _, p := range reserved {
		if !IsReservedPath(p) {
			t.Errorf("IsReservedPath(%q) = false, want true", p)
		}
		if _, err := NormalizeArticleRedirectPath(p); !errors.Is(err, ErrReservedPath) || !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), ReservedPathMessage) {
			t.Errorf("NormalizeArticleRedirectPath(%q) = %v, want ErrReservedPath", p, err)
		}
		if _, err := NormalizeWordPressRoute(LanguageLayout{}, "en", p); !errors.Is(err, ErrReservedPath) {
			t.Errorf("NormalizeWordPressRoute(%q) = %v, want ErrReservedPath", p, err)
		}
	}
	allowed := []string{
		"/", "/downloads", "/downloads/brochure", "/apis", "/apis/v1",
		"/admins", "/logins", "/previews", "/llms.txt2", "/sitemaps",
		"/ja/download/brochure", "/en/admin/guide", "/uk/llms.txt",
	}
	for _, p := range allowed {
		if IsReservedPath(p) {
			t.Errorf("IsReservedPath(%q) = true, want false", p)
		}
		if got, err := NormalizeArticleRedirectPath(p); err != nil || got != p {
			t.Errorf("NormalizeArticleRedirectPath(%q) = %q, %v", p, got, err)
		}
	}

	// Path-prefixed sub-gardens allow root-only prefixes while still reserving
	// garden-scoped platform routes.
	for _, p := range []string{"/download/brochure", "/preview/demo", "/admin/help", "/api/v1", "/login", "/_media/x", "/theme-assets/x", "/robots.txt", "/.well-known/a", "/hooks/x", "/mcp/x", "/oauth/x"} {
		if IsReservedPathForHost(p, false) {
			t.Errorf("IsReservedPathForHost(%q, false) = true, want false", p)
		}
		if got, err := NormalizeArticleRedirectPathForHost(p, false); err != nil || got != p {
			t.Errorf("NormalizeArticleRedirectPathForHost(%q, false) = %q, %v", p, got, err)
		}
	}
	for _, p := range []string{"/_pressprout/api/v1", "/sitemap.xml", "/sitemap-posts.xml", "/image-sitemap.xml", "/image-sitemap-1.xml", "/news-sitemap.xml", "/news-sitemap-1.xml", "/llms.txt", "/feed", "/feed/rss", "/comments/feed"} {
		if !IsReservedPathForHost(p, false) {
			t.Errorf("IsReservedPathForHost(%q, false) = false, want true", p)
		}
		if _, err := NormalizeArticleRedirectPathForHost(p, false); !errors.Is(err, ErrReservedPath) {
			t.Errorf("NormalizeArticleRedirectPathForHost(%q, false) = %v, want ErrReservedPath", p, err)
		}
	}
}

func TestReservedPathContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "reserved", Label: "Reserved test",
	}))
	// Grant an actor publish rights for scheduling tests.
	actor, err := store.CreateSiteUser(ctx, contractSite, "reserved-actor", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	if _, err := store.SetReadingSettings(ctx, contractSite, contractHost, 0, ReadingSettings{
		DefaultLocale: "en",
		Locales:       []HomepageLocale{{Locale: "en"}, {Locale: "ja"}},
	}); err != nil {
		t.Fatal(err)
	}
	create := func(locale, slug string) Snapshot {
		t.Helper()
		d, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor,
			Locale: locale, Title: "Article " + slug, Slug: slug, Body: []byte("[]"),
		})
		must(err)
		return d
	}

	// 1. New publish, schedule, redirect source and WordPress import at reserved paths are refused.
	draft := create("en", "brochure")
	for _, bad := range []string{"/download/brochure", "/DOWNLOAD/brochure", "/llms.txt", "/admin/test", "/login", "/.well-known/a", "/sitemap-posts.xml"} {
		_, err := store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
			HostID: contractHost, Revision: draft.Revision, Path: bad, Visibility: "public",
		})
		if !errors.Is(err, ErrReservedPath) {
			t.Fatalf("Publish(%q) = %v, want ErrReservedPath", bad, err)
		}
	}
	_, err = store.SchedulePublication(ctx, ScheduleInput{
		PublishInput: PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
			HostID: contractHost, Revision: draft.Revision, Path: "/download/brochure", Visibility: "public",
		},
		DueAt: time.Now().UTC().Add(time.Hour), Timezone: "UTC",
	})
	if !errors.Is(err, ErrReservedPath) {
		t.Fatalf("SchedulePublication(/download/brochure) = %v, want ErrReservedPath", err)
	}
	_, err = store.ImportWordPressItem(ctx, WordPressImportInput{
		SourceKey: "wp-reserved", ExternalID: 1, GroupKey: "grp-1", Fingerprint: sha256.Sum256([]byte("wp-1")),
		Draft: CreateDraftInput{
			SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor,
			Locale: "en", Title: "Imported", Slug: "imported", Body: []byte("[]"),
		},
		HostID: contractHost, PublishPath: "/download/imported",
	})
	if !errors.Is(err, ErrReservedPath) {
		t.Fatalf("ImportWordPressItem(/download/imported) = %v, want ErrReservedPath", err)
	}

	// 2. Non-reserved similar prefixes (/downloads, /apis) and language-prefixed paths (/ja/download/x) succeed.
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version},
		HostID: contractHost, Revision: draft.Revision, Path: "/downloads/brochure", Visibility: "public",
	})
	must(err)
	// Redirect source at a reserved path is refused.
	if _, err := store.SetArticleRedirect(ctx, PublicationChange{
		SiteID: contractSite, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 2,
	}, contractHost, "/llms.txt", 301); !errors.Is(err, ErrReservedPath) {
		t.Fatalf("SetArticleRedirect(/llms.txt) = %v, want ErrReservedPath", err)
	}

	jaDraft := create("ja", "brochure")
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: jaDraft.ContentID, ActorID: actor, ExpectedVersion: jaDraft.Version},
		HostID: contractHost, Revision: jaDraft.Revision, Path: "/ja/download/brochure", Visibility: "public",
	})
	must(err)

	// 3. An already-published page at a reserved address can be republished and scheduled at that address.
	legacy := create("en", "legacy-dl")
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: legacy.ContentID, ActorID: actor, ExpectedVersion: legacy.Version},
		HostID: contractHost, Revision: legacy.Revision, Path: "/legacy-temp", Visibility: "public",
	})
	must(err)
	// Simulate a page that already held /download/legacy before the update.
	_, err = store.db.ExecContext(ctx, store.bind(`UPDATE published_items SET canonical_path='/download/legacy' WHERE site_id=? AND content_id=?`),
		store.id(contractSite), store.id(legacy.ContentID))
	must(err)
	_, err = store.db.ExecContext(ctx, store.bind(`UPDATE routes SET normalized_path='/download/legacy' WHERE site_id=? AND content_id=? AND kind='canonical'`),
		store.id(contractSite), store.id(legacy.ContentID))
	must(err)
	st, err := store.ContentStatus(ctx, contractSite, legacy.ContentID)
	must(err)
	saved, err := store.SaveDraft(ctx, SaveDraftInput{
		ContentID: legacy.ContentID, TypeID: contractType, EditorID: actor, ExpectedVersion: st.Version,
		Title: "Updated legacy", Slug: "legacy-dl", Body: []byte("[]"),
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: legacy.ContentID, ActorID: actor, ExpectedVersion: saved.Version},
		HostID: contractHost, Revision: saved.Revision, Path: "/download/legacy", Visibility: "public",
	})
	must(err)

	// 4. A schedule persisted before the update still executes cleanly when due.
	preSched := create("en", "pre-sched")
	now := time.Now().UTC().Truncate(time.Microsecond)
	store.now = func() time.Time { return now }
	schedID := uuid.New()
	_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO publication_schedules
		(schedule_id,site_id,content_id,actor_id,host_id,locale,revision,normalized_path,visibility,due_at,display_timezone,generation,state,failure_reason,publication_generation,action,expected_public_revision,expected_publication_generation,campaign_launch)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,1,'pending','',0,'publish',0,0,FALSE)`),
		store.id(schedID), store.id(contractSite), store.id(preSched.ContentID), store.id(actor), store.id(contractHost),
		"en", preSched.Revision, "/download/preexisting", "public", now.Add(-time.Minute), "UTC")
	must(err)
	ran, err := store.RunSchedule(ctx, contractSite)
	must(err)
	if ran.State != "completed" || ran.Path != "/download/preexisting" {
		t.Fatalf("pre-existing schedule = %+v, want completed at /download/preexisting", ran)
	}

	// 5. Path-prefixed sub-gardens allow root-only prefixes (/download/x, /admin/x,
	// /preview/x) while separate-host gardens act as host roots and refuse them.
	subGarden, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: contractSite, ActorID: actor, Key: "library", Name: "Library", Address: "library",
		SegmentsBeforeLanguage: 1, AllTypes: true, DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)
	subDraft, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, GardenID: subGarden.GardenID, TypeID: contractType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Sub Brochure", Slug: "sub-brochure", Body: []byte("[]"),
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: subDraft.ContentID, ActorID: actor, ExpectedVersion: subDraft.Version},
		HostID: subGarden.GardenID, Revision: subDraft.Revision, Path: "/download/brochure", Visibility: "public",
	})
	must(err)
	if _, err := store.SetArticleRedirect(ctx, PublicationChange{
		SiteID: contractSite, ContentID: subDraft.ContentID, ActorID: actor, ExpectedVersion: 2,
	}, subGarden.GardenID, "/download/old-brochure", 301); err != nil {
		t.Fatalf("sub-garden SetArticleRedirect(/download/old-brochure) = %v", err)
	}
	if _, err := store.SetPatternRedirect(ctx, contractSite, subGarden.GardenID, 0, PatternRedirect{
		Source: "/download/*", Target: "/files/*", Status: 301,
	}); err != nil {
		t.Fatalf("sub-garden SetPatternRedirect(/download/*) = %v", err)
	}
	if _, err := store.SetExternalRedirect(ctx, contractSite, subGarden.GardenID, actor, 0, ExternalRedirect{
		Source: "/preview/external", Target: "https://example.org/demo", Status: 302,
	}); err != nil {
		t.Fatalf("sub-garden SetExternalRedirect(/preview/external) = %v", err)
	}
	// Garden-scoped platform paths stay refused in path-prefixed sub-gardens.
	subBad, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, GardenID: subGarden.GardenID, TypeID: contractType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Sub Sitemap", Slug: "sub-sitemap", Body: []byte("[]"),
	})
	must(err)
	for _, bad := range []string{"/sitemap.xml", "/image-sitemap.xml", "/news-sitemap.xml", "/llms.txt", "/_pressprout/api/v1/x", "/feed/rss", "/comments/feed"} {
		if _, err := store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: subBad.ContentID, ActorID: actor, ExpectedVersion: subBad.Version},
			HostID: subGarden.GardenID, Revision: subBad.Revision, Path: bad, Visibility: "public",
		}); !errors.Is(err, ErrReservedPath) {
			t.Fatalf("sub-garden Publish(%q) = %v, want ErrReservedPath", bad, err)
		}
	}

	// Separate-host garden acts as a host root and refuses /download/x, /preview/x, /admin/x.
	sepHost := uuid.New()
	_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO gardens
		(site_id,garden_id,garden_key,name,main_slot,parent_garden_id,address,segments_before_language,state,all_types,version,updated_by,updated_at)
		VALUES (?,?,'standalone','Standalone',NULL,NULL,'',0,?,TRUE,1,?,?)`),
		store.id(contractSite), store.id(sepHost), GardenStateSeparate, store.id(actor), now)
	must(err)
	if _, err := store.SetReadingSettings(ctx, contractSite, sepHost, 0, ReadingSettings{
		DefaultLocale: "en", Locales: []HomepageLocale{{Locale: "en"}},
	}); err != nil {
		t.Fatal(err)
	}
	sepDraft, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, GardenID: sepHost, TypeID: contractType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Sep Download", Slug: "sep-dl", Body: []byte("[]"),
	})
	must(err)
	for _, bad := range []string{"/download/brochure", "/preview/demo", "/admin/help", "/llms.txt", "/sitemap.xml"} {
		if _, err := store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{SiteID: contractSite, ContentID: sepDraft.ContentID, ActorID: actor, ExpectedVersion: sepDraft.Version},
			HostID: sepHost, Revision: sepDraft.Revision, Path: bad, Visibility: "public",
		}); !errors.Is(err, ErrReservedPath) {
			t.Fatalf("separate-host Publish(%q) = %v, want ErrReservedPath", bad, err)
		}
	}
}
