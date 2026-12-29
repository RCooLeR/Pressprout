package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"image/color"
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
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/imagegen"
	"github.com/RCooLeR/Pressprout/internal/remotemcp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestGardensMediaScopeContract verifies Bug 41 across Desk API, personal keys,
// Remote MCP, and public media delivery:
//   - Accounts limited to specific languages or content types may browse, preview,
//     choose, upload into their garden, write media texts in their own languages,
//     and change/replace/delete their own uploads while unused outside their limits.
//   - They are refused (403) from writing texts in other languages, mutating
//     descriptions/editorial/replacements/deletions of foreign pictures (or own
//     uploads referenced outside their limits), and from managing rights,
//     public renditions, garden sharing, or garden moves.
//   - Any account without CapPublish on a live page showing a picture is refused
//     from withdrawing its public featured/inline rendition, and the live page
//     keeps serving its picture (HTTP 200) after every refusal.
func TestGardensMediaScopeContract(t *testing.T) {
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
		With(builtinmodules.APIKeys, true).
		With(builtinmodules.Agents, true)
	installed, err := store.InstallSite(ctx, "bug41-owner", "fixture-verifier", mods)
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	postType := installed.PostTypeID
	pageType := installed.PageTypeID

	pubOrigin, _ := url.Parse("https://public.example")
	deskOrigin, _ := url.Parse("https://desk.example")
	privDir := t.TempDir()

	identity := access.New(store)
	adminPwd := "admin-pass-bug41-12345"
	adminID, err := identity.CreateUser(ctx, site, "bug41-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug41-admin", adminPwd)
	must(err)
	adminDigest, err := sessionDigest(adminSess.Token)
	must(err)

	api, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOrigin, PublicOrigin: pubOrigin,
		PrivateFilesDir: privDir,
	})
	must(err)
	desk := editorialAIRequest(t, &api, deskOrigin)

	// Roles: editor+agents (no publish) and publisher+media+agents (has publish).
	desk(http.MethodPost, "/api/v1/users/roles", adminSess.Token, "", map[string]any{
		"id":           "custom:media-editor",
		"label":        "Media Editor",
		"capabilities": []string{"content", "seo", "media", "agents"},
	}, 201)
	desk(http.MethodPost, "/api/v1/users/roles", adminSess.Token, "", map[string]any{
		"id":           "custom:garden-pub-media",
		"label":        "Garden Publisher Media",
		"capabilities": []string{"content", "seo", "publish", "media", "agents"},
	}, 201)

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
		"default_locale": "en", "locales": []string{"en", "ko"},
	})
	grants := createGarden(map[string]any{
		"key": "grants", "name": "Grants", "address": "grants",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ko"},
	})

	makeUser := func(username string, grants []storage.Grant) (uuid.UUID, string) {
		t.Helper()
		pwd := "pass-" + username + "-bug41-12345"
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

	_, koTok := makeUser("patents-ko", []storage.Grant{{
		Role: "custom:media-editor", Gardens: []uuid.UUID{patents.GardenID},
		AllLocales: false, Locales: []string{"ko"}, AllTypes: true,
	}})
	postOnlyID, postOnlyTok := makeUser("patents-post-only", []storage.Grant{{
		Role: "custom:media-editor", Gardens: []uuid.UUID{patents.GardenID},
		AllLocales: true, AllTypes: false, Types: []uuid.UUID{postType},
	}})
	_, koPostTok := makeUser("patents-ko-post", []storage.Grant{{
		Role: "custom:media-editor", Gardens: []uuid.UUID{patents.GardenID},
		AllLocales: false, Locales: []string{"ko"}, AllTypes: false, Types: []uuid.UUID{postType},
	}})
	fullEdID, fullEdTok := makeUser("patents-full-editor", []storage.Grant{{
		Role: "custom:media-editor", Gardens: []uuid.UUID{patents.GardenID},
		AllLocales: true, AllTypes: true,
	}})
	_, fullPubTok := makeUser("patents-full-pub", []storage.Grant{{
		Role: "custom:garden-pub-media", Gardens: []uuid.UUID{patents.GardenID},
		AllLocales: true, AllTypes: true,
	}})

	upload := func(targetURL, token string, col color.RGBA, want int) storage.PrivateFileVersion {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, deskOrigin.String()+targetURL, bytes.NewReader(tinyTestPNG(t, col)))
		req.Header.Set("Origin", deskOrigin.String())
		req.Header.Set("Content-Type", "application/octet-stream")
		req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("POST %s status = %d, want %d; body=%s", targetURL, rec.Code, want, rec.Body.String())
		}
		var v storage.PrivateFileVersion
		if want == http.StatusCreated {
			must(json.Unmarshal(rec.Body.Bytes(), &v))
		}
		return v
	}

	// Admin uploads two images in patents: one used on a live English page, one unused.
	liveEnImg := upload("/api/v1/media/files?name=en-cover.png&garden=patents", adminSess.Token, color.RGBA{20, 40, 60, 255}, 201)
	desk(http.MethodPut, "/api/v1/media/versions/"+liveEnImg.ID.String()+"/editorial", adminSess.Token, "", map[string]any{"editorial": true}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+liveEnImg.ID.String()+"/featured-rendition", adminSess.Token, "", map[string]any{"enabled": true}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+liveEnImg.ID.String()+"/inline-rendition", adminSess.Token, "", map[string]any{"enabled": true}, 200)

	foreignUnused := upload("/api/v1/media/files?name=foreign-unused.png&garden=patents", adminSess.Token, color.RGBA{30, 50, 70, 255}, 201)

	// Publish a live English page (pageType) in patents using liveEnImg as cover AND inline image.
	inlineBlock, err := json.Marshal(map[string]any{
		"format": "pressprout.blocks", "version": 1,
		"blocks": []map[string]any{{
			"id": uuid.NewString(), "type": "core.image", "version": 1,
			"attrs": map[string]any{"version_id": liveEnImg.ID.String(), "alt": "English photo", "caption": ""},
		}},
	})
	must(err)
	enPage, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: pageType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Live English Page", Slug: "live-english",
		Body: inlineBlock, FeaturedImageVersionID: &liveEnImg.ID, CanSelectPrivateMedia: true,
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: enPage.ContentID, ActorID: adminID, ExpectedVersion: enPage.Version},
		HostID:            patents.GardenID, Revision: enPage.Revision, Path: "/live-english", Visibility: "public",
	})
	must(err)

	featuredHandler := downloads.FeaturedHandler(site, mainHost, store, privDir)
	inlineHandler := downloads.InlineHandler(site, mainHost, store, privDir)
	assertLivePageImagesServe := func(label string) {
		t.Helper()
		fPath := content.FeaturedImagePath(enPage.ContentID, liveEnImg.ID, content.JPEGRendition)
		rec := httptest.NewRecorder()
		featuredHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fPath, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: live English cover %s returned HTTP %d, want 200", label, fPath, rec.Code)
		}
		iPath := content.InlineImagePath(enPage.ContentID, liveEnImg.ID, content.JPEGRendition)
		rec2 := httptest.NewRecorder()
		inlineHandler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, iPath, nil))
		if rec2.Code != http.StatusOK {
			t.Fatalf("%s: live English inline %s returned HTTP %d, want 200", label, iPath, rec2.Code)
		}
	}
	assertLivePageImagesServe("initial")

	// Own uploads by narrow accounts.
	koOwnUnused := upload("/api/v1/media/files?name=ko-own.png&garden=patents", koTok, color.RGBA{90, 10, 10, 255}, 201)
	koOwnUsedByEn := upload("/api/v1/media/files?name=ko-used-en.png&garden=patents", koTok, color.RGBA{95, 15, 15, 255}, 201)
	_, err = store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "EN Draft Using KO Upload", Slug: "en-uses-ko",
		Body: []byte(`[]`), FeaturedImageVersionID: &koOwnUsedByEn.ID, CanSelectPrivateMedia: true,
	})
	must(err)

	postOwnUnused := upload("/api/v1/media/files?name=post-own.png&garden=patents", postOnlyTok, color.RGBA{10, 90, 10, 255}, 201)
	postOwnUsedByPage := upload("/api/v1/media/files?name=post-used-page.png&garden=patents", postOnlyTok, color.RGBA{15, 95, 15, 255}, 201)
	_, err = store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: pageType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Page Draft Using Post-Only Upload", Slug: "page-uses-post",
		Body: []byte(`[]`), FeaturedImageVersionID: &postOwnUsedByPage.ID, CanSelectPrivateMedia: true,
	})
	must(err)

	// === 1. Language-limited (ko), type-limited (postType), and combined (ko+postType) accounts on FOREIGN pictures ===
	for _, actor := range []struct {
		name  string
		token string
		ownKo bool
		ownEn bool
	}{
		{"patents-ko", koTok, true, false},
		{"patents-post-only", postOnlyTok, true, true},
		{"patents-ko-post", koPostTok, true, false},
	} {
		// Browse and preview stay allowed in patents.
		desk(http.MethodGet, "/api/v1/media/files?garden=patents", actor.token, "", nil, 200)
		desk(http.MethodGet, "/api/v1/media/versions/"+liveEnImg.ID.String()+"/preview", actor.token, "", nil, 200)

		// Texts in own languages allowed; other languages refused.
		enWant := 403
		if actor.ownEn {
			enWant = 200
		}
		desk(http.MethodPut, "/api/v1/media/versions/"+foreignUnused.ID.String()+"/texts?locale=en", actor.token, `"0"`, map[string]any{"alt": "EN alt " + actor.name, "caption": ""}, enWant)
		if actor.ownEn {
			// Reset revision expectations cleanly by only testing foreignUnused en once, and liveEnImg ko per actor via distinct versions.
		}

		// Every non-text mutation on foreign liveEnImg and foreignUnused MUST be 403.
		for _, target := range []storage.PrivateFileVersion{liveEnImg, foreignUnused} {
			desk(http.MethodPut, "/api/v1/media/versions/"+target.ID.String()+"/description", actor.token, `"0"`, map[string]any{"description": "hijack"}, 403)
			desk(http.MethodPut, "/api/v1/media/versions/"+target.ID.String()+"/rights", actor.token, `"0"`, map[string]any{"credit": "hijack"}, 403)
			desk(http.MethodPut, "/api/v1/media/versions/"+target.ID.String()+"/editorial", actor.token, "", map[string]any{"editorial": false}, 403)
			desk(http.MethodPut, "/api/v1/media/versions/"+target.ID.String()+"/editorial", actor.token, "", map[string]any{"editorial": true}, 403)
			desk(http.MethodPut, "/api/v1/media/versions/"+target.ID.String()+"/featured-rendition", actor.token, "", map[string]any{"enabled": false}, 403)
			desk(http.MethodPut, "/api/v1/media/versions/"+target.ID.String()+"/featured-rendition", actor.token, "", map[string]any{"enabled": true}, 403)
			desk(http.MethodPut, "/api/v1/media/versions/"+target.ID.String()+"/inline-rendition", actor.token, "", map[string]any{"enabled": false}, 403)
			desk(http.MethodPut, "/api/v1/media/versions/"+target.ID.String()+"/inline-rendition", actor.token, "", map[string]any{"enabled": true}, 403)
			desk(http.MethodPut, "/api/v1/media/files/"+target.FileID.String()+"/sharing", actor.token, "", map[string]any{"all_gardens": true}, 403)
			desk(http.MethodPut, "/api/v1/media/files/"+target.FileID.String()+"/garden", actor.token, "", map[string]any{"garden_id": grants.GardenID.String()}, 403)
			upload("/api/v1/media/files/"+target.FileID.String()+"/versions?name=hijack.png", actor.token, color.RGBA{1, 1, 1, 255}, 403)
			desk(http.MethodDelete, "/api/v1/media/files/"+target.FileID.String(), actor.token, "", nil, 403)
		}
		assertLivePageImagesServe("after " + actor.name + " attempts")
	}

	// Korean-only writes Korean text on foreign liveEnImg (allowed) and is refused on English text.
	desk(http.MethodPut, "/api/v1/media/versions/"+liveEnImg.ID.String()+"/texts?locale=ko", koTok, `"0"`, map[string]any{"alt": "한국어 대체 텍스트", "caption": ""}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+liveEnImg.ID.String()+"/texts?locale=en", koTok, `"0"`, map[string]any{"alt": "English hijack", "caption": ""}, 403)
	assertLivePageImagesServe("after ko texts")

	// === 2. Own upload: allowed to edit description, toggle editorial, replace, delete when unused; refused on rights/public/sharing ===
	desk(http.MethodPut, "/api/v1/media/versions/"+koOwnUnused.ID.String()+"/texts?locale=ko", koTok, `"0"`, map[string]any{"alt": "내 사진", "caption": ""}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+koOwnUnused.ID.String()+"/texts?locale=en", koTok, `"0"`, map[string]any{"alt": "Forbidden EN", "caption": ""}, 403)
	desk(http.MethodPut, "/api/v1/media/versions/"+koOwnUnused.ID.String()+"/description", koTok, `"0"`, map[string]any{"description": "Own upload description"}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+koOwnUnused.ID.String()+"/editorial", koTok, "", map[string]any{"editorial": true}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+koOwnUnused.ID.String()+"/editorial", koTok, "", map[string]any{"editorial": false}, 200)
	// Rights and garden sharing require all languages & types of the garden.
	// Scoped uploaders may enable public renditions on their own unused uploads, but cannot withdraw them.
	desk(http.MethodPut, "/api/v1/media/versions/"+koOwnUnused.ID.String()+"/rights", koTok, `"0"`, map[string]any{"credit": "me"}, 403)
	desk(http.MethodPut, "/api/v1/media/versions/"+koOwnUnused.ID.String()+"/featured-rendition", koTok, "", map[string]any{"enabled": true}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+koOwnUnused.ID.String()+"/inline-rendition", koTok, "", map[string]any{"enabled": true}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+koOwnUnused.ID.String()+"/featured-rendition", koTok, "", map[string]any{"enabled": false}, 403)
	desk(http.MethodPut, "/api/v1/media/files/"+koOwnUnused.FileID.String()+"/sharing", koTok, "", map[string]any{"all_gardens": true}, 403)
	// Replace and delete own unused upload: allowed.
	upload("/api/v1/media/files/"+koOwnUnused.FileID.String()+"/versions?name=ko-own-v2.png", koTok, color.RGBA{91, 11, 11, 255}, 201)
	desk(http.MethodDelete, "/api/v1/media/files/"+koOwnUnused.FileID.String(), koTok, "", nil, 204)

	// Own upload used outside language limits (koOwnUsedByEn) or type limits (postOwnUsedByPage): mutations refused!
	for _, tc := range []struct {
		token string
		media storage.PrivateFileVersion
	}{
		{koTok, koOwnUsedByEn},
		{postOnlyTok, postOwnUsedByPage},
	} {
		desk(http.MethodPut, "/api/v1/media/versions/"+tc.media.ID.String()+"/description", tc.token, `"0"`, map[string]any{"description": "blocked"}, 403)
		desk(http.MethodPut, "/api/v1/media/versions/"+tc.media.ID.String()+"/editorial", tc.token, "", map[string]any{"editorial": true}, 403)
		upload("/api/v1/media/files/"+tc.media.FileID.String()+"/versions?name=blocked.png", tc.token, color.RGBA{2, 2, 2, 255}, 403)
		desk(http.MethodDelete, "/api/v1/media/files/"+tc.media.FileID.String(), tc.token, "", nil, 403)
	}

	// === 3. Live page protection: unrestricted garden Editor WITHOUT CapPublish cannot withdraw a live page's rendition ===
	// Unrestricted editor CAN approve/withdraw renditions on unused foreign pictures and manage rights/sharing.
	desk(http.MethodPut, "/api/v1/media/versions/"+foreignUnused.ID.String()+"/featured-rendition", fullEdTok, "", map[string]any{"enabled": true}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+foreignUnused.ID.String()+"/featured-rendition", fullEdTok, "", map[string]any{"enabled": false}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+foreignUnused.ID.String()+"/rights", fullEdTok, `"0"`, map[string]any{"credit": "Editor"}, 200)
	desk(http.MethodPut, "/api/v1/media/files/"+foreignUnused.FileID.String()+"/sharing", fullEdTok, "", map[string]any{"all_gardens": true}, 200)
	// But withdrawing cover or inline rendition shown on live English page is REFUSED without CapPublish!
	desk(http.MethodPut, "/api/v1/media/versions/"+liveEnImg.ID.String()+"/featured-rendition", fullEdTok, "", map[string]any{"enabled": false}, 403)
	desk(http.MethodPut, "/api/v1/media/versions/"+liveEnImg.ID.String()+"/inline-rendition", fullEdTok, "", map[string]any{"enabled": false}, 403)
	assertLivePageImagesServe("after unrestricted editor without publish")

	// Unrestricted garden Publisher WITH CapPublish CAN withdraw and re-approve live renditions.
	desk(http.MethodPut, "/api/v1/media/versions/"+liveEnImg.ID.String()+"/featured-rendition", fullPubTok, "", map[string]any{"enabled": false}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+liveEnImg.ID.String()+"/featured-rendition", fullPubTok, "", map[string]any{"enabled": true}, 200)
	assertLivePageImagesServe("after publisher re-approve")

	// === 4. Personal Key & Remote MCP enforcement for type-limited account and unrestricted editor ===
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	postOnlyDigest, err := sessionDigest(postOnlyTok)
	must(err)
	issuedKey, err := store.CreatePersonalKey(ctx, storage.EditorialAuthority{
		Kind: storage.EditorialSession, SiteID: site, ActorID: postOnlyID,
		SessionDigest: postOnlyDigest, ExpectedEpoch: epoch,
	}, "Post-Only Key", storage.PersonalKeyPolicy{
		Capabilities: []string{"content", "seo", "media"}, ExpiresAt: time.Now().Add(time.Hour),
	})
	must(err)

	keyReq := func(method, path, ifMatch string, body any, want int) {
		t.Helper()
		var reader *bytes.Reader
		if body != nil {
			b, err := json.Marshal(body)
			must(err)
			reader = bytes.NewReader(b)
		} else {
			reader = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, deskOrigin.String()+path, reader)
		req.Header.Set("Authorization", "Bearer "+issuedKey.Credential)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("Key %s %s = HTTP %d, want %d; body=%s", method, path, rec.Code, want, rec.Body.String())
		}
	}
	keyReq(http.MethodGet, "/api/v1/media/files?garden=patents", "", nil, 200)
	keyReq(http.MethodPut, "/api/v1/media/versions/"+postOwnUnused.ID.String()+"/description", `"0"`, map[string]any{"description": "Own via key"}, 200)
	keyReq(http.MethodPut, "/api/v1/media/versions/"+foreignUnused.ID.String()+"/description", `"0"`, map[string]any{"description": "Foreign via key"}, 403)
	keyReq(http.MethodPut, "/api/v1/media/versions/"+postOwnUnused.ID.String()+"/rights", `"0"`, map[string]any{"credit": "No rights"}, 403)

	// Setup Remote MCP OAuth server and connect agents for postOnly and fullEditor.
	protocol, err := oauthserver.New(oauthserver.Config{
		Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp",
		Scopes: append(storage.AgentScopeNames(), "article:full-read"), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "client", Name: "Bug41 client", RedirectURIs: []string{"https://client.example/cb"}}},
	})
	must(err)
	mcpCfg, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(store, site, protocol, mcpCfg.Generation, "https://desk.example", mainHost)
	must(err)
	remote.PrivateFilesDir = privDir
	must(enableAgents(ctx, store, storage.EditorialAuthority{
		Kind: storage.EditorialSession, SiteID: site, ActorID: adminID,
		SessionDigest: adminDigest, ExpectedEpoch: epoch,
	}))

	connectAgent := func(actorID uuid.UUID, tok string, scopes []string) string {
		t.Helper()
		d, err := sessionDigest(tok)
		must(err)
		browser := sha256.Sum256([]byte(uuid.NewString()))
		verifier := strings.Repeat("B", 43)
		challenge, err := oauthserver.PKCEChallenge(verifier)
		must(err)
		pending, err := store.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{
			SiteID: site, ID: uuid.New(), Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
			BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb",
			Resource: "https://desk.example/mcp", Challenge: challenge,
			RequestedScopes: strings.Join(scopes, " "),
		})
		must(err)
		code, codeDigest, err := oauthserver.NewSecret(nil)
		must(err)
		_, err = approveAgentScopes(ctx, store, storage.EditorialAuthority{
			Kind: storage.EditorialSession, SiteID: site, ActorID: adminID,
			SessionDigest: adminDigest, ExpectedEpoch: epoch,
		}, storage.AgentApproval{
			SiteID: site, PendingID: pending.ID, ActorID: actorID, SessionDigest: d,
			BrowserDigest: browser, Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
			CodeDigest: codeDigest, ClientName: "Bug41 Agent",
		}, scopes)
		must(err)
		form := url.Values{
			"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"},
			"redirect_uri": {"https://client.example/cb"}, "resource": {"https://desk.example/mcp"},
			"code_verifier": {verifier},
		}
		tokReq := httptest.NewRequest(http.MethodPost, "https://desk.example/oauth/token", strings.NewReader(form.Encode()))
		tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		tokRec := httptest.NewRecorder()
		remote.TokenHandler().ServeHTTP(tokRec, tokReq)
		if tokRec.Code != 200 {
			t.Fatalf("token exchange = HTTP %d: %s", tokRec.Code, tokRec.Body.String())
		}
		var out struct {
			AccessToken string `json:"access_token"`
		}
		must(json.Unmarshal(tokRec.Body.Bytes(), &out))
		initBody, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "initialize",
			"params": map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "bug41", "version": "1"}},
		})
		initReq := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(initBody))
		initReq.Header.Set("Authorization", "Bearer "+out.AccessToken)
		initReq.Header.Set("Content-Type", "application/json")
		initReq.Header.Set("Accept", "application/json, text/event-stream")
		initReq.Header.Set("MCP-Protocol-Version", "2025-11-25")
		initRec := httptest.NewRecorder()
		remote.Handler().ServeHTTP(initRec, initReq)
		if initRec.Code != 200 {
			t.Fatalf("MCP initialize = HTTP %d: %s", initRec.Code, initRec.Body.String())
		}
		return out.AccessToken
	}
	postOnlyBearer := connectAgent(postOnlyID, postOnlyTok, []string{"content", "seo", "media"})
	fullEdBearer := connectAgent(fullEdID, fullEdTok, []string{"content", "seo", "media"})

	mcpToolsList := func(bearer string) []string {
		t.Helper()
		reqBody, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{}})
		req := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(reqBody))
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		rec := httptest.NewRecorder()
		remote.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("MCP tools/list HTTP %d: %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Result struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			} `json:"result"`
		}
		must(json.Unmarshal(rec.Body.Bytes(), &out))
		names := make([]string, 0, len(out.Result.Tools))
		for _, tool := range out.Result.Tools {
			names = append(names, tool.Name)
		}
		return names
	}
	mcpCall := func(bearer, name string, args map[string]any, wantErr bool) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		req := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+bearer)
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
			if wantErr {
				return string(out.Error)
			}
			t.Fatalf("MCP %s protocol error: %s", name, out.Error)
		}
		text := ""
		if len(out.Result.Content) > 0 {
			text = out.Result.Content[0].Text
		}
		if out.Result.IsError != wantErr {
			t.Fatalf("MCP %s(%v) isError=%v want %v; text=%s", name, args, out.Result.IsError, wantErr, text)
		}
		return text
	}

	// Type-limited agent must NOT be offered saveMediaRights, set_featured_rendition, set_inline_rendition, or set_public_video.
	postOnlyTools := mcpToolsList(postOnlyBearer)
	for _, forbidden := range []string{"saveMediaRights", "set_featured_rendition", "set_inline_rendition", "set_public_video"} {
		if slices.Contains(postOnlyTools, forbidden) {
			t.Fatalf("type-limited agent unexpectedly offered %q", forbidden)
		}
	}
	// Type-limited agent uploads its own image, sets editorial=true on it, and sets description on it.
	upText := mcpCall(postOnlyBearer, "upload_media", map[string]any{
		"name": "agent-own.png", "data_base64": base64.StdEncoding.EncodeToString(tinyTestPNG(t, color.RGBA{44, 55, 66, 255})),
	}, false)
	var agentOwn struct {
		VersionID uuid.UUID `json:"version_id"`
	}
	must(json.Unmarshal([]byte(upText), &agentOwn))
	mcpCall(postOnlyBearer, "set_media_editorial", map[string]any{"version_id": agentOwn.VersionID.String(), "editorial": true}, false)
	mcpCall(postOnlyBearer, "setImageDescription", map[string]any{"version_id": agentOwn.VersionID.String(), "if_match": `"0"`, "description": "Agent own"}, false)
	// Type-limited agent is REFUSED from changing foreignUnused editorial or description.
	mcpCall(postOnlyBearer, "set_media_editorial", map[string]any{"version_id": foreignUnused.ID.String(), "editorial": true}, true)
	mcpCall(postOnlyBearer, "setImageDescription", map[string]any{"version_id": foreignUnused.ID.String(), "if_match": `"0"`, "description": "No"}, true)

	// Unrestricted editor agent without CapPublish is REFUSED from withdrawing liveEnImg's featured/inline renditions.
	mcpCall(fullEdBearer, "set_featured_rendition", map[string]any{"version_id": liveEnImg.ID.String(), "enabled": false}, true)
	mcpCall(fullEdBearer, "set_inline_rendition", map[string]any{"version_id": liveEnImg.ID.String(), "enabled": false}, true)
	assertLivePageImagesServe("after unrestricted editor MCP attempts")
}

