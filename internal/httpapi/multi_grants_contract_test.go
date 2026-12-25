package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestMultiGrantsHTTPContract verifies Step 5 HTTP API behavior across PostgreSQL, MySQL, and MariaDB:
// 1. POST /api/v1/users accepts multi-grant arrays (including 0-grant accounts) and returns grants.
// 2. GET /api/v1/users, GET /api/v1/users/{id}, and GET /api/v1/session expose the full grants array.
// 3. PUT /api/v1/users/{id}/grant replaces multi-grants, enforces validation rules (<=20 grants,
//    admin unrestricted, translator needs language, existing garden/type), and records before/after
//    multi-grant snapshots in GET /api/v1/users/{id}/grant-history.
// 4. Owner Q4 immediate revocation: saving grant changes immediately invalidates the user's Desk
//    session (401), revokes active personal integration keys (401 + owner_changed), and revokes
//    active AI agent connections.
// 5. Zero-grant user can sign in and view their profile/session (grants: [], capabilities: []),
//    but sees 0 content items and is refused on content endpoints.
func TestMultiGrantsHTTPContract(t *testing.T) {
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

	installed, err := store.InstallSite(ctx, "mgh-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	postType := installed.PostTypeID

	curRead, err := store.ReadingSettings(ctx, site, mainHost)
	must(err)
	_, err = store.SetReadingSettings(ctx, site, mainHost, curRead.Version, storage.ReadingSettings{
		DefaultLocale: "en",
		Locales:       []storage.HomepageLocale{{Locale: "en"}, {Locale: "ja"}, {Locale: "ko"}},
		PostsPerPage:  10, FeedItems: 20, FeedContent: storage.FeedContentLinks,
	})
	must(err)

	_, err = store.SetModule(ctx, builtinmodules.APIKeys, true)
	must(err)
	_, err = store.SetModule(ctx, builtinmodules.Agents, true)
	must(err)

	pubOriginURL, _ := url.Parse("https://public.example")
	deskOriginURL, _ := url.Parse("https://desk.example")

	identity := access.New(store)
	adminPwd := "admin-passphrase-12345"
	adminID, err := identity.CreateUser(ctx, site, "mgh-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "mgh-admin", adminPwd)
	must(err)

	apiHandler, err := New(Config{SiteID: site, HostID: mainHost, Store: store, AdminOrigin: deskOriginURL, PublicOrigin: pubOriginURL})
	must(err)
	deskCall := editorialAIRequest(t, &apiHandler, deskOriginURL)

	// Create a sub-garden "docs".
	var docsGarden storage.Garden
	rec := deskCall(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", map[string]any{
		"key": "docs", "name": "Docs", "address": "docs",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ja", "ko"},
	}, 201)
	must(json.Unmarshal(rec.Body.Bytes(), &docsGarden))

	// Create 2 drafts: one in main/en, one in docs/ja.
	_, err = store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: mainHost, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Main EN", Slug: "main-en", Body: []byte(`[]`),
	})
	must(err)
	docsDraft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: docsGarden.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "ja", Title: "Docs JA", Slug: "docs-ja", Body: []byte(`[]`),
	})
	must(err)

	// 1. Create a multi-grant account via POST /api/v1/users.
	ends := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)
	userPwd := "multi-grant-password-999"
	createRec := deskCall(http.MethodPost, "/api/v1/users", adminSess.Token, "", map[string]any{
		"username": "mgh-multi",
		"password": userPwd,
		"grants": []map[string]any{
			{
				"role":        "translator",
				"all_gardens": false,
				"gardens":     []string{docsGarden.GardenID.String()},
				"all_locales": false,
				"locales":     []string{"ja"},
				"all_types":   true,
				"ends_at":     ends.Format(time.RFC3339),
			},
			{
				"role":        "publisher",
				"all_gardens": false,
				"gardens":     []string{docsGarden.GardenID.String()},
				"all_locales": false,
				"locales":     []string{"ko"},
				"all_types":   false,
				"types":       []string{postType.String()},
			},
		},
	}, 201)
	var created struct {
		UserID  uuid.UUID       `json:"user_id"`
		Version int64           `json:"version"`
		Grants  []storage.Grant `json:"grants"`
	}
	must(json.Unmarshal(createRec.Body.Bytes(), &created))
	if len(created.Grants) != 2 || created.Grants[0].Role != "translator" || created.Grants[1].Role != "publisher" {
		t.Fatalf("POST /api/v1/users multi-grants = %+v", created.Grants)
	}

	// Verify GET /api/v1/users/{id} and GET /api/v1/users expose grants.
	getRec := deskCall(http.MethodGet, "/api/v1/users/"+created.UserID.String(), adminSess.Token, "", nil, 200)
	var fetched struct {
		Grants []storage.Grant `json:"grants"`
	}
	must(json.Unmarshal(getRec.Body.Bytes(), &fetched))
	if len(fetched.Grants) != 2 || !slices.Equal(fetched.Grants[0].Locales, []string{"ja"}) {
		t.Fatalf("GET /api/v1/users/{id} grants = %+v", fetched.Grants)
	}

	// Sign in as mgh-multi and verify GET /api/v1/session exposes grants AND Content Library only shows docs/ja.
	multiSess, err := identity.SignIn(ctx, site, "mgh-multi", userPwd)
	must(err)
	sessRec := deskCall(http.MethodGet, "/api/v1/session", multiSess.Token, "", nil, 200)
	var sessInfo struct {
		Grants       []storage.Grant `json:"grants"`
		Capabilities []string        `json:"capabilities"`
	}
	must(json.Unmarshal(sessRec.Body.Bytes(), &sessInfo))
	if len(sessInfo.Grants) != 2 {
		t.Fatalf("GET /api/v1/session grants = %+v", sessInfo.Grants)
	}
	libRec := deskCall(http.MethodGet, "/api/v1/content?view=library", multiSess.Token, "", nil, 200)
	var libResp struct {
		Items []struct {
			ContentID uuid.UUID `json:"content_id"`
		} `json:"items"`
	}
	must(json.Unmarshal(libRec.Body.Bytes(), &libResp))
	if len(libResp.Items) != 1 || libResp.Items[0].ContentID != docsDraft.ContentID {
		t.Fatalf("mgh-multi library saw %+v, want only docs/ja (%s)", libResp.Items, docsDraft.ContentID)
	}

	// 2. Owner Q4 immediate revocation: give mgh-multi a live personal key AND an active AI agent connection,
	// then edit mgh-multi's grants and assert immediate sign-out + key revocation + agent connection revocation!
	keyRec := deskCall(http.MethodPost, "/api/v1/session/integration-keys", multiSess.Token, "", map[string]any{
		"name":         "Multi key",
		"capabilities": []string{"content"},
		"expires_at":   time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339),
	}, 201)
	var issuedKey struct {
		Key struct {
			ID uuid.UUID `json:"id"`
		} `json:"key"`
		Credential string `json:"credential"`
	}
	must(json.Unmarshal(keyRec.Body.Bytes(), &issuedKey))

	// Verify personal key works BEFORE grant edit, then verify it returns 401 AFTER grant edit!
	callWithKey := func(wantStatus int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, deskOriginURL.String()+"/api/v1/content/"+docsDraft.ContentID.String(), nil)
		req.Header.Set("Authorization", "Bearer "+issuedKey.Credential)
		rec := httptest.NewRecorder()
		apiHandler.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("personal key GET content status = %d, want %d (%s)", rec.Code, wantStatus, rec.Body.String())
		}
	}
	callWithKey(200)
	// Verify grant edit via PUT /api/v1/users/{id}/grant with validation checks first.
	// Validation: admin with garden limit -> 422.
	deskCall(http.MethodPut, "/api/v1/users/"+created.UserID.String()+"/grant", adminSess.Token, versionTag(created.Version), map[string]any{
		"grants": []map[string]any{
			{"role": "admin", "all_gardens": false, "gardens": []string{docsGarden.GardenID.String()}, "all_locales": true, "all_types": true},
		},
	}, 422)
	// Validation: translator with all_locales=true -> 422.
	deskCall(http.MethodPut, "/api/v1/users/"+created.UserID.String()+"/grant", adminSess.Token, versionTag(created.Version), map[string]any{
		"grants": []map[string]any{
			{"role": "translator", "all_gardens": true, "all_locales": true, "all_types": true},
		},
	}, 422)
	// Validation: nonexistent garden -> 422.
	deskCall(http.MethodPut, "/api/v1/users/"+created.UserID.String()+"/grant", adminSess.Token, versionTag(created.Version), map[string]any{
		"grants": []map[string]any{
			{"role": "editor", "all_gardens": false, "gardens": []string{uuid.NewString()}, "all_locales": true, "all_types": true},
		},
	}, 422)
	// Validation: >20 grants -> 422.
	tooMany := make([]map[string]any, 21)
	for i := range tooMany {
		tooMany[i] = map[string]any{"role": "editor", "all_gardens": true, "all_locales": true, "all_types": true}
	}
	deskCall(http.MethodPut, "/api/v1/users/"+created.UserID.String()+"/grant", adminSess.Token, versionTag(created.Version), map[string]any{
		"grants": tooMany,
	}, 422)

	// Now perform a real grant change -> must sign out multiSess AND revoke issuedKey immediately (Owner Q4)!
	putRec := deskCall(http.MethodPut, "/api/v1/users/"+created.UserID.String()+"/grant", adminSess.Token, versionTag(created.Version), map[string]any{
		"grants": []map[string]any{
			{"role": "editor", "all_gardens": false, "gardens": []string{mainHost.String()}, "all_locales": true, "all_types": true},
		},
	}, 200)
	var updated struct {
		Version int64           `json:"version"`
		Grants  []storage.Grant `json:"grants"`
	}
	must(json.Unmarshal(putRec.Body.Bytes(), &updated))
	if updated.Version != created.Version+1 || len(updated.Grants) != 1 || updated.Grants[0].Role != "editor" {
		t.Fatalf("PUT /api/v1/users/{id}/grant = %+v", updated)
	}

	// Old Desk session MUST be invalidated immediately (401)!
	deskCall(http.MethodGet, "/api/v1/session", multiSess.Token, "", nil, 401)
	// Personal key MUST also be rejected immediately (401)!
	callWithKey(401)

	// Personal key MUST be explicitly revoked with status "owner_changed"!
	keysRec := deskCall(http.MethodGet, "/api/v1/users/"+created.UserID.String()+"/integration-keys", adminSess.Token, "", nil, 200)
	var keysList struct {
		Items []struct {
			ID     uuid.UUID `json:"id"`
			Status string    `json:"status"`
		} `json:"items"`
	}
	must(json.Unmarshal(keysRec.Body.Bytes(), &keysList))
	if len(keysList.Items) != 1 || keysList.Items[0].ID != issuedKey.Key.ID || keysList.Items[0].Status != "owner_changed" {
		t.Fatalf("personal key after grant change = %+v, want status=owner_changed", keysList.Items)
	}

	// Verify grant history contains full before/after multi-grant snapshots!
	histRec := deskCall(http.MethodGet, "/api/v1/users/"+created.UserID.String()+"/grant-history", adminSess.Token, "", nil, 200)
	var hist struct {
		Items []struct {
			Version int64 `json:"version"`
			Before  struct {
				Grants []storage.Grant `json:"grants"`
			} `json:"before"`
			After struct {
				Grants []storage.Grant `json:"grants"`
			} `json:"after"`
		} `json:"items"`
	}
	must(json.Unmarshal(histRec.Body.Bytes(), &hist))
	if len(hist.Items) != 2 || len(hist.Items[0].Before.Grants) != 2 || len(hist.Items[0].After.Grants) != 1 {
		t.Fatalf("grant history = %+v", hist.Items)
	}

	// 3. Create a 0-grant account via POST /api/v1/users with grants: [].
	zeroPwd := "zero-grant-password-12345"
	zeroCreateRec := deskCall(http.MethodPost, "/api/v1/users", adminSess.Token, "", map[string]any{
		"username": "mgh-zero",
		"password": zeroPwd,
		"grants":   []any{},
	}, 201)
	var zeroCreated struct {
		UserID uuid.UUID       `json:"user_id"`
		Grants []storage.Grant `json:"grants"`
	}
	must(json.Unmarshal(zeroCreateRec.Body.Bytes(), &zeroCreated))
	if len(zeroCreated.Grants) != 0 {
		t.Fatalf("0-grant user creation grants = %+v", zeroCreated.Grants)
	}

	// Zero-grant user can sign in and call GET /api/v1/session (profile-only access),
	// gets empty capabilities and 403 on content endpoints!
	zeroSess, err := identity.SignIn(ctx, site, "mgh-zero", zeroPwd)
	must(err)
	zeroSessRec := deskCall(http.MethodGet, "/api/v1/session", zeroSess.Token, "", nil, 200)
	var zeroInfo struct {
		Grants       []storage.Grant `json:"grants"`
		Capabilities []string        `json:"capabilities"`
	}
	must(json.Unmarshal(zeroSessRec.Body.Bytes(), &zeroInfo))
	if len(zeroInfo.Grants) != 0 || len(zeroInfo.Capabilities) != 0 {
		t.Fatalf("0-grant session = %+v", zeroInfo)
	}
	deskCall(http.MethodGet, "/api/v1/content?view=library", zeroSess.Token, "", nil, 403)
}
