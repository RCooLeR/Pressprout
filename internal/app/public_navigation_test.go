package app

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicNavigationSiteContract(t *testing.T) {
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
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "test", Key: "article", Label: "Article"}))
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Public", Body: []byte("[]")})
	must(err)
	_, err = store.SaveNavigationMenu(ctx, site, actor, "en", "primary", 0, []storage.NavigationEntry{{Label: "Article", ContentID: &draft.ContentID}, {Label: "Internal", URL: "/private"}})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 1}, HostID: host, Revision: 1, Visibility: "public", Path: "/visible"})
	must(err)
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	handler, err := siteHandler(ctx, site, host, store, siteConfig{public: "https://public.example", themesDir: t.TempDir()})
	must(err)
	request := func(method, path, tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://public.example"+httpserver.ContentAPIPath+path, nil)
		req.Header.Set("If-None-Match", tag)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, out.Code, out.Body)
		}
		return out
	}
	first := request("GET", "/navigation?locale=en&location=primary", "", 200)
	if !strings.Contains(first.Body.String(), "/visible") || strings.Contains(first.Body.String(), "/private") {
		t.Fatal("incorrect public links")
	}
	tag := first.Header().Get("ETag")
	request("GET", "/navigation?locale=en&location=primary", tag, 304)
	request("GET", "/navigation?locale=en&location=other", "", 404)
	must(store.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 2}))
	after := request("GET", "/navigation?locale=en&location=primary", tag, 200)
	if strings.Contains(after.Body.String(), "/visible") {
		t.Fatal("withdrawn link remained")
	}
}
