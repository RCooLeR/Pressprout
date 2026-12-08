package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestHeadlessReaderNative runs only in an explicitly provisioned private browser fixture.
func TestHeadlessReaderNative(t *testing.T) {
	browser := os.Getenv("PRESSPROUT_TEST_READER_BROWSER")
	if browser == "" {
		t.Skip("requires the private Chromium fixture")
	}
	reader := os.Getenv("PRESSPROUT_TEST_READER_APP")
	if reader == "" {
		reader = "reading-room-react"
	}
	if reader != "reading-room-react" && reader != "field-notes-vue" {
		t.Fatal("unknown headless reader fixture")
	}
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	db, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer db.Close()
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(db.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "reader", Key: "story", Label: "Story"}))
	settings, err := db.ReadingSettings(ctx, site, host)
	must(err)
	settings.Locales = []storage.HomepageLocale{{Locale: "en", SiteProfile: storage.SiteProfile{SiteTitle: "The Field Notes", Tagline: "Stories for curious minds"}}, {Locale: "uk"}, {Locale: "ar"}, {Locale: "fr"}}
	_, err = db.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	listID := uuid.NewString()
	body := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"` + uuid.NewString() + `","type":"core.paragraph","version":1,"attrs":{"text":"A real public story from the native host."}},{"id":"` + uuid.NewString() + `","type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Careful reading","marks":[{"type":"bold"}]}]}]}}},{"id":"` + listID + `","type":"core.list","version":1,"attrs":{"ordered":false,"items":[{"id":"` + uuid.NewString() + `","content":[{"type":"text","text":"A public list item"}]}]}}],"list_blocks":["` + listID + `"]}`)
	for i := 0; i < 12; i++ {
		filler, err := db.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: fmt.Sprintf("Archive story %02d", i), Slug: fmt.Sprintf("archive-%02d", i), Body: []byte("[]")})
		must(err)
		_, err = db.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: filler.ContentID, ActorID: actor, ExpectedVersion: 1}, HostID: host, Revision: 1, Visibility: "public", Path: fmt.Sprintf("/en/archive-%02d", i)})
		must(err)
	}
	original, err := db.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "A quieter kind of attention", Slug: "attention", Body: body})
	must(err)
	publish := func(item storage.Snapshot, path string) {
		t.Helper()
		_, err := db.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: item.Version}, HostID: host, Revision: item.Revision, Visibility: "public", Path: path})
		must(err)
	}
	publish(original, "/en/attention")
	for _, v := range []struct{ locale, title, path string }{{"uk", "Тиха увага", "/uk/attention"}, {"ar", "انتباه أكثر هدوءاً", "/ar/attention"}} {
		translated, err := db.CreateTranslationDraft(ctx, storage.TranslationDraftInput{SiteID: site, SourceContentID: original.ContentID, SourceRevision: original.Revision, ExpectedSourceVersion: 2, OwnerID: actor, EditorID: actor, Locale: v.locale, Title: v.title, Slug: "attention", Body: body})
		must(err)
		publish(translated, v.path)
	}
	_, err = db.SaveNavigationMenu(ctx, site, actor, "en", "primary", 0, []storage.NavigationEntry{{Label: "Featured story", ContentID: &original.ContentID}, {Label: "External journal", URL: "https://example.org/"}})
	must(err)
	frontend := httptest.NewUnstartedServer(nil)
	defer frontend.Close()
	api := httptest.NewUnstartedServer(nil)
	defer api.Close()
	frontendOrigin := "http://" + frontend.Listener.Addr().String()
	apiOrigin := "http://" + api.Listener.Addr().String()
	turnOnModules(t, db, builtinmodules.HeadlessAPI)
	handler, err := siteHandler(ctx, site, host, db, siteConfig{public: apiOrigin, themesDir: t.TempDir(), publicContentAPIOrigins: []string{frontendOrigin}})
	must(err)
	api.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			http.Error(w, "reader forwarded private credentials", http.StatusBadRequest)
			return
		}
		handler.ServeHTTP(w, r)
	})
	api.Start()
	source, err := filepath.Abs(filepath.Join("..", "..", "examples", "frontends", reader, "public"))
	must(err)
	files := http.FileServer(http.Dir(source))
	frontend.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/config.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprintf(w, "window.PRESSPROUT_PUBLIC_ORIGIN=%q;", apiOrigin)
		case "/__fixture/republish":
			if r.Method != "POST" {
				http.Error(w, "method", 405)
				return
			}
			next, err := db.SaveDraft(ctx, storage.SaveDraftInput{ContentID: original.ContentID, TypeID: kind, EditorID: actor, ExpectedVersion: 2, Title: "A quieter kind of attention, revised", Slug: original.Slug, Body: []byte(`[{"type":"paragraph","text":"A changed published revision from the native CMS."}]`)})
			if err == nil {
				_, err = db.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: next.ContentID, ActorID: actor, ExpectedVersion: next.Version}, HostID: host, Revision: next.Revision, Visibility: "public", Path: "/en/attention"})
			}
			if err != nil {
				http.Error(w, "republish failed", 500)
				return
			}
			w.WriteHeader(204)
		case "/__fixture/withdraw":
			if r.Method != "POST" {
				http.Error(w, "method", 405)
				return
			}
			status, err := db.ContentStatus(ctx, site, original.ContentID)
			if err == nil {
				err = db.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: original.ContentID, ActorID: actor, ExpectedVersion: status.Version})
			}
			if err != nil {
				http.Error(w, "withdraw failed", 500)
				return
			}
			w.WriteHeader(204)
		default:
			files.ServeHTTP(w, r)
		}
	})
	frontend.Start()
	cmd := exec.CommandContext(ctx, "node", browser)
	cmd.Env = append(os.Environ(), "READER_FRONTEND="+frontendOrigin, "READER_API="+apiOrigin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("private browser failed: %v\n%s", err, out)
	}
	t.Logf("%s: %s", reader, out)
}
