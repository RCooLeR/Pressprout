package storage

import (
	"database/sql"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// TestMultiGrantsStorageContract verifies Step 5 across PostgreSQL, MySQL, and MariaDB:
// 1. Exact three-form parity between Go Access.Item, SQL List Reach (ContentLibrary,
//    EditorialList, EditorialSEODrafts), and SQL User-Finder (ListSiteUsersForArticle,
//    PreviewTarget, EditorialReviewers, ContentQualityAssignees) across a full matrix of
//    multi-grant users, gardens (including parent->child inheritance and main isolation),
//    languages, content types, custom roles, zero-grant accounts, and ends_at expiry.
// 2. Session expiry clamping to min(sessionExpiry, earliestGrantEndsAt).
// 3. Downgrade guard 000435 refusal for multi-grant, zero-grant, garden-limited,
//    type-limited, multi-locale, and time-limited accounts, plus clean 438->427->438
//    round trip when only single legacy grants remain.
func TestMultiGrantsStorageContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }

	installed, err := store.InstallSite(ctx, "mg-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	mainGarden := installed.HostID
	postType := installed.PostTypeID
	pageType := installed.PageTypeID

	adminCred, err := store.SiteUserCredential(ctx, site, "mg-owner")
	must(err)
	adminID := adminCred.UserID

	// Enable en, ja, ko on main garden.
	curRead, err := store.ReadingSettings(ctx, site, mainGarden)
	must(err)
	_, err = store.SetReadingSettings(ctx, site, mainGarden, curRead.Version, ReadingSettings{
		DefaultLocale: "en",
		Locales:       []HomepageLocale{{Locale: "en"}, {Locale: "ja"}, {Locale: "ko"}},
		PostsPerPage:  10, FeedItems: 20, FeedContent: FeedContentLinks,
	})
	must(err)

	// Create 3 more gardens: Products (top-level), Products/API (child of Products), Support (top-level).
	products, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: adminID, Key: "products", Name: "Products", Address: "products",
		SegmentsBeforeLanguage: 1, AllTypes: true, DefaultLocale: "en", Locales: []string{"en", "ja", "ko"},
	})
	must(err)
	productsAPI, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: adminID, Key: "products-sdk", Name: "Products SDK", Address: "sdk",
		ParentGardenID: products.GardenID, SegmentsBeforeLanguage: 2, AllTypes: true,
		DefaultLocale: "en", Locales: []string{"en", "ja", "ko"},
	})
	must(err)
	support, err := store.CreateGarden(ctx, CreateGardenInput{
		SiteID: site, ActorID: adminID, Key: "support", Name: "Support", Address: "support",
		SegmentsBeforeLanguage: 1, AllTypes: true, DefaultLocale: "en", Locales: []string{"en", "ja", "ko"},
	})
	must(err)

	// Custom role with SEO only (reads drafts + edits SEO, cannot edit content or publish).
	_, err = store.SetSiteRole(ctx, site, "custom:seo-only", "SEO Only", []string{"seo"}, 0)
	must(err)

	// Create 24 articles: 4 gardens x 3 locales x 2 types.
	type fixtureArticle struct {
		id       uuid.UUID
		gardenID uuid.UUID
		locale   string
		typeID   uuid.UUID
		ownerID  uuid.UUID
		label    string
	}
	gardens := []struct {
		id   uuid.UUID
		name string
	}{
		{mainGarden, "main"},
		{products.GardenID, "products"},
		{productsAPI.GardenID, "products-api"},
		{support.GardenID, "support"},
	}
	locales := []string{"en", "ja", "ko"}
	types := []struct {
		id   uuid.UUID
		name string
	}{
		{postType, "post"},
		{pageType, "page"},
	}
	var articles []fixtureArticle
	for _, g := range gardens {
		for _, loc := range locales {
			for _, tp := range types {
				snap, err := store.CreateDraft(ctx, CreateDraftInput{
					SiteID: site, GardenID: g.id, TypeID: tp.id, OwnerID: adminID, EditorID: adminID,
					Locale: loc, Title: g.name + "-" + loc + "-" + tp.name, Slug: g.name + "-" + loc + "-" + tp.name,
					Body: []byte(`[]`),
				})
				must(err)
				articles = append(articles, fixtureArticle{
					id: snap.ContentID, gardenID: g.id, locale: loc, typeID: tp.id, ownerID: adminID,
					label: g.name + "/" + loc + "/" + tp.name,
				})
			}
		}
	}

	// Create 5 additional accounts exercising every grant dimension.
	expTime := now.Add(2 * time.Hour)
	multiID, err := store.CreateSiteUserWithGrants(ctx, site, "mg-multi", "fixture-verifier", []Grant{
		{Role: "translator", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: false, Locales: []string{"ja"}, AllTypes: true},
		{Role: "translator", AllGardens: false, Gardens: []uuid.UUID{support.GardenID}, AllLocales: false, Locales: []string{"ko"}, AllTypes: true},
		{Role: "editor", AllGardens: true, AllLocales: false, Locales: []string{"en"}, AllTypes: false, Types: []uuid.UUID{pageType}},
	}, false)
	must(err)
	mainOnlyID, err := store.CreateSiteUserWithGrants(ctx, site, "mg-main-only", "fixture-verifier", []Grant{
		{Role: "editor", AllGardens: false, Gardens: []uuid.UUID{mainGarden}, AllLocales: true, AllTypes: true},
	}, false)
	must(err)
	expiringID, err := store.CreateSiteUserWithGrants(ctx, site, "mg-expiring", "fixture-verifier", []Grant{
		{Role: "publisher", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: false, Locales: []string{"en"}, AllTypes: true, EndsAt: &expTime},
	}, false)
	must(err)
	zeroID, err := store.CreateSiteUserWithGrants(ctx, site, "mg-zero", "fixture-verifier", []Grant{}, false)
	must(err)
	customComboID, err := store.CreateSiteUserWithGrants(ctx, site, "mg-custom", "fixture-verifier", []Grant{
		{Role: "custom:seo-only", AllGardens: false, Gardens: []uuid.UUID{support.GardenID}, AllLocales: false, Locales: []string{"en"}, AllTypes: false, Types: []uuid.UUID{postType}},
		{Role: "publisher", AllGardens: false, Gardens: []uuid.UUID{productsAPI.GardenID}, AllLocales: false, Locales: []string{"ja"}, AllTypes: false, Types: []uuid.UUID{pageType}},
	}, false)
	must(err)

	type fixtureUser struct {
		id     uuid.UUID
		name   string
		digest [32]byte
	}
	users := []fixtureUser{
		{adminID, "mg-owner", [32]byte{1}},
		{multiID, "mg-multi", [32]byte{2}},
		{mainOnlyID, "mg-main-only", [32]byte{3}},
		{expiringID, "mg-expiring", [32]byte{4}},
		{zeroID, "mg-zero", [32]byte{5}},
		{customComboID, "mg-custom", [32]byte{6}},
	}
	// Issue sessions lasting 8 hours for all 6 users (including zero-grant user!).
	for _, u := range users {
		cred, err := store.SiteUserCredential(ctx, site, u.name)
		must(err)
		must(store.CreateUserSession(ctx, site, u.id, cred.Version, u.digest, now.Add(8*time.Hour)))
	}

	// Verify zero-grant user CAN authenticate their session, with 0 grants and empty Access.
	zeroUser, err := store.UserForSession(ctx, site, [32]byte{5}, now)
	must(err)
	if len(zeroUser.Grants) != 0 || zeroUser.Access().Anywhere(CapReadDraft) {
		t.Fatalf("[%s] zero-grant session unexpected grants/access: %+v", engine, zeroUser)
	}

	// Verify session expiry clamping for expiring user via PreviewTarget.
	var prodEnPost fixtureArticle
	for _, a := range articles {
		if a.label == "products/en/post" {
			prodEnPost = a
		}
	}
	pt, err := store.PreviewTarget(ctx, site, [32]byte{4}, prodEnPost.id, 1, now)
	must(err)
	if !pt.SessionExpiry.Equal(expTime) {
		t.Fatalf("[%s] expiring user PreviewTarget.SessionExpiry = %v, want clamped %v", engine, pt.SessionExpiry, expTime)
	}

	// === Assert exact Three-Form Parity across ALL 6 users x ALL 24 articles ===
	checkThreeFormParity := func(phase string) {
		t.Helper()
		loaded := make(map[uuid.UUID]SiteUser, len(users))
		for _, u := range users {
			su, err := store.UserForSession(ctx, site, u.digest, now)
			must(err)
			loaded[u.id] = su
		}

		// Form 2 (SQL Reach): check ContentLibrary, EditorialList, EditorialSEODrafts for every user.
		for _, u := range users {
			acc := loaded[u.id].Access()

			// ContentLibrary & EditorialList (CapReadDraft)
			var wantRead []uuid.UUID
			for _, a := range articles {
				if acc.Item(CapReadDraft, Target{GardenID: a.gardenID, Locale: a.locale, TypeID: a.typeID, OwnerID: a.ownerID}) {
					wantRead = append(wantRead, a.id)
				}
			}
			slices.SortFunc(wantRead, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })

			lib, err := store.ContentLibrary(ctx, ContentLibraryQuery{
				Scope: EditorialScope{SiteID: site, Reach: acc.Reach(CapReadDraft)},
				Limit: 100,
			})
			must(err)
			var gotLib []uuid.UUID
			for _, it := range lib.Items {
				gotLib = append(gotLib, it.ContentID)
			}
			slices.SortFunc(gotLib, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
			if !slices.Equal(gotLib, wantRead) {
				t.Fatalf("[%s %s] Form1 vs Form2(ContentLibrary) mismatch for %s: got %d want %d", engine, phase, u.name, len(gotLib), len(wantRead))
			}

			edItems, err := store.EditorialList(ctx, EditorialScope{SiteID: site, Reach: acc.Reach(CapReadDraft)}, uuid.Nil, 100)
			must(err)
			var gotEd []uuid.UUID
			for _, it := range edItems {
				gotEd = append(gotEd, it.ContentID)
			}
			slices.SortFunc(gotEd, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
			if !slices.Equal(gotEd, wantRead) {
				t.Fatalf("[%s %s] Form1 vs Form2(EditorialList) mismatch for %s: got %d want %d", engine, phase, u.name, len(gotEd), len(wantRead))
			}

			// EditorialSEODrafts (CapSEO)
			var wantSEO []uuid.UUID
			for _, a := range articles {
				if acc.Item(CapSEO, Target{GardenID: a.gardenID, Locale: a.locale, TypeID: a.typeID, OwnerID: a.ownerID}) {
					wantSEO = append(wantSEO, a.id)
				}
			}
			slices.SortFunc(wantSEO, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
			seoItems, err := store.EditorialSEODrafts(ctx, EditorialScope{SiteID: site, Reach: acc.Reach(CapSEO)}, uuid.Nil, 100)
			must(err)
			var gotSEO []uuid.UUID
			for _, it := range seoItems {
				gotSEO = append(gotSEO, it.ContentID)
			}
			slices.SortFunc(gotSEO, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
			if !slices.Equal(gotSEO, wantSEO) {
				t.Fatalf("[%s %s] Form1 vs Form2(EditorialSEODrafts) mismatch for %s: got %d want %d", engine, phase, u.name, len(gotSEO), len(wantSEO))
			}
		}

		// Form 3 (SQL User-Finder): check ListSiteUsersForArticle, PreviewTarget, EditorialReviewers, ContentQualityAssignees.
		for _, a := range articles {
			target := Target{GardenID: a.gardenID, Locale: a.locale, TypeID: a.typeID, OwnerID: a.ownerID}
			checks := []struct {
				name         string
				cap          Capability
				bits         RoleCapabilities
				anyDraftRead bool
			}{
				{"read_draft", CapReadDraft, 0, true},
				{"content", CapContent, capContent, false},
				{"publish", CapPublish, capPublish, false},
			}
			for _, ch := range checks {
				var wantUsers []uuid.UUID
				for _, u := range users {
					if loaded[u.id].Access().Item(ch.cap, target) {
						wantUsers = append(wantUsers, u.id)
					}
				}
				slices.SortFunc(wantUsers, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
				gotUsers, err := store.ListSiteUsersForArticle(ctx, site, a.gardenID, a.locale, a.typeID, a.ownerID, ch.bits, ch.anyDraftRead)
				must(err)
				slices.SortFunc(gotUsers, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
				if !slices.Equal(gotUsers, wantUsers) {
					t.Fatalf("[%s %s] Form1 vs Form3(ListSiteUsersForArticle %s) mismatch on %s: got %v want %v",
						engine, phase, ch.name, a.label, gotUsers, wantUsers)
				}
			}

			// PreviewTarget parity for every user on this article.
			for _, u := range users {
				wantPreview := loaded[u.id].Access().Item(CapPreview, target)
				_, err := store.PreviewTarget(ctx, site, u.digest, a.id, 1, now)
				gotPreview := err == nil
				if err != nil && !errors.Is(err, ErrNotFound) {
					t.Fatalf("[%s %s] PreviewTarget(%s, %s) unexpected err: %v", engine, phase, u.name, a.label, err)
				}
				if gotPreview != wantPreview {
					t.Fatalf("[%s %s] Form1 vs Form3(PreviewTarget) mismatch for %s on %s: got %v want %v",
						engine, phase, u.name, a.label, gotPreview, wantPreview)
				}
			}

			// EditorialReviewers parity (excludes actor=adminID and owner=adminID).
			reviewers, err := store.EditorialReviewers(ctx, site, adminID, a.id, uuid.Nil, 50)
			must(err)
			var gotRev, wantRev []uuid.UUID
			for _, r := range reviewers {
				gotRev = append(gotRev, r.ID)
			}
			for _, u := range users {
				if u.id == adminID {
					continue
				}
				if loaded[u.id].Access().Item(CapPublish, target) {
					wantRev = append(wantRev, u.id)
				}
			}
			slices.SortFunc(gotRev, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
			slices.SortFunc(wantRev, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
			if !slices.Equal(gotRev, wantRev) {
				t.Fatalf("[%s %s] Form1 vs Form3(EditorialReviewers) mismatch on %s: got %v want %v",
					engine, phase, a.label, gotRev, wantRev)
			}

			// ContentQualityAssignees parity.
			assignees, err := store.ContentQualityAssignees(ctx, site, adminID, a.id, uuid.Nil, 50)
			must(err)
			var gotAss, wantAss []uuid.UUID
			for _, as := range assignees {
				gotAss = append(gotAss, as.ID)
			}
			for _, u := range users {
				if loaded[u.id].Access().Item(CapContent, target) {
					wantAss = append(wantAss, u.id)
				}
			}
			slices.SortFunc(gotAss, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
			slices.SortFunc(wantAss, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
			if !slices.Equal(gotAss, wantAss) {
				t.Fatalf("[%s %s] Form1 vs Form3(ContentQualityAssignees) mismatch on %s: got %v want %v",
					engine, phase, a.label, gotAss, wantAss)
			}
		}

		// Spot-check key invariants directly:
		multiAcc := loaded[multiID].Access()
		// Parent-garden inheritance: Products grant covers Products/API ja post & page!
		if !multiAcc.Item(CapContent, Target{GardenID: productsAPI.GardenID, Locale: "ja", TypeID: postType}) {
			t.Fatalf("[%s %s] multi should inherit Products/API from Products grant", engine, phase)
		}
		// Non-mixing: Products/ko/post and Support/ja/post and Products/en/post MUST be denied!
		for _, forbidden := range []Target{
			{GardenID: products.GardenID, Locale: "ko", TypeID: postType},
			{GardenID: support.GardenID, Locale: "ja", TypeID: postType},
			{GardenID: products.GardenID, Locale: "en", TypeID: postType},
		} {
			if multiAcc.Item(CapReadDraft, forbidden) {
				t.Fatalf("[%s %s] multi grants mixed across rows for %+v", engine, phase, forbidden)
			}
		}
		// Main isolation: mainOnly MUST NOT cover Products or Support!
		mainOnlyAcc := loaded[mainOnlyID].Access()
		if !mainOnlyAcc.Item(CapContent, Target{GardenID: mainGarden, Locale: "en", TypeID: postType}) {
			t.Fatalf("[%s %s] mainOnly should cover main garden", engine, phase)
		}
		if mainOnlyAcc.Item(CapReadDraft, Target{GardenID: products.GardenID, Locale: "en", TypeID: postType}) {
			t.Fatalf("[%s %s] mainOnly leaked into top-level Products garden", engine, phase)
		}
	}

	// Phase 1: before expiring grant ends (now = 10:00, ends_at = 12:00).
	checkThreeFormParity("before-expiry")
	expUserBefore, err := store.UserForSession(ctx, site, [32]byte{4}, now)
	must(err)
	if !expUserBefore.Access().Item(CapPublish, Target{GardenID: productsAPI.GardenID, Locale: "en", TypeID: postType}) {
		t.Fatalf("[%s] expiring user should publish Products/API en before ends_at", engine)
	}

	// Phase 2: right at ends_at (now = 12:00) -> expiring grant vanishes on ALL 3 forms!
	now = expTime
	checkThreeFormParity("at-expiry")
	expUserAfter, err := store.UserForSession(ctx, site, [32]byte{4}, now)
	must(err)
	if expUserAfter.Access().Item(CapReadDraft, Target{GardenID: products.GardenID, Locale: "en", TypeID: postType}) {
		t.Fatalf("[%s] expiring user still had access at ends_at", engine)
	}

	// === Downgrade guard 000435 refusal + clean 438->427->438 round trip ===
	source, err := newCoreMigrationSource(engine)
	must(err)
	runMig := func(read func(uint) (io.ReadCloser, string, error), ver uint) error {
		r, _, err := read(ver)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return err
		}
		if engine != PostgreSQL && strings.HasPrefix(string(body), "-- require") {
			return (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(body)))
		}
		_, err = store.db.ExecContext(ctx, string(body))
		return err
	}

	// Step down 438 -> 436 to re-add legacy columns, then verify 000435.down refuses
	// while multi-grant / zero-grant / garden-limited / type-limited / expiring accounts exist!
	for ver := uint(438); ver >= 436; ver-- {
		if err := runMig(source.ReadDown, ver); err != nil {
			t.Fatalf("[%s] down %06d failed: %v", engine, ver, err)
		}
	}
	if err := runMig(source.ReadDown, 435); err == nil {
		t.Fatalf("[%s] 000435 down succeeded while non-legacy grants exist; expected guard refusal", engine)
	}
	// Re-apply 436..438 so we can convert accounts to single legacy grants via Store APIs.
	for ver := uint(436); ver <= 438; ver++ {
		if err := runMig(source.ReadUp, ver); err != nil {
			t.Fatalf("[%s] up %06d failed: %v", engine, ver, err)
		}
	}

	// Convert every non-admin account to a single legacy grant (exercising built-in, locale, and custom role).
	legacyTargets := []struct {
		id    uuid.UUID
		grant UserGrant
	}{
		{multiID, UserGrant{Role: "translator", Locale: "uk"}},
		{mainOnlyID, UserGrant{Role: "editor"}},
		{expiringID, UserGrant{Role: "publisher"}},
		{zeroID, UserGrant{Role: "custom:seo-only"}},
		{customComboID, UserGrant{Role: "editor", Locale: "en"}},
	}
	for _, lt := range legacyTargets {
		u, err := store.ReadManagedSiteUser(ctx, site, adminID, lt.id)
		must(err)
		_, err = store.SetManagedSiteUserGrant(ctx, site, adminID, lt.id, u.Version, lt.grant)
		must(err)
	}

	// Clean downgrade 438 -> 428 must succeed and restore legacy columns on site_users!
	for ver := uint(438); ver >= 428; ver-- {
		if err := runMig(source.ReadDown, ver); err != nil {
			t.Fatalf("[%s] clean down %06d failed: %v", engine, ver, err)
		}
	}
	// Verify legacy site_users columns were faithfully restored for translator-uk and custom:seo-only.
	var gotRole, gotCustom sql.NullString
	var gotLocale string
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT role,custom_role,locale FROM site_users WHERE site_id=? AND user_id=?`),
		store.id(site), store.id(multiID)).Scan(&gotRole, &gotCustom, &gotLocale))
	if !gotRole.Valid || gotRole.String != "translator" || gotCustom.Valid || gotLocale != "uk" {
		t.Fatalf("[%s] restored legacy translator = (%v,%v,%q)", engine, gotRole, gotCustom, gotLocale)
	}
	must(store.db.QueryRowContext(ctx, store.bind(`SELECT role,custom_role,locale FROM site_users WHERE site_id=? AND user_id=?`),
		store.id(site), store.id(zeroID)).Scan(&gotRole, &gotCustom, &gotLocale))
	if gotRole.Valid || !gotCustom.Valid || gotCustom.String != "custom:seo-only" || gotLocale != "" {
		t.Fatalf("[%s] restored legacy custom role = (%v,%v,%q)", engine, gotRole, gotCustom, gotLocale)
	}

	// Re-apply 428 -> 438 and verify all grants survived the round trip!
	for ver := uint(428); ver <= 438; ver++ {
		if err := runMig(source.ReadUp, ver); err != nil {
			t.Fatalf("[%s] re-up %06d failed: %v", engine, ver, err)
		}
	}
	restoredMulti, err := store.ReadManagedSiteUser(ctx, site, adminID, multiID)
	must(err)
	if len(restoredMulti.Grants) != 1 || restoredMulti.Grants[0].Role != "translator" || !slices.Equal(restoredMulti.Grants[0].Locales, []string{"uk"}) {
		t.Fatalf("[%s] multi grants after 438->427->438 = %+v", engine, restoredMulti.Grants)
	}
	restoredCustom, err := store.ReadManagedSiteUser(ctx, site, adminID, zeroID)
	must(err)
	if len(restoredCustom.Grants) != 1 || restoredCustom.Grants[0].Role != "custom:seo-only" || !restoredCustom.Grants[0].AllLocales {
		t.Fatalf("[%s] custom grants after 438->427->438 = %+v", engine, restoredCustom.Grants)
	}
}
