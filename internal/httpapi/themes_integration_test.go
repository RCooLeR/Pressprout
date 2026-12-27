package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

func TestThemeManagementHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site := uuid.New()
	identity := access.New(store)
	login := func(name string, role access.Role, locale string, bootstrap bool) string {
		t.Helper()
		password := uuid.NewString()
		_, err := identity.CreateUser(ctx, site, name, password, role, locale, bootstrap)
		check(err)
		session, err := identity.SignIn(ctx, site, name, password)
		check(err)
		return session.Token
	}
	operator := login("theme-operator", access.Admin, "", true)
	translator := login("theme-translator", access.Translator, "uk", false)
	const managerRole = "custom:theme-manager"
	_, err := store.SetSiteRole(ctx, site, managerRole, "Theme manager", []string{"themes"}, 0)
	check(err)
	manager := login("theme-manager", managerRole, "", false)
	scopedManager := login("theme-manager-uk", managerRole, "uk", false)
	const readerRole = "custom:theme-reader"
	_, err = store.SetSiteRole(ctx, site, readerRole, "Theme reader", []string{"forms"}, 0)
	check(err)
	reader := login("theme-reader", readerRole, "", false)
	const designerRole = "custom:theme-designer"
	_, err = store.SetSiteRole(ctx, site, designerRole, "Theme designer", []string{"themes"}, 0)
	check(err)
	designer := login("theme-designer", designerRole, "", false)
	scopedDesigner := login("theme-designer-uk", designerRole, "uk", false)
	origin := &url.URL{Scheme: "https", Host: "desk.example"}
	host := uuid.New()
	settings, err := store.ReadingSettings(ctx, site, host)
	check(err)
	_, err = store.SetReadingSettings(ctx, site, host, 0, settings) // makes host the main garden
	check(err)
	config := Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin}
	api, err := New(config)
	check(err)
	request := editorialAIRequest(t, &api, origin)
	const selection = "/api/v1/themes/selection"
	const releases = "/api/v1/themes/releases"
	const rollback = selection + "/rollback"
	const designPath = "/api/v1/themes/design"
	const menuChoices = designPath + "/menus/en"
	empty := struct{}{}
	request(http.MethodGet, releases, "", "", nil, 401)
	request(http.MethodGet, releases, translator, "", nil, 503)
	request(http.MethodGet, selection, operator, "", nil, 503)
	request(http.MethodGet, selection, translator, "", nil, 403)
	request(http.MethodGet, designPath, operator, "", nil, 503)
	request(http.MethodGet, designPath, translator, "", nil, 403)
	request(http.MethodPut, selection, operator, `"0"`, empty, 503)

	dir := t.TempDir()
	config.Themes, err = themes.Open(dir)
	check(err)
	api, err = New(config)
	check(err)
	request(http.MethodGet, menuChoices, manager, "", nil, 200)
	request(http.MethodGet, menuChoices, scopedManager, "", nil, 403)
	request(http.MethodGet, menuChoices, reader, "", nil, 403)
	request(http.MethodGet, "/api/v1/navigation/en", manager, "", nil, 403)
	request(http.MethodPut, "/api/v1/navigation/en/journal-links", operator, `"0"`, json.RawMessage(`{"entries":[]}`), 200)
	request(http.MethodPut, "/api/v1/navigation/en/trail-links", operator, `"0"`, json.RawMessage(`{"entries":[]}`), 200)
	firstMenu := request(http.MethodGet, menuChoices+"?limit=1", manager, "", nil, 200)
	var menuPage struct {
		Items []storage.NavigationMenuSummary
		Next  string
	}
	check(json.Unmarshal(firstMenu.Body.Bytes(), &menuPage))
	if len(menuPage.Items) != 1 || menuPage.Items[0].Key != "journal-links" || menuPage.Next != "journal-links" {
		t.Fatalf("visual menu choices did not expose the saved menu and cursor: %+v", menuPage)
	}
	check(json.Unmarshal(request(http.MethodGet, menuChoices+"?after=journal-links", manager, "", nil, 200).Body.Bytes(), &menuPage))
	if len(menuPage.Items) != 1 || menuPage.Items[0].Key != "trail-links" {
		t.Fatalf("visual menu choices did not support keyset paging: %+v", menuPage)
	}
	if body := request(http.MethodGet, releases, translator, "", nil, 200).Body.String(); !strings.Contains(body, `"items":[]`) {
		t.Fatal("expected an empty managed catalog")
	}
	install := func(version string) themes.Reference {
		t.Helper()
		source := t.TempDir()
		check(os.WriteFile(filepath.Join(source, "theme.json"), []byte(`{"id":"themes.fixture","version":"`+version+`","theme_api":"1.0.0"}`), 0o600))
		check(os.Mkdir(filepath.Join(source, "templates"), 0o700))
		check(os.WriteFile(filepath.Join(source, "templates", "single.html"), []byte("<p>Theme fixture</p>"), 0o600))
		release, err := config.Themes.Install(source)
		check(err)
		return release.Reference
	}
	one, two := install("1.0.0"), install("1.1.0")
	page := func(path string, want themes.Reference, token string) string {
		t.Helper()
		var response struct {
			Items []themes.Reference
			Next  string
		}
		reply := request(http.MethodGet, path, token, "", nil, 200)
		check(json.Unmarshal(reply.Body.Bytes(), &response))
		if len(response.Items) != 1 || response.Items[0] != want {
			t.Fatal("theme catalog did not return the expected pinned release")
		}
		return response.Next
	}
	next := page(releases+"?limit=1", one, translator)
	if next == "" || page(releases+"?limit=1&after="+url.QueryEscape(next), two, operator) != "" {
		t.Fatal("theme catalog pagination was incomplete")
	}
	page(releases+"?limit=1", one, manager)
	request(http.MethodGet, releases, scopedManager, "", nil, 403)
	request(http.MethodGet, releases, reader, "", nil, 403)
	for _, entry := range []struct {
		token        string
		list, themes bool
	}{{translator, true, false}, {manager, true, true}, {scopedManager, false, false}, {reader, false, false},
		{designer, true, true}, {scopedDesigner, false, false}} {
		var session map[string]any
		check(json.Unmarshal(request(http.MethodGet, "/api/v1/session", entry.token, "", nil, 200).Body.Bytes(), &session))
		if session["can_list_theme_releases"] != entry.list || slices.Contains(sessionCapabilityList(session), "themes") != entry.themes {
			t.Fatal("session advertised incorrect theme capabilities")
		}
	}
	for _, suffix := range []string{"?limit=0", "?limit=1&limit=2", "?after=%zz", "?after=malformed", "?after="} {
		request(http.MethodGet, releases+suffix, translator, "", nil, 400)
	}
	request(http.MethodGet, selection, translator, "", nil, 403)
	request(http.MethodPut, selection, translator, `"0"`, one, 403)
	request(http.MethodPost, rollback, translator, `"0"`, empty, 403)
	request(http.MethodPut, selection, scopedManager, `"0"`, one, 403)
	// Any site-wide holder of the themes capability reads the catalog, the
	// selection and its history.
	page(releases+"?limit=1", one, designer)
	request(http.MethodGet, selection, designer, "", nil, 200)
	request(http.MethodGet, selection, scopedDesigner, "", nil, 403)
	request(http.MethodGet, selection+"/history", designer, "", nil, 200)
	request(http.MethodGet, designPath, designer, "", nil, 200)

	expect := func(method, path, tag string, input any, generation int64, active, previous *storage.ThemeReference) {
		t.Helper()
		reply := request(method, path, operator, tag, input, 200)
		var state storage.ThemeState
		check(json.Unmarshal(reply.Body.Bytes(), &state))
		equal := func(a, b *storage.ThemeReference) bool {
			return a == nil && b == nil || a != nil && b != nil && *a == *b
		}
		if reply.Header().Get("ETag") != versionTag(generation) || state.Generation != generation ||
			!equal(state.Active, active) || !equal(state.Previous, previous) {
			t.Fatalf("unexpected theme selection at generation %d: %s", generation, reply.Body)
		}
	}
	expect(http.MethodGet, selection, "", nil, 0, nil, nil)
	request(http.MethodPut, selection, operator, "", one, 428)
	request(http.MethodPut, selection, operator, `W/"0"`, one, 412)
	request(http.MethodPost, rollback, operator, `"0"`, map[string]string{"version": one.Version}, 400)
	request(http.MethodPost, rollback, operator, `"0"`, empty, 409)
	request(http.MethodPut, selection, operator, `"0"`, themes.Reference{ID: one.ID, Version: one.Version}, 422)
	wrong := one
	wrong.Digest = strings.Repeat("a", 64)
	request(http.MethodPut, selection, operator, `"0"`, wrong, 422)

	expect(http.MethodPut, selection, `"0"`, one, 1, &one, nil)
	request(http.MethodPut, selection, operator, `"0"`, two, 412)
	expect(http.MethodPut, selection, `"1"`, one, 1, &one, nil)
	expect(http.MethodPost, rollback, `"1"`, empty, 2, nil, &one)
	expect(http.MethodPost, rollback, `"2"`, empty, 3, &one, nil)
	expect(http.MethodPut, selection, `"3"`, two, 4, &two, &one)
	request(http.MethodPost, rollback, operator, `"3"`, empty, 412)
	expect(http.MethodPost, rollback, `"4"`, empty, 5, &one, &two)
	expect(http.MethodPost, rollback, `"5"`, empty, 6, &two, &one)
	if reply := request(http.MethodPut, selection, manager, `"6"`, two, 200); reply.Header().Get("ETag") != `"6"` {
		t.Fatal("a site-wide custom grant could not confirm the selected theme")
	}

	digestPath := filepath.Join(dir, one.ID, one.Version, "digest")
	check(os.Chmod(digestPath, 0o600))
	check(os.WriteFile(digestPath, []byte(wrong.Digest), 0o600))
	reply := request(http.MethodPost, rollback, operator, `"6"`, empty, 422)
	if strings.Contains(reply.Body.String(), dir) || strings.Contains(reply.Body.String(), one.Digest) {
		t.Fatal("validation response disclosed local release details")
	}
	expect(http.MethodGet, selection, "", nil, 6, &two, &one)
	three := install("1.2.0")
	reply = request(http.MethodPut, selection, manager, `"6"`, three, 200)
	var state storage.ThemeState
	check(json.Unmarshal(reply.Body.Bytes(), &state))
	principal, err := identity.Authenticate(ctx, site, manager)
	check(err)
	if state.ActorID == nil || *state.ActorID != principal.UserID || state.Active == nil || *state.Active != three ||
		reply.Header().Get("ETag") != `"7"` {
		t.Fatal("the accepted theme selection did not record the delegated actor")
	}

	// A saved design can be reopened by its exact reference before it is
	// selected. Sharing an installation directory must not expose another
	// site's generated releases, even if a caller supplies the correct digest.
	design := themes.DefaultVisualDesign()
	parseDesign := func(body []byte) visualDesignResponse {
		t.Helper()
		var result visualDesignResponse
		check(json.Unmarshal(body, &result))
		return result
	}
	defaults := parseDesign(request(http.MethodGet, designPath, manager, "", nil, 200).Body.Bytes())
	if !defaults.Design.Equal(design) || defaults.Release != nil {
		t.Fatal("a hand-authored active theme should open starter design defaults")
	}
	request(http.MethodPost, designPath, scopedManager, "", map[string]any{"design": design}, 403)
	request(http.MethodPost, designPath, manager, "", empty, 400)
	request(http.MethodGet, designPath+"?id=partial", manager, "", nil, 400)
	design.Width = "unbounded"
	request(http.MethodPost, designPath, manager, "", map[string]any{"design": design}, 422)
	design.Width, design.Accent = "wide", "#AA33FF"
	design.Templates = &themes.VisualTemplates{Header: []string{"identity", "identity"}}
	request(http.MethodPost, designPath, manager, "", map[string]any{"design": design}, 422)
	design.Templates.Header = []string{"navigation", "identity"}
	design.Parts = &themes.VisualParts{HeaderCopy: map[string]string{"en": "Local edition", "uk": "Місцеве видання"},
		FooterCopy: map[string]string{"en": "Journal notes"}, Menu: &themes.VisualMenu{Key: "journal-links", Placement: "footer"}}
	save := func() visualDesignResponse {
		return parseDesign(request(http.MethodPost, designPath, manager, "", map[string]any{"design": design}, 200).Body.Bytes())
	}
	saved := save()
	design.Accent = "#aa33ff"
	if saved.Release == nil || !saved.Design.Equal(design) || saved.Release.ID != themes.VisualThemeID(site) {
		t.Fatal("the saved design has the wrong site or did not retain canonical colors")
	}
	if again := save(); again.Release == nil || *again.Release != *saved.Release {
		t.Fatal("resaving the same design produced a different release")
	}
	openDesign := func(ref themes.Reference, status int) visualDesignResponse {
		q := url.Values{"id": {ref.ID}, "version": {ref.Version}, "digest": {ref.Digest}}
		response := request(http.MethodGet, designPath+"?"+q.Encode(), manager, "", nil, status)
		if status != http.StatusOK {
			return visualDesignResponse{}
		}
		return parseDesign(response.Body.Bytes())
	}
	if opened := openDesign(*saved.Release, 200); opened.Release == nil || *opened.Release != *saved.Release || !opened.Design.Equal(design) {
		t.Fatal("reopening an unpublished design returned different settings")
	}
	foreign, err := config.Themes.InstallVisual(uuid.New(), design)
	check(err)
	openDesign(foreign.Reference, 404)
	if strings.Contains(request(http.MethodGet, releases, manager, "", nil, 200).Body.String(), foreign.ID) {
		t.Fatal("foreign site theme appeared in the local catalog")
	}
	request(http.MethodPut, selection, manager, `"7"`, foreign.Reference, 422)
	expect(http.MethodGet, selection, "", nil, 7, &three, &two)
	expect(http.MethodPut, selection, `"7"`, *saved.Release, 8, saved.Release, &three)
	if active := parseDesign(request(http.MethodGet, designPath, manager, "", nil, 200).Body.Bytes()); active.Release == nil || *active.Release != *saved.Release || !active.Design.Equal(design) {
		t.Fatal("the active design was not available for editing")
	}
	expect(http.MethodPost, rollback, `"8"`, empty, 9, &three, saved.Release)

	// Release details and screenshots use the catalog's grants and an exact digest.
	releasePath := func(ref themes.Reference, suffix string) string {
		return releases + "/" + ref.ID + "/" + ref.Version + suffix + "?digest=" + ref.Digest
	}
	var details themes.Details
	check(json.Unmarshal(request(http.MethodGet, releasePath(three, ""), translator, "", nil, 200).Body.Bytes(), &details))
	if details.Reference != three || details.Screenshot || details.Visual || len(details.Parents) != 0 ||
		len(details.Templates) != 1 || details.Templates[0] != (themes.TemplateSource{Name: "single.html", Package: "themes.fixture@1.2.0"}) {
		t.Fatalf("release details: %+v", details)
	}
	request(http.MethodGet, releasePath(three, ""), reader, "", nil, 403)
	request(http.MethodGet, releasePath(three, ""), scopedManager, "", nil, 403)
	request(http.MethodGet, releases+"/"+three.ID+"/"+three.Version, manager, "", nil, 400)
	request(http.MethodGet, releasePath(three, "")+"&digest="+three.Digest, manager, "", nil, 400)
	request(http.MethodGet, releasePath(three, "")+"&limit=1", manager, "", nil, 400)
	stale := three
	stale.Digest = strings.Repeat("c", 64)
	request(http.MethodGet, releasePath(stale, ""), manager, "", nil, 404)
	request(http.MethodGet, releasePath(foreign.Reference, ""), manager, "", nil, 404)
	request(http.MethodGet, releasePath(foreign.Reference, "/screenshot"), manager, "", nil, 404)
	request(http.MethodGet, releasePath(three, "/screenshot"), manager, "", nil, 404)
	if visual := request(http.MethodGet, releasePath(*saved.Release, ""), manager, "", nil, 200).Body.String(); !strings.Contains(visual, `"visual":true`) {
		t.Fatalf("visual release details: %s", visual)
	}

	pictured := t.TempDir()
	const png = "\x89PNG\r\n\x1a\npictured"
	for name, body := range map[string]string{
		"theme.json": `{"id":"themes.pictured","version":"1.0.0","theme_api":"^1.0.0","name":"Pictured","screenshot":"shot",
			"assets":{"shot":"assets/shot.png"},"navigation":{"single.html":"trail-links"},
			"navigation_locations":{"primary":"Main menu","trail-links":"Trail links"}}`,
		"templates/single.html": "<p>Pictured</p>",
		"assets/shot.png":       png,
	} {
		file := filepath.Join(pictured, filepath.FromSlash(name))
		check(os.MkdirAll(filepath.Dir(file), 0o700))
		check(os.WriteFile(file, []byte(body), 0o600))
	}
	picture, err := config.Themes.Install(pictured)
	check(err)
	// The digest pins the screenshot, so unlike other API answers the browser
	// may keep it; the shared request helper insists on no-store.
	shotRequest := httptest.NewRequest(http.MethodGet, origin.String()+releasePath(picture.Reference, "/screenshot"), nil)
	shotRequest.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: translator})
	shot := httptest.NewRecorder()
	api.ServeHTTP(shot, shotRequest)
	if shot.Code != http.StatusOK || shot.Header().Get("Cache-Control") != "private, max-age=31536000, immutable" {
		t.Fatalf("screenshot caching: %d %v", shot.Code, shot.Header())
	}
	if shot.Body.String() != png || shot.Header().Get("Content-Type") != "image/png" || shot.Header().Get("ETag") == "" ||
		shot.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(shot.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("screenshot response: %v %q", shot.Header(), shot.Body.String())
	}
	request(http.MethodGet, releasePath(picture.Reference, "/screenshot"), reader, "", nil, 403)

	// Customize writes a generated child with the changed token values, which
	// is activated like any release.
	tokened := t.TempDir()
	for name, body := range map[string]string{
		"theme.json": `{"id":"themes.tokens","version":"1.0.0","theme_api":"^1.0.0",
			"tokens":{"accent":{"type":"color","label":"Accent","value":"#556744"},"measure":{"type":"length","label":"Width","value":"42rem"}}}`,
		"templates/single.html": `<link rel="stylesheet" href="{{asset "tokens"}}"><p>Tokens</p>`,
	} {
		file := filepath.Join(tokened, filepath.FromSlash(name))
		check(os.MkdirAll(filepath.Dir(file), 0o700))
		check(os.WriteFile(file, []byte(body), 0o600))
	}
	tokenBase, err := config.Themes.Install(tokened)
	check(err)
	const customizations = "/api/v1/themes/customizations"
	customize := map[string]any{"base": tokenBase.Reference, "values": map[string]string{"accent": "#AA3300"}}
	request(http.MethodPost, customizations, translator, "", customize, 403)
	request(http.MethodPost, customizations, reader, "", customize, 403)
	request(http.MethodPost, customizations, scopedDesigner, "", customize, 403)
	request(http.MethodPost, customizations, scopedManager, "", customize, 403)
	var customized themeCustomizationResponse
	check(json.Unmarshal(request(http.MethodPost, customizations, designer, "", customize, 200).Body.Bytes(), &customized))
	if customized.Release.ID != themes.CustomThemeID(site) || customized.Release.Digest == "" {
		t.Fatalf("customized release: %+v", customized.Release)
	}
	var again themeCustomizationResponse
	check(json.Unmarshal(request(http.MethodPost, customizations, manager, "", customize, 200).Body.Bytes(), &again))
	if again.Release != customized.Release {
		t.Fatalf("the same customization produced another release: %+v", again.Release)
	}
	var customDetails themes.Details
	check(json.Unmarshal(request(http.MethodGet, releasePath(customized.Release, ""), designer, "", nil, 200).Body.Bytes(), &customDetails))
	if !customDetails.Customized || len(customDetails.Parents) != 1 || customDetails.Parents[0].Reference != tokenBase.Reference ||
		len(customDetails.Tokens) != 2 || customDetails.Tokens[0].Value != "#aa3300" || customDetails.Tokens[1].Value != "42rem" {
		t.Fatalf("customized release details: %+v", customDetails)
	}
	for _, input := range []any{
		map[string]any{"base": tokenBase.Reference, "values": map[string]string{"accent": "#556744"}},
		map[string]any{"base": tokenBase.Reference, "values": map[string]string{"accent": "tomato"}},
		map[string]any{"base": tokenBase.Reference, "values": map[string]string{"missing": "1rem"}},
		map[string]any{"base": three, "values": map[string]string{"accent": "#000000"}},
		map[string]any{"base": customized.Release, "values": map[string]string{"accent": "#000000"}},
	} {
		request(http.MethodPost, customizations, designer, "", input, 422)
	}
	staleBase := tokenBase.Reference
	staleBase.Digest = strings.Repeat("d", 64)
	request(http.MethodPost, customizations, designer, "", map[string]any{"base": staleBase, "values": map[string]string{"accent": "#000000"}}, 404)
	request(http.MethodPost, customizations, designer, "", map[string]any{"base": foreign.Reference, "values": map[string]string{"accent": "#000000"}}, 404)
	request(http.MethodPost, customizations, designer, "", map[string]any{"values": map[string]string{"accent": "#000000"}}, 400)
	request(http.MethodPost, customizations, designer, "", map[string]any{"base": tokenBase.Reference, "values": map[string]string{}, "extra": true}, 400)

	// The Menus screen shows the active theme's location labels.
	expect(http.MethodPut, selection, `"9"`, picture.Reference, 10, &picture.Reference, &three)
	var locations navigationLocationsView
	check(json.Unmarshal(request(http.MethodGet, "/api/v1/navigation-locations/en", operator, "", nil, 200).Body.Bytes(), &locations))
	if len(locations.Locations) != 2 || locations.Locations[0].Location != "primary" || locations.Locations[0].Label != "Main menu" ||
		locations.Locations[1].Location != "trail-links" || locations.Locations[1].Label != "Trail links" {
		t.Fatalf("navigation location labels: %+v", locations.Locations)
	}

	// The activation history pages newest first and names desk actors.
	var history themeActivationPage
	check(json.Unmarshal(request(http.MethodGet, selection+"/history?limit=2", manager, "", nil, 200).Body.Bytes(), &history))
	if len(history.Items) != 2 || history.Next != "9" || history.Items[0].Generation != 10 || history.Items[0].Release == nil ||
		*history.Items[0].Release != picture.Reference || history.Items[0].Actor != "theme-operator" || history.Items[0].ActivatedAt == nil ||
		history.Items[1].Generation != 9 || *history.Items[1].Release != three {
		t.Fatalf("first history page: %+v", history)
	}
	history = themeActivationPage{}
	check(json.Unmarshal(request(http.MethodGet, selection+"/history?limit=100&before=3", manager, "", nil, 200).Body.Bytes(), &history))
	if len(history.Items) != 2 || history.Next != "" || history.Items[0].Generation != 2 || history.Items[0].Release != nil ||
		history.Items[1].Generation != 1 || *history.Items[1].Release != one {
		t.Fatalf("last history page: %+v", history)
	}
	// Restore the built-in theme independently of the preceding release, then undo it.
	restore := map[string]bool{"restore_default": true}
	request(http.MethodPost, rollback, translator, `"10"`, restore, 403)
	request(http.MethodPost, rollback, operator, `"9"`, restore, 412)
	expect(http.MethodPost, rollback, `"10"`, restore, 11, nil, &picture.Reference)
	expect(http.MethodPost, rollback, `"11"`, empty, 12, &picture.Reference, nil)
	history = themeActivationPage{}
	check(json.Unmarshal(request(http.MethodGet, selection+"/history?limit=4", manager, "", nil, 200).Body.Bytes(), &history))
	if len(history.Items) != 4 || history.Items[0].Generation != 12 || *history.Items[0].Release != picture.Reference ||
		history.Items[1].Generation != 11 || history.Items[1].Release != nil ||
		*history.Items[2].Release != picture.Reference || *history.Items[3].Release != three {
		t.Fatalf("restore and rollback history: %+v", history)
	}

	request(http.MethodGet, selection+"/history", translator, "", nil, 403)
	request(http.MethodGet, selection+"/history", scopedManager, "", nil, 403)
	for _, suffix := range []string{"?limit=0", "?limit=101", "?before=0", "?before=x", "?before=1&before=2"} {
		request(http.MethodGet, selection+"/history"+suffix, manager, "", nil, 400)
	}
}
