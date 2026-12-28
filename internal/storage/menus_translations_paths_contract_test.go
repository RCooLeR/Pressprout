package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// TestMenusTranslationsAndPathsContract verifies F9 (first_published_at via
// publication operation), F10 (300-entry menus), F15 (move article between
// translation groups), F16 (atomic recursive path prefix rename with 308
// redirects), F18 (?menu=<key> public navigation flag + migration 000481),
// and F20 (optional query params on article/term navigation links) on all 3 SQL engines.
func TestMenusTranslationsAndPathsContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("[%s] %v", engine, err)
		}
	}

	installed, err := store.InstallSite(ctx, "b-admin", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	host := installed.HostID
	adminCred, err := store.SiteUserCredential(ctx, site, "b-admin")
	must(err)
	adminID := adminCred.UserID
	sess := [32]byte{11, 22, 33}
	must(store.CreateUserSession(ctx, site, adminID, 1, sess, now.Add(time.Hour)))

	// Enable en + ja on main garden.
	rs, err := store.ReadingSettings(ctx, site, host)
	must(err)
	rs.Locales = []HomepageLocale{{Locale: "en"}, {Locale: "ja"}}
	_, err = store.SetReadingSettings(ctx, site, host, rs.Version, rs)
	must(err)

	// Provision a custom content type.
	docType := uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: site, TypeID: docType, Namespace: "contract", Key: "doc", Label: "Doc",
	}))
	emptyBody := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)

	// 1. F9: Publish with first_published_at via WritePublicationOperation (requires settings + publish, first publish only).
	d1, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, ContentID: uuid.New(), TypeID: docType, Locale: "en",
		OwnerID: adminID, EditorID: adminID, Title: "Products Hub", Slug: "products", Body: emptyBody,
	})
	must(err)
	past := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)
	auth := OperationAuthority{SiteID: site, ActorID: adminID, Kind: EditorialSession, SessionDigest: sess}
	_, err = store.WritePublicationOperation(ctx, auth, "publish", PublicationOperationInput{
		ContentID: d1.ContentID, ExpectedVersion: d1.Version, HostID: host,
		Revision: d1.Revision, Path: "/products", Visibility: "public", FirstPublishedAt: &past,
	})
	must(err)
	pubPage, redirect, err := store.ResolvePublic(ctx, site, host, "/products")
	must(err)
	if redirect || !pubPage.PublishedAt.Equal(past) {
		t.Fatalf("[%s] PublishedAt = %v (redirect=%v), want %v", engine, pubPage.PublishedAt, redirect, past)
	}
	// Re-publishing with first_published_at MUST be refused with ErrConflict!
	laterPast := time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)
	if _, err := store.WritePublicationOperation(ctx, auth, "publish", PublicationOperationInput{
		ContentID: d1.ContentID, ExpectedVersion: d1.Version + 1, HostID: host,
		Revision: d1.Revision, Path: "/products", Visibility: "public", FirstPublishedAt: &laterPast,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("[%s] setting first_published_at on second publish returned %v, want ErrConflict", engine, err)
	}

	// 2. F10 + F18 + F20: 150-entry menu (>100, <=300) with query params and public_api toggle.
	entries := make([]NavigationEntry, 0, 150)
	entries = append(entries, NavigationEntry{Label: "Filtered Products", ContentID: &d1.ContentID, Query: "?edition=2026&sort=new"})
	for i := 1; i < 150; i++ {
		entries = append(entries, NavigationEntry{Label: fmt.Sprintf("Link %d", i), URL: fmt.Sprintf("/item-%d", i)})
	}
	pubFalse := false
	menu, err := store.SaveNavigationMenuWithOptionsInGarden(ctx, site, host, adminID, "en", "campaign-2026", 0, nil, &pubFalse, entries)
	must(err)
	if menu.Public {
		t.Fatalf("[%s] expected public=false initially", engine)
	}
	// Private menu MUST return ErrNotFound on ReadPublicNavigationByKey!
	if _, err := store.ReadPublicNavigationByKey(ctx, site, host, "en", "campaign-2026", "https://example.test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("[%s] private menu returned %v on ReadPublicNavigationByKey, want ErrNotFound", engine, err)
	}
	// Mark menu public and verify ReadPublicNavigationByKey returns the entry with "?edition=2026&sort=new"!
	pubTrue := true
	menu, err = store.SaveNavigationMenuWithOptionsInGarden(ctx, site, host, adminID, "en", "campaign-2026", menu.Version, nil, &pubTrue, entries)
	must(err)
	if !menu.Public {
		t.Fatalf("[%s] expected public=true after update", engine)
	}
	proj, err := store.ReadPublicNavigationByKey(ctx, site, host, "en", "campaign-2026", "https://example.test")
	must(err)
	if len(proj.Links) == 0 || proj.Links[0].URL != "/products/?edition=2026&sort=new" {
		t.Fatalf("[%s] ReadPublicNavigationByKey link[0] = %+v, want /products/?edition=2026&sort=new", engine, proj.Links)
	}

	// 3. F15: Move article between translation groups (join & detach).
	jaSolo, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, ContentID: uuid.New(), TypeID: docType, Locale: "ja",
		OwnerID: adminID, EditorID: adminID, Title: "製品ハブ", Slug: "products-ja", Body: emptyBody,
	})
	must(err)
	adminGrant := AccessFromCapabilities("", []string{"content", "publish", "settings"})
	// Join jaSolo into d1's translation group!
	joined, err := store.MoveArticleTranslationGroup(ctx, MoveTranslationGroupInput{
		SiteID: site, ContentID: jaSolo.ContentID, TargetGroupID: d1.TranslationGroupID,
		ActorID: adminID, ExpectedVersion: jaSolo.Version, Access: adminGrant,
	})
	must(err)
	jaSnap, err := store.GetRevision(ctx, jaSolo.ContentID, docType, jaSolo.Revision)
	must(err)
	if jaSnap.TranslationGroupID != d1.TranslationGroupID {
		t.Fatalf("[%s] joined group = %s, want %s", engine, jaSnap.TranslationGroupID, d1.TranslationGroupID)
	}
	// Joining another ja draft into the same group MUST conflict!
	jaDup, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, ContentID: uuid.New(), TypeID: docType, Locale: "ja",
		OwnerID: adminID, EditorID: adminID, Title: "重複", Slug: "dup-ja", Body: emptyBody,
	})
	must(err)
	if _, err := store.MoveArticleTranslationGroup(ctx, MoveTranslationGroupInput{
		SiteID: site, ContentID: jaDup.ContentID, TargetGroupID: d1.TranslationGroupID,
		ActorID: adminID, ExpectedVersion: jaDup.Version, Access: adminGrant,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("[%s] duplicate locale join returned %v, want ErrConflict", engine, err)
	}
	// Detach jaSolo back into a brand-new translation group!
	_, err = store.MoveArticleTranslationGroup(ctx, MoveTranslationGroupInput{
		SiteID: site, ContentID: jaSolo.ContentID, TargetGroupID: uuid.Nil,
		ActorID: adminID, ExpectedVersion: joined.Version, Access: adminGrant,
	})
	must(err)
	jaDetachedSnap, err := store.GetRevision(ctx, jaSolo.ContentID, docType, jaSolo.Revision)
	must(err)
	if jaDetachedSnap.TranslationGroupID == d1.TranslationGroupID || jaDetachedSnap.TranslationGroupID == uuid.Nil {
		t.Fatalf("[%s] detached group = %s, want new distinct group", engine, jaDetachedSnap.TranslationGroupID)
	}

	// 4. F16: Atomic recursive path prefix rename (/products/* -> /solutions/*) with 308 redirects!
	childA, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, ContentID: uuid.New(), TypeID: docType, Locale: "en",
		OwnerID: adminID, EditorID: adminID, Title: "Alpha", Slug: "alpha", Body: emptyBody,
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: childA.ContentID, ActorID: adminID, ExpectedVersion: childA.Version},
		HostID: host, Revision: childA.Revision, Path: "/products/alpha", Visibility: "public",
	})
	must(err)
	childB, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, ContentID: uuid.New(), TypeID: docType, Locale: "en",
		OwnerID: adminID, EditorID: adminID, Title: "Beta", Slug: "beta", Body: emptyBody,
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: childB.ContentID, ActorID: adminID, ExpectedVersion: childB.Version},
		HostID: host, Revision: childB.Revision, Path: "/products/suite/beta", Visibility: "public",
	})
	must(err)

	prev, err := store.PreviewPathPrefixRename(ctx, PathPrefixRenameInput{
		SiteID: site, GardenID: host, ActorID: adminID, OldPrefix: "/products", NewPrefix: "/solutions", Access: adminGrant,
	})
	must(err)
	if !prev.CanRename || len(prev.Items) != 2 {
		t.Fatalf("[%s] PreviewPathPrefixRename = %+v, want CanRename=true & 2 items", engine, prev)
	}
	renamed, err := store.RenamePathPrefix(ctx, PathPrefixRenameInput{
		SiteID: site, GardenID: host, ActorID: adminID, OldPrefix: "/products", NewPrefix: "/solutions", Access: adminGrant,
	})
	must(err)
	if renamed.RenamedCount != 2 {
		t.Fatalf("[%s] RenamedCount = %d, want 2", engine, renamed.RenamedCount)
	}
	// Verify new canonical routes AND automatic 308 aliases on old addresses!
	alphaNew, alphaNewRedir, err := store.ResolvePublic(ctx, site, host, "/solutions/alpha")
	must(err)
	if alphaNewRedir || alphaNew.ContentID != childA.ContentID {
		t.Fatalf("[%s] /solutions/alpha resolved to %s (redir=%v), want %s", engine, alphaNew.ContentID, alphaNewRedir, childA.ContentID)
	}
	alphaOld, alphaOldRedir, err := store.ResolvePublic(ctx, site, host, "/products/alpha")
	must(err)
	if !alphaOldRedir || alphaOld.Path != "/solutions/alpha" {
		t.Fatalf("[%s] /products/alpha redirect = (redir=%v, path=%q), want (true, /solutions/alpha)", engine, alphaOldRedir, alphaOld.Path)
	}

	// 5. Verify migration round-trip through 480 cleanly on this engine!
	must(runDownRange(ctx, engine, dsn, coreSchemaVersion, 480))
	must(Migrate(ctx, engine, dsn))
}
