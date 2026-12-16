package httpapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"image"
	"image/jpeg"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestExternalEditorialHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, typ := uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "desk", Key: "article", Label: "Article"}))
	identity := access.New(store)
	password := uuid.NewString()
	login := func(name string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		user, err := identity.CreateUser(ctx, site, name, password, role, locale, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return user, session.Token
	}
	_, operator := login("external-admin", access.Admin, "")
	author, cookie := login("external-author", access.Translator, "en")
	authorSession, err := identity.SignIn(ctx, site, "external-author", password)
	must(err)
	_, otherLocale := login("external-other-locale", access.Translator, "uk")
	body := json.RawMessage(`{"format":"pressprout.blocks","version":1,
		"seo":{"description":"Shared SEO description","social_title":"Private social override"},
		"blocks":[
			{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"Shared paragraph"}},
			{"id":"` + uuid.NewString() + `","type":"core.heading","version":1,"attrs":{"text":"Private heading","level":2}},
			{"id":"` + uuid.NewString() + `","type":"wordpress.opaque","version":1,"attrs":{"markup":"Private raw markup"}}
		]}`)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: author, EditorID: author,
		Locale: "en", Slug: "connected", Title: "Shared title", Body: body})
	must(err)
	dir := t.TempDir()
	var source bytes.Buffer
	must(jpeg.Encode(&source, image.NewRGBA(image.Rect(0, 0, 10, 8)), nil))
	media, err := downloads.Import(ctx, dir, store, site, uuid.Nil, "cover-editorial.jpg", "", bytes.NewReader(source.Bytes()))
	must(err)
	must(store.SetMediaEditorial(ctx, site, media.ID, true))
	must(downloads.PrepareFeaturedImage(ctx, dir, store, site, media.ID))
	otherMedia, err := downloads.Import(ctx, dir, store, site, uuid.Nil, "unrelated.jpg", "", bytes.NewReader(source.Bytes()))
	must(err)
	must(store.SetMediaEditorial(ctx, site, otherMedia.ID, true))
	must(downloads.PrepareFeaturedImage(ctx, dir, store, site, otherMedia.ID))
	origin, _ := url.Parse("https://desk.example")
	config := Config{SiteID: site, HostID: uuid.New(), Store: store, AdminOrigin: origin, PublicOrigin: origin, PrivateFilesDir: dir}
	// The editorial MCP bridge is the agents module.
	_, err = store.SetModule(ctx, builtinmodules.Agents, false)
	must(err)
	api, err := New(config)
	must(err)
	desk := editorialAIRequest(t, &api, origin)
	articlePath := "/api/v1/content/" + draft.ContentID.String()
	deskPath := articlePath + "/external-editorial"
	tag := versionTag(draft.Version)
	preview := func(connection, version uuid.UUID) string {
		return deskPath + "/" + connection.String() + "/covers/" + version.String() + "/preview"
	}
	desk("GET", deskPath, cookie, "", nil, 404)
	desk("GET", preview(uuid.New(), media.ID), cookie, "", nil, 404)
	if reply := desk("GET", "/api/v1/session", cookie, "", nil, 200).Body.String(); strings.Contains(reply, "external_editorial") {
		t.Fatal("disabled feature was advertised to the desk")
	}
	_, err = store.SetModule(ctx, builtinmodules.Agents, true)
	must(err)
	if reply := desk("GET", "/api/v1/session", cookie, "", nil, 200).Body.String(); !strings.Contains(reply, `"external_editorial":true`) {
		t.Fatal("editor session did not advertise the enabled feature")
	}
	bearer := func(method, path, token, requestOrigin, host, body string, code int) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, origin.String()+externalEditorialPath+path, strings.NewReader(body))
		request.Host = host
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		if requestOrigin != "" {
			request.Header.Set("Origin", requestOrigin)
		}
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(&http.Cookie{Name: api.cookie, Value: cookie})
		reply := httptest.NewRecorder()
		api.ServeHTTP(reply, request)
		if reply.Code != code {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, reply.Code, code, reply.Body.String())
		}
		return reply
	}
	callExternal := func(method, path, token, body string, code int) *httptest.ResponseRecorder {
		t.Helper()
		return bearer(method, path, token, "", origin.Host, body, code)
	}
	scope := externalEditorialScope{ShareSEO: true}
	desk("POST", deskPath, cookie, "", scope, 428)
	desk("POST", deskPath, cookie, versionTag(draft.Version+1), scope, 412)
	desk("POST", deskPath, otherLocale, tag, scope, 404)
	issue := func(scope externalEditorialScope) externalEditorialDeskState {
		t.Helper()
		var state externalEditorialDeskState
		var current externalEditorialDeskState
		must(json.Unmarshal(desk("GET", deskPath, cookie, "", nil, 200).Body.Bytes(), &current))
		request := externalEditorialIssue{externalEditorialScope: scope}
		if current.Grant != nil {
			request.ExpectedID = current.Grant.ID
			request.DiscardProposal = current.Proposal != nil
		}
		must(json.Unmarshal(desk("POST", deskPath, cookie, tag, request, 201).Body.Bytes(), &state))
		if state.Grant == nil || !state.Grant.Active || len(state.Token) != 43 || state.Grant.ContentID != draft.ContentID {
			t.Fatal("missing active article grant or token")
		}
		return state
	}
	seo := issue(scope)
	callExternal("GET", "/draft", "", "", 401)
	callExternal("GET", "/draft", cookie, "", 401)
	callExternal("GET", "/draft?view=permissions", "", "", 401)
	callExternal("GET", "/draft?view=permissions", cookie, "", 401)
	callExternal("GET", "/draft?view=permissions", strings.Repeat("!", 43), "", 401)
	callExternal("GET", "/draft?view=permissions", strings.Repeat("A", 43), "", 401)
	assertEditorialPermissions(t, callExternal("GET", "/draft?view=permissions", seo.Token, "", 200), scope)
	callExternal("GET", "/draft?view=unknown", seo.Token, "", 400)
	callExternal("GET", "/draft?view=permissions&view=permissions", seo.Token, "", 400)
	reply := callExternal("GET", "/draft", seo.Token, "", 200).Body.String()
	for _, secret := range []string{"Shared title", "Shared paragraph", "Private social override", "paragraphs", seo.Token} {
		if strings.Contains(reply, secret) {
			t.Fatalf("SEO scope disclosed %q", secret)
		}
	}
	if !strings.Contains(reply, "Shared SEO description") {
		t.Fatal("selected SEO description was omitted")
	}
	callExternal("GET", "/media", seo.Token, "", 403)
	callExternal("POST", "/proposal", seo.Token, `{"paragraph":"Out of scope"}`, 403)
	all := issue(externalEditorialScope{ShareText: true, ShareSEO: true, ShareMedia: true})
	coverPath := preview(all.Grant.ID, media.ID)
	desk("GET", coverPath, cookie, "", nil, 404)
	callExternal("GET", "/draft", seo.Token, "", 401)
	callExternal("GET", "/draft?view=permissions", seo.Token, "", 401)
	desk("DELETE", deskPath+"?id="+seo.Grant.ID.String(), cookie, "", nil, 204)
	bearer("GET", "/draft", all.Token, "https://other.example", origin.Host, "", 403)
	bearer("GET", "/draft", all.Token, "", "other.example", "", 404)
	bearer("GET", "/draft?view=permissions", all.Token, "https://other.example", origin.Host, "", 403)
	bearer("GET", "/draft?view=permissions", all.Token, "", "other.example", "", 404)
	sameSiteAPI := api
	foreign := config
	foreign.SiteID = uuid.New()
	api, err = New(foreign)
	must(err)
	callExternal("GET", "/draft?view=permissions", all.Token, "", 401)
	api = sameSiteAPI
	reply = callExternal("GET", "/draft", all.Token, "", 200).Body.String()
	for _, secret := range []string{"Private heading", "Private raw markup", "Private social override", all.Token} {
		if strings.Contains(reply, secret) {
			t.Fatalf("draft exposed %q", secret)
		}
	}
	if !strings.Contains(reply, "Shared title") || !strings.Contains(reply, "Shared paragraph") {
		t.Fatal("native text was omitted")
	}
	reply = callExternal("GET", "/media?prefix=cover-", all.Token, "", 200).Body.String()
	if !strings.Contains(reply, media.ID.String()) || !strings.Contains(reply, "cover-editorial.jpg") {
		t.Fatal("eligible cover was omitted")
	}
	before := desk("GET", articlePath, cookie, "", nil, 200).Body.Bytes()
	payload := `{"paragraph":"Held paragraph","seo_description":"Held search description","featured_image_version_id":"` + media.ID.String() + `"}`
	bearer("POST", "/proposal", all.Token, "https://other.example", origin.Host, payload, 403)
	first := callExternal("POST", "/proposal", all.Token, payload, 202).Body.String()
	assertEditorialPermissions(t, callExternal("GET", "/draft?view=permissions", all.Token, "", 200),
		externalEditorialScope{ShareText: true, ShareSEO: true, ShareMedia: true})
	if retry := callExternal("POST", "/proposal", all.Token, payload, 202).Body.String(); retry != first {
		t.Fatal("an identical retry changed the proposal receipt")
	}
	callExternal("POST", "/proposal", all.Token, `{"paragraph":"Replacement"}`, 409)
	reply = desk("GET", deskPath, cookie, "", nil, 200).Body.String()
	if !strings.Contains(reply, "Held paragraph") || strings.Contains(reply, all.Token) {
		t.Fatal("desk did not receive the proposal without the token")
	}
	if after := desk("GET", articlePath, cookie, "", nil, 200).Body.Bytes(); !bytes.Equal(before, after) {
		t.Fatal("external proposal changed the article")
	}
	cover := desk("GET", coverPath, cookie, "", nil, 200)
	info, err := jpeg.DecodeConfig(bytes.NewReader(cover.Body.Bytes()))
	must(err)
	if cover.Header().Get("Content-Type") != "image/jpeg" || cover.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" ||
		info.Width != 10 || info.Height != 8 {
		t.Fatal("proposed cover preview did not serve the expected private JPEG")
	}
	desk("GET", coverPath, "", "", nil, 401)
	desk("GET", coverPath, operator, "", nil, 404)
	desk("GET", coverPath, authorSession.Token, "", nil, 200)
	desk("GET", coverPath, otherLocale, "", nil, 404)
	desk("GET", preview(all.Grant.ID, otherMedia.ID), cookie, "", nil, 404)
	desk("GET", preview(seo.Grant.ID, media.ID), cookie, "", nil, 404)
	desk("GET", "/api/v1/media/versions/"+media.ID.String()+"/preview", cookie, "", nil, 403)
	bearerPreview := httptest.NewRequest(http.MethodGet, origin.String()+coverPath, nil)
	bearerPreview.Header.Set("Authorization", "Bearer "+all.Token)
	bearerReply := httptest.NewRecorder()
	api.ServeHTTP(bearerReply, bearerPreview)
	if bearerReply.Code != http.StatusUnauthorized {
		t.Fatal("external bearer token permitted a session-only cover preview")
	}
	must(store.SetMediaEditorial(ctx, site, media.ID, false))
	desk("GET", coverPath, cookie, "", nil, 404)
	if retry := callExternal("POST", "/proposal", all.Token, payload, 202).Body.String(); retry != first {
		t.Fatal("an identical retry lost its receipt after the cover became ineligible")
	}
	var withdrawn externalEditorialDeskState
	must(json.Unmarshal(desk("GET", deskPath, cookie, "", nil, 200).Body.Bytes(), &withdrawn))
	if withdrawn.Grant == nil || !withdrawn.Grant.Active || !withdrawn.CoverUnavailable || withdrawn.Proposal == nil ||
		withdrawn.Proposal.FeaturedImageVersionID != nil || withdrawn.Proposal.Paragraph == nil || *withdrawn.Proposal.Paragraph != "Held paragraph" ||
		withdrawn.Proposal.SEODescription == nil || *withdrawn.Proposal.SEODescription != "Held search description" {
		t.Fatal("cover withdrawal did not preserve the active proposal's text and hide the cover")
	}
	if reply := callExternal("GET", "/media?prefix=cover-", all.Token, "", 200).Body.String(); !strings.Contains(reply, `"items":[]`) {
		t.Fatal("ineligible image remained visible")
	}
	desk("DELETE", deskPath+"?id="+all.Grant.ID.String(), cookie, "", nil, 204)
	callExternal("GET", "/draft", all.Token, "", 401)
	callExternal("GET", "/draft?view=permissions", all.Token, "", 401)
	expired := issue(externalEditorialScope{ShareText: true})
	updateExternalEditorialFixture(t, "UPDATE editorial_mcp_connections SET expires_at='2000-01-01 00:00:00' WHERE connection_id=", expired.Grant.ID)
	callExternal("GET", "/draft?view=permissions", expired.Token, "", 401)
	callExternal("GET", "/draft", expired.Token, "", 401)
	must(store.SetMediaEditorial(ctx, site, media.ID, true))
	current := issue(externalEditorialScope{ShareMedia: true})
	callExternal("POST", "/proposal", current.Token, `{"featured_image_version_id":"`+media.ID.String()+`"}`, 202)
	desk("POST", deskPath, cookie, tag, externalEditorialIssue{externalEditorialScope: scope, ExpectedID: current.Grant.ID}, 409)
	currentCover := preview(current.Grant.ID, media.ID)
	desk("GET", currentCover, cookie, "", nil, 200)
	newDraft := desk("PUT", articlePath, cookie, tag, map[string]any{"title": "Newer title", "slug": "connected", "body": body}, 200)
	desk("GET", currentCover, cookie, "", nil, 404)
	callExternal("GET", "/draft", current.Token, "", 401)
	callExternal("GET", "/draft?view=permissions", current.Token, "", 401)
	var fromOtherSession externalEditorialDeskState
	must(json.Unmarshal(desk("POST", deskPath, authorSession.Token, newDraft.Header().Get("ETag"),
		externalEditorialIssue{externalEditorialScope: externalEditorialScope{ShareMedia: true}, ExpectedID: current.Grant.ID, DiscardProposal: true}, 201).Body.Bytes(), &fromOtherSession))
	if fromOtherSession.Grant == nil {
		t.Fatal("missing grant from second live session")
	}
	callExternal("POST", "/proposal", fromOtherSession.Token, `{"featured_image_version_id":"`+media.ID.String()+`"}`, 202)
	otherSessionCover := preview(fromOtherSession.Grant.ID, media.ID)
	desk("GET", otherSessionCover, cookie, "", nil, 200)
	must(identity.Revoke(ctx, site, authorSession.Token))
	desk("GET", otherSessionCover, cookie, "", nil, 404)
	callExternal("GET", "/draft?view=permissions", fromOtherSession.Token, "", 401)
}

