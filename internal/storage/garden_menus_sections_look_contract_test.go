package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// TestGardenMenusSectionsLookStorageContract verifies Step 6 storage behavior across
// PostgreSQL, MySQL, and MariaDB:
// 1. Per-garden navigation menus, theme location assignments, own -> parent -> main
//    inheritance, and PublicRenderGate cache invalidation on ancestor or own menu changes.
// 2. Per-garden site sections allowing the same section key and member content type to be
//    claimed independently in multiple gardens, refusing cross-garden roots.
// 3. Per-garden look (layout, token_set, navigation, menu_key) with parent inheritance,
//    applied to unplaced articles and overridden field-by-field by enclosing site sections.
// 4. Per-garden site option editions with own -> parent -> main inheritance, reset to
//    inherited via DeleteOptionEditionInGarden, and VerifySiteOptionPages validation.
// 5. Garden deletion cleanup of garden-scoped menus, audit rows, sections, and option values.
// 6. Downgrade guards refusing 000467..000439 when sub-garden rows or look exist, and clean
//    467 -> 438 -> 467 downgrade/upgrade round trip.
func TestGardenMenusSectionsLookStorageContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	installed, err := store.InstallSite(ctx, "step6-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	pageType := installed.PageTypeID
	postType := installed.PostTypeID
	actor, err := store.CreateSiteUser(ctx, site, "step6-admin", "fixture-verifier", UserGrant{Role: "admin"}, false)
	must(err)

	_, err = store.SetModule(ctx, builtinmodules.Sections, true)
	must(err)

	sessionDigest := sha256.Sum256([]byte("step6-owner-session"))
	must(store.CreateUserSession(ctx, site, actor, 1, sessionDigest, time.Now().UTC().Add(2*time.Hour)))

	// Create 3-level hierarchy: Main -> Products (/products) -> Spring (/products/spring).
	products, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: actor, Key: "products", Name: "Products", Address: "products",
		SegmentsBeforeLanguage: 1, AllTypes: true, DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)
	spring, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ParentGardenID: products.GardenID, ActorID: actor, Key: "spring", Name: "Spring Launch",
		Address: "spring", SegmentsBeforeLanguage: 1, AllTypes: true, DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)

	// 1. Per-garden menus, locations, inheritance, and render-gate invalidation.
	_, err = store.SaveNamedNavigationMenuInGarden(ctx, site, uuid.Nil, actor, "en", "main-nav", 0, "Main Nav", []NavigationEntry{
		{Label: "Main Home", URL: "/"},
	})
	must(err)
	_, err = store.AssignNavigationLocationsInGarden(ctx, site, uuid.Nil, "en", []NavigationLocation{
		{Location: "header", MenuKey: "main-nav"},
	})
	must(err)

	// Main, Products, and Spring all resolve "header" -> "Main Home".
	for name, host := range map[string]uuid.UUID{"main": mainHost, "products": products.GardenID, "spring": spring.GardenID} {
		links, err := store.PublicNavigation(ctx, site, host, "en", "header")
		must(err)
		if len(links) != 1 || links[0].Label != "Main Home" {
			t.Fatalf("%s header = %+v, want Main Home", name, links)
		}
	}
	effLocs, err := store.EffectiveNavigationLocationsInGarden(ctx, site, products.GardenID, "en")
	must(err)
	if len(effLocs) != 1 || effLocs[0].MenuKey != "main-nav" || !effLocs[0].Inherited || effLocs[0].InheritedFromGardenID != mainHost {
		t.Fatalf("products effective locations = %+v, want inherited from main", effLocs)
	}

	// Publish an article in Spring to test cache gate invalidation across menu inheritance.
	springPost, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: spring.GardenID, TypeID: postType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Spring News", Slug: "spring-news", Body: []byte(`[]`),
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: springPost.ContentID, ActorID: actor, ExpectedVersion: springPost.Version},
		HostID:            spring.GardenID, Revision: 1, Path: "/spring-news", Visibility: "public",
	})
	must(err)
	headerSel := func(context.Context, PublicRenderGate) (string, error) { return "header", nil }
	gate1, page1, err := store.ReadArticleRender(ctx, site, spring.GardenID, "/spring-news", true, headerSel)
	must(err)
	if len(page1.Navigation) != 1 || page1.Navigation[0].Label != "Main Home" {
		t.Fatalf("spring initial nav = %+v, want Main Home", page1.Navigation)
	}

	// Products defines its own menu and overrides "header". Spring inherits it and invalidates its gate!
	_, err = store.SaveNamedNavigationMenuInGarden(ctx, site, products.GardenID, actor, "en", "products-nav", 0, "Products Nav", []NavigationEntry{
		{Label: "Products Home", URL: "/products"},
	})
	must(err)
	_, err = store.AssignNavigationLocationsInGarden(ctx, site, products.GardenID, "en", []NavigationLocation{
		{Location: "header", MenuKey: "products-nav"},
	})
	must(err)
	gate2, page2, err := store.ReadArticleRender(ctx, site, spring.GardenID, "/spring-news", true, headerSel)
	must(err)
	if gate2.NavigationGeneration == gate1.NavigationGeneration {
		t.Fatalf("spring nav generation did not advance after parent override: %d", gate2.NavigationGeneration)
	}
	if len(page2.Navigation) != 1 || page2.Navigation[0].Label != "Products Home" {
		t.Fatalf("spring nav after parent override = %+v, want Products Home", page2.Navigation)
	}
	// Main still sees its own menu.
	mainLinks, err := store.PublicNavigation(ctx, site, mainHost, "en", "header")
	must(err)
	if len(mainLinks) != 1 || mainLinks[0].Label != "Main Home" {
		t.Fatalf("main nav changed unexpectedly: %+v", mainLinks)
	}

	// Spring overrides "header" with its own menu, then deletes it to fall back to Products.
	springNav, err := store.SaveNamedNavigationMenuInGarden(ctx, site, spring.GardenID, actor, "en", "spring-nav", 0, "Spring Nav", []NavigationEntry{
		{Label: "Spring Home", URL: "/products/spring"},
	})
	must(err)
	_, err = store.AssignNavigationLocationsInGarden(ctx, site, spring.GardenID, "en", []NavigationLocation{
		{Location: "header", MenuKey: "spring-nav"},
	})
	must(err)
	gate3, page3, err := store.ReadArticleRender(ctx, site, spring.GardenID, "/spring-news", true, headerSel)
	must(err)
	if gate3.NavigationGeneration == gate2.NavigationGeneration || len(page3.Navigation) != 1 || page3.Navigation[0].Label != "Spring Home" {
		t.Fatalf("spring own nav override failed: gen %d->%d nav=%+v", gate2.NavigationGeneration, gate3.NavigationGeneration, page3.Navigation)
	}
	must(store.DeleteNavigationMenuInGarden(ctx, site, spring.GardenID, actor, "en", "spring-nav", springNav.Version))
	gate4, page4, err := store.ReadArticleRender(ctx, site, spring.GardenID, "/spring-news", true, headerSel)
	must(err)
	if gate4.NavigationGeneration == gate3.NavigationGeneration || len(page4.Navigation) != 1 || page4.Navigation[0].Label != "Products Home" {
		t.Fatalf("spring nav fallback after delete failed: gen %d->%d nav=%+v", gate3.NavigationGeneration, gate4.NavigationGeneration, page4.Navigation)
	}

	// 2. Per-garden site sections claiming the same section key AND same content type.
	mainRoot, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: mainHost, TypeID: pageType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Main Docs", Slug: "docs", Body: []byte(`[]`),
	})
	must(err)
	prodRoot, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: products.GardenID, TypeID: pageType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Products Docs", Slug: "docs", Body: []byte(`[]`),
	})
	must(err)
	treeVer, err := store.PageTreeVersion(ctx, site)
	must(err)
	treeVer, err = store.PlacePageTreeNode(ctx, site, mainRoot.TranslationGroupID, uuid.Nil, 0, treeVer)
	must(err)
	treeVer, err = store.PlacePageTreeNode(ctx, site, prodRoot.TranslationGroupID, uuid.Nil, 0, treeVer)
	must(err)

	// Cross-garden root must be refused.
	if _, _, err := store.CreateSiteSectionInGarden(ctx, site, products.GardenID, actor, "bad", mainRoot.TranslationGroupID, treeVer, SiteSectionSettings{}); !errors.Is(err, ErrPageTreePlacement) {
		t.Fatalf("cross-garden section root error = %v, want ErrPageTreePlacement", err)
	}

	_, treeVer, err = store.CreateSiteSectionInGarden(ctx, site, uuid.Nil, actor, "docs", mainRoot.TranslationGroupID, treeVer, SiteSectionSettings{
		Layout: "handbook", TokenSet: "slate", TypeIDs: []uuid.UUID{postType},
	})
	must(err)
	prodSec, treeVer, err := store.CreateSiteSectionInGarden(ctx, site, products.GardenID, actor, "docs", prodRoot.TranslationGroupID, treeVer, SiteSectionSettings{
		Layout: "campaign", TokenSet: "coral", TypeIDs: []uuid.UUID{postType},
	})
	must(err)
	if prodSec.GardenID != products.GardenID {
		t.Fatalf("products section garden_id = %s, want %s", prodSec.GardenID, products.GardenID)
	}

	mainPost, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: mainHost, TypeID: postType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Main Post", Slug: "main-post", Body: []byte(`[]`),
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: mainPost.ContentID, ActorID: actor, ExpectedVersion: mainPost.Version},
		HostID:            mainHost, Revision: 1, Path: "/main-post", Visibility: "public",
	})
	must(err)
	prodPost, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, GardenID: products.GardenID, TypeID: postType, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Prod Post", Slug: "prod-post", Body: []byte(`[]`),
	})
	must(err)
	_, err = store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: site, ContentID: prodPost.ContentID, ActorID: actor, ExpectedVersion: prodPost.Version},
		HostID:            products.GardenID, Revision: 1, Path: "/prod-post", Visibility: "public",
	})
	must(err)

	mainGate, _, err := store.ReadArticleRender(ctx, site, mainHost, "/main-post", true, nil)
	must(err)
	prodGate, _, err := store.ReadArticleRender(ctx, site, products.GardenID, "/prod-post", true, nil)
	must(err)
	if mainGate.Section.Layout != "handbook" || mainGate.Section.TokenSet != "slate" {
		t.Fatalf("main post section = %+v, want handbook/slate", mainGate.Section)
	}
	if prodGate.Section.Layout != "campaign" || prodGate.Section.TokenSet != "coral" {
		t.Fatalf("products post section = %+v, want campaign/coral", prodGate.Section)
	}

	// 3. Garden look + parent inheritance + site section precedence.
	strPtr := func(v string) *string { return &v }
	products, err = store.UpdateGarden(ctx, UpdateGardenInput{
		SiteID: site, GardenID: products.GardenID, ActorID: actor, ExpectedVersion: products.Version,
		Layout: strPtr("brand"), TokenSet: strPtr("indigo"), Navigation: strPtr(SiteSectionNavigationMenu), MenuKey: strPtr("products-nav"),
	})
	must(err)
	spring, err = store.UpdateGarden(ctx, UpdateGardenInput{
		SiteID: site, GardenID: spring.GardenID, ActorID: actor, ExpectedVersion: spring.Version,
		TokenSet: strPtr("coral"),
	})
	must(err)
	if spring.EffectiveLayout != "brand" || spring.EffectiveTokenSet != "coral" || spring.EffectiveNavigation != SiteSectionNavigationMenu || spring.EffectiveMenuKey != "products-nav" {
		t.Fatalf("spring effective look = %+v, want brand/coral/menu/products-nav", spring)
	}
	// Unplaced article in Spring inherits layout+menu from Products and tokenSet from Spring.
	springGate, springRendered, err := store.ReadArticleRender(ctx, site, spring.GardenID, "/spring-news", true, nil)
	must(err)
	if springGate.Section.Layout != "brand" || springGate.Section.TokenSet != "coral" || springRendered.SiteSection == nil || len(springRendered.SiteSection.Menu) != 1 || springRendered.SiteSection.Menu[0].Label != "Products Home" {
		t.Fatalf("spring article garden look = gate:%+v view:%+v", springGate.Section, springRendered.SiteSection)
	}

	// 4. Per-garden site options + parent->main inheritance + reset.
	fieldID := uuid.New()
	optVal := func(text string) []FieldValue {
		return []FieldValue{{ID: uuid.New(), FieldID: fieldID, State: "scalar", Kind: "text", Text: &text}}
	}
	optText := func(ed OptionPageEdition) string {
		if len(ed.Values) == 0 || ed.Values[0].Text == nil {
			return ""
		}
		return *ed.Values[0].Text
	}
	optDef, err := store.DefineOptionPage(ctx, site, 0, OptionPageDefinition{
		OptionPageSummary: OptionPageSummary{Key: "footer", Title: "Footer"},
		Fields:            []FieldDefinition{{ID: fieldID, Key: "tagline", Kind: "text"}},
	})
	must(err)
	_, err = store.SaveOptionEditionInGarden(ctx, site, uuid.Nil, actor, sessionDigest, "footer", "en", 0, optDef.Version, optVal("Global Inc"))
	must(err)
	prodOpt, err := store.OptionEditionInGarden(ctx, site, products.GardenID, "footer", "en")
	must(err)
	if !prodOpt.Inherited || prodOpt.InheritedFromGardenID != mainHost || prodOpt.Version != 0 || optText(prodOpt) != "Global Inc" {
		t.Fatalf("products inherited option = %+v", prodOpt)
	}
	_, err = store.SaveOptionEditionInGarden(ctx, site, products.GardenID, actor, sessionDigest, "footer", "en", 0, optDef.Version, optVal("Products Div"))
	must(err)
	springOpt, err := store.OptionEditionInGarden(ctx, site, spring.GardenID, "footer", "en")
	must(err)
	if !springOpt.Inherited || springOpt.InheritedFromGardenID != products.GardenID || optText(springOpt) != "Products Div" {
		t.Fatalf("spring inherited option from products = %+v", springOpt)
	}
	springSaved, err := store.SaveOptionEditionInGarden(ctx, site, spring.GardenID, actor, sessionDigest, "footer", "en", 0, optDef.Version, optVal("Spring Launch"))
	must(err)
	if springSaved.Inherited || springSaved.Version != 1 {
		t.Fatalf("spring saved option = %+v", springSaved)
	}
	resolved, err := store.ResolveOptionEditionForHost(ctx, site, spring.GardenID, "footer", "en")
	must(err)
	if resolved.Inherited || optText(resolved) != "Spring Launch" {
		t.Fatalf("resolved spring option = %+v", resolved)
	}
	// Reset Spring override -> back to Products Div.
	afterReset, err := store.DeleteOptionEditionInGarden(ctx, site, spring.GardenID, actor, sessionDigest, "footer", "en", springSaved.Version)
	must(err)
	if !afterReset.Inherited || afterReset.InheritedFromGardenID != products.GardenID || afterReset.Version != 0 || optText(afterReset) != "Products Div" {
		t.Fatalf("spring option after reset = %+v", afterReset)
	}
	if _, err := store.DeleteOptionEditionInGarden(ctx, site, mainHost, actor, sessionDigest, "footer", "en", 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("resetting main option error = %v, want ErrInvalid", err)
	}
	must(store.VerifySiteOptionPages(ctx))

	// 5. Garden deletion cleans up garden-scoped menus, audit, sections, and option overrides.
	tempGarden, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: actor, Key: "temp", Name: "Temp", Address: "temp",
		SegmentsBeforeLanguage: 1, AllTypes: true, Layout: "brand", DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)
	_, err = store.SaveNamedNavigationMenuInGarden(ctx, site, tempGarden.GardenID, actor, "en", "temp-nav", 0, "Temp", []NavigationEntry{{Label: "T", URL: "/temp"}})
	must(err)
	_, err = store.AssignNavigationLocationsInGarden(ctx, site, tempGarden.GardenID, "en", []NavigationLocation{{Location: "header", MenuKey: "temp-nav"}})
	must(err)
	_, err = store.SaveOptionEditionInGarden(ctx, site, tempGarden.GardenID, actor, sessionDigest, "footer", "en", 0, optDef.Version, optVal("Temp"))
	must(err)
	must(store.DeleteGarden(ctx, site, tempGarden.GardenID, tempGarden.Version))

	for _, table := range []string{"navigation_menus", "navigation_locations", "navigation_menu_audit", "site_sections", "site_option_editions"} {
		var cnt int
		must(store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM `+table+` WHERE site_id=? AND garden_id=?`), store.id(site), store.id(tempGarden.GardenID)).Scan(&cnt))
		if cnt != 0 {
			t.Fatalf("%s retained %d rows for deleted garden", table, cnt)
		}
	}

	// 6. Downgrade guards refuse while sub-garden rows or garden look exist, then clean 467 -> 438 -> 467 round trip.
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	runMig := func(version uint, read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(version)
		if err != nil {
			t.Fatal(err)
		}
		defer body.Close()
		raw, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		sqlText := string(raw)
		if engine != PostgreSQL && strings.HasPrefix(strings.TrimSpace(sqlText), "-- require") {
			return (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(sqlText))
		}
		_, err = store.db.ExecContext(ctx, sqlText)
		return err
	}
	// Guard 000467 must refuse while products option override exists.
	if err := runMig(467, source.ReadDown); err == nil {
		t.Fatal("000467 down succeeded with sub-garden option edition present")
	}
	// Guard 000464 must refuse while products site_section_types exists.
	if err := runMig(464, source.ReadDown); err == nil {
		t.Fatal("000464 down succeeded with sub-garden site_section_types present")
	}
	// Guard 000454 must refuse while products navigation_locations exists.
	if err := runMig(454, source.ReadDown); err == nil {
		t.Fatal("000454 down succeeded with sub-garden navigation_locations present")
	}
	// Guard 000439 must refuse while garden look columns are non-empty.
	if err := runMig(439, source.ReadDown); err == nil {
		t.Fatal("000439 down succeeded with garden look set")
	}

	// Clean all sub-garden Step 6 rows & look, then round-trip 467 -> 438 -> 467!
	for _, stmt := range []string{
		`DELETE FROM site_option_editions WHERE garden_id <> ?`,
		`DELETE FROM site_section_types WHERE garden_id <> ?`,
		`DELETE FROM site_sections WHERE garden_id <> ?`,
		`DELETE FROM navigation_locations WHERE garden_id <> ?`,
		`DELETE FROM navigation_menu_targets WHERE garden_id <> ?`,
		`DELETE FROM navigation_menu_term_targets WHERE garden_id <> ?`,
		`DELETE FROM navigation_menus WHERE garden_id <> ?`,
		`DELETE FROM navigation_menu_audit WHERE garden_id <> ?`,
	} {
		_, err = store.db.ExecContext(ctx, store.bind(stmt), store.id(uuid.Nil))
		must(err)
	}
	_, err = store.db.ExecContext(ctx, `UPDATE gardens SET layout_key='',token_set='',navigation_mode='',menu_key=''`)
	must(err)

	for v := uint(coreSchemaVersion); v >= 439; v-- {
		if err := runMig(v, source.ReadDown); err != nil {
			t.Fatalf("[%s] down migration %06d failed: %v", engine, v, err)
		}
	}
	_, err = store.db.ExecContext(ctx, `UPDATE schema_migrations SET version=438, dirty=FALSE`)
	must(err)
	must(Migrate(ctx, engine, dsn))
	must(store.CheckSchema(ctx))
}
