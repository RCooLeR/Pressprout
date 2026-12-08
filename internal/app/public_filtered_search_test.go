package app

import (
	"encoding/json"
	"github.com/google/uuid"
	"net/http/httptest"
	"net/url"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"testing"
)

func TestPublicFilteredSearchSiteContract(t *testing.T) {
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
	site, host, kind, actor, field := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	def := storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "site", Key: "docs", Label: "Docs", Fields: []storage.FieldDefinition{{ID: field, Key: "release", Kind: "text", Public: true, Filterable: true}}}
	must(db.ProvisionType(ctx, def))
	publish := func(title, value string) {
		t.Helper()
		d, e := db.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: title, Body: []byte("[]"), Values: []storage.FieldValue{{ID: uuid.New(), FieldID: field, Kind: "text", State: "scalar", Text: &value}}})
		must(e)
		_, e = db.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: d.ContentID, ActorID: actor, ExpectedVersion: 1}, HostID: host, Revision: 1, Visibility: "public", Path: "/" + d.ContentID.String()})
		must(e)
	}
	publish("needle alpha", "v1")
	publish("needle beta", "v1")
	publish("needle excluded", "v2")
	turnOnModules(t, db, builtinmodules.HeadlessAPI)
	h, err := siteHandler(ctx, site, host, db, siteConfig{public: "https://public.example", themesDir: t.TempDir(), publicContentAPIOrigins: []string{"https://front.example"}})
	must(err)
	request := func(method, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://public.example"+httpserver.ContentAPIPath+path, nil)
		req.Header.Set("Origin", "https://front.example")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w
	}
	path := "/search?locale=en&q=needle&type=site%2Fdocs&filter.release=v1&limit=1"
	w := request("GET", path, 200)
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("ETag") != "" || w.Header().Get("Access-Control-Allow-Origin") != "https://front.example" {
		t.Fatal("search response policy")
	}
	var page struct {
		Items []struct {
			Title string `json:"title"`
		} `json:"items"`
		Next string `json:"next_cursor"`
	}
	must(json.Unmarshal(w.Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Items[0].Title == "needle excluded" || page.Next == "" {
		t.Fatalf("filtered first page: %+v", page)
	}
	first := page.Items[0].Title
	cursor := page.Next
	w = request("GET", path+"&after="+url.QueryEscape(cursor), 200)
	page.Items = nil
	page.Next = ""
	must(json.Unmarshal(w.Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Items[0].Title == first || page.Items[0].Title == "needle excluded" {
		t.Fatalf("filtered second page: %+v", page)
	}
	request("GET", "/search?locale=en&q=needle&type=site%2Fdocs&filter.release=v2&limit=1&after="+url.QueryEscape(cursor), 400)
	head := request("HEAD", path, 200)
	if head.Body.Len() != 0 || head.Header().Get("Cache-Control") != "no-store" || head.Header().Get("Access-Control-Allow-Origin") != "https://front.example" {
		t.Fatal("HEAD response policy")
	}
	def.Fields[0].Public = false
	_, err = db.UpdateTypeSchema(ctx, def, 1)
	must(err)
	request("GET", path+"&after="+url.QueryEscape(cursor), 400)
}
