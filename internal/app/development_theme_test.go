package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

func preparedThemeFixture(t *testing.T) (string, string) {
	t.Helper()
	source := t.TempDir()
	for name, body := range map[string]string{
		"theme.json":            `{"id":"studio.preview","version":"1.0.0","theme_api":"1.0.0","entrypoints":["single"],"assets":{"site":"assets/site.css"}}`,
		"templates/single.html": `<html><head><link rel="stylesheet" href="{{asset "site"}}"></head><body>Prepared {{.Content.Title}}</body></html>`,
		"assets/site.css":       "body{color:red}",
	} {
		file := filepath.Join(source, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return source, t.TempDir()
}

func preparedThemeEdit(t *testing.T, source, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(source, filepath.FromSlash(name)), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func preparedThemeAssetLink(t *testing.T, body string) string {
	t.Helper()
	match := regexp.MustCompile(`href="([^"]+)"`).FindStringSubmatch(body)
	if len(match) != 2 || !strings.HasPrefix(match[1], themes.AssetPrefix) {
		t.Fatalf("missing package asset URL: %s", body)
	}
	return match[1]
}

func TestPreparedThemeDevelopmentFlagValidation(t *testing.T) {
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"--theme-source", "source", "--theme-dir", "directory"}, "theme-dir and theme-source are mutually exclusive"},
		{[]string{"--theme-source", "source", "--theme-dir", "directory", "--watch-theme"}, "theme-dir and theme-source are mutually exclusive"},
		{[]string{"--watch-theme"}, "watch-theme requires theme-dir or theme-source"},
	} {
		t.Run(strings.Join(test.args, " "), func(t *testing.T) {
			var output bytes.Buffer
			err := Run(t.Context(), append([]string{"pressprout", "serve"}, test.args...), &output)
			if err == nil || err.Error() != test.want {
				t.Fatalf("CLI did not reject configuration before database access: %v", err)
			}
		})
	}
	for _, configuration := range []struct {
		directory, source string
		watch             bool
	}{{"", "source", false}, {"", "source", true}, {"directory", "", true}, {"", "", false}} {
		if err := validateDevelopmentTheme(configuration.directory, configuration.source, configuration.watch); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPreparedThemeDevelopmentWatchCallback(t *testing.T) {
	source, directory := preparedThemeFixture(t)
	repo, err := themes.Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	development, err := repo.NewDevelopment(source)
	if err != nil {
		t.Fatal(err)
	}
	watch := newLocalThemeWatch("", development.Renderer())
	watch.load = development.Reload
	now := time.Now()
	watch.now = func() time.Time { return now }
	watch.next = now.Add(time.Second)
	rejected := 0
	watch.rejected = func(context.Context, error) { rejected++ }
	render := func(wantCSS string) string {
		t.Helper()
		renderer, err := watch.theme(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var body bytes.Buffer
		if err := renderer.Render(&body, rendering.Page{Locale: "en", Title: "Watch"}); err != nil {
			t.Fatal(err)
		}
		link := preparedThemeAssetLink(t, body.String())
		response := httptest.NewRecorder()
		development.ServeHTTP(response, httptest.NewRequest("GET", link, nil))
		if response.Code != 200 || response.Body.String() != wantCSS {
			t.Fatalf("renderer/assets diverged: %d %s", response.Code, response.Body)
		}
		return link
	}
	first := render("body{color:red}")
	preparedThemeEdit(t, source, "assets/site.css", "body{color:blue}")
	if link := render("body{color:red}"); link != first {
		t.Fatal("watch ignored polling bound")
	}
	now = now.Add(2 * time.Second)
	second := render("body{color:blue}")
	if first == second {
		t.Fatal("watch did not select new fingerprint")
	}
	preparedThemeEdit(t, source, "templates/single.html", "{{")
	preparedThemeEdit(t, source, "assets/site.css", "body{color:green}")
	now = now.Add(2 * time.Second)
	if link := render("body{color:blue}"); link != second || rejected != 1 {
		t.Fatal("rejected watch candidate changed renderer/assets")
	}
	now = now.Add(2 * time.Second)
	render("body{color:blue}")
	if rejected != 1 {
		t.Fatal("identical error logged repeatedly")
	}
}

// TestPreparedThemeDevelopmentContract uses the harness-managed disposable DB.
// It exercises siteHandler's real public routing and watch callback selection.
func TestPreparedThemeDevelopmentContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, store, site)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "core", Key: "article", Label: "Article"}))
	body := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"Published body"}}]}`)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Public guide", Slug: "guide", Body: body})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: "/guide", Visibility: "public"})
	must(err)
	source, directory := preparedThemeFixture(t)
	config := siteConfig{public: "https://public.example", themeSource: source, themesDir: directory, watchTheme: true}
	handler, err := siteHandler(ctx, site, host, store, config)
	must(err)
	request := func(target string, want int) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, config.public+target, nil))
		if response.Code != want {
			t.Fatalf("%s: %d %s", target, response.Code, response.Body)
		}
		return response
	}
	firstPage := request("/guide", 200).Body.String()
	if !strings.Contains(firstPage, "Prepared Public guide") {
		t.Fatal("prepared renderer not selected", firstPage)
	}
	first := preparedThemeAssetLink(t, firstPage)
	if css := request(first, 200).Body.String(); css != "body{color:red}" {
		t.Fatal("prepared asset not mounted", css)
	}
	preparedThemeEdit(t, source, "assets/site.css", "body{color:blue}")
	// Production polling has no test clock; cross its documented one-second bound.
	time.Sleep(1100 * time.Millisecond)
	second := preparedThemeAssetLink(t, request("/guide", 200).Body.String())
	if second == first || request(second, 200).Body.String() != "body{color:blue}" {
		t.Fatal("site did not mount watched candidate assets")
	}
	preparedThemeEdit(t, source, "templates/single.html", "{{")
	preparedThemeEdit(t, source, "assets/site.css", "body{color:green}")
	time.Sleep(1100 * time.Millisecond)
	if link := preparedThemeAssetLink(t, request("/guide", 200).Body.String()); link != second || request(second, 200).Body.String() != "body{color:blue}" {
		t.Fatal("site rejected candidate did not preserve previous pair")
	}
	if lenEntries, err := os.ReadDir(directory); err != nil || len(lenEntries) != 0 {
		t.Fatal("serve installed prepared package", err)
	}
	// Restrictions apply to prepared sources just as they do to bare local themes.
	config.admin = "https://admin.example"
	config.preview = "https://preview.example"
	preparedThemeEdit(t, source, "templates/single.html", `{{.Content.Title}}`)
	if _, err := siteHandler(ctx, site, host, store, config); err == nil || !strings.Contains(err.Error(), "draft previews require the built-in theme or an installed theme release") {
		t.Fatalf("prepared source allowed private draft previews: %v", err)
	}
}
