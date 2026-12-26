package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestGardenRolesAndSharedFieldsHTTPContract verifies Step 7a & 7b over HTTP across all 3 engines:
// 1. Viewer (read-only), Author (own drafts only on list/get/save), Reviewer (decide review
//    without publish), Trasher (trash/restore draft, 403 on published article).
// 2. Owner Q3 shared-field EveryLanguage rule returning 403 problem "shared-fields-forbidden".
// 3. Garden admin HTTP endpoints: GET /api/v1/gardens/{id}/users, /users/{user_id},
//    /roles, PUT /api/v1/gardens/{id}/users/{user_id}/grants (all 7 anti-escalation rules,
//    preserving outside grants + Q4 session revocation).
// 4. GET /api/v1/users/{id}/check-access?content_id=<uuid> for site admin and garden admin.
func TestGardenRolesAndSharedFieldsHTTPContract(t *testing.T) {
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

	installed, err := store.InstallSite(ctx, "s7http-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	postType := installed.PostTypeID

	skuField := uuid.New()
	summaryField := uuid.New()
	productType := uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{
		SiteID: site, TypeID: productType, Namespace: "contract", Key: "product", Label: "Product",
		Fields: []storage.FieldDefinition{
			{ID: skuField, Key: "sku", Kind: "text", Label: "SKU", TranslationPolicy: storage.TranslationShared},
			{ID: summaryField, Key: "summary", Kind: "text", Label: "Summary", TranslationPolicy: storage.TranslationTranslated},
		},
	}))

	pubOriginURL, _ := url.Parse("https://public.example")
	deskOriginURL, _ := url.Parse("https://desk.example")

	identity := access.New(store)
	adminPwd := "admin-pass-step7-12345"
	adminID, err := identity.CreateUser(ctx, site, "s7http-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "s7http-admin", adminPwd)
	must(err)

	apiHandler, err := New(Config{SiteID: site, HostID: mainHost, Store: store, AdminOrigin: deskOriginURL, PublicOrigin: pubOriginURL})
	must(err)
	deskCall := editorialAIRequest(t, &apiHandler, deskOriginURL)

	// Create Products and Support gardens.
	var products, support storage.Garden
	rec := deskCall(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", map[string]any{
		"key": "products", "name": "Products", "address": "products",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "fr"},
	}, 201)
	must(json.Unmarshal(rec.Body.Bytes(), &products))
	rec = deskCall(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", map[string]any{
		"key": "support", "name": "Support", "address": "support",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "fr"},
	}, 201)
	must(json.Unmarshal(rec.Body.Bytes(), &support))

	// GET /api/v1/users/capabilities includes the 4 new capabilities and 4 new built-in roles.
	capRec := deskCall(http.MethodGet, "/api/v1/users/capabilities", adminSess.Token, "", nil, 200)
	var matrix struct {
		Capabilities []string `json:"capabilities"`
		Roles        []struct {
			ID string `json:"id"`
		} `json:"roles"`
	}
	must(json.Unmarshal(capRec.Body.Bytes(), &matrix))
	for _, wantCap := range []string{"view", "own_content", "review", "trash"} {
		if !slices.Contains(matrix.Capabilities, wantCap) {
			t.Fatalf("capabilities matrix missing %q: %v", wantCap, matrix.Capabilities)
		}
	}
	var roleIDs []string
	for _, r := range matrix.Roles {
		roleIDs = append(roleIDs, r.ID)
	}
	for _, wantRole := range []string{"viewer", "author", "reviewer", "garden_admin"} {
		if !slices.Contains(roleIDs, wantRole) {
			t.Fatalf("built-in roles missing %q: %v", wantRole, roleIDs)
		}
	}

	// Create custom roles via API: custom:trasher (with new trash cap) and custom:agent-only (with agents).
	deskCall(http.MethodPost, "/api/v1/users/roles", adminSess.Token, "", map[string]any{
		"id": "custom:trasher", "label": "Trasher", "capabilities": []string{"trash", "admin_bar"},
	}, 201)
	deskCall(http.MethodPost, "/api/v1/users/roles", adminSess.Token, "", map[string]any{
		"id": "custom:agent-only", "label": "Agent", "capabilities": []string{"content", "agents"},
	}, 201)

	makeUser := func(username string, grants []storage.Grant) (uuid.UUID, string) {
		t.Helper()
		pwd := "passphrase-" + username + "-12345"
		rec := deskCall(http.MethodPost, "/api/v1/users", adminSess.Token, "", map[string]any{
			"username": username, "password": pwd, "grants": grants,
		}, 201)
		var u struct {
			UserID uuid.UUID `json:"user_id"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &u))
		sess, err := identity.SignIn(ctx, site, username, pwd)
		must(err)
		return u.UserID, sess.Token
	}

	_, viewerTok := makeUser("s7h-viewer", []storage.Grant{
		{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true},
	})
	author1ID, author1Tok := makeUser("s7h-author1", []storage.Grant{
		{Role: "author", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true},
	})
	author2ID, author2Tok := makeUser("s7h-author2", []storage.Grant{
		{Role: "author", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true},
	})
	reviewerID, reviewerTok := makeUser("s7h-reviewer", []storage.Grant{
		{Role: "reviewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true},
	})
	_, trasherTok := makeUser("s7h-trasher", []storage.Grant{
		{Role: "custom:trasher", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true},
	})
	frTransID, frTransTok := makeUser("s7h-fr-trans", []storage.Grant{
		{Role: "translator", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: false, Locales: []string{"fr"}, AllTypes: true},
	})

	// 1. Author1 creates draft via HTTP, Author2 cannot see or edit it, Viewer can read but gets 403 on PUT.
	createRec := deskCall(http.MethodPost, "/api/v1/content", author1Tok, "", map[string]any{
		"garden_id": products.GardenID, "type_id": postType, "locale": "en",
		"title": "Author1 Post", "slug": "author1-post", "body": []any{},
	}, 201)
	var art1 struct {
		ContentID uuid.UUID `json:"content_id"`
		Version   int64     `json:"version"`
	}
	must(json.Unmarshal(createRec.Body.Bytes(), &art1))

	// Author2's content list is empty and GET returns 404.
	listA2 := deskCall(http.MethodGet, "/api/v1/content?page=1&per_page=20&garden=products", author2Tok, "", nil, 200)
	var pageA2 struct {
		Total int64 `json:"total"`
	}
	must(json.Unmarshal(listA2.Body.Bytes(), &pageA2))
	if pageA2.Total != 0 {
		t.Fatalf("author2 saw %d items, want 0", pageA2.Total)
	}
	deskCall(http.MethodGet, "/api/v1/content/"+art1.ContentID.String(), author2Tok, "", nil, 404)

	// Viewer can GET art1, gets 403 on PUT.
	deskCall(http.MethodGet, "/api/v1/content/"+art1.ContentID.String(), viewerTok, "", nil, 200)
	deskCall(http.MethodPut, "/api/v1/content/"+art1.ContentID.String(), viewerTok, `"1"`, map[string]any{
		"title": "No", "slug": "author1-post", "body": []any{},
	}, 403)

	// 2. Author1 requests review from Reviewer -> Reviewer approves without publish -> Reviewer gets 403 on publish!
	revCreateRec := deskCall(http.MethodPost, "/api/v1/content/"+art1.ContentID.String()+"/reviews", author1Tok, `"1"`, map[string]any{
		"revision": 1, "reviewer_id": reviewerID, "note": "Check please",
	}, 201)
	var revResp struct {
		Version int64 `json:"version"`
	}
	must(json.Unmarshal(revCreateRec.Body.Bytes(), &revResp))
	deskCall(http.MethodPost, "/api/v1/content/"+art1.ContentID.String()+"/reviews/1/decision", reviewerTok, `"1"`, map[string]any{
		"decision": "approved", "note": "LGTM",
	}, 200)
	deskCall(http.MethodPost, "/api/v1/content/"+art1.ContentID.String()+"/publication", reviewerTok, `"1"`, map[string]any{
		"revision": 1, "path": "/en/author1-post", "visibility": "public",
	}, 403)

	// 3. Trasher trashes unpublished draft, views Trash list, restores it; then admin publishes it and Trasher gets 403!
	trashRec := deskCall(http.MethodPut, "/api/v1/content/"+art1.ContentID.String()+"/trash", trasherTok, `"1"`, nil, 200)
	trashETag := trashRec.Header().Get("ETag")
	deskCall(http.MethodGet, "/api/v1/content?state=trash&garden=products", trasherTok, "", nil, 200)
	restoreRec := deskCall(http.MethodDelete, "/api/v1/content/"+art1.ContentID.String()+"/trash", trasherTok, trashETag, nil, 200)
	restoreETag := restoreRec.Header().Get("ETag")
	pubRec := deskCall(http.MethodPost, "/api/v1/content/"+art1.ContentID.String()+"/publication", adminSess.Token, restoreETag, map[string]any{
		"revision": 1, "path": "/en/author1-post", "visibility": "public",
	}, 200)
	liveETag := pubRec.Header().Get("ETag")
	deskCall(http.MethodPut, "/api/v1/content/"+art1.ContentID.String()+"/trash", trasherTok, liveETag, nil, 403)

	// 4. Owner Q3 shared-field EveryLanguage HTTP error ("shared-fields-forbidden").
	sku1, sku2, sumEN, sumFR := "SKU-A", "SKU-B", "EN sum", "FR sum"
	prodEN, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: products.GardenID, TypeID: productType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Prod EN", Slug: "prod-en", Body: []byte(`[]`),
		Values: []storage.FieldValue{
			{ID: uuid.New(), FieldID: skuField, Kind: "text", State: "scalar", Text: &sku1},
			{ID: uuid.New(), FieldID: summaryField, Kind: "text", State: "scalar", Ordinal: 1, Text: &sumEN},
		},
	})
	must(err)
	prodFR, err := store.CreateTranslationDraft(ctx, storage.TranslationDraftInput{
		SiteID: site, SourceContentID: prodEN.ContentID, SourceRevision: prodEN.Revision, ExpectedSourceVersion: prodEN.Version,
		OwnerID: adminID, EditorID: adminID, Locale: "fr", Title: "Prod FR", Slug: "prod-fr", Body: []byte(`[]`),
		Values: []storage.FieldValue{
			{ID: uuid.New(), FieldID: summaryField, Kind: "text", State: "scalar", Text: &sumFR},
		},
	})
	must(err)
	// French-only translator changing shared SKU -> 403 with urn:pressprout:problem:shared-fields-forbidden!
	changedVals := slices.Clone(prodFR.Values)
	for i := range changedVals {
		if changedVals[i].FieldID == skuField {
			changedVals[i].Text = &sku2
		}
	}
	sfErrRec := deskCall(http.MethodPut, "/api/v1/content/"+prodFR.ContentID.String(), frTransTok, `"1"`, map[string]any{
		"title": "Prod FR", "slug": "prod-fr", "body": []any{},
		"values": changedVals,
	}, 403)
	var prob struct {
		Type string `json:"type"`
	}
	must(json.Unmarshal(sfErrRec.Body.Bytes(), &prob))
	if prob.Type != "urn:pressprout:problem:shared-fields-forbidden" {
		t.Fatalf("shared-field problem type = %q, want urn:pressprout:problem:shared-fields-forbidden", prob.Type)
	}

	// 5. Garden admin HTTP endpoints & anti-escalation rules.
	gaExp := time.Now().UTC().Add(30 * 24 * time.Hour).Truncate(time.Second)
	gaID, gaTok := makeUser("s7h-garden-admin", []storage.Grant{
		{Role: "garden_admin", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true, EndsAt: &gaExp},
	})
	targetID, targetTok := makeUser("s7h-target", []storage.Grant{
		{Role: "viewer", AllGardens: false, Gardens: []uuid.UUID{products.GardenID}, AllLocales: true, AllTypes: true, EndsAt: &gaExp},
		{Role: "editor", AllGardens: false, Gardens: []uuid.UUID{support.GardenID}, AllLocales: true, AllTypes: true},
	})

	// List users in Products shows target with 1 managed grant + has_other_access=true.
	gUsersRec := deskCall(http.MethodGet, "/api/v1/gardens/"+products.GardenID.String()+"/users?has_access=true", gaTok, "", nil, 200)
	var gUsersPage struct {
		Items []storage.GardenManagedUser `json:"items"`
	}
	must(json.Unmarshal(gUsersRec.Body.Bytes(), &gUsersPage))
	foundTarget := false
	for _, u := range gUsersPage.Items {
		if u.UserID == targetID {
			foundTarget = true
			if !u.HasOtherAccess || len(u.Grants) != 1 || u.Grants[0].Role != "viewer" {
				t.Fatalf("unexpected garden user view: %+v", u)
			}
		}
	}
	if !foundTarget {
		t.Fatalf("target user missing from garden users list: %+v", gUsersPage.Items)
	}

	// Assignable roles exclude admin and custom:agent-only (which requires agents).
	gRolesRec := deskCall(http.MethodGet, "/api/v1/gardens/"+products.GardenID.String()+"/roles", gaTok, "", nil, 200)
	var gRoles storage.GardenAssignableRoles
	must(json.Unmarshal(gRolesRec.Body.Bytes(), &gRoles))
	if slices.Contains(gRoles.BuiltIn, "admin") || !slices.Contains(gRoles.BuiltIn, "reviewer") {
		t.Fatalf("unexpected garden built-in roles: %v", gRoles.BuiltIn)
	}
	for _, cr := range gRoles.Custom {
		if cr.ID == "custom:agent-only" {
			t.Fatal("assignable roles leaked custom:agent-only with agents capability")
		}
	}

	// Anti-escalation HTTP checks: self-edit (403), create user (403), edit role (403), create garden (403), foreign garden (403).
	deskCall(http.MethodPut, "/api/v1/gardens/"+products.GardenID.String()+"/users/"+gaID.String()+"/grants", gaTok, `"1"`, map[string]any{"grants": []any{}}, 403)
	deskCall(http.MethodPost, "/api/v1/users", gaTok, "", map[string]any{"username": "nope", "password": "long-enough-password-12345", "role": "viewer"}, 403)
	deskCall(http.MethodPost, "/api/v1/users/roles", gaTok, "", map[string]any{"id": "custom:nope", "label": "Nope", "capabilities": []string{"view"}}, 403)
	deskCall(http.MethodPost, "/api/v1/gardens", gaTok, "", map[string]any{"key": "nope", "name": "Nope", "address": "nope", "segments_before_language": 1, "all_types": true, "default_locale": "en", "locales": []string{"en"}}, 403)
	deskCall(http.MethodGet, "/api/v1/gardens/"+support.GardenID.String()+"/users", gaTok, "", nil, 403)

	// Valid garden-admin PUT updates Products grant, keeps Support grant, revokes targetTok (Q4).
	shortExp := gaExp.Add(-24 * time.Hour)
	putRec := deskCall(http.MethodPut, "/api/v1/gardens/"+products.GardenID.String()+"/users/"+targetID.String()+"/grants", gaTok, `"1"`, map[string]any{
		"grants": []map[string]any{
			{"role": "reviewer", "all_gardens": false, "gardens": []uuid.UUID{products.GardenID}, "all_locales": true, "all_types": true, "ends_at": shortExp},
		},
	}, 200)
	var updatedTarget storage.GardenManagedUser
	must(json.Unmarshal(putRec.Body.Bytes(), &updatedTarget))
	if !updatedTarget.HasOtherAccess || len(updatedTarget.Grants) != 1 || updatedTarget.Grants[0].Role != "reviewer" {
		t.Fatalf("unexpected PUT garden user grants response: %+v", updatedTarget)
	}
	// Target's old session is immediately revoked (401).
	deskCall(http.MethodGet, "/api/v1/session", targetTok, "", nil, 401)

	// 6. GET /api/v1/users/{id}/check-access?content_id=<uuid>
	chkRec := deskCall(http.MethodGet, "/api/v1/users/"+author2ID.String()+"/check-access?content_id="+art1.ContentID.String(), adminSess.Token, "", nil, 200)
	var chk storage.ArticleAccessCheck
	must(json.Unmarshal(chkRec.Body.Bytes(), &chk))
	if chk.OwnerID != author1ID || !chk.Published {
		t.Fatalf("unexpected check-access metadata: %+v", chk)
	}
	foundNotOwner := false
	for _, act := range chk.Actions {
		if act.Action == "edit" && !act.Allowed && act.Reason == "not_owner" {
			foundNotOwner = true
		}
	}
	if !foundNotOwner {
		t.Fatalf("check-access did not report edit=false(not_owner) for author2: %+v", chk.Actions)
	}
	// Also check frTrans on prodFR via garden admin (Products garden).
	chkGA := deskCall(http.MethodGet, "/api/v1/users/"+frTransID.String()+"/check-access?content_id="+prodFR.ContentID.String(), gaTok, "", nil, 200)
	var chkFR storage.ArticleAccessCheck
	must(json.Unmarshal(chkGA.Body.Bytes(), &chkFR))
	foundMissingLangs := false
	for _, act := range chkFR.Actions {
		if act.Action == "edit_shared_fields" && !act.Allowed && act.Reason == "missing_languages" {
			foundMissingLangs = true
		}
	}
	if !foundMissingLangs {
		t.Fatalf("garden_admin check-access did not report edit_shared_fields missing_languages: %+v", chkFR.Actions)
	}
}
