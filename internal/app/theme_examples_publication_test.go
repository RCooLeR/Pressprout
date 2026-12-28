package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/net/html"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

// Use actual publications and independent pools, rather than supplying a
// template with an already prepared map of language URLs. No browser script
// runs: all content and choices must arrive in the installed theme's HTML.
func TestThemeExamplesPublicationContract(t *testing.T) {
	_, _, writer, reader := nativeAppStores(t)
	sources := os.Getenv("PRESSPROUT_TEST_THEME_EXAMPLES")
	if sources == "" {
		t.Fatal("the native theme contract requires the prepared example packages")
	}
	for _, name := range []string{"reading-room-react", "field-atlas-vue", "exhibit-bootstrap", "bench-notes-svelte", "signal-desk-htmx"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			site, host, typ := uuid.New(), uuid.New(), uuid.New()
			withoutClosingSlash(t, writer, site)
			actor, err := writer.CreateSiteUser(ctx, site, "publisher", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
			must(err)
			must(writer.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "editorial", Key: "note", Label: "Note"}))
			_, err = writer.SetReadingSettings(ctx, site, host, 0, storage.ReadingSettings{DefaultLocale: "en", Locales: []storage.HomepageLocale{{Locale: "en"}, {Locale: "uk"}, {Locale: "ar"}}})
			must(err)
			body := func(text string) json.RawMessage {
				t.Helper()
				raw, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{
					map[string]any{"id": uuid.NewString(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": text}},
				}})
				must(err)
				return raw
			}
			create := func(locale, title string, group uuid.UUID) storage.Snapshot {
				t.Helper()
				draft, err := writer.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor,
					TranslationGroupID: group, Locale: locale, Title: title, Slug: "native-note", Body: body(title + " body")})
				must(err)
				return draft
			}
			publish := func(item storage.Snapshot, path string) {
				t.Helper()
				status, err := writer.ContentStatus(ctx, site, item.ContentID)
				must(err)
				_, err = writer.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: item.ContentID,
					ActorID: actor, ExpectedVersion: status.Version}, HostID: host, Revision: item.Revision, Path: path, Visibility: "public"})
				must(err)
			}
			en := create("en", "A native publication", uuid.Nil)
			uk := create("uk", "Опублікована нотатка", en.TranslationGroupID)
			ar := create("ar", "مقالة منشورة", en.TranslationGroupID)
			const enPath, arPath = "/native-note", "/ar/native-note"
			ukPath := "/uk/" + url.PathEscape("нотатка")
			publish(en, enPath)
			publish(ar, arPath)
			directory := t.TempDir()
			repo, err := themes.Open(directory)
			must(err)
			release, err := repo.Install(filepath.Join(sources, name))
			must(err)
			_, err = repo.Load(release.Reference)
			must(err)
			// Activation checks the theme's required modules in this subtest's directory; the previous
			// subtest's site handler attached its own, since removed, directory to the shared store.
			writer.UseThemeModules(repo.RequiredModules)
			_, err = writer.SetTheme(ctx, site, 0, &release.Reference)
			must(err)
			const origin = "https://theme.example.test"
			first, err := siteHandler(ctx, site, host, reader, siteConfig{public: origin, themesDir: directory, contentFallbackLocale: "en"})
			must(err)
			second, err := siteHandler(ctx, site, host, writer, siteConfig{public: origin, themesDir: directory, contentFallbackLocale: "en"})
			must(err)
			read := func(handler http.Handler, path string, status int) string {
				t.Helper()
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, origin+path, nil))
				if response.Code != status {
					t.Fatalf("%s: status %d, want %d", path, response.Code, status)
				}
				return response.Body.String()
			}
			choice := func(markup, locale, href string) {
				t.Helper()
				document, err := html.Parse(strings.NewReader(markup))
				must(err)
				found := false
				var walk func(*html.Node)
				walk = func(node *html.Node) {
					if node.Type == html.ElementNode && node.Data == "a" {
						var language, target string
						for _, attribute := range node.Attr {
							switch attribute.Key {
							case "hreflang":
								language = attribute.Val
							case "href":
								target = attribute.Val
							}
						}
						if language == locale {
							if href == "" || target != href {
								t.Fatalf("unexpected %s choice %q, want %q", locale, target, href)
							}
							found = true
						}
					}
					for child := node.FirstChild; child != nil; child = child.NextSibling {
						walk(child)
					}
				}
				walk(document)
				if href != "" && !found {
					t.Fatalf("missing native %s article choice", locale)
				}
			}
			// Warm both independent handlers before the translation exists.
			for _, handler := range []http.Handler{first, second} {
				page := read(handler, enPath, 200)
				choice(page, "uk", "")
				if !strings.Contains(page, "A native publication body") {
					t.Fatal("native text needs client-side rendering")
				}
			}
			publish(uk, ukPath)
			for _, handler := range []http.Handler{first, second} {
				choice(read(handler, enPath, 200), "uk", origin+ukPath)
			}
			status, err := writer.ContentStatus(ctx, site, uk.ContentID)
			must(err)
			correction, err := writer.SaveDraft(ctx, storage.SaveDraftInput{ContentID: uk.ContentID, TypeID: typ, EditorID: actor,
				ExpectedVersion: status.Version, Title: "Unpublished correction sentinel", Slug: "new-note", Body: body("Unpublished correction sentinel")})
			must(err)
			choice(read(first, enPath, 200), "uk", origin+ukPath)
			if strings.Contains(read(second, ukPath, 200), "Unpublished correction sentinel") {
				t.Fatal("an unpublished correction entered the native theme")
			}
			const moved = "/uk/new-note"
			publish(correction, moved)
			for _, handler := range []http.Handler{first, second} {
				choice(read(handler, enPath, 200), "uk", origin+moved)
			}
			arabic := read(first, arPath, 200)
			if !strings.Contains(arabic, `lang="ar"`) || !strings.Contains(arabic, `dir="rtl"`) || !strings.Contains(arabic, "مقالة منشورة body") {
				t.Fatal("native Arabic article lost its content or direction")
			}
			choice(arabic, "uk", origin+moved)
			status, err = writer.ContentStatus(ctx, site, uk.ContentID)
			must(err)
			must(writer.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: uk.ContentID, ActorID: actor, ExpectedVersion: status.Version}))
			for _, handler := range []http.Handler{first, second} {
				choice(read(handler, enPath, 200), "uk", "")
				read(handler, moved, 404)
			}
			selection, err := writer.ThemeStatus(ctx, site)
			must(err)
			if selection.Generation != 1 || selection.Active == nil || *selection.Active != release.Reference {
				t.Fatal("publication changes required replacing or reactivating the theme")
			}
		})
	}
}