func assertEditorialPermissions(t *testing.T, reply *httptest.ResponseRecorder, scope externalEditorialScope) {
	t.Helper()
	var got map[string]any
	want := map[string]any{"share_text": scope.ShareText, "share_seo": scope.ShareSEO, "share_media": scope.ShareMedia, "share_artwork": scope.ShareArtwork}
	if err := json.Unmarshal(reply.Body.Bytes(), &got); err != nil || !maps.Equal(got, want) {
		t.Fatalf("permissions response %s, want exactly %v: %v", reply.Body, want, err)
	}
	if !strings.Contains(reply.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("permissions response omitted no-store")
	}
}

// The caller has already opened a loopback disposable fixture. Target one
// row to model a state transition without waiting for a real expiry.
func updateExternalEditorialFixture(t *testing.T, query string, id uuid.UUID) {
	t.Helper()
	driver, placeholder, key := "mysql", "?", any(id[:])
	if os.Getenv("PRESSPROUT_TEST_ENGINE") == string(storage.PostgreSQL) ||
		(os.Getenv("PRESSPROUT_TEST_ENGINE") == "" && os.Getenv("PRESSPROUT_TEST_DATABASE") == "pressprout_review_fixture") {
		driver, placeholder, key = "pgx", "$1", id.String()
	}
	db, err := sql.Open(driver, os.Getenv("PRESSPROUT_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	result, err := db.ExecContext(t.Context(), query+placeholder, key)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := result.RowsAffected(); err != nil || changed != 1 {
		t.Fatalf("fixture update changed %d rows: %v", changed, err)
	}
}

func TestExternalEditorialTextBounds(t *testing.T) {
	content := strings.Repeat("é", 600)
	block := func() string {
		return `{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"` + content + `"}}`
	}
	blocks := make([]string, 17)
	for i := range blocks {
		blocks[i] = block()
	}
	paragraphs, truncated := externalEditorialParagraphs(json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[` + strings.Join(blocks, ",") + `]}`))
	if len(paragraphs) != 16 || !truncated || paragraphs[0] != strings.Repeat("é", 512) {
		t.Fatal("paragraph disclosure exceeded its byte or count bound")
	}
	if v := externalEditorialTextLimit("aé", 2); v != "a" {
		t.Fatal("byte boundary split a UTF-8 rune")
	}
}
