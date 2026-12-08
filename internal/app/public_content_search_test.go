package app

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicContentSearchSiteContract(t *testing.T) {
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
	site, host, kind, other, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(db.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "site", Key: "docs", Label: "Docs"}))
	must(db.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: other, Namespace: "site", Key: "news", Label: "News"}))
	makeItem := func(typ uuid.UUID, title, visibility string) storage.Snapshot {
		t.Helper()
		d, err := db.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en", Title: title, Body: []byte("[]")})
		must(err)
		_, err = db.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: d.ContentID, ActorID: actor, ExpectedVersion: 1}, HostID: host, Revision: 1, Visibility: visibility, Path: "/" + d.ContentID.String()})
		must(err)
		return d
	}
	first := makeItem(kind, "searchneedle alpha", "public")
	_ = makeItem(kind, "searchneedle beta", "public")
	_ = makeItem(other, "searchneedle news", "public")
	_ = makeItem(kind, "searchneedle private", "private")
	turnOnModules(t, db, builtinmodules.HeadlessAPI)
	handler, err := siteHandler(ctx, site, host, db, siteConfig{public: "https://public.example", themesDir: t.TempDir()})
	must(err)
	request := func(path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("GET", "https://public.example"+httpserver.ContentAPIPath+path, nil)
		req.Header.Set("If-None-Match", `"old"`)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("search status=%d body=%s", w.Code, w.Body)
		}
		return w
	}
	path := "/search?locale=en&q=searchneedle&type=site%2Fdocs&limit=1"
	w := request(path, 200)
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("ETag") != "" {
		t.Fatal("search response cached")
	}
	var page struct {
		Items []struct {
			Title string `json:"title"`
		} `json:"items"`
		Next string `json:"next_cursor"`
	}
	must(json.Unmarshal(w.Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Items[0].Title != "searchneedle beta" || page.Next == "" {
		t.Fatal("type scope or pagination wrong")
	}
	cursor := page.Next
	w = request(path+"&after="+url.QueryEscape(cursor), 200)
	page.Items = nil
	page.Next = ""
	must(json.Unmarshal(w.Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Items[0].Title != "searchneedle alpha" {
		t.Fatal("missing next keyword page")
	}
	subjectPath := "/search?locale=en&q=what+is+searchneedle&type=site%2Fdocs&limit=1"
	w = request(subjectPath, 200)
	page.Items = nil
	page.Next = ""
	must(json.Unmarshal(w.Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Next == "" {
		t.Fatal("subject fallback did not paginate")
	}
	w = request(subjectPath+"&after="+url.QueryEscape(page.Next), 200)
	page.Items = nil
	page.Next = ""
	must(json.Unmarshal(w.Body.Bytes(), &page))
	if len(page.Items) != 1 || page.Items[0].Title != "searchneedle alpha" {
		t.Fatal("subject fallback cursor changed stream")
	}
	must(db.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: first.ContentID, ActorID: actor, ExpectedVersion: 2}))
	w = request(path+"&after="+url.QueryEscape(cursor), 200)
	request("/search?locale=fr&q=searchneedle", 404)
	request("/search?locale=en&q=searchneedle&mode=hybrid&type=site%2Fdocs", 400)
	page.Items = nil
	page.Next = ""
	must(json.Unmarshal(w.Body.Bytes(), &page))
	if len(page.Items) != 0 {
		t.Fatal("withdrawn hit survived")
	}
}
