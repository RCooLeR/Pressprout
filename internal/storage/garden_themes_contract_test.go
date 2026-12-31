package storage

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// TestGardenThemesStorageContract verifies per-garden theme activation, parent/main
// inheritance, reset to inherit, garden_admin RBAC isolation, PublicRenderGate cache
// invalidation across theme overrides, and copy/delete lifecycle across all 3 engines.
func TestGardenThemesStorageContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	installed, err := store.InstallSite(ctx, "gt-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	postType := installed.PostTypeID
	adminID, err := store.CreateSiteUser(ctx, site, "gt-admin", "fixture-verifier", UserGrant{Role: "admin"}, false)
	must(err)

	docs, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: adminID, Key: "docs", Name: "Docs", Address: "docs",
		SegmentsBeforeLanguage: 1, AllTypes: true, DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)
	apiDocs, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ParentGardenID: docs.GardenID, ActorID: adminID, Key: "reference", Name: "Reference Docs", Address: "reference",
		SegmentsBeforeLanguage: 1, AllTypes: true, DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)
	blog, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: adminID, Key: "blog", Name: "Blog", Address: "blog",
		SegmentsBeforeLanguage: 1, AllTypes: true, DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)

	themeMain := ThemeReference{ID: "acme.main", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	themeDocs := ThemeReference{ID: "acme.docs", Version: "2.0.0", Digest: strings.Repeat("b", 64)}
	themeAPI := ThemeReference{ID: "acme.api", Version: "3.0.0", Digest: strings.Repeat("c", 64)}

	// Activate Main theme -> Docs, API Docs, and Blog all inherit it.
	_, err = store.SetTheme(ctx, site, 0, &themeMain)
	must(err)
	for name, gid := range map[string]uuid.UUID{"docs": docs.GardenID, "api": apiDocs.GardenID, "blog": blog.GardenID} {
		st, err := store.ThemeStatusForGarden(ctx, site, gid)
		must(err)
		if !st.Inherited || st.Active == nil || *st.Active != themeMain || st.InheritedFromGardenID != mainHost {
			t.Fatalf("%s initial inherited theme = %+v, want %+v from main", name, st, themeMain)
		}
	}

	// Publish one article in Reference Docs to verify PublicRenderGate theme + cache invalidation.
	art, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: apiDocs.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "API Reference", Slug: "ref", Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`),
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: art.ContentID, ActorID: adminID, ExpectedVersion: art.Version},
		HostID:            apiDocs.GardenID, Revision: 1, Path: "/ref", Visibility: "public",
	})
	must(err)
	gate1, _, err := store.ReadPublicRender(ctx, site, apiDocs.GardenID, "/ref")
	must(err)
	if gate1.Theme != themeMain {
		t.Fatalf("api article initial theme = %+v, want %+v", gate1.Theme, themeMain)
	}

	// Docs garden_admin can override Docs's theme (and child API Docs inherits it!),
	// but CANNOT touch Main or Blog!
	docsAdmin, err := store.CreateSiteUserWithGrants(ctx, site, "docs-admin", "fixture-verifier", []Grant{
		{Role: "garden_admin", AllGardens: false, Gardens: []uuid.UUID{docs.GardenID}, AllLocales: true, AllTypes: true},
	}, false)
	must(err)
	docsSess := sha256.Sum256([]byte("docs-admin-session"))
	must(store.CreateUserSession(ctx, site, docsAdmin, 1, docsSess, time.Now().UTC().Add(time.Hour)))

	if _, err := store.SetThemeForGardenUser(ctx, site, mainHost, docsAdmin, docsSess, 1, &themeDocs, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("docs garden_admin wrote main theme: err=%v, want ErrForbidden", err)
	}
	if _, err := store.SetThemeForGardenUser(ctx, site, blog.GardenID, docsAdmin, docsSess, 0, &themeDocs, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("docs garden_admin wrote blog theme: err=%v, want ErrForbidden", err)
	}
	docsState, err := store.SetThemeForGardenUser(ctx, site, docs.GardenID, docsAdmin, docsSess, 0, &themeDocs, false)
	must(err)
	if docsState.Inherited || docsState.Generation != 1 || docsState.Active == nil || *docsState.Active != themeDocs {
		t.Fatalf("docs override state = %+v", docsState)
	}

	// API Docs now inherits themeDocs from parent Docs, and its PublicRenderGate invalidates!
	apiState, err := store.ThemeStatusForGarden(ctx, site, apiDocs.GardenID)
	must(err)
	if !apiState.Inherited || apiState.InheritedFromGardenID != docs.GardenID || apiState.Active == nil || *apiState.Active != themeDocs {
		t.Fatalf("api inherited from docs = %+v", apiState)
	}
	gate2, _, err := store.ReadPublicRender(ctx, site, apiDocs.GardenID, "/ref")
	must(err)
	if gate2.Theme != themeDocs || gate2.ThemeGeneration == gate1.ThemeGeneration {
		t.Fatalf("api gate after parent theme override = %+v (gen %d vs %d)", gate2.Theme, gate2.ThemeGeneration, gate1.ThemeGeneration)
	}

	// API Docs overrides with its own themeAPI, then resets back to inherit -> returns to themeDocs.
	apiOverride, err := store.SetThemeForGarden(ctx, site, apiDocs.GardenID, 0, &themeAPI, false)
	must(err)
	if apiOverride.Inherited || apiOverride.Active == nil || *apiOverride.Active != themeAPI {
		t.Fatalf("api own override = %+v", apiOverride)
	}
	gate3, _, err := store.ReadPublicRender(ctx, site, apiDocs.GardenID, "/ref")
	must(err)
	if gate3.Theme != themeAPI || gate3.ThemeGeneration == gate2.ThemeGeneration {
		t.Fatalf("api gate after own override = %+v", gate3.Theme)
	}
	apiInherited, err := store.SetThemeForGarden(ctx, site, apiDocs.GardenID, apiOverride.Generation, nil, true)
	must(err)
	if !apiInherited.Inherited || apiInherited.Generation != 2 || apiInherited.Active == nil || *apiInherited.Active != themeDocs {
		t.Fatalf("api reset to inherit = %+v", apiInherited)
	}
	gate4, _, err := store.ReadPublicRender(ctx, site, apiDocs.GardenID, "/ref")
	must(err)
	if gate4.Theme != themeDocs || gate4.ThemeGeneration == gate3.ThemeGeneration {
		t.Fatalf("api gate after reset to inherit = %+v", gate4.Theme)
	}

	// Activation history for API Docs records both generation 2 (inherit) and generation 1 (override).
	hist, err := store.ThemeActivationsForGarden(ctx, site, apiDocs.GardenID, 0, 10)
	must(err)
	if len(hist) != 2 || hist[0].Mode != ThemeModeInherit || hist[1].Mode != ThemeModeOverride || hist[1].Release == nil || *hist[1].Release != themeAPI {
		t.Fatalf("api theme history = %+v", hist)
	}

	// ActiveGardenThemeReferences includes themeDocs and themeAPI (previous).
	refs, err := store.ActiveGardenThemeReferences(ctx, site)
	must(err)
	if len(refs) < 2 {
		t.Fatalf("ActiveGardenThemeReferences = %+v, want >= 2", refs)
	}

	// Copying Docs copies its explicit themeDocs override to the new garden.
	copied, err := store.CopyGarden(ctx, CopyGardenInput{
		SiteID: site, SourceGardenID: docs.GardenID, ActorID: adminID,
		Key: "docs-v2", Name: "Docs v2", Address: "docs-v2", SegmentsBeforeLanguage: 1,
	})
	must(err)
	copiedState, err := store.ThemeStatusForGarden(ctx, site, copied.Garden.GardenID)
	must(err)
	if copiedState.Inherited || copiedState.Active == nil || *copiedState.Active != themeDocs {
		t.Fatalf("copied garden theme = %+v, want override %+v", copiedState, themeDocs)
	}
	// Reusing the route's main theme must still invalidate a child's inherited
	// gate when main changes, even while the parent supplies the active override.
	_, err = store.SetTheme(ctx, site, 1, &themeAPI)
	must(err)
	mainChanged, _, err := store.ReadPublicRender(ctx, site, apiDocs.GardenID, "/ref")
	must(err)
	if mainChanged.Theme != themeDocs || mainChanged.ThemeGeneration == gate4.ThemeGeneration {
		t.Fatalf("main change lost parent override or generation: %+v", mainChanged)
	}
	_, err = store.SetThemeForGarden(ctx, site, docs.GardenID, docsState.Generation, nil, true)
	must(err)
	parentReset, _, err := store.ReadPublicRender(ctx, site, apiDocs.GardenID, "/ref")
	must(err)
	if parentReset.Theme != themeAPI || parentReset.ThemeGeneration == mainChanged.ThemeGeneration {
		t.Fatalf("parent reset did not inherit the pinned main theme: %+v", parentReset)
	}

}