// TestOneLanguageAgentMediaContract verifies Bug 42 (with Bug 41 limits):
//   - An account limited to one language (ko) receives "media" in eligible agent
//     scopes and can connect an OAuth agent and issue personal keys with "media".
//   - That agent uploads a picture into its sole garden, writes its alt text in
//     Korean, shares its own upload for editorial use, and attaches it to a
//     Korean draft — while remaining refused on foreign pictures, other languages,
//     media rights, and public renditions.
//   - A language-scoped personal key with "media" works over both HTTP and MCP
//     within the exact same limits.
func TestOneLanguageAgentMediaContract(t *testing.T) {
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
		With(builtinmodules.APIKeys, true).
		With(builtinmodules.Agents, true).
		With(builtinmodules.ImageGeneration, true)
	installed, err := store.InstallSite(ctx, "bug42-owner", "fixture-verifier", mods)
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	postType := installed.PostTypeID

	pubOrigin, _ := url.Parse("https://public.example")
	deskOrigin, _ := url.Parse("https://desk.example")
	privDir := t.TempDir()

	identity := access.New(store)
	adminPwd := "admin-pass-bug42-12345"
	adminID, err := identity.CreateUser(ctx, site, "bug42-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "bug42-admin", adminPwd)
	must(err)
	adminDigest, err := sessionDigest(adminSess.Token)
	must(err)

	api, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOrigin, PublicOrigin: pubOrigin,
		PrivateFilesDir: privDir,
	})
	must(err)
	desk := editorialAIRequest(t, &api, deskOrigin)

	desk(http.MethodPost, "/api/v1/users/roles", adminSess.Token, "", map[string]any{
		"id":           "custom:ko-agent-editor",
		"label":        "Korean Agent Editor",
		"capabilities": []string{"content", "seo", "media", "agents"},
	}, 201)

	rec := desk(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", map[string]any{
		"key": "patents", "name": "Patents", "address": "patents",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "ko"},
	}, 201)
	var patents storage.Garden
	must(json.Unmarshal(rec.Body.Bytes(), &patents))

	koPwd := "pass-ko-agent-bug42-12345"
	uRec := desk(http.MethodPost, "/api/v1/users", adminSess.Token, "", map[string]any{
		"username": "patents-ko-agent", "password": koPwd,
		"grants": []storage.Grant{{
			Role: "custom:ko-agent-editor", Gardens: []uuid.UUID{patents.GardenID},
			AllLocales: false, Locales: []string{"ko"}, AllTypes: true,
		}},
	}, 201)
	var u struct {
		UserID uuid.UUID `json:"user_id"`
	}
	must(json.Unmarshal(uRec.Body.Bytes(), &u))
	koID := u.UserID
	koSess, err := identity.SignIn(ctx, site, "patents-ko-agent", koPwd)
	must(err)
	koDigest, err := sessionDigest(koSess.Token)
	must(err)

	// Upload a foreign image in patents owned by admin and used on a live English post.
	reqUp := httptest.NewRequest(http.MethodPost, deskOrigin.String()+"/api/v1/media/files?name=en-live.png&garden=patents", bytes.NewReader(tinyTestPNG(t, color.RGBA{12, 34, 56, 255})))
	reqUp.Header.Set("Origin", deskOrigin.String())
	reqUp.Header.Set("Content-Type", "application/octet-stream")
	reqUp.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: adminSess.Token})
	recUp := httptest.NewRecorder()
	api.ServeHTTP(recUp, reqUp)
	if recUp.Code != http.StatusCreated {
		t.Fatalf("admin upload = %d: %s", recUp.Code, recUp.Body.String())
	}
	var foreignImg storage.PrivateFileVersion
	must(json.Unmarshal(recUp.Body.Bytes(), &foreignImg))
	desk(http.MethodPut, "/api/v1/media/versions/"+foreignImg.ID.String()+"/editorial", adminSess.Token, "", map[string]any{"editorial": true}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+foreignImg.ID.String()+"/featured-rendition", adminSess.Token, "", map[string]any{"enabled": true}, 200)

	enLive, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: patents.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Live EN", Slug: "live-en", Body: []byte(`[]`), FeaturedImageVersionID: &foreignImg.ID, CanSelectPrivateMedia: true,
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: enLive.ContentID, ActorID: adminID, ExpectedVersion: enLive.Version},
		HostID:            patents.GardenID, Revision: enLive.Revision, Path: "/live-en", Visibility: "public",
	})
	must(err)

	// Configure Remote MCP + Agents.
	protocol, err := oauthserver.New(oauthserver.Config{
		Issuer: "https://desk.example/oauth", Resource: "https://desk.example/mcp",
		Scopes: append(storage.AgentScopeNames(), "article:full-read"), RefreshTokens: true,
		Clients: []oauthserver.Client{{ID: "client", Name: "Bug42 client", RedirectURIs: []string{"https://client.example/cb"}}},
	})
	must(err)
	mcpCfg, err := store.ConfigureRemoteMCP(ctx, site, 0, true, protocol.Fingerprint())
	must(err)
	remote, err := remotemcp.New(store, site, protocol, mcpCfg.Generation, "https://desk.example", mainHost)
	must(err)
	remote.PrivateFilesDir = privDir
	remote.ImageGeneration = &imagegen.Service{} // only its presence matters for the list of tools
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	adminAuth := storage.EditorialAuthority{
		Kind: storage.EditorialSession, SiteID: site, ActorID: adminID,
		SessionDigest: adminDigest, ExpectedEpoch: epoch,
	}
	must(enableAgents(ctx, store, adminAuth))

	// === 1. Connect OAuth agent for one-language (ko) account requesting "content seo media" ===
	browser := sha256.Sum256([]byte(uuid.NewString()))
	verifier := strings.Repeat("C", 43)
	challenge, err := oauthserver.PKCEChallenge(verifier)
	must(err)
	scopes := []string{"content", "seo", "media"}
	pending, err := store.CreateRemoteMCPPending(ctx, storage.RemoteMCPPending{
		SiteID: site, ID: uuid.New(), Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
		BrowserDigest: browser, ClientID: "client", RedirectURI: "https://client.example/cb",
		Resource: "https://desk.example/mcp", Challenge: challenge,
		RequestedScopes: strings.Join(scopes, " "),
	})
	must(err)
	code, codeDigest, err := oauthserver.NewSecret(nil)
	must(err)
	_, err = approveAgentScopes(ctx, store, adminAuth, storage.AgentApproval{
		SiteID: site, PendingID: pending.ID, ActorID: koID, SessionDigest: koDigest,
		BrowserDigest: browser, Generation: mcpCfg.Generation, Configuration: mcpCfg.Fingerprint,
		CodeDigest: codeDigest, ClientName: "KO Agent",
	}, scopes)
	must(err)
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"client"},
		"redirect_uri": {"https://client.example/cb"}, "resource": {"https://desk.example/mcp"},
		"code_verifier": {verifier},
	}
	tokReq := httptest.NewRequest(http.MethodPost, "https://desk.example/oauth/token", strings.NewReader(form.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokRec := httptest.NewRecorder()
	remote.TokenHandler().ServeHTTP(tokRec, tokReq)
	if tokRec.Code != 200 {
		t.Fatalf("KO agent token exchange = HTTP %d: %s", tokRec.Code, tokRec.Body.String())
	}
	var tokOut struct {
		AccessToken string `json:"access_token"`
	}
	must(json.Unmarshal(tokRec.Body.Bytes(), &tokOut))
	koBearer := tokOut.AccessToken

	mcpReq := func(bearer string, payload map[string]any) []byte {
		t.Helper()
		b, _ := json.Marshal(payload)
		r := httptest.NewRequest(http.MethodPost, "https://desk.example/mcp", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		w := httptest.NewRecorder()
		remote.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("MCP HTTP %d: %s", w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	mcpReq(koBearer, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "ko-agent", "version": "1"}},
	})
	listTools := func(bearer string) []string {
		t.Helper()
		var out struct {
			Result struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			} `json:"result"`
		}
		must(json.Unmarshal(mcpReq(bearer, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": map[string]any{}}), &out))
		var names []string
		for _, tool := range out.Result.Tools {
			names = append(names, tool.Name)
		}
		return names
	}
	toolNames := listTools(koBearer)
	for _, want := range []string{"upload_media", "upload_media_chunk", "import_media_from_url", "read_media_file", "set_media_editorial", "listMedia", "setMediaTexts", "setImageDescription"} {
		if !slices.Contains(toolNames, want) {
			t.Fatalf("KO agent missing tool %q in %v", want, toolNames)
		}
	}
	for _, forbidden := range []string{"saveMediaRights", "set_featured_rendition", "set_inline_rendition", "set_public_video",
		"create_image_generation", "get_image_generation", "cancel_image_generation"} {
		if slices.Contains(toolNames, forbidden) {
			t.Fatalf("KO agent unexpectedly offered %q", forbidden)
		}
	}
	// An account limited to a garden may not start picture jobs either, whatever its languages;
	// one that holds media for the whole site is still offered them.
	gardenAuth := func(name string, grant storage.Grant) storage.EditorialAuthority {
		t.Helper()
		password := "pass-" + name + "-12345"
		var user struct {
			UserID uuid.UUID `json:"user_id"`
		}
		must(json.Unmarshal(desk(http.MethodPost, "/api/v1/users", adminSess.Token, "", map[string]any{
			"username": name, "password": password, "grants": []storage.Grant{grant},
		}, 201).Body.Bytes(), &user))
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		digest, err := sessionDigest(session.Token)
		must(err)
		return storage.EditorialAuthority{Kind: storage.EditorialSession, SiteID: site, ActorID: user.UserID, SessionDigest: digest, ExpectedEpoch: epoch}
	}
	for _, account := range []struct {
		name    string
		grant   storage.Grant
		offered bool
	}{
		{"patents-every-language", storage.Grant{Role: "custom:ko-agent-editor", Gardens: []uuid.UUID{patents.GardenID}, AllLocales: true, AllTypes: true}, false},
		{"whole-site-media", storage.Grant{Role: "custom:ko-agent-editor", AllGardens: true, AllLocales: true, AllTypes: true}, true},
	} {
		key, err := store.CreatePersonalKey(ctx, gardenAuth(account.name, account.grant), account.name, storage.PersonalKeyPolicy{
			Capabilities: []string{"content", "media"}, ExpiresAt: time.Now().Add(24 * time.Hour),
		})
		must(err)
		names := listTools(key.Credential)
		if !slices.Contains(names, "upload_media") {
			t.Fatalf("%s is not offered upload_media: %v", account.name, names)
		}
		for _, tool := range []string{"create_image_generation", "get_image_generation", "cancel_image_generation"} {
			if slices.Contains(names, tool) != account.offered {
				t.Fatalf("%s offered %s: %v, want %v", account.name, tool, !account.offered, account.offered)
			}
		}
	}

	callTool := func(bearer, name string, args map[string]any, wantErr bool) string {
		t.Helper()
		raw := mcpReq(bearer, map[string]any{
			"jsonrpc": "2.0", "id": 3, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
			Error json.RawMessage `json:"error"`
		}
		must(json.Unmarshal(raw, &out))
		if len(out.Error) != 0 {
			if wantErr {
				return string(out.Error)
			}
			t.Fatalf("MCP %s protocol error: %s", name, out.Error)
		}
		text := ""
		if len(out.Result.Content) > 0 {
			text = out.Result.Content[0].Text
		}
		if out.Result.IsError != wantErr {
			t.Fatalf("MCP %s(%v) isError=%v want %v; text=%s", name, args, out.Result.IsError, wantErr, text)
		}
		return text
	}

	// KO agent uploads a picture, writes Korean alt text, marks its own upload editorial, and uses it in a Korean draft!
	upText := callTool(koBearer, "upload_media", map[string]any{
		"name": "ko-photo.png", "data_base64": base64.StdEncoding.EncodeToString(tinyTestPNG(t, color.RGBA{77, 88, 99, 255})),
	}, false)
	var uploaded storage.PrivateFileVersion
	must(json.Unmarshal([]byte(upText), &uploaded))
	if uploaded.GardenID != patents.GardenID {
		t.Fatalf("KO agent upload landed in garden %s, want %s", uploaded.GardenID, patents.GardenID)
	}
	callTool(koBearer, "setMediaTexts", map[string]any{
		"version_id": uploaded.ID.String(), "locale": "ko", "if_match": `"0"`, "alt": "한국어 대체 텍스트", "caption": "설명",
	}, false)
	// English text write MUST be refused.
	callTool(koBearer, "setMediaTexts", map[string]any{
		"version_id": uploaded.ID.String(), "locale": "en", "if_match": `"0"`, "alt": "English blocked", "caption": "",
	}, true)
	// Until it is shared, the upload's answer and each refused draft name the missing step.
	coverDraft := map[string]any{
		"type_id": postType.String(), "locale": "ko", "title": "한국어 보도자료", "slug": "ko-press-release",
		"featured_image_version_id": uploaded.ID.String(),
	}
	var plain struct {
		ContentID uuid.UUID `json:"content_id"`
	}
	plainDraft := map[string]any{"type_id": postType.String(), "locale": "ko", "title": "초안", "slug": "ko-plain"}
	must(json.Unmarshal([]byte(callTool(koBearer, "createDraft", plainDraft, false)), &plain))
	saveCover := map[string]any{
		"content_id": plain.ContentID.String(), "if_match": `"1"`,
		"changes": map[string]any{"featured_image_version_id": uploaded.ID.String()},
	}
	for name, text := range map[string]string{
		"upload_media": upText,
		"createDraft":  callTool(koBearer, "createDraft", coverDraft, true),
		"save_article": callTool(koBearer, "save_article", saveCover, true),
	} {
		if !strings.Contains(text, "set_media_editorial") {
			t.Fatalf("%s does not name the next step: %s", name, text)
		}
	}
	// Mark own upload editorial and use it as cover in a Korean draft.
	callTool(koBearer, "set_media_editorial", map[string]any{"version_id": uploaded.ID.String(), "editorial": true}, false)
	callTool(koBearer, "createDraft", coverDraft, false)
	callTool(koBearer, "save_article", saveCover, false)

	// Foreign image mutations remain refused under Bug 41 limits.
	callTool(koBearer, "set_media_editorial", map[string]any{"version_id": foreignImg.ID.String(), "editorial": false}, true)
	callTool(koBearer, "setImageDescription", map[string]any{"version_id": foreignImg.ID.String(), "if_match": `"0"`, "description": "No"}, true)
	callTool(koBearer, "setMediaTexts", map[string]any{
		"version_id": foreignImg.ID.String(), "locale": "en", "if_match": `"0"`, "alt": "No EN", "caption": "",
	}, true)
	// Korean alt text on foreign image IS allowed.
	callTool(koBearer, "setMediaTexts", map[string]any{
		"version_id": foreignImg.ID.String(), "locale": "ko", "if_match": `"0"`, "alt": "외부 사진 한국어", "caption": "",
	}, false)

	// Live English page cover still serves HTTP 200.
	fh := downloads.FeaturedHandler(site, mainHost, store, privDir)
	fRec := httptest.NewRecorder()
	fh.ServeHTTP(fRec, httptest.NewRequest(http.MethodGet, content.FeaturedImagePath(enLive.ContentID, foreignImg.ID, content.JPEGRendition), nil))
	if fRec.Code != http.StatusOK {
		t.Fatalf("live EN cover after KO agent = HTTP %d, want 200", fRec.Code)
	}

	// === 2. Personal Key for one-language (ko) account with "media" ===
	koKeyAuth := storage.EditorialAuthority{
		Kind: storage.EditorialSession, SiteID: site, ActorID: koID,
		SessionDigest: koDigest, ExpectedEpoch: epoch,
	}
	issuedKey, err := store.CreatePersonalKey(ctx, koKeyAuth, "KO Media Key", storage.PersonalKeyPolicy{
		Capabilities: []string{"content", "seo", "media"}, Locale: "ko", ExpiresAt: time.Now().Add(24 * time.Hour),
	})
	must(err)

	// HTTP API with KO personal key.
	keyHTTP := func(method, path, ifMatch string, body any, want int) {
		t.Helper()
		var reader *bytes.Reader
		if body != nil {
			b, err := json.Marshal(body)
			must(err)
			reader = bytes.NewReader(b)
		} else {
			reader = bytes.NewReader(nil)
		}
		r := httptest.NewRequest(method, deskOrigin.String()+path, reader)
		r.Header.Set("Authorization", "Bearer "+issuedKey.Credential)
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		if ifMatch != "" {
			r.Header.Set("If-Match", ifMatch)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("KO Key %s %s = HTTP %d, want %d; body=%s", method, path, w.Code, want, w.Body.String())
		}
	}
	keyHTTP(http.MethodGet, "/api/v1/media/files?garden=patents", "", nil, 200)
	keyHTTP(http.MethodPut, "/api/v1/media/versions/"+uploaded.ID.String()+"/texts?locale=ko", `"1"`, map[string]any{"alt": "키로 수정", "caption": ""}, 200)
	keyHTTP(http.MethodPut, "/api/v1/media/versions/"+uploaded.ID.String()+"/texts?locale=en", `"0"`, map[string]any{"alt": "No EN", "caption": ""}, 403)
	keyHTTP(http.MethodPut, "/api/v1/media/versions/"+uploaded.ID.String()+"/description", `"0"`, map[string]any{"description": "Own key desc"}, 200)
	keyHTTP(http.MethodPut, "/api/v1/media/versions/"+foreignImg.ID.String()+"/description", `"0"`, map[string]any{"description": "No foreign"}, 403)
	keyHTTP(http.MethodPut, "/api/v1/media/versions/"+uploaded.ID.String()+"/rights", `"0"`, map[string]any{"credit": "No rights"}, 403)

	// Remote MCP with KO personal key: read + upload media tools are available (D5 draft-only policy keeps non-draft mutations closed).
	mcpReq(issuedKey.Credential, map[string]any{
		"jsonrpc": "2.0", "id": 10, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "ko-key", "version": "1"}},
	})
	callTool(issuedKey.Credential, "listMedia", map[string]any{}, false)
	callTool(issuedKey.Credential, "getMediaTexts", map[string]any{"version_id": uploaded.ID.String(), "locale": "ko"}, false)
	keyUpload := callTool(issuedKey.Credential, "upload_media", map[string]any{
		"name": "ko-key-upload.png", "data_base64": base64.StdEncoding.EncodeToString(tinyTestPNG(t, color.RGBA{55, 66, 77, 255})),
	}, false)
	if !strings.Contains(keyUpload, "Ask a person to share it") || strings.Contains(keyUpload, "set_media_editorial") {
		t.Fatalf("a personal key is sent to a tool it does not have: %s", keyUpload)
	}
	callTool(issuedKey.Credential, "saveMediaRights", map[string]any{"version_id": uploaded.ID.String(), "if_match": `"0"`, "credit": "No"}, true)
}
