package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/preview"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestModuleBlocksCLIContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	dsnFile, passwordFile := filepath.Join(dir, "db.dsn"), filepath.Join(dir, "operator.credential")
	password := uuid.NewString()
	must(os.WriteFile(dsnFile, []byte(os.Getenv("PRESSPROUT_TEST_DSN")), 0600))
	must(os.WriteFile(passwordFile, []byte(password), 0600))
	base := []string{"pressprout", "--engine", os.Getenv("PRESSPROUT_TEST_ENGINE"), "--dsn-file", dsnFile}
	run := func(ctx context.Context, args ...string) error {
		return Run(ctx, append(base, args...), io.Discard)
	}
	const owner = "library.resource-tools"
	initiallyEnabled, err := store.ModuleEnabled(ctx, owner)
	must(err)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		action := "disable"
		if initiallyEnabled {
			action = "enable"
		}
		if err := run(cleanup, "module", action, "--module", owner); err != nil {
			t.Errorf("restore fixture module activation: %v", err)
		}
	})
	must(run(ctx, "migrate"))
	toggle := func(action string) {
		t.Helper()
		must(run(ctx, "module", action, "--module", owner))
	}
	toggle("enable")

	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, store, site)
	must(run(ctx, "user", "bootstrap", "--site-id", site.String(), "--username", "blocks-operator", "--password-file", passwordFile))
	actor, err := store.CreateSiteUser(ctx, site, "blocks-author", "fixture-verifier", storage.UserGrant{Role: "editor"}, false)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "library", Key: "resource", Label: "Resource"}))
	create := func(locale, title, slug string, body []byte) storage.Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor,
			EditorID: actor, Locale: locale, Title: title, Slug: slug, Body: body})
		must(err)
		return draft
	}
	change := func(id uuid.UUID, version int64) storage.PublicationChange {
		return storage.PublicationChange{SiteID: site, ContentID: id, ActorID: actor, ExpectedVersion: version}
	}
	publish := func(draft storage.Snapshot, version int64, path, visibility string) {
		t.Helper()
		_, err := store.Publish(ctx, storage.PublishInput{PublicationChange: change(draft.ContentID, version),
			Revision: draft.Revision, HostID: host, Path: path, Visibility: visibility})
		must(err)
	}
	const initialPath, movedPath, sourcePath = "/en/caf%C3%A9%20tea", "/en/changed", "/en/source"
	target := create("en", "Resource <tag> & tea", "target", []byte("[]"))
	foreign := create("uk", "Hidden locale title", "foreign", []byte("[]"))
	publish(target, target.Version, initialPath, "public")
	publish(foreign, foreign.Version, "/uk/foreign", "public")
	type block struct {
		ID      uuid.UUID      `json:"id"`
		Type    string         `json:"type"`
		Version int            `json:"version"`
		Attrs   map[string]any `json:"attrs"`
	}
	native := func(kind string, version int, attrs map[string]any) block {
		return block{uuid.New(), kind, version, attrs}
	}
	document, err := json.Marshal(map[string]any{
		"format": "pressprout.blocks", "version": 1,
		"blocks": []block{
			native("core.paragraph", 1, map[string]any{"text": "Text ahead of block"}),
			native(resourcetools.Summary, 1, map[string]any{"content_id": target.ContentID}),
			native(resourcetools.Summary, 2, map[string]any{"content_id": target.ContentID, "label": "unknown version secret"}),
			native(resourcetools.Summary, 1, map[string]any{"content_id": foreign.ContentID, "label": "cross-locale secret"}),
			native("wordpress.source", 1, map[string]any{"text": "WordPress source secret"}),
			native("core.paragraph", 1, map[string]any{"text": "Text after block"}),
		},
	})
	must(err)
	source := create("en", "Article with resource reference", "source", document)
	publish(source, source.Version, sourcePath, "public")

	const publicOrigin, adminOrigin, previewOrigin = "https://blocks-public.example", "https://blocks-desk.example", "https://blocks-preview.example"
	cfg := siteConfig{public: publicOrigin, admin: adminOrigin, preview: previewOrigin, themesDir: filepath.Join(dir, "themes"), traceEvery: 1}
	handlers := make([]http.Handler, 2)
	second, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"))
	must(err)
	t.Cleanup(func() { _ = second.Close() })
	handlers[0], err = siteHandler(ctx, site, host, store, cfg)
	must(err)
	handlers[1], err = siteHandler(ctx, site, host, second, cfg)
	must(err)
	request := func(handler http.Handler, method, url string, body any, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		var data []byte
		if body != nil {
			var err error
			data, err = json.Marshal(body)
			must(err)
		}
		req := httptest.NewRequest(method, url, bytes.NewReader(data)).WithContext(ctx)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", adminOrigin)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s request returned HTTP %d, expected %d", method, response.Code, status)
		}
		return response
	}
	check := func(html, href, label string) {
		t.Helper()
		before, after := strings.Index(html, "Text ahead of block"), strings.Index(html, "Text after block")
		if before < 0 || after <= before {
			t.Fatal("text around the module block lost its original order")
		}
		for _, secret := range []string{"unknown version secret", "cross-locale secret", "WordPress source secret", "Hidden locale title", "<tag>"} {
			if strings.Contains(html, secret) {
				t.Fatalf("article exposed %q", secret)
			}
		}
		if href == "" {
			for _, omitted := range []string{initialPath, movedPath, "Resource &lt;tag&gt; &amp; tea", "Renamed resource"} {
				if strings.Contains(html, omitted) {
					t.Fatalf("ineligible resource summary exposed %q", omitted)
				}
			}
			return
		}
		if link := `href="` + href + `">` + label + `</a>`; strings.Count(html, link) != 1 || !strings.Contains(html[before:after], link) {
			t.Fatalf("resource link missing or out of order: %s", link)
		}
	}
	const themeMarker = `<main data-theme="module-block-fixture">`
	checkTheme := func(html string, installed bool) {
		t.Helper()
		if strings.Contains(html, themeMarker) != installed {
			t.Fatalf("article did not use its expected theme (installed=%v)", installed)
		}
	}
	themeActive := false
	public := func(path, label string) {
		t.Helper()
		for _, handler := range handlers {
			response := request(handler, http.MethodGet, publicOrigin+sourcePath, nil, nil, http.StatusOK)
			html := response.Body.String()
			checkTheme(html, themeActive)
			check(html, path, label)
		}
	}
	const initialLabel = "Resource &lt;tag&gt; &amp; tea"
	public(initialPath, initialLabel)
	login := request(handlers[0], http.MethodPost, adminOrigin+"/api/v1/session",
		map[string]string{"username": "blocks-operator", "password": password}, nil, http.StatusOK)
	cookies := login.Result().Cookies()
	// The session cookie comes first; the browser's device cookie may follow.
	if len(cookies) == 0 || !strings.Contains(cookies[0].Name, "pressprout") || strings.HasSuffix(cookies[0].Name, "device") {
		t.Fatal("admin login did not issue a session cookie")
	}
	issuePreview := func() preview.Link {
		t.Helper()
		issued := request(handlers[0], http.MethodPost, adminOrigin+"/api/v1/content/"+source.ContentID.String()+"/previews",
			preview.Request{Revision: source.Revision}, cookies[0], http.StatusCreated)
		var grant preview.Link
		must(json.Unmarshal(issued.Body.Bytes(), &grant))
		if !strings.HasPrefix(grant.URL, previewOrigin+"/") {
			t.Fatal("the preview grant did not use the configured private origin")
		}
		return grant
	}
	builtinPreview := issuePreview()
	checkPreview := func(grant preview.Link, installed bool, path, label string) {
		t.Helper()
		response := request(handlers[1], http.MethodGet, grant.URL, nil, nil, http.StatusOK)
		html := response.Body.String()
		checkTheme(html, installed)
		check(html, path, label)
	}
	checkPreview(builtinPreview, false, publicOrigin+initialPath, initialLabel)

	themeSource := filepath.Join(dir, "theme-source")
	must(os.MkdirAll(filepath.Join(themeSource, "templates"), 0700))
	must(os.WriteFile(filepath.Join(themeSource, "theme.json"),
		[]byte(`{"id":"test.module-blocks","version":"1.0.0","theme_api":"1.0.0","entrypoints":["single"]}`), 0600))
	must(os.WriteFile(filepath.Join(themeSource, "templates", "single.html"),
		[]byte(themeMarker+`<h1>{{.Content.Title}}</h1>{{renderBlocks .Content.Blocks}}</main>`), 0600))
	must(run(ctx, "theme", "install", "--themes-dir", cfg.themesDir, "--source", themeSource))
	must(run(ctx, "theme", "activate", "--themes-dir", cfg.themesDir, "--site-id", site.String(),
		"--id", "test.module-blocks", "--version", "1.0.0", "--expected-generation", "0"))
	themeActive = true
	public(initialPath, initialLabel)
	// A designer can use the same working template through --theme-dir or
	// as an installed release. Both paths must identify the renderer that ran.
	localCfg := cfg
	localCfg.themeDir, localCfg.preview, localCfg.traceCapacity = themeSource, "", 1
	local, err := siteHandler(ctx, site, host, second, localCfg)
	must(err)
	checkTheme(request(local, http.MethodGet, publicOrigin+sourcePath, nil, nil, http.StatusOK).Body.String(), true)
	latest := func(h http.Handler, cache, file string) uuid.UUID {
		t.Helper()
		list := request(h, http.MethodGet, adminOrigin+"/api/v1/diagnostics?view=summary", nil, cookies[0], http.StatusOK)
		var result struct {
			Items []diagnostics.Summary `json:"items"`
		}
		must(json.Unmarshal(list.Body.Bytes(), &result))
		if len(result.Items) == 0 {
			t.Fatal("published module article has no request trace")
		}
		summary := result.Items[0]
		detail := request(h, http.MethodGet, adminOrigin+"/api/v1/diagnostics/"+summary.ID.String(), nil, cookies[0], http.StatusOK)
		var trace diagnostics.Trace
		must(json.Unmarshal(detail.Body.Bytes(), &trace))
		if trace.ID != summary.ID || trace.Cache != summary.Cache || !strings.Contains(detail.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("per-request operator endpoint returned a different trace or cache policy")
		}
		if trace.Cache != cache || trace.TemplateSource != file || trace.Revision != source.Revision || trace.SQLCalls == 0 ||
			trace.BlockRenderCalls != 1 || len(trace.BlockRenders) != 1 || trace.OmittedBlocks != 2 {
			t.Fatalf("unexpected module trace for %s: %+v", cache, trace)
		}
		group := trace.BlockRenders[0]
		if group.Module != owner || group.Block != resourcetools.Summary || group.Version != 1 || group.Calls != 1 || group.Failures != 0 {
			t.Fatalf("unexpected compiled block timing: %+v", group)
		}
		return trace.ID
	}
	installedTrace := latest(handlers[0], "bypass_dependencies", "test.module-blocks@1.0.0/templates/single.html")
	localTrace := latest(local, "live_theme", "templates/single.html")
	request(local, http.MethodGet, adminOrigin+"/api/v1/diagnostics/"+installedTrace.String(), nil, cookies[0], http.StatusNotFound)
	request(local, http.MethodHead, publicOrigin+sourcePath, nil, nil, http.StatusOK)
	request(local, http.MethodGet, adminOrigin+"/api/v1/diagnostics/"+localTrace.String(), nil, cookies[0], http.StatusNotFound)
	installedPreview := issuePreview()
	private := func(path, label string) {
		t.Helper()
		checkPreview(builtinPreview, false, path, label)
		checkPreview(installedPreview, true, path, label)
	}
	private(publicOrigin+initialPath, initialLabel)

	toggle("disable")
	public("", "")
	private("", "")
	toggle("enable")
	public(initialPath, initialLabel)
	renamed, err := store.SaveDraft(ctx, storage.SaveDraftInput{ContentID: target.ContentID, TypeID: kind, EditorID: actor,
		ExpectedVersion: target.Version + 1, Title: "Renamed resource", Slug: "changed", Body: []byte("[]")})
	must(err)
	public(initialPath, initialLabel)
	publish(renamed, renamed.Version, movedPath, "public")
	public(movedPath, "Renamed resource")
	publish(renamed, renamed.Version+1, movedPath, "private")
	public("", "")
	private("", "")
	publish(renamed, renamed.Version+2, movedPath, "public")
	public(movedPath, "Renamed resource")
	private(publicOrigin+movedPath, "Renamed resource")
	_, err = store.Trash(ctx, change(renamed.ContentID, renamed.Version+3))
	must(err)
	public("", "")
	private("", "")
}
