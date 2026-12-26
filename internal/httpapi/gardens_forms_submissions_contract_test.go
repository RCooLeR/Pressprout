package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestGardensFormsSubmissionsContract verifies Bug 37:
//   - An administrator or forms reviewer scoped to one garden (and its child gardens)
//     reads, exports, and promotes only submissions of non-all_gardens forms owned
//     by their garden(s), across Desk HTTP, CSV export, Personal Keys, and MCP.
//   - Submissions of forms in other gardens (including parent gardens for a child
//     garden admin) and submissions of all_gardens=TRUE forms remain hidden (404 / omitted).
//   - Language limits combine with garden limits without leaking across gardens or locales.
//   - Listing forms for a named garden outside the account's reach returns 404.
//   - Editing or deleting an all_gardens=TRUE form requires whole-site forms/settings access.
func TestGardensFormsSubmissionsContract(t *testing.T) {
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

	mods := builtinmodules.Defaults().
		With(builtinmodules.Forms, true).
		With(builtinmodules.APIKeys, true)
	installed, err := store.InstallSite(ctx, "bug37-owner", "fixture-verifier", mods)
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID

	curReading, err := store.ReadingSettings(ctx, site, mainHost)
	must(err)
	_, err = store.SetReadingSettings(ctx, site, mainHost, curReading.Version, storage.ReadingSettings{
		DefaultLocale: "en",
		Locales:       []storage.HomepageLocale{{Locale: "en"}, {Locale: "ja"}},
		PostsPerPage:  10, FeedItems: 20, FeedContent: storage.FeedContentLinks,
	})
	must(err)

	pubOrigin, _ := url.Parse("https://public.example")
	deskOrigin, _ := url.Parse("https://desk.example")

	identity := access.New(store)
	adminPwd := "admin-pass-bug37-12345"
	_, err = identity.CreateUser(ctx, site, "bug37-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug37-admin", adminPwd)
	must(err)

	api, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOrigin, PublicOrigin: pubOrigin,
	})
	must(err)
	desk := editorialAIRequest(t, &api, deskOrigin)

	createGarden := func(payload map[string]any) storage.Garden {
		t.Helper()
		rec := desk(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", payload, 201)
		var g storage.Garden
		must(json.Unmarshal(rec.Body.Bytes(), &g))
		return g
	}
	patents := createGarden(map[string]any{
		"key": "patents", "name": "Patents", "address": "patents",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})
	awards := createGarden(map[string]any{
		"key": "awards", "name": "Awards", "address": "awards",
		"parent_garden_id":         patents.GardenID.String(),
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})
	grants := createGarden(map[string]any{
		"key": "grants", "name": "Grants", "address": "grants",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja"},
	})

	// Provision a backing form type.
	formTypeID := uuid.New()
	nameField := uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{
		SiteID: site, TypeID: formTypeID, Namespace: "forms", Key: "inquiry", Label: "Inquiry",
		Fields: []storage.FieldDefinition{
			{ID: nameField, Key: "visitor_name", Label: "Visitor name", Kind: "text", Required: true},
		},
	}))

	// Create forms in main, patents (en + ja), awards (child of patents), grants (en + ja), and all_gardens.
	submit := func(key, locale string, gardenID uuid.UUID, allGardens bool, visitor string) (int64, uuid.UUID) {
		t.Helper()
		v, err := store.SaveForm(ctx, site, 0, storage.FormDefinition{
			Key: key, Title: "Form " + key, Locale: locale, TypeID: formTypeID,
			Enabled: true, FieldIDs: []uuid.UUID{nameField},
			GardenID: gardenID, AllGardens: allGardens,
		})
		must(err)
		subID := uuid.New()
		_, err = store.SubmitForm(ctx, site, key, v, subID, map[uuid.UUID]string{nameField: visitor})
		must(err)
		return v, subID
	}

	_, mainSub := submit("main-contact", "en", mainHost, false, "Alice Main-Secret")
	_, patEnSub := submit("patents-en", "en", patents.GardenID, false, "Bob Patents-EN")
	_, patJaSub := submit("patents-ja", "ja", patents.GardenID, false, "Kenji Patents-JA")
	_, awdEnSub := submit("awards-en", "en", awards.GardenID, false, "Clara Awards-Child")
	_, grtEnSub := submit("grants-en", "en", grants.GardenID, false, "David Grants-Secret")
	_, grtJaSub := submit("grants-ja", "ja", grants.GardenID, false, "Yuki Grants-JA-Secret")
	siteFormVer, allSub := submit("site-feedback", "en", mainHost, true, "Eve AllGardens-Secret")

	// Helper to create a user with explicit grants via Desk users endpoint.
	makeUser := func(username string, grants []storage.Grant) (uuid.UUID, string) {
		t.Helper()
		pwd := "pass-" + username + "-12345"
		rec := desk(http.MethodPost, "/api/v1/users", adminSess.Token, "", map[string]any{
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

	patentsAdminID, patentsAdminTok := makeUser("patents-admin", []storage.Grant{{
		Role: "garden_admin", Gardens: []uuid.UUID{patents.GardenID}, AllLocales: true, AllTypes: true,
	}})
	_, awardsAdminTok := makeUser("awards-admin", []storage.Grant{{
		Role: "garden_admin", Gardens: []uuid.UUID{awards.GardenID}, AllLocales: true, AllTypes: true,
	}})
	_, patentsJaTok := makeUser("patents-ja-admin", []storage.Grant{{
		Role: "garden_admin", Gardens: []uuid.UUID{patents.GardenID}, Locales: []string{"ja"}, AllTypes: true,
	}})

	listKeys := func(tok string) []string {
		t.Helper()
		rec := desk(http.MethodGet, "/api/v1/form-submissions", tok, "", nil, 200)
		var page struct {
			Items []struct {
				FormKey string `json:"form_key"`
			} `json:"items"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &page))
		keys := make([]string, 0, len(page.Items))
		for _, it := range page.Items {
			keys = append(keys, it.FormKey)
		}
		slices.Sort(keys)
		return keys
	}

	// 1. Site-wide admin sees all 7 submissions including all_gardens.
	wantAll := []string{"awards-en", "grants-en", "grants-ja", "main-contact", "patents-en", "patents-ja", "site-feedback"}
	if got := listKeys(adminSess.Token); !slices.Equal(got, wantAll) {
		t.Fatalf("site admin listFormSubmissions = %v, want %v", got, wantAll)
	}

	// 2. Patents garden admin sees ONLY patents (en, ja) and child awards (en).
	wantPatents := []string{"awards-en", "patents-en", "patents-ja"}
	if got := listKeys(patentsAdminTok); !slices.Equal(got, wantPatents) {
		t.Fatalf("patents admin listFormSubmissions = %v, want %v", got, wantPatents)
	}

	// 3. Awards child garden admin sees ONLY awards-en.
	wantAwards := []string{"awards-en"}
	if got := listKeys(awardsAdminTok); !slices.Equal(got, wantAwards) {
		t.Fatalf("awards child admin listFormSubmissions = %v, want %v", got, wantAwards)
	}

	// 4. Patents JA-limited admin sees ONLY patents-ja.
	wantPatentsJa := []string{"patents-ja"}
	if got := listKeys(patentsJaTok); !slices.Equal(got, wantPatentsJa) {
		t.Fatalf("patents ja admin listFormSubmissions = %v, want %v", got, wantPatentsJa)
	}

	// 5. Direct GET detail: patents admin allowed on own + child, 404 on main/grants/all_gardens.
	desk(http.MethodGet, "/api/v1/form-submissions/patents-en/"+patEnSub.String(), patentsAdminTok, "", nil, 200)
	desk(http.MethodGet, "/api/v1/form-submissions/awards-en/"+awdEnSub.String(), patentsAdminTok, "", nil, 200)
	desk(http.MethodGet, "/api/v1/form-submissions/main-contact/"+mainSub.String(), patentsAdminTok, "", nil, 404)
	desk(http.MethodGet, "/api/v1/form-submissions/grants-en/"+grtEnSub.String(), patentsAdminTok, "", nil, 404)
	desk(http.MethodGet, "/api/v1/form-submissions/site-feedback/"+allSub.String(), patentsAdminTok, "", nil, 404)
	// Child admin cannot read parent garden submission.
	desk(http.MethodGet, "/api/v1/form-submissions/patents-en/"+patEnSub.String(), awardsAdminTok, "", nil, 404)
	// Language-limited patents admin cannot read en submission in patents or ja submission in grants.
	desk(http.MethodGet, "/api/v1/form-submissions/patents-en/"+patEnSub.String(), patentsJaTok, "", nil, 404)
	desk(http.MethodGet, "/api/v1/form-submissions/grants-ja/"+grtJaSub.String(), patentsJaTok, "", nil, 404)
	desk(http.MethodGet, "/api/v1/form-submissions/patents-ja/"+patJaSub.String(), patentsJaTok, "", nil, 200)

	// 6. CSV export: patents admin gets ONLY own + child rows, never foreign or all_gardens personal data.
	csvRec := desk(http.MethodGet, "/api/v1/form-submissions.csv", patentsAdminTok, "", nil, 200)
	csvBody := csvRec.Body.String()
	for _, mustContain := range []string{"Bob Patents-EN", "Kenji Patents-JA", "Clara Awards-Child"} {
		if !strings.Contains(csvBody, mustContain) {
			t.Fatalf("patents CSV export missing %q:\n%s", mustContain, csvBody)
		}
	}
	for _, mustNotContain := range []string{"Alice Main-Secret", "David Grants-Secret", "Yuki Grants-JA-Secret", "Eve AllGardens-Secret"} {
		if strings.Contains(csvBody, mustNotContain) {
			t.Fatalf("patents CSV export leaked foreign personal data %q:\n%s", mustNotContain, csvBody)
		}
	}

	// 7. Promotion to draft: patents admin can promote own + child, refused (404) on grants & all_gardens.
	desk(http.MethodPost, "/api/v1/form-submissions/grants-en/"+grtEnSub.String()+"/draft", patentsAdminTok, "", map[string]any{"title": "Leak", "slug": "leak-grants"}, 404)
	desk(http.MethodPost, "/api/v1/form-submissions/site-feedback/"+allSub.String()+"/draft", patentsAdminTok, "", map[string]any{"title": "Leak", "slug": "leak-all"}, 404)
	desk(http.MethodPost, "/api/v1/form-submissions/patents-en/"+patEnSub.String()+"/draft", patentsAdminTok, "", map[string]any{"title": "Patents Draft", "slug": "patents-draft"}, 201)
	desk(http.MethodPost, "/api/v1/form-submissions/awards-en/"+awdEnSub.String()+"/draft", patentsAdminTok, "", map[string]any{"title": "Awards Draft", "slug": "awards-draft"}, 201)

	// 8. Form listing with foreign garden filter returns 404 (not found).
	desk(http.MethodGet, "/api/v1/forms?garden=grants", patentsAdminTok, "", nil, 404)
	desk(http.MethodGet, "/api/v1/forms?garden_id="+grants.GardenID.String(), patentsAdminTok, "", nil, 404)
	desk(http.MethodGet, "/api/v1/forms?garden=patents", patentsAdminTok, "", nil, 200)
	desk(http.MethodGet, "/api/v1/forms?garden_id="+patents.GardenID.String(), patentsAdminTok, "", nil, 200)
	desk(http.MethodGet, "/api/v1/forms?garden_id="+awards.GardenID.String(), patentsAdminTok, "", nil, 200)
	// Garden admin cannot mutate an all_gardens=TRUE form.
	desk(http.MethodPost, "/api/v1/forms/site-feedback/disable", patentsAdminTok, "", map[string]any{"expected_version": siteFormVer}, 403)
	desk(http.MethodPut, "/api/v1/forms/patents-en", patentsAdminTok, "", map[string]any{
		"expected_version": 1, "title": "Escalated", "locale": "en",
		"type_id": formTypeID.String(), "field_ids": []string{nameField.String()},
		"enabled": true, "garden_id": patents.GardenID.String(), "all_gardens": true,
	}, 403)

	// 9. Personal Key and MCP for patentsAdmin enforce identical garden isolation.
	patentsDigest, err := sessionDigest(patentsAdminTok)
	must(err)
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	issuedKey, err := store.CreatePersonalKey(ctx, storage.EditorialAuthority{
		Kind: storage.EditorialSession, SiteID: site, ActorID: patentsAdminID,
		SessionDigest: patentsDigest, ExpectedEpoch: epoch,
	}, "Bug37 key", storage.PersonalKeyPolicy{
		Capabilities: []string{"content", "forms"},
		ExpiresAt:    time.Now().Add(time.Hour),
	})
	must(err)

	keyReq := func(method, path string, payload any, want int) *httptest.ResponseRecorder {
		t.Helper()
		var body []byte
		if payload != nil {
			body, err = json.Marshal(payload)
			must(err)
		}
		req := httptest.NewRequest(method, deskOrigin.String()+path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+issuedKey.Credential)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("key %s %s = HTTP %d, want %d; body=%s", method, path, rec.Code, want, rec.Body.String())
		}
		return rec
	}

	keyListRec := keyReq(http.MethodGet, "/api/v1/form-submissions", nil, 200)
	var keyPage struct {
		Items []struct {
			FormKey string `json:"form_key"`
		} `json:"items"`
	}
	must(json.Unmarshal(keyListRec.Body.Bytes(), &keyPage))
	keyGot := make([]string, 0, len(keyPage.Items))
	for _, it := range keyPage.Items {
		keyGot = append(keyGot, it.FormKey)
	}
	slices.Sort(keyGot)
	if !slices.Equal(keyGot, wantPatents) {
		t.Fatalf("personal key listFormSubmissions = %v, want %v", keyGot, wantPatents)
	}
	keyReq(http.MethodGet, "/api/v1/form-submissions/grants-en/"+grtEnSub.String(), nil, 404)
	keyReq(http.MethodGet, "/api/v1/form-submissions/site-feedback/"+allSub.String(), nil, 404)
	keyReq(http.MethodGet, "/api/v1/form-submissions/awards-en/"+awdEnSub.String(), nil, 200)
	keyReq(http.MethodPost, "/api/v1/form-submissions/grants-en/"+grtEnSub.String()+"/draft", map[string]any{"title": "Leak", "slug": "key-leak"}, 404)

	// MCP over personal key.
	protocol, err := oauthserver.New(oauthserver.Config{
		Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp",
		Scopes: append(storage.AgentScopeNames(), "article:full-read"), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "client", Name: "Bug37 client", RedirectURIs: []string{"https://client.example/cb"}}},
	})
	must(err)
	mcpCfg, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(store, site, protocol, mcpCfg.Generation, "https://desk.example", mainHost)
	must(err)

	mcpCall := func(name string, args map[string]any, wantErr bool) string {
		t.Helper()
		body, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		must(err)
		req := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+issuedKey.Credential)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		rec := httptest.NewRecorder()
		remote.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("MCP %s HTTP %d: %s", name, rec.Code, rec.Body.String())
		}
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
			Error json.RawMessage `json:"error"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &out))
		if len(out.Error) != 0 {
			t.Fatalf("MCP %s protocol error: %s", name, out.Error)
		}
		text := ""
		if len(out.Result.Content) > 0 {
			text = out.Result.Content[0].Text
		}
		if out.Result.IsError != wantErr {
			t.Fatalf("MCP %s(%v) isError=%t, want %t; text=%s", name, args, out.Result.IsError, wantErr, text)
		}
		return text
	}

	initBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "bug37", "version": "1"}},
	})
	initReq := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(initBody))
	initReq.Header.Set("Authorization", "Bearer "+issuedKey.Credential)
	initReq.Header.Set("Content-Type", "application/json")
	initReq.Header.Set("Accept", "application/json, text/event-stream")
	initReq.Header.Set("MCP-Protocol-Version", "2025-11-25")
	initRec := httptest.NewRecorder()
	remote.Handler().ServeHTTP(initRec, initReq)
	if initRec.Code != http.StatusOK {
		t.Fatalf("MCP initialize = HTTP %d: %s", initRec.Code, initRec.Body.String())
	}

	mcpListText := mcpCall("listFormSubmissions", map[string]any{}, false)
	var mcpPage struct {
		Items []struct {
			FormKey string `json:"form_key"`
		} `json:"items"`
	}
	must(json.Unmarshal([]byte(mcpListText), &mcpPage))
	mcpGot := make([]string, 0, len(mcpPage.Items))
	for _, it := range mcpPage.Items {
		mcpGot = append(mcpGot, it.FormKey)
	}
	slices.Sort(mcpGot)
	if !slices.Equal(mcpGot, wantPatents) {
		t.Fatalf("MCP listFormSubmissions = %v, want %v", mcpGot, wantPatents)
	}
	mcpCall("getFormSubmission", map[string]any{"form_key": "patents-en", "submission_id": patEnSub.String()}, false)
	mcpCall("getFormSubmission", map[string]any{"form_key": "grants-en", "submission_id": grtEnSub.String()}, true)
	mcpCall("getFormSubmission", map[string]any{"form_key": "site-feedback", "submission_id": allSub.String()}, true)
	mcpCall("createDraftFromFormSubmission", map[string]any{"form_key": "grants-en", "submission_id": grtEnSub.String(), "title": "Leak", "slug": "mcp-leak"}, true)

	// 10. Direct storage ListFormReceipts / ReviewFormSubmission / PromoteFormSubmission.
	directList, err := store.ListFormReceipts(ctx, site, patentsAdminID, nil, 50)
	must(err)
	directGot := make([]string, 0, len(directList))
	for _, it := range directList {
		directGot = append(directGot, it.FormKey)
	}
	slices.Sort(directGot)
	if !slices.Equal(directGot, wantPatents) {
		t.Fatalf("store.ListFormReceipts = %v, want %v", directGot, wantPatents)
	}
	if _, err := store.ReviewFormSubmission(ctx, site, patentsAdminID, "grants-en", grtEnSub); err != storage.ErrNotFound {
		t.Fatalf("store.ReviewFormSubmission foreign = %v, want ErrNotFound", err)
	}
	if _, err := store.ReviewFormSubmission(ctx, site, patentsAdminID, "site-feedback", allSub); err != storage.ErrNotFound {
		t.Fatalf("store.ReviewFormSubmission all_gardens = %v, want ErrNotFound", err)
	}
}
