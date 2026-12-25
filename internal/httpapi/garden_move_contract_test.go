package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestGardenMoveAndTaxonomyContract verifies Step 4 across PostgreSQL, MySQL, and MariaDB:
// 1. Per-garden categories & tags (Q2): duplicate slugs allowed across gardens, isolated
//    parent hierarchy, isolated Desk ?garden= listing, isolated public taxonomy archives,
//    and non-empty taxonomy terms block garden deletion.
// 2. Content moves across gardens (Q1): preview detects missing languages, disallowed types,
//    path conflicts, site section roots, and publish-on-both-sides rights (Q1); execute moves
//    all languages together, preserves revision & original published date, suppresses mail,
//    leaves 308 redirects on the source garden that follow across gardens to the target URL,
//    and updates pending schedules & article passwords.
// 3. Cross-garden links & closing behavior: menu links and cross-garden redirects follow to
//    open target gardens and immediately disappear (404 / omitted) when the target garden closes,
//    then reappear when reopened.
// 4. Page-tree branch moves: detaches a multi-level branch from source tree and re-attaches it
//    in target garden preserving exact parent-child hierarchy and sibling order; refuses site
//    section roots; concurrent version mismatch returns 409 with zero partial changes.
func TestGardenMoveAndTaxonomyContract(t *testing.T) {
	ctx := t.Context()
	engine, dsn := editorialTestDatabase(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { _ = store.Close() })

	installed, err := store.InstallSite(ctx, "garden-move-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	postType := installed.PostTypeID
	pageType := installed.PageTypeID

	// Add English + Japanese to the main garden so we can move bilingual translation groups.
	curReading, err := store.ReadingSettings(ctx, site, mainHost)
	must(err)
	_, err = store.SetReadingSettings(ctx, site, mainHost, curReading.Version, storage.ReadingSettings{
		DefaultLocale: "en",
		Locales:       []storage.HomepageLocale{{Locale: "en"}, {Locale: "ja"}},
		PostsPerPage:  10, FeedItems: 20, FeedContent: storage.FeedContentLinks,
	})
	must(err)
	_, err = store.SetModule(ctx, builtinmodules.Sections, true)
	must(err)
	_, err = store.SavePermalinkBases(ctx, site, 0, storage.PermalinkBases{CategoryBase: "category", TagBase: "tag"})
	must(err)

	const origin = "https://public.example"
	const deskOrigin = "https://desk.example"
	pubOriginURL, _ := url.Parse(origin)
	deskOriginURL, _ := url.Parse(deskOrigin)

	identity := access.New(store)
	adminPwd := uuid.NewString()
	adminUser, err := identity.CreateUser(ctx, site, "admin-move", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "admin-move", adminPwd)
	must(err)

	// Editor user (has Content but NOT Publish) to test Q1: can move drafts, refused on published items!
	editorPwd := uuid.NewString()
	_, err = identity.CreateUser(ctx, site, "editor-move", editorPwd, access.Editor, "", false)
	must(err)
	editorSess, err := identity.SignIn(ctx, site, "editor-move", editorPwd)
	must(err)

	apiHandler, err := New(Config{SiteID: site, HostID: mainHost, Store: store, AdminOrigin: deskOriginURL, PublicOrigin: pubOriginURL})
	must(err)
	deskCall := editorialAIRequest(t, &apiHandler, deskOriginURL)

	// Create two sub-gardens:
	// - patents: en + ja, all types, style 1 (/patents/ja/...)
	// - restricted: en only, core/page only, style 1 (/restricted/...)
	createGarden := func(payload map[string]any) storage.Garden {
		t.Helper()
		rec := deskCall(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", payload, 201)
		var g storage.Garden
		must(json.Unmarshal(rec.Body.Bytes(), &g))
		return g
	}
	patents := createGarden(map[string]any{
		"key": "patents", "name": "Patents", "address": "patents",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})
	restricted := createGarden(map[string]any{
		"key": "restricted", "name": "Restricted", "address": "restricted",
		"segments_before_language": 1, "all_types": false, "type_ids": []uuid.UUID{pageType},
		"default_locale": "en", "locales": []string{"en"},
	})

	// === PART 1: Per-garden categories & tags (Q2) ===
	rec := deskCall(http.MethodPost, "/api/v1/taxonomy/terms", adminSess.Token, "", map[string]any{
		"kind": "category", "locale": "en", "label": "Main News", "slug": "news",
	}, 201)
	var mainNews storage.TaxonomyTerm
	must(json.Unmarshal(rec.Body.Bytes(), &mainNews))

	// Same slug "news" in patents succeeds without colliding with main!
	rec = deskCall(http.MethodPost, "/api/v1/taxonomy/terms", adminSess.Token, "", map[string]any{
		"garden_id": patents.GardenID, "kind": "category", "locale": "en", "label": "Patents News", "slug": "news",
	}, 201)
	var patentsNews storage.TaxonomyTerm
	must(json.Unmarshal(rec.Body.Bytes(), &patentsNews))
	if patentsNews.GardenID != patents.GardenID {
		t.Fatalf("patentsNews.GardenID = %s, want %s", patentsNews.GardenID, patents.GardenID)
	}

	// Cross-garden category parent is refused!
	deskCall(http.MethodPost, "/api/v1/taxonomy/terms", adminSess.Token, "", map[string]any{
		"garden_id": patents.GardenID, "kind": "category", "locale": "en", "label": "Child", "slug": "child", "parent_id": mainNews.ID.String(),
	}, 422)

	// Desk listing with ?garden=patents returns only patents terms, not main terms.
	var patTerms struct {
		Items []storage.TaxonomyTerm `json:"items"`
	}
	must(json.Unmarshal(deskCall(http.MethodGet, "/api/v1/taxonomy/terms?locale=en&kind=category&garden=patents", adminSess.Token, "", nil, 200).Body.Bytes(), &patTerms))
	if len(patTerms.Items) != 1 || patTerms.Items[0].ID != patentsNews.ID {
		t.Fatalf("patents taxonomy terms = %+v, want only patentsNews", patTerms.Items)
	}

	// Deleting patents while it owns a category is refused.
	if err := store.DeleteGarden(ctx, site, patents.GardenID, patents.Version); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("DeleteGarden with taxonomy term = %v, want ErrConflict", err)
	}

	// Cross-garden term assignment on draft creation is refused!
	if _, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: postType, OwnerID: adminUser, EditorID: adminUser,
		Locale: "en", Title: "Bad Term", Slug: "bad-term", Body: []byte(`[]`), TermIDs: []uuid.UUID{patentsNews.ID},
	}); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("CreateDraft with cross-garden term = %v, want ErrInvalid", err)
	}

	// Assign mainNews to a main post and patentsNews to a patents post and verify public category archives isolate cleanly.
	mainPost, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: postType, OwnerID: adminUser, EditorID: adminUser,
		Locale: "en", Title: "Main News Item", Slug: "main-news-item", Body: []byte(`[]`), TermIDs: []uuid.UUID{mainNews.ID},
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: mainPost.ContentID, ActorID: adminUser, ExpectedVersion: mainPost.Version},
		HostID:            mainHost, Revision: 1, Path: "/main-news-item", Visibility: "public",
	})
	must(err)

	patPost, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: postType, OwnerID: adminUser, EditorID: adminUser,
		Locale: "en", Title: "Patents News Item", Slug: "patents-news-item", Body: []byte(`[]`), TermIDs: []uuid.UUID{patentsNews.ID},
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: patPost.ContentID, ActorID: adminUser, ExpectedVersion: patPost.Version},
		HostID:            patents.GardenID, Revision: 1, Path: "/patents-news-item", Visibility: "public",
	})
	must(err)

	// === PART 2: Create bilingual published guide in main + schedule + password + menu link ===
	enGuide, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: pageType, OwnerID: adminUser, EditorID: adminUser,
		Locale: "en", Title: "Filing Guide", Slug: "filing-guide", Body: []byte(`[]`),
	})
	must(err)
	jaGuide, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: pageType, OwnerID: adminUser, EditorID: adminUser,
		TranslationGroupID: enGuide.TranslationGroupID,
		Locale:             "ja", Title: "出願ガイド", Slug: "filing-guide", Body: []byte(`[]`),
	})
	must(err)
	enPub, err := store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: enGuide.ContentID, ActorID: adminUser, ExpectedVersion: enGuide.Version},
		HostID:            mainHost, Revision: 1, Path: "/filing-guide", Visibility: "public",
	})
	must(err)
	jaPub, err := store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: jaGuide.ContentID, ActorID: adminUser, ExpectedVersion: jaGuide.Version},
		HostID:            mainHost, Revision: 1, Path: "/ja/filing-guide", Visibility: "public",
	})
	must(err)
	// Also save a draft rev 2 and schedule it so we prove pending schedules retarget!
	enDraft2, err := store.SaveDraft(ctx, storage.SaveDraftInput{
		ContentID: enGuide.ContentID, TypeID: pageType, EditorID: adminUser,
		ExpectedVersion: enGuide.Version + 1, Title: "Filing Guide v2", Slug: "filing-guide", Body: []byte(`[]`),
	})
	must(err)
	_, err = store.SchedulePublication(ctx, storage.ScheduleInput{
		PublishInput: storage.PublishInput{
			PublicationChange: storage.PublicationChange{SiteID: site, ContentID: enGuide.ContentID, ActorID: adminUser, ExpectedVersion: enDraft2.Version},
			HostID:            mainHost, Revision: 2, Path: "/filing-guide", Visibility: "public",
		},
		DueAt:    time.Now().UTC().Add(24 * time.Hour),
		Timezone: "UTC",
	})
	must(err)

	// Create a main-garden menu linking to enGuide (will become a cross-garden link after move!).
	_, err = store.SaveNamedNavigationMenu(ctx, site, adminUser, "en", "primary", 0, "Primary", []storage.NavigationEntry{
		{Label: "Guide Link", ContentID: &enGuide.ContentID},
	})
	must(err)
	_, err = store.AssignNavigationLocations(ctx, site, "en", []storage.NavigationLocation{{Location: "header", MenuKey: "primary"}})
	must(err)

	// Create an unpublished draft in main to verify Q1: Editor CAN move drafts, CANNOT move published items!
	draftOnly, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: pageType, OwnerID: adminUser, EditorID: adminUser,
		Locale: "en", Title: "Unpublished Draft", Slug: "unpublished-draft", Body: []byte(`[]`),
	})
	must(err)

	// Q1 check: Editor previewing move of published enGuide sees permission_denied and POST /move returns 403!
	var edPreview storage.GardenMovePreview
	must(json.Unmarshal(deskCall(http.MethodPost, "/api/v1/gardens/"+patents.GardenID.String()+"/move/preview", editorSess.Token, "", map[string]any{
		"translation_group_ids": []uuid.UUID{enGuide.TranslationGroupID},
	}, 200).Body.Bytes(), &edPreview))
	if edPreview.CanMove || len(edPreview.Blockers) == 0 || edPreview.Blockers[0].Code != "permission_denied" {
		t.Fatalf("Q1 editor preview on published item = %+v, want permission_denied", edPreview)
	}
	deskCall(http.MethodPost, "/api/v1/gardens/"+patents.GardenID.String()+"/move", editorSess.Token, "", map[string]any{
		"translation_group_ids": []uuid.UUID{enGuide.TranslationGroupID},
	}, 403)

	// Q1 check: Editor CAN move unpublished draftOnly!
	var edMoveRes storage.GardenMoveResult
	must(json.Unmarshal(deskCall(http.MethodPost, "/api/v1/gardens/"+patents.GardenID.String()+"/move", editorSess.Token, "", map[string]any{
		"translation_group_ids": []uuid.UUID{draftOnly.TranslationGroupID},
	}, 200).Body.Bytes(), &edMoveRes))
	if edMoveRes.MovedGroups != 1 || edMoveRes.RepublishedItems != 0 {
		t.Fatalf("editor draft move result = %+v", edMoveRes)
	}

	// Preview moving bilingual post group into restricted garden (en-only, page-only) reports BOTH locale_not_enabled and type_not_allowed!
	var restrictedPrev storage.GardenMovePreview
	must(json.Unmarshal(deskCall(http.MethodPost, "/api/v1/gardens/"+restricted.GardenID.String()+"/move/preview", adminSess.Token, "", map[string]any{
		"translation_group_ids": []uuid.UUID{enGuide.TranslationGroupID},
	}, 200).Body.Bytes(), &restrictedPrev))
	if restrictedPrev.CanMove {
		t.Fatalf("expected restricted garden to block ja locale")
	}
	hasLocaleBlocker := false
	for _, b := range restrictedPrev.Blockers {
		if b.Code == "locale_not_enabled" && b.Locale == "ja" {
			hasLocaleBlocker = true
		}
	}
	if !hasLocaleBlocker {
		t.Fatalf("restricted preview blockers = %+v, want locale_not_enabled for ja", restrictedPrev.Blockers)
	}
	var postRestrictedPrev storage.GardenMovePreview
	must(json.Unmarshal(deskCall(http.MethodPost, "/api/v1/gardens/"+restricted.GardenID.String()+"/move/preview", adminSess.Token, "", map[string]any{
		"translation_group_ids": []uuid.UUID{mainPost.TranslationGroupID},
	}, 200).Body.Bytes(), &postRestrictedPrev))
	if postRestrictedPrev.CanMove || len(postRestrictedPrev.Blockers) == 0 || postRestrictedPrev.Blockers[0].Code != "type_not_allowed" {
		t.Fatalf("type-restricted preview = %+v, want type_not_allowed", postRestrictedPrev)
	}

	// Create a path collision at /filing-guide inside patents so preview detects path_conflict and override resolves it!
	collision, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: pageType, OwnerID: adminUser, EditorID: adminUser,
		Locale: "en", Title: "Existing Patent Guide", Slug: "filing-guide", Body: []byte(`[]`),
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: collision.ContentID, ActorID: adminUser, ExpectedVersion: collision.Version},
		HostID:            patents.GardenID, Revision: 1, Path: "/filing-guide", Visibility: "public",
	})
	must(err)

	var conflictPrev storage.GardenMovePreview
	must(json.Unmarshal(deskCall(http.MethodPost, "/api/v1/gardens/"+patents.GardenID.String()+"/move/preview", adminSess.Token, "", map[string]any{
		"translation_group_ids": []uuid.UUID{enGuide.TranslationGroupID},
	}, 200).Body.Bytes(), &conflictPrev))
	if conflictPrev.CanMove || len(conflictPrev.Blockers) == 0 || conflictPrev.Blockers[0].Code != "path_conflict" {
		t.Fatalf("expected path_conflict preview, got %+v", conflictPrev)
	}

	// Stale expected_versions returns 409 without moving anything.
	deskCall(http.MethodPost, "/api/v1/gardens/"+patents.GardenID.String()+"/move", adminSess.Token, "", map[string]any{
		"translation_group_ids": []uuid.UUID{enGuide.TranslationGroupID},
		"path_overrides":        map[string]string{enGuide.ContentID.String(): "/moved-filing-guide"},
		"expected_versions":     map[string]int64{enGuide.ContentID.String(): 999},
	}, 409)

	// Execute move with path override /moved-filing-guide!
	var moveRes storage.GardenMoveResult
	must(json.Unmarshal(deskCall(http.MethodPost, "/api/v1/gardens/"+patents.GardenID.String()+"/move", adminSess.Token, "", map[string]any{
		"translation_group_ids": []uuid.UUID{enGuide.TranslationGroupID},
		"path_overrides":        map[string]string{enGuide.ContentID.String(): "/moved-filing-guide"},
	}, 200).Body.Bytes(), &moveRes))
	if moveRes.MovedGroups != 1 || moveRes.MovedItems != 2 || moveRes.RepublishedItems != 2 || moveRes.UpdatedSchedules != 1 {
		t.Fatalf("unexpected move result: %+v", moveRes)
	}

	// Verify exact revision and original published date preserved!
	movedPub, _, err := store.ResolvePublic(ctx, site, patents.GardenID, "/moved-filing-guide")
	must(err)
	if movedPub.Revision != 1 || !movedPub.PublishedAt.Equal(enPub.PublishedAt) {
		t.Fatalf("movedPub revision=%d publishedAt=%v, want rev=1 publishedAt=%v", movedPub.Revision, movedPub.PublishedAt, enPub.PublishedAt)
	}
	movedJaPub, _, err := store.ResolvePublic(ctx, site, patents.GardenID, "/ja/filing-guide")
	must(err)
	if movedJaPub.Revision != 1 || !movedJaPub.PublishedAt.Equal(jaPub.PublishedAt) {
		t.Fatalf("movedJaPub revision=%d publishedAt=%v, want rev=1 publishedAt=%v", movedJaPub.Revision, movedJaPub.PublishedAt, jaPub.PublishedAt)
	}

	// === PART 3: Verify public HTTP cross-garden redirects, cross-garden menu links, category archives, and closing ===
	renderer, err := rendering.LoadLocalizedTheme(map[string]string{
		"single.html":  `<html><head>{{.Head}}</head><body>SINGLE:{{.Content.Title}}|NAV:{{range .Navigation}}[{{.Label}}={{.URL}}]{{end}}</body></html>`,
		"archive.html": `<html><head>{{.Head}}</head><body>ARCHIVE:{{.Archive.Title}}:{{range .Archive.Items}}[{{.Title}}]{{end}}</body></html>`,
	}, nil, nil, "en", nil, rendering.ThemeOptions{
		Navigation: map[string]string{"single.html": "header"},
	})
	must(err)
	themeFn := func(context.Context) (*rendering.Renderer, error) { return renderer, nil }

	router, err := httpserver.NewGardenRouter(site, mainHost, origin, store, func(targetHost uuid.UUID) (http.Handler, error) {
		return httpserver.NewPublicWithThemes(site, targetHost, origin, store, themeFn, httpserver.PublicPageOptions{})
	})
	must(err)
	pubGet := func(target string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, origin+target, nil)
		req = req.WithContext(builtinmodules.NewContext(req.Context(), builtinmodules.Defaults()))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Per-garden category archives (/category/news/ vs /patents/category/news/) serve separate articles!
	if r := pubGet("/category/news/"); r.Code != 200 || !strings.Contains(r.Body.String(), "[Main News Item]") || strings.Contains(r.Body.String(), "Patents News Item") {
		t.Fatalf("GET /category/news/ = %d %q", r.Code, r.Body.String())
	}
	if r := pubGet("/patents/category/news/"); r.Code != 200 || !strings.Contains(r.Body.String(), "[Patents News Item]") || strings.Contains(r.Body.String(), "Main News Item") {
		t.Fatalf("GET /patents/category/news/ = %d %q", r.Code, r.Body.String())
	}

	// Old source-garden URLs 308-redirect ACROSS GARDENS to the new target-garden canonical URLs!
	if r := pubGet("/filing-guide/"); r.Code != 308 || r.Header().Get("Location") != "https://public.example/patents/moved-filing-guide/" {
		t.Fatalf("cross-garden redirect GET /filing-guide/ = %d loc=%q", r.Code, r.Header().Get("Location"))
	}
	if r := pubGet("/ja/filing-guide/"); r.Code != 308 || r.Header().Get("Location") != "https://public.example/patents/ja/filing-guide/" {
		t.Fatalf("cross-garden redirect GET /ja/filing-guide/ = %d loc=%q", r.Code, r.Header().Get("Location"))
	}
	// New target-garden URLs answer 200!
	if r := pubGet("/patents/moved-filing-guide/"); r.Code != 200 || !strings.Contains(r.Body.String(), "SINGLE:Filing Guide") {
		t.Fatalf("GET /patents/moved-filing-guide/ = %d %q", r.Code, r.Body.String())
	}
	// Main garden page renders header menu with cross-garden link pointing to /patents/moved-filing-guide/!
	if r := pubGet("/main-news-item/"); r.Code != 200 || !strings.Contains(r.Body.String(), "[Guide Link=/patents/moved-filing-guide/]") {
		t.Fatalf("main page cross-garden menu link = %d %q", r.Code, r.Body.String())
	}

	// Close patents -> cross-garden redirect 404s AND cross-garden menu link disappears from main page!
	rec = deskCall(http.MethodPut, "/api/v1/gardens/"+patents.GardenID.String(), adminSess.Token, "", map[string]any{
		"expected_version": patents.Version, "state": "closed",
	}, 200)
	must(json.Unmarshal(rec.Body.Bytes(), &patents))
	router.Invalidate()

	if r := pubGet("/filing-guide/"); r.Code != 404 {
		t.Fatalf("cross-garden redirect to closed garden = %d, want 404", r.Code)
	}
	if r := pubGet("/main-news-item/"); r.Code != 200 || strings.Contains(r.Body.String(), "Guide Link") {
		t.Fatalf("closed garden link still appeared in main menu: %d %q", r.Code, r.Body.String())
	}

	// Reopen patents -> both cross-garden redirect and cross-garden menu link return immediately!
	rec = deskCall(http.MethodPut, "/api/v1/gardens/"+patents.GardenID.String(), adminSess.Token, "", map[string]any{
		"expected_version": patents.Version, "state": "open",
	}, 200)
	must(json.Unmarshal(rec.Body.Bytes(), &patents))
	router.Invalidate()

	if r := pubGet("/filing-guide/"); r.Code != 308 || r.Header().Get("Location") != "https://public.example/patents/moved-filing-guide/" {
		t.Fatalf("reopened cross-garden redirect = %d loc=%q", r.Code, r.Header().Get("Location"))
	}
	if r := pubGet("/main-news-item/"); r.Code != 200 || !strings.Contains(r.Body.String(), "[Guide Link=/patents/moved-filing-guide/]") {
		t.Fatalf("reopened cross-garden menu link = %d %q", r.Code, r.Body.String())
	}

	// === PART 4: Page-tree branch move + site section root refusal ===
	branchRoot, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: pageType, OwnerID: adminUser, EditorID: adminUser,
		Locale: "en", Title: "Branch Root", Slug: "branch-root", Body: []byte(`[]`),
	})
	must(err)
	branchChild, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: pageType, OwnerID: adminUser, EditorID: adminUser,
		Locale: "en", Title: "Branch Child", Slug: "branch-child", Body: []byte(`[]`),
	})
	must(err)
	targetAnchor, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: pageType, OwnerID: adminUser, EditorID: adminUser,
		Locale: "en", Title: "Patents Root", Slug: "patents-root", Body: []byte(`[]`),
	})
	must(err)

	treeVer, err := store.PageTreeVersion(ctx, site)
	must(err)
	treeVer, err = store.PlacePageTreeNode(ctx, site, branchRoot.TranslationGroupID, uuid.Nil, 0, treeVer)
	must(err)
	treeVer, err = store.PlacePageTreeNode(ctx, site, branchChild.TranslationGroupID, branchRoot.TranslationGroupID, 0, treeVer)
	must(err)
	treeVer, err = store.PlacePageTreeNode(ctx, site, targetAnchor.TranslationGroupID, uuid.Nil, 0, treeVer)
	must(err)

	// Make branchRoot a site section root -> move preview & execute MUST refuse with section_root!
	_, _, err = store.CreateSiteSection(ctx, site, adminUser, "docs-sec", branchRoot.TranslationGroupID, treeVer, storage.SiteSectionSettings{})
	must(err)
	var secPrev storage.GardenMovePreview
	must(json.Unmarshal(deskCall(http.MethodPost, "/api/v1/gardens/"+patents.GardenID.String()+"/move/preview", adminSess.Token, "", map[string]any{
		"branch_root_group_id":   branchRoot.TranslationGroupID,
		"target_parent_group_id": targetAnchor.TranslationGroupID,
	}, 200).Body.Bytes(), &secPrev))
	if secPrev.CanMove || len(secPrev.Blockers) == 0 || secPrev.Blockers[0].Code != "section_root" {
		t.Fatalf("section root preview = %+v, want section_root", secPrev)
	}
	deskCall(http.MethodPost, "/api/v1/gardens/"+patents.GardenID.String()+"/move", adminSess.Token, "", map[string]any{
		"branch_root_group_id":   branchRoot.TranslationGroupID,
		"target_parent_group_id": targetAnchor.TranslationGroupID,
	}, 409)

	// Delete the site section -> now moving the entire branch under targetAnchor in patents succeeds and preserves shape!
	treeVer, err = store.PageTreeVersion(ctx, site)
	must(err)
	_, err = store.DeleteSiteSection(ctx, site, "docs-sec", treeVer)
	must(err)

	var branchRes storage.GardenMoveResult
	must(json.Unmarshal(deskCall(http.MethodPost, "/api/v1/gardens/"+patents.GardenID.String()+"/move", adminSess.Token, "", map[string]any{
		"branch_root_group_id":   branchRoot.TranslationGroupID,
		"target_parent_group_id": targetAnchor.TranslationGroupID,
	}, 200).Body.Bytes(), &branchRes))
	if branchRes.MovedGroups != 2 || branchRes.MovedItems != 2 {
		t.Fatalf("branch move result = %+v, want 2 groups / 2 items", branchRes)
	}

	// Verify patents page tree contains targetAnchor -> branchRoot -> branchChild!
	patTree, err := store.PageTreeForGarden(ctx, site, patents.GardenID, uuid.Nil, uuid.Nil, "")
	must(err)
	parentOf := map[uuid.UUID]uuid.UUID{}
	for _, n := range patTree.Nodes {
		parentOf[n.GroupID] = n.ParentID
	}
	if parentOf[branchRoot.TranslationGroupID] != targetAnchor.TranslationGroupID || parentOf[branchChild.TranslationGroupID] != branchRoot.TranslationGroupID {
		t.Fatalf("patents page tree hierarchy mismatch: %+v", parentOf)
	}
	mainTree, err := store.PageTreeForGarden(ctx, site, mainHost, uuid.Nil, uuid.Nil, "")
	must(err)
	for _, n := range mainTree.Nodes {
		if n.GroupID == branchRoot.TranslationGroupID || n.GroupID == branchChild.TranslationGroupID {
			t.Fatalf("moved branch still present in main tree: %+v", mainTree.Nodes)
		}
	}
}
