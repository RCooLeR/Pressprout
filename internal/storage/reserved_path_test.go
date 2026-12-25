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
}
