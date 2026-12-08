package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicTermContentSiteContract(t *testing.T) {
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
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	actor, err := store.CreateSiteUser(ctx, site, "term-content-operator", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "terms", Key: "article", Label: "Article"}))
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	_, err = store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	term, err := store.RegisterTaxonomyTerm(ctx, storage.TaxonomyTermInput{SiteID: site, Kind: "category", Locale: "en", Label: "Public", Slug: "public"})
	must(err)
	item, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Fixture", Body: []byte(`[]`), TermIDs: []uuid.UUID{term.ID}})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: 1}, HostID: host, Revision: 1, Path: "/term-item", Visibility: "public"})
	must(err)
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	config := siteConfig{public: "https://public.example", themesDir: t.TempDir(), publicContentAPIOrigins: []string{"https://reader.example"}}
	handler, err := siteHandler(ctx, site, host, store, config)
	must(err)
	request := func(method string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, config.public+httpserver.ContentAPIPath+"/content?locale=en&term_id="+term.ID.String(), nil)
		r.Header.Set("Origin", "https://reader.example")
		r.Header.Set("If-None-Match", `"old"`)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s HTTP %d: %s", method, w.Code, w.Body.String())
		}
		return w
	}
	first := request(http.MethodGet, 200)
	var page struct {
		Items []struct {
			ID uuid.UUID `json:"id"`
		} `json:"items"`
	}
	must(json.Unmarshal(first.Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Items[0].ID != item.ContentID {
		t.Fatal("wrong term-filtered site result")
	}
	head := request(http.MethodHead, 200)
	if head.Body.Len() != 0 || head.Header().Get("Cache-Control") != "no-store" || head.Header().Get("ETag") != "" {
		t.Fatal("HEAD cache response changed")
	}
	must(store.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: item.ContentID, ActorID: actor, ExpectedVersion: 2}))
	after := request(http.MethodGet, 200)
	page.Items = nil
	must(json.Unmarshal(after.Body.Bytes(), &page))
	if len(page.Items) != 0 || after.Header().Get("ETag") != "" {
		t.Fatal("withdrawal returned stale article")
	}
}
