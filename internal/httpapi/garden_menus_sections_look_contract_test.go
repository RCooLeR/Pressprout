package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestGardenMenusSectionsLookHTTPContract verifies Step 6 Desk HTTP API across all 3 engines:
// 1. Garden look fields on POST/PUT /api/v1/gardens and effective look + theme offer on GET /api/v1/gardens.
// 2. Garden-scoped Themes operator can update ONLY look fields on their garden and is refused on
//    other gardens or structural garden fields.
// 3. Per-garden menus & locations (?garden=) with inherited flags and garden-scoped Menus authorization.
// 4. Per-garden site sections (?garden=) claiming the same content type in two gardens.
// 5. Per-garden option editions (?garden=) with inheritance, override save, and DELETE reset.
func TestGardenMenusSectionsLookHTTPContract(t *testing.T) {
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

	installed, err := store.InstallSite(ctx, "s6http-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	pageType := installed.PageTypeID
	postType := installed.PostTypeID
	_, err = store.SetModule(ctx, builtinmodules.Sections, true)
	must(err)

	pubOriginURL, _ := url.Parse("https://public.example")
	deskOriginURL, _ := url.Parse("https://desk.example")

	identity := access.New(store)
	adminPwd := "admin-pass-step6-12345"
	adminID, err := identity.CreateUser(ctx, site, "s6http-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "s6http-admin", adminPwd)
	must(err)

	apiHandler, err := New(Config{SiteID: site, HostID: mainHost, Store: store, AdminOrigin: deskOriginURL, PublicOrigin: pubOriginURL})
	must(err)
	deskCall := editorialAIRequest(t, &apiHandler, deskOriginURL)

	// 1. Create Products & child Spring garden with look settings.
	var products storage.Garden
	rec := deskCall(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", map[string]any{
		"key": "products", "name": "Products", "address": "products",
		"segments_before_language": 1, "all_types": true,
		"layout": "brand", "token_set": "indigo",
		"default_locale": "en", "locales": []string{"en"},
	}, 201)
	must(json.Unmarshal(rec.Body.Bytes(), &products))

	var spring storage.Garden
	rec = deskCall(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", map[string]any{
		"parent_garden_id": products.GardenID,
		"key": "spring", "name": "Spring", "address": "spring",
		"segments_before_language": 1, "all_types": true,
		"token_set": "coral",
		"default_locale": "en", "locales": []string{"en"},
	}, 201)
	must(json.Unmarshal(rec.Body.Bytes(), &spring))
	if spring.EffectiveLayout != "brand" || spring.EffectiveTokenSet != "coral" {
		t.Fatalf("spring effective look = %+v, want brand/coral", spring)
	}

	// GET /api/v1/gardens returns items + theme section offer.
	listRec := deskCall(http.MethodGet, "/api/v1/gardens", adminSess.Token, "", nil, 200)
	var listResp struct {
		Items []storage.Garden `json:"items"`
		Theme siteSectionTheme `json:"theme"`
	}
	must(json.Unmarshal(listRec.Body.Bytes(), &listResp))
	if len(listResp.Items) != 3 {
		t.Fatalf("gardens count = %d, want 3", len(listResp.Items))
	}

	// 2. Create a custom role with Themes + Menus + Settings + Content and grant it ONLY on Products (inherits Spring).
	_, err = store.SetSiteRole(ctx, site, "custom:garden-ops", "Garden Ops",
		[]string{"themes", "menus", "settings", "content"}, 0)
	must(err)
	opsPwd := "garden-ops-pass-12345"
	opsRec := deskCall(http.MethodPost, "/api/v1/users", adminSess.Token, "", map[string]any{
		"username": "s6http-ops",
		"password": opsPwd,
		"grants": []map[string]any{{
			"role":        "custom:garden-ops",
			"all_gardens": false,
			"gardens":     []string{products.GardenID.String()},
			"all_locales": true,
			"all_types":   true,
		}},
	}, 201)
	_ = opsRec
	opsSess, err := identity.SignIn(ctx, site, "s6http-ops", opsPwd)
	must(err)

	// Garden-ops CAN update look on Spring (child of Products), CANNOT rename Spring, CANNOT touch Main.
	deskCall(http.MethodPut, "/api/v1/gardens/"+spring.GardenID.String(), opsSess.Token, "", map[string]any{
		"expected_version": spring.Version,
		"token_set":        "mint",
	}, 200)
	spring.Version++
	deskCall(http.MethodPut, "/api/v1/gardens/"+spring.GardenID.String(), opsSess.Token, "", map[string]any{
		"expected_version": spring.Version,
		"name":             "Hijacked",
	}, 403)
	deskCall(http.MethodPut, "/api/v1/gardens/"+mainHost.String(), opsSess.Token, "", map[string]any{
		"expected_version": 1,
		"token_set":        "mint",
	}, 403)

	// 3. Per-garden menus & locations with inheritance.
	deskCall(http.MethodPut, "/api/v1/navigation/en/main-nav", adminSess.Token, `"0"`, map[string]any{
		"name":    "Main Nav",
		"entries": []map[string]any{{"label": "Home", "url": "/"}},
	}, 200)
	deskCall(http.MethodPut, "/api/v1/navigation-locations/en", adminSess.Token, "", map[string]any{
		"assignments": []map[string]any{{"location": "primary", "menu_key": "main-nav"}},
	}, 200)

	// Products sees primary inherited from main.
	locRec := deskCall(http.MethodGet, "/api/v1/navigation-locations/en?garden=products", opsSess.Token, "", nil, 200)
	var locView navigationLocationsView
	must(json.Unmarshal(locRec.Body.Bytes(), &locView))
	if len(locView.Locations) == 0 || locView.Locations[0].MenuKey != "main-nav" || !locView.Locations[0].Inherited {
		t.Fatalf("products locations = %+v, want inherited main-nav", locView.Locations)
	}
	// Ops is refused on Main navigation, allowed on Products.
	deskCall(http.MethodPut, "/api/v1/navigation/en/prod-nav", opsSess.Token, `"0"`, map[string]any{
		"name":    "No",
		"entries": []map[string]any{{"label": "X", "url": "/"}},
	}, 403)
	deskCall(http.MethodPut, "/api/v1/navigation/en/prod-nav?garden=products", opsSess.Token, `"0"`, map[string]any{
		"name":    "Prod Nav",
		"entries": []map[string]any{{"label": "Products", "url": "/products"}},
	}, 200)
	putLocRec := deskCall(http.MethodPut, "/api/v1/navigation-locations/en?garden=products", opsSess.Token, "", map[string]any{
		"assignments": []map[string]any{{"location": "primary", "menu_key": "prod-nav"}},
	}, 200)
	var locViewAfter navigationLocationsView
	must(json.Unmarshal(putLocRec.Body.Bytes(), &locViewAfter))
	if locViewAfter.Locations[0].MenuKey != "prod-nav" || locViewAfter.Locations[0].Inherited {
		t.Fatalf("products locations after override = %+v, want own prod-nav", locViewAfter.Locations)
	}

	// 4. Per-garden site sections claiming the same postType in both Main and Products.
	mainRoot, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: mainHost, TypeID: pageType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Main Root", Slug: "main-root", Body: []byte(`[]`),
	})
	must(err)
	prodRoot, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: products.GardenID, TypeID: pageType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Prod Root", Slug: "prod-root", Body: []byte(`[]`),
	})
	must(err)
	treeVer, err := store.PageTreeVersion(ctx, site)
	must(err)
	treeVer, err = store.PlacePageTreeNode(ctx, site, mainRoot.TranslationGroupID, uuid.Nil, 0, treeVer)
	must(err)
	treeVer, err = store.PlacePageTreeNode(ctx, site, prodRoot.TranslationGroupID, uuid.Nil, 0, treeVer)
	must(err)

	deskCall(http.MethodPost, "/api/v1/site-sections", adminSess.Token, "", map[string]any{
		"expected_tree_version": treeVer,
		"key":                   "hub",
		"root_group_id":         mainRoot.TranslationGroupID,
		"layout":                "handbook",
		"type_ids":              []uuid.UUID{postType},
	}, 201)
	treeVer++
	deskCall(http.MethodPost, "/api/v1/site-sections?garden=products", opsSess.Token, "", map[string]any{
		"expected_tree_version": treeVer,
		"key":                   "hub",
		"root_group_id":         prodRoot.TranslationGroupID,
		"layout":                "campaign",
		"type_ids":              []uuid.UUID{postType},
	}, 201)

	// 5. Per-garden option editions: inheritance, save override, DELETE reset.
	fieldID := uuid.New()
	optDef, err := store.DefineOptionPage(ctx, site, 0, storage.OptionPageDefinition{
		OptionPageSummary: storage.OptionPageSummary{Key: "brand", Title: "Brand"},
		Fields:            []storage.FieldDefinition{{ID: fieldID, Key: "footer_note", Kind: "text"}},
	})
	must(err)
	optText := func(ed storage.OptionPageEdition) string {
		if len(ed.Values) == 0 || ed.Values[0].Text == nil {
			return ""
		}
		return *ed.Values[0].Text
	}
	mainNote := "Main Note"
	deskCall(http.MethodPut, "/api/v1/options/brand/en", adminSess.Token, optionTag(optDef.Version, 0), map[string]any{
		"values": []storage.FieldValue{{ID: uuid.New(), FieldID: fieldID, State: "scalar", Kind: "text", Text: &mainNote}},
	}, 200)

	// Products inherits Main Note.
	optRec := deskCall(http.MethodGet, "/api/v1/options/brand/en?garden=products", opsSess.Token, "", nil, 200)
	var optEd storage.OptionPageEdition
	must(json.Unmarshal(optRec.Body.Bytes(), &optEd))
	if !optEd.Inherited || optEd.Version != 0 || optText(optEd) != "Main Note" {
		t.Fatalf("products inherited option = %+v", optEd)
	}

	// Ops saves override on Products, then resets it via DELETE.
	prodNote := "Products Note"
	saveRec := deskCall(http.MethodPut, "/api/v1/options/brand/en?garden=products", opsSess.Token, optRec.Header().Get("ETag"), map[string]any{
		"values": []storage.FieldValue{{ID: uuid.New(), FieldID: fieldID, State: "scalar", Kind: "text", Text: &prodNote}},
	}, 200)
	var optSaved storage.OptionPageEdition
	must(json.Unmarshal(saveRec.Body.Bytes(), &optSaved))
	if optSaved.Inherited || optSaved.Version != 1 || optText(optSaved) != "Products Note" {
		t.Fatalf("products saved option = %+v", optSaved)
	}
	resetRec := deskCall(http.MethodDelete, "/api/v1/options/brand/en?garden=products", opsSess.Token, saveRec.Header().Get("ETag"), nil, 200)
	var optReset storage.OptionPageEdition
	must(json.Unmarshal(resetRec.Body.Bytes(), &optReset))
	if !optReset.Inherited || optReset.Version != 0 || optText(optReset) != "Main Note" {
		t.Fatalf("products reset option = %+v", optReset)
	}
}
