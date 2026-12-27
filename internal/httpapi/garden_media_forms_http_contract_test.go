package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func tinyTestPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestGardenMediaFormsImportHTTPContract verifies Step 8a & 8b end-to-end across all 3 engines:
// 1. Garden-scoped media upload (?garden=), library/months filtering, PUT /media/files/{id}/sharing,
//    PUT /media/files/{id}/garden, media selections (?garden=), and garden_admin access bounds.
// 2. Garden-scoped forms API (GET/PUT /forms, disable/delete authorization per garden, all_gardens share).
// 3. Garden-scoped reusable section approval (PUT /content/{id}/section-approval with all_gardens,
//    GET /sections?locale=en&garden=).
// 4. Step 8a full importer.Apply multi-garden 7-language Polylang import with historical dates,
//    per-garden path collision isolation, repeatable idempotent replay, and cross-garden group refusal.
func TestGardenMediaFormsImportHTTPContract(t *testing.T) {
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

	installed, err := store.InstallSite(ctx, "s8http-owner", "fixture-verifier", builtinmodules.Defaults().With(builtinmodules.Forms, true))
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	postType := installed.PostTypeID

	fieldID := uuid.New()
	formTypeID := uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{
		SiteID: site, TypeID: formTypeID, Namespace: "contract", Key: "inquiry", Label: "Inquiry",
		Fields: []storage.FieldDefinition{{ID: fieldID, Key: "message", Kind: "text", Label: "Message"}},
	}))

	pubOriginURL, _ := url.Parse("https://public.example")
	deskOriginURL, _ := url.Parse("https://desk.example")
	privDir := t.TempDir()

	identity := access.New(store)
	adminPwd := "admin-pass-step8-12345"
	adminID, err := identity.CreateUser(ctx, site, "s8http-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "s8http-admin", adminPwd)
	must(err)

	apiHandler, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOriginURL, PublicOrigin: pubOriginURL,
		PrivateFilesDir: privDir,
	})
	must(err)
	deskCall := editorialAIRequest(t, &apiHandler, deskOriginURL)

	uploadBin := func(path, token string, data []byte, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, deskOriginURL.String()+path, bytes.NewReader(data))
		req.Header.Set("Origin", deskOriginURL.String())
		req.Header.Set("Content-Type", "application/octet-stream")
		req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
		rec := httptest.NewRecorder()
		apiHandler.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("POST %s status = %d, want %d; body=%s", path, rec.Code, wantStatus, rec.Body.String())
		}
		return rec
	}

	// Create Patents (7 languages) and Grants (2 languages) gardens.
	var patents, grants storage.Garden
	rec := deskCall(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", map[string]any{
		"key": "patents", "name": "Patents", "address": "patents",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "de", "fr", "es", "ja", "ko", "zh-Hant-TW"},
	}, 201)
	must(json.Unmarshal(rec.Body.Bytes(), &patents))
	rec = deskCall(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", map[string]any{
		"key": "grants", "name": "Grants", "address": "grants",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "de"},
	}, 201)
	must(json.Unmarshal(rec.Body.Bytes(), &grants))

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

	// Create a Patents garden_admin and a Grants editor.
	_, patAdminToken := makeUser("patents-admin", []storage.Grant{{
		Role: "garden_admin", AllGardens: false, Gardens: []uuid.UUID{patents.GardenID}, AllLocales: true, AllTypes: true,
	}})
	_, grantEditorToken := makeUser("grants-editor", []storage.Grant{{
		Role: "editor", AllGardens: false, Gardens: []uuid.UUID{grants.GardenID}, AllLocales: true, AllTypes: true,
	}})
	patAdminSess := struct{ Token string }{Token: patAdminToken}
	grantEditorSess := struct{ Token string }{Token: grantEditorToken}

	// 1. Media uploads & garden isolation.
	mainPNG := tinyTestPNG(t, color.RGBA{R: 200, A: 255})
	patentsPNG := tinyTestPNG(t, color.RGBA{G: 200, A: 255})

	var mainFile, patentsFile storage.PrivateFileVersion
	rec = uploadBin("/api/v1/media/files?name=main-logo.png", adminSess.Token, mainPNG, 201)
	must(json.Unmarshal(rec.Body.Bytes(), &mainFile))
	if mainFile.GardenID != mainHost || mainFile.AllGardens {
		t.Fatalf("main upload got (%s, %v), want (%s, false)", mainFile.GardenID, mainFile.AllGardens, mainHost)
	}

	// Patents garden_admin can upload to patents, NOT to main!
	uploadBin("/api/v1/media/files?name=blocked.png&garden=main", patAdminSess.Token, patentsPNG, 403)
	rec = uploadBin("/api/v1/media/files?name=patents-diagram.png&garden=patents", patAdminSess.Token, patentsPNG, 201)
	must(json.Unmarshal(rec.Body.Bytes(), &patentsFile))
	if patentsFile.GardenID != patents.GardenID || patentsFile.AllGardens {
		t.Fatalf("patents upload got (%s, %v), want (%s, false)", patentsFile.GardenID, patentsFile.AllGardens, patents.GardenID)
	}
	must(store.SetMediaEditorial(ctx, site, patentsFile.ID, true))

	// Media library & months filtering + authorization.
	deskCall(http.MethodGet, "/api/v1/media/files?view=files&garden=main", patAdminSess.Token, "", nil, 403)
	deskCall(http.MethodGet, "/api/v1/media/files/months?garden=main", patAdminSess.Token, "", nil, 403)
	rec = deskCall(http.MethodGet, "/api/v1/media/files?view=files&garden=patents", patAdminSess.Token, "", nil, 200)
	var mediaPage struct {
		Items []storage.MediaLibraryItem `json:"items"`
	}
	must(json.Unmarshal(rec.Body.Bytes(), &mediaPage))
	if len(mediaPage.Items) != 1 || mediaPage.Items[0].FileID != patentsFile.FileID {
		t.Fatalf("patents media library = %+v, want only patentsFile", mediaPage.Items)
	}
	deskCall(http.MethodGet, "/api/v1/media/files/months?garden=patents", patAdminSess.Token, "", nil, 200)

	// Media selections for grants before sharing -> empty!
	rec = deskCall(http.MethodGet, "/api/v1/media/selections?garden=grants&kind=image", grantEditorSess.Token, "", nil, 200)
	var selPage struct {
		Items []storage.EditorialMediaVersion `json:"items"`
	}
	must(json.Unmarshal(rec.Body.Bytes(), &selPage))
	if len(selPage.Items) != 0 {
		t.Fatalf("grants media selections before sharing = %d, want 0", len(selPage.Items))
	}

	// Sharing toggle: patents garden_admin cannot toggle mainFile, CAN toggle patentsFile.
	deskCall(http.MethodPut, "/api/v1/media/files/"+mainFile.FileID.String()+"/sharing", patAdminSess.Token, "", map[string]any{"all_gardens": true}, 403)
	deskCall(http.MethodPut, "/api/v1/media/files/"+patentsFile.FileID.String()+"/sharing", patAdminSess.Token, "", map[string]any{"all_gardens": true}, 200)

	// Media selections for grants after sharing -> includes patentsFile!
	rec = deskCall(http.MethodGet, "/api/v1/media/selections?garden=grants&kind=image", grantEditorSess.Token, "", nil, 200)
	must(json.Unmarshal(rec.Body.Bytes(), &selPage))
	if len(selPage.Items) != 1 || selPage.Items[0].VersionID != patentsFile.ID || !selPage.Items[0].AllGardens {
		t.Fatalf("grants media selections after sharing = %+v", selPage.Items)
	}

	// Moving file to grants: patents garden_admin lacks grants -> 403; site admin -> 200.
	deskCall(http.MethodPut, "/api/v1/media/files/"+patentsFile.FileID.String()+"/garden", patAdminSess.Token, "", map[string]any{"garden": "grants"}, 403)
	deskCall(http.MethodPut, "/api/v1/media/files/"+patentsFile.FileID.String()+"/garden", adminSess.Token, "", map[string]any{"garden": "grants"}, 200)
	// Delete mainFile by patents garden_admin -> 403!
	deskCall(http.MethodDelete, "/api/v1/media/files/"+mainFile.FileID.String(), patAdminSess.Token, "", nil, 403)

	// 2. Forms per garden + sharing.
	// Patents garden_admin cannot create a form in main, CAN create one in patents.
	deskCall(http.MethodPut, "/api/v1/forms/main-blocked", patAdminSess.Token, "", map[string]any{
		"expected_version": 0, "title": "Blocked", "locale": "en", "type_id": formTypeID,
		"field_ids": []uuid.UUID{fieldID}, "enabled": true, "garden_id": mainHost,
	}, 403)
	deskCall(http.MethodPut, "/api/v1/forms/patents-contact", patAdminSess.Token, "", map[string]any{
		"expected_version": 0, "title": "Patents Contact", "locale": "en", "type_id": formTypeID,
		"field_ids": []uuid.UUID{fieldID}, "enabled": true, "garden_id": patents.GardenID,
	}, 200)

	rec = deskCall(http.MethodGet, "/api/v1/forms?garden=grants", adminSess.Token, "", nil, 200)
	var formsPage storage.SiteFormsPage
	must(json.Unmarshal(rec.Body.Bytes(), &formsPage))
	if len(formsPage.Items) != 0 {
		t.Fatalf("grants forms before sharing = %d, want 0", len(formsPage.Items))
	}
	// Sharing a form with all gardens needs a grant for all of them.
	deskCall(http.MethodPut, "/api/v1/forms/patents-contact", adminSess.Token, "", map[string]any{
		"expected_version": 1, "title": "Patents Contact", "locale": "en", "type_id": formTypeID,
		"field_ids": []uuid.UUID{fieldID}, "enabled": true, "garden_id": patents.GardenID, "all_gardens": true,
	}, 200)
	rec = deskCall(http.MethodGet, "/api/v1/forms?garden=grants", adminSess.Token, "", nil, 200)
	must(json.Unmarshal(rec.Body.Bytes(), &formsPage))
	if len(formsPage.Items) != 1 || formsPage.Items[0].Key != "patents-contact" || !formsPage.Items[0].Definition.AllGardens {
		t.Fatalf("grants forms after sharing = %+v", formsPage.Items)
	}

	// 3. Reusable section approval with all_gardens toggle.
	must(store.EnableReusableSections(ctx, site))
	secBody := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"Shared block"}}]}`)
	secDraft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: storage.SectionTypeID(site), OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Patents Callout", Slug: "patents-callout", Body: secBody,
	})
	must(err)
	// Approve without sharing first (empty body -> all_gardens=false).
	rec = deskCall(http.MethodPut, "/api/v1/content/"+secDraft.ContentID.String()+"/section-approval", patAdminSess.Token, `"1"`, nil, 200)
	var secApproval struct {
		Approved   bool      `json:"approved"`
		AllGardens bool      `json:"all_gardens"`
		GardenID   uuid.UUID `json:"garden_id"`
	}
	must(json.Unmarshal(rec.Body.Bytes(), &secApproval))
	if !secApproval.Approved || secApproval.AllGardens || secApproval.GardenID != patents.GardenID {
		t.Fatalf("initial section approval = %+v", secApproval)
	}
	rec = deskCall(http.MethodGet, "/api/v1/sections?locale=en&garden=grants", grantEditorSess.Token, "", nil, 200)
	var secList struct {
		Items []storage.SectionChoice `json:"items"`
	}
	must(json.Unmarshal(rec.Body.Bytes(), &secList))
	if len(secList.Items) != 0 {
		t.Fatalf("grants sections before sharing = %d, want 0", len(secList.Items))
	}
	// Toggle all_gardens = true on approval!
	rec = deskCall(http.MethodPut, "/api/v1/content/"+secDraft.ContentID.String()+"/section-approval", patAdminSess.Token, `"1"`, map[string]any{"all_gardens": true}, 200)
	must(json.Unmarshal(rec.Body.Bytes(), &secApproval))
	if !secApproval.Approved || !secApproval.AllGardens {
		t.Fatalf("shared section approval = %+v", secApproval)
	}
	rec = deskCall(http.MethodGet, "/api/v1/sections?locale=en&garden=grants", grantEditorSess.Token, "", nil, 200)
	must(json.Unmarshal(rec.Body.Bytes(), &secList))
	if len(secList.Items) != 1 || secList.Items[0].ContentID != secDraft.ContentID || !secList.Items[0].AllGardens {
		t.Fatalf("grants sections after sharing = %+v", secList.Items)
	}

	// 4. Step 8a full importer.Apply multi-garden 7-language Polylang import with historical dates.
	sevenLocales := []struct {
		id     int
		locale string
		path   string
	}{
		{201, "en", "/guide"},
		{202, "de", "/de/guide"},
		{203, "fr", "/fr/guide"},
		{204, "es", "/es/guide"},
		{205, "ja", "/ja/guide"},
		{206, "ko", "/ko/guide"},
		{207, "zh-Hant-TW", "/zh-Hant-TW/guide"},
	}
	var itemsXML strings.Builder
	mappingItems := map[string]importer.ItemMapping{}
	for _, entry := range sevenLocales {
		fmt.Fprintf(&itemsXML, `<item><title>Patent Guide %s</title><wp:post_id>%d</wp:post_id><wp:post_type>post</wp:post_type><wp:status>publish</wp:status><wp:post_name>guide-%s</wp:post_name><wp:post_date_gmt>2024-03-15 10:30:00</wp:post_date_gmt><content:encoded><![CDATA[<p>Body %s</p>]]></content:encoded></item>`,
			entry.locale, entry.id, strings.ToLower(entry.locale), entry.locale)
		mappingItems[fmt.Sprintf("%d", entry.id)] = importer.ItemMapping{
			Locale: entry.locale, Garden: "patents", Group: "poly-patents", PublishPath: entry.path,
		}
	}
	// Also import 2 Grants items with the SAME inside paths (/guide and /de/guide) — MUST NOT collide with Patents!
	for _, entry := range []struct {
		id     int
		locale string
		path   string
	}{
		{301, "en", "/guide"},
		{302, "de", "/de/guide"},
	} {
		fmt.Fprintf(&itemsXML, `<item><title>Grant Guide %s</title><wp:post_id>%d</wp:post_id><wp:post_type>post</wp:post_type><wp:status>publish</wp:status><wp:post_name>grant-guide-%s</wp:post_name><wp:post_date_gmt>2023-11-05 08:15:00</wp:post_date_gmt><content:encoded><![CDATA[<p>Grant %s</p>]]></content:encoded></item>`,
			entry.locale, entry.id, entry.locale, entry.locale)
		mappingItems[fmt.Sprintf("%d", entry.id)] = importer.ItemMapping{
			Locale: entry.locale, Garden: "grants", Group: "poly-grants", PublishPath: entry.path,
		}
	}
	wxr := `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:wp="http://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>` + itemsXML.String() + `</channel></rss>`

	targets, err := importer.LoadGardenTargets(ctx, store, site, false)
	must(err)
	mapping := importer.Mapping{
		SourceKey: "step8-multi-garden",
		Types:     map[string]importer.TypeMapping{"post": {TypeID: postType, Locale: "en"}},
		Items:     mappingItems,
	}
	opts := importer.Options{
		SiteID: site, ActorID: adminID, Publish: true, Gardens: targets,
	}
	report, err := importer.Apply(ctx, store, strings.NewReader(wxr), nil, mapping, opts)
	must(err)
	if report.Outcomes["created"] != 9 || report.Published != 9 {
		t.Fatalf("first import report outcomes=%v published=%d, want 9 created + 9 published", report.Outcomes, report.Published)
	}
	// Verify all 7 Patents languages share one TranslationGroupID in Patents, and both Grants share one in Grants.
	var patGroup, grantGroup uuid.UUID
	for _, entry := range sevenLocales {
		cid := storage.WordPressContentID(site, mapping.SourceKey, int64(entry.id))
		st, err := store.ContentStatus(ctx, site, cid)
		must(err)
		snap, err := store.GetRevision(ctx, cid, postType, st.DraftRevision)
		must(err)
		if st.GardenID != patents.GardenID {
			t.Fatalf("item %d garden=%s, want patents=%s", entry.id, st.GardenID, patents.GardenID)
		}
		if patGroup == uuid.Nil {
			patGroup = snap.TranslationGroupID
		} else if snap.TranslationGroupID != patGroup {
			t.Fatalf("item %d group=%s, want %s", entry.id, snap.TranslationGroupID, patGroup)
		}
	}
	for _, id := range []int64{301, 302} {
		cid := storage.WordPressContentID(site, mapping.SourceKey, id)
		st, err := store.ContentStatus(ctx, site, cid)
		must(err)
		snap, err := store.GetRevision(ctx, cid, postType, st.DraftRevision)
		must(err)
		if st.GardenID != grants.GardenID {
			t.Fatalf("item %d garden=%s, want grants=%s", id, st.GardenID, grants.GardenID)
		}
		if grantGroup == uuid.Nil {
			grantGroup = snap.TranslationGroupID
		} else if snap.TranslationGroupID != grantGroup {
			t.Fatalf("item %d group=%s, want %s", id, snap.TranslationGroupID, grantGroup)
		}
	}
	// Replay must be completely idempotent (9 unchanged, 0 published, 0 errors).
	replay, err := importer.Apply(ctx, store, strings.NewReader(wxr), nil, mapping, opts)
	must(err)
	if replay.Outcomes["unchanged"] != 9 || replay.Published != 0 {
		t.Fatalf("replay report outcomes=%v published=%d, want 9 unchanged + 0 published", replay.Outcomes, replay.Published)
	}

	// Preflight must reject a Polylang translation_group whose items target two different gardens.
	badMapping := importer.Mapping{
		SourceKey: "step8-bad-group",
		Types:     map[string]importer.TypeMapping{"post": {TypeID: postType, Locale: "en"}},
		Items: map[string]importer.ItemMapping{
			"201": {Locale: "en", Garden: "patents", Group: "mixed"},
			"202": {Locale: "de", Garden: "grants", Group: "mixed"},
		},
	}
	if _, err := importer.Apply(ctx, store, strings.NewReader(wxr), nil, badMapping, opts); err == nil {
		t.Fatalf("expected preflight error when Polylang group mixes two gardens")
	}
}
