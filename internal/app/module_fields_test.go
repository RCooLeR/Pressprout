package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/preview"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestModuleFieldsCLIContract(t *testing.T) {
	ctx, primary, _ := restoreDB(t, true)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const owner, field = "library.resource-tools", "library.reading-time"
	const publicOrigin, adminOrigin, previewOrigin = "https://fields-public.example", "https://fields-desk.example", "https://fields-preview.example"
	const enPath, ukPath = "/en/reading-time", "/uk/reading-time"
	dir := t.TempDir()
	dsnFile, passwordFile := filepath.Join(dir, "db.dsn"), filepath.Join(dir, "operator.credential")
	engine, dsn := os.Getenv("PRESSPROUT_TEST_ENGINE"), os.Getenv("PRESSPROUT_TEST_DSN")
	password := uuid.NewString()
	must(os.WriteFile(dsnFile, []byte(dsn), 0600))
	must(os.WriteFile(passwordFile, []byte(password), 0600))
	run := func(ctx context.Context, args ...string) error {
		base := []string{"pressprout", "--engine", engine, "--dsn-file", dsnFile}
		return Run(ctx, append(base, args...), io.Discard)
	}
	must(run(ctx, "migrate"))
	initiallyEnabled, err := primary.ModuleEnabled(ctx, owner)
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
	toggle := func(action string) {
		t.Helper()
		must(run(ctx, "module", action, "--module", owner))
	}
	toggle("enable")
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	host = plainSite(t, primary, site)
	must(run(ctx, "user", "bootstrap", "--site-id", site.String(), "--username", "fields-operator", "--password-file", passwordFile))
	must(primary.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "library", Key: "resource", Label: "Resource"}))
	replica, err := storage.Open(ctx, storage.Engine(engine), dsn)
	must(err)
	t.Cleanup(func() { _ = replica.Close() })
	cfg := siteConfig{public: publicOrigin, admin: adminOrigin, preview: previewOrigin, themesDir: filepath.Join(dir, "themes")}
	first, err := siteHandler(ctx, site, host, primary, cfg)
	must(err)
	second, err := siteHandler(ctx, site, host, replica, cfg)
	must(err)
	var session *http.Cookie
	request := func(handler http.Handler, method, url string, body any, headers map[string]string, status int) *httptest.ResponseRecorder {
		t.Helper()
		var data []byte
		if body != nil {
			encoded, err := json.Marshal(body)
			must(err)
			data = encoded
		}
		req := httptest.NewRequest(method, url, bytes.NewReader(data)).WithContext(ctx)
		if body != nil {
			req.Header.Set("Origin", adminOrigin)
			req.Header.Set("Content-Type", "application/json")
		}
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		if session != nil && strings.HasPrefix(url, adminOrigin+"/") {
			req.AddCookie(session)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s returned %d, expected %d", method, req.URL.Path, response.Code, status)
		}
		return response
	}
	login := request(first, http.MethodPost, adminOrigin+"/api/v1/session",
		map[string]string{"username": "fields-operator", "password": password}, nil, http.StatusOK)
	cookies := login.Result().Cookies()
	// The session cookie comes first; the browser's device cookie may follow.
	if len(cookies) == 0 || !strings.Contains(cookies[0].Name, "pressprout") || strings.HasSuffix(cookies[0].Name, "device") {
		t.Fatal("admin login did not issue a session cookie")
	}
	session = cookies[0]

	editorFields := func(want int) {
		t.Helper()
		response := request(first, http.MethodGet, adminOrigin+"/api/v1/types/"+kind.String()+"/module-fields", nil, nil, http.StatusOK)
		var result struct {
			Items []storage.EditorialModuleField `json:"items"`
		}
		must(json.Unmarshal(response.Body.Bytes(), &result))
		fields := result.Items
		if len(fields) != want || want > 0 && (fields[0].ID != field || fields[0].Label != "Reading time (minutes)") {
			t.Fatalf("unexpected module fields for the editor: %+v", fields)
		}
	}
	editorFields(1)

	type article struct {
		storage.ContentStatus
		Overrides map[string]int64 `json:"module_overrides"`
	}
	draftBody := func(title, slug, text string) map[string]any {
		return map[string]any{"title": title, "slug": slug, "body": []map[string]string{{"type": "paragraph", "text": text}}}
	}
	base := adminOrigin + "/api/v1/content"
	create := func(locale, text string) article {
		t.Helper()
		body := draftBody("Reading time in "+locale, "reading-time", text)
		body["locale"], body["type_id"] = locale, kind
		response := request(first, http.MethodPost, base, body, nil, http.StatusCreated)
		var result article
		must(json.Unmarshal(response.Body.Bytes(), &result))
		return result
	}
	change := func(method, suffix string, prior article, body any) article {
		t.Helper()
		headers := map[string]string{"If-Match": fmt.Sprintf("\"%d\"", prior.Version)}
		response := request(first, method, base+"/"+prior.ContentID.String()+suffix, body, headers, http.StatusOK)
		var next article
		must(json.Unmarshal(response.Body.Bytes(), &next))
		return next
	}
	publish := func(prior article, path string) article {
		t.Helper()
		return change(http.MethodPost, "/publication", prior, map[string]any{
			"revision": prior.DraftRevision, "path": path, "visibility": "public",
		})
	}
	draftOverride := func(prior article, value *int64) article {
		t.Helper()
		body := draftBody("Reading time in en", "reading-time", strings.Repeat("word ", 401))
		body["module_overrides"] = map[string]*int64{field: value}
		next := change(http.MethodPut, "", prior, body)
		minutes, found := next.Overrides[field]
		if (value != nil) != found || found && minutes != *value {
			t.Fatalf("unexpected stored overrides: %v", next.Overrides)
		}
		return next
	}
	public := func(handler http.Handler, path, tag string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return request(handler, http.MethodGet, publicOrigin+path, nil, map[string]string{"If-None-Match": tag}, status)
	}
	check := func(response *httptest.ResponseRecorder, class, text string) string {
		t.Helper()
		html := response.Body.String()
		marker := `class="` + class + `">`
		if text == "" {
			if strings.Contains(html, marker) {
				t.Fatalf("unexpected module field in %s", class)
			}
		} else if !strings.Contains(html, marker+text+"</") {
			t.Fatalf("module field %s did not render %q", class, text)
		}
		return response.Header().Get("ETag")
	}
	issue := func(article article) preview.Link {
		t.Helper()
		response := request(first, http.MethodPost, base+"/"+article.ContentID.String()+"/previews",
			preview.Request{Revision: article.DraftRevision}, nil, http.StatusCreated)
		var grant preview.Link
		must(json.Unmarshal(response.Body.Bytes(), &grant))
		if !strings.HasPrefix(grant.URL, previewOrigin+"/") {
			t.Fatal("preview link escaped the private origin")
		}
		return grant
	}
	private := func(grant preview.Link, class, want string) {
		t.Helper()
		response := request(second, http.MethodGet, grant.URL, nil, nil, http.StatusOK)
		if !strings.Contains(response.Header().Get("Cache-Control"), "no-store") || response.Header().Get("ETag") != "" {
			t.Fatal("private preview is cacheable")
		}
		check(response, class, want)
	}
	rebuild := func() {
		t.Helper()
		must(run(ctx, "module", "rebuild", "--consumer", resourcetools.Projection, "--site-id", site.String()))
	}

	en := publish(create("en", "one word"), enPath)
	publishedPreview := issue(en)
	uk := publish(create("uk", strings.Repeat("слово ", 201)), ukPath)
	initialTags := make([]string, 2)
	instances := []http.Handler{first, second}
	for i, handler := range instances {
		initialTags[i] = check(public(handler, enPath, "", http.StatusOK), "reading-time", "")
		if initialTags[i] == "" {
			t.Fatal("public response did not provide an entity tag")
		}
		public(handler, enPath, initialTags[i], http.StatusNotModified)
	}
	private(publishedPreview, "reading-time", "")

	rebuild()
	for i, handler := range instances {
		updatedTag := check(public(handler, enPath, initialTags[i], http.StatusOK), "reading-time", "1 minute to read")
		if updatedTag == "" || updatedTag == initialTags[i] {
			t.Fatal("projection rebuild did not change the cached public representation")
		}
		public(handler, enPath, updatedTag, http.StatusNotModified)
		check(public(handler, ukPath, "", http.StatusOK), "reading-time", "2 хвилини читання")
	}
	private(publishedPreview, "reading-time", "1 minute to read")
	private(issue(uk), "reading-time", "2 хвилини читання")

	override := int64(12)
	en = draftOverride(en, &override)
	overridePreview := issue(en)
	private(overridePreview, "reading-time", "12 minutes to read")
	check(public(second, enPath, "", http.StatusOK), "reading-time", "1 minute to read")
	en = publish(en, enPath)
	rebuild()
	for _, handler := range instances {
		check(public(handler, enPath, "", http.StatusOK), "reading-time", "12 minutes to read")
	}
	private(publishedPreview, "reading-time", "")

	en = draftOverride(en, nil)
	clearPreview := issue(en)
	private(clearPreview, "reading-time", "")
	check(public(second, enPath, "", http.StatusOK), "reading-time", "12 minutes to read")
	en = publish(en, enPath)
	check(public(first, enPath, "", http.StatusOK), "reading-time", "")
	rebuild()
	check(public(second, enPath, "", http.StatusOK), "reading-time", "3 minutes to read")
	private(clearPreview, "reading-time", "3 minutes to read")
	private(overridePreview, "reading-time", "12 minutes to read")

	toggle("disable")
	editorFields(0)
	for _, handler := range instances {
		check(public(handler, enPath, "", http.StatusOK), "reading-time", "")
	}
	private(clearPreview, "reading-time", "")
	private(overridePreview, "reading-time", "")
	toggle("enable")
	editorFields(1)
	check(public(second, enPath, "", http.StatusOK), "reading-time", "3 minutes to read")
	private(overridePreview, "reading-time", "12 minutes to read")

	source := filepath.Join(dir, "theme-source")
	must(os.MkdirAll(filepath.Join(source, "templates"), 0700))
	must(os.WriteFile(filepath.Join(source, "theme.json"),
		[]byte(`{"id":"test.module-fields","version":"1.0.0","theme_api":"1.0.0","entrypoints":["single"]}`), 0600))
	must(os.WriteFile(filepath.Join(source, "templates", "single.html"),
		[]byte(`<main><h1>{{.Content.Title}}</h1>{{with index .Content.ModuleFields "library.reading-time"}}<p class="custom-minutes">{{.}}</p>{{end}}</main>`), 0600))
	must(run(ctx, "theme", "install", "--themes-dir", cfg.themesDir, "--source", source))
	must(run(ctx, "theme", "activate", "--themes-dir", cfg.themesDir, "--site-id", site.String(),
		"--id", "test.module-fields", "--version", "1.0.0", "--expected-generation", "0"))
	for _, handler := range instances {
		check(public(handler, enPath, "", http.StatusOK), "custom-minutes", "3")
		check(public(handler, ukPath, "", http.StatusOK), "custom-minutes", "2")
	}
	private(issue(en), "custom-minutes", "3")
}
