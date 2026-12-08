package app

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicFieldContentSiteContract(t *testing.T) {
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
	def := storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "site", Key: "documentation", Label: "Docs", Fields: []storage.FieldDefinition{{ID: field, Key: "release", Kind: "text", Public: true, Filterable: true}}}
	must(db.ProvisionType(ctx, def))
	v := "v1"
	draft, err := db.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Current public", Body: []byte("[]"), Values: []storage.FieldValue{{ID: uuid.New(), FieldID: field, Kind: "text", State: "scalar", Text: &v}}})
	must(err)
	_, err = db.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 1}, HostID: host, Revision: 1, Visibility: "public", Path: "/guide"})
	must(err)
	turnOnModules(t, db, builtinmodules.HeadlessAPI)
	h, err := siteHandler(ctx, site, host, db, siteConfig{public: "https://public.example", themesDir: t.TempDir()})
	must(err)
	request := func(tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("GET", "https://public.example"+httpserver.ContentAPIPath+"/content?locale=en&type=site%2Fdocumentation&filter.release=v1", nil)
		req.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("status=%d body=%s", w.Code, w.Body)
		}
		return w
	}
	first := request("", 200)
	var body struct {
		Items []struct {
			Title string `json:"title"`
		} `json:"items"`
	}
	must(json.Unmarshal(first.Body.Bytes(), &body))
	if len(body.Items) != 1 || body.Items[0].Title != "Current public" {
		t.Fatal("public field match missing")
	}
	tag := first.Header().Get("ETag")
	request(tag, 304)
	def.Fields[0].Public = false
	_, err = db.UpdateTypeSchema(ctx, def, 1)
	must(err)
	request(tag, 400)
	def.Fields[0].Public = true
	_, err = db.UpdateTypeSchema(ctx, def, 2)
	must(err)
	request("", 200)
	must(db.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 2}))
	request(tag, 404)
}
