package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestGardenCopyHTTPContract verifies POST /api/v1/gardens/{id}/copy authorization,
// conflict handling, and end-to-end garden duplication across all 3 engines.
func TestGardenCopyHTTPContract(t *testing.T) {
	ctx := t.Context()
	engine, dsn := editorialTestDatabase(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	t.Cleanup(func() { _ = store.Close() })

	installed, err := store.InstallSite(ctx, "s9http-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site := installed.SiteID
	mainHost := installed.HostID
	postType := installed.PostTypeID

	pubOriginURL, _ := url.Parse("https://public.example")
	deskOriginURL, _ := url.Parse("https://desk.example")

	identity := access.New(store)
	adminPwd := "admin-pass-step9-12345"
	adminID, err := identity.CreateUser(ctx, site, "s9http-admin", adminPwd, access.Admin, "", false)
	must(err)
	adminSess, err := identity.SignIn(ctx, site, "s9http-admin", adminPwd)
	must(err)

	apiHandler, err := New(Config{
		SiteID: site, HostID: mainHost, Store: store,
		AdminOrigin: deskOriginURL, PublicOrigin: pubOriginURL,
	})
	must(err)
	deskCall := editorialAIRequest(t, &apiHandler, deskOriginURL)

	// Create Spring 2027 garden + 1 published article.
	var spring27 storage.Garden
	rec := deskCall(http.MethodPost, "/api/v1/gardens", adminSess.Token, "", map[string]any{
		"key": "spring-2027", "name": "Spring 2027", "address": "spring-2027",
		"segments_before_language": 1, "all_types": true,
		"default_locale": "en", "locales": []string{"en", "de"},
	}, 201)
	must(json.Unmarshal(rec.Body.Bytes(), &spring27))

	emptyBody := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, GardenID: spring27.GardenID, TypeID: postType, OwnerID: adminID, EditorID: adminID,
		Locale: "en", Title: "Launch Note", Slug: "launch", Body: emptyBody,
	})
	must(err)
	_, err = store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: adminID, ExpectedVersion: draft.Version},
		HostID: spring27.GardenID, Revision: draft.Revision, Path: "/launch", Visibility: "public",
	})
	must(err)

	// A garden_admin of Spring 2027 MUST get 403 when trying to copy a garden (site-wide Settings required).
	gaPwd := "pass-s9-garden-admin-12345"
	deskCall(http.MethodPost, "/api/v1/users", adminSess.Token, "", map[string]any{
		"username": "s9-ga", "password": gaPwd,
		"grants": []storage.Grant{{Role: "garden_admin", AllGardens: false, Gardens: []uuid.UUID{spring27.GardenID}, AllLocales: true, AllTypes: true}},
	}, 201)
	gaSess, err := identity.SignIn(ctx, site, "s9-ga", gaPwd)
	must(err)
	deskCall(http.MethodPost, "/api/v1/gardens/"+spring27.GardenID.String()+"/copy", gaSess.Token, "", map[string]any{
		"key": "spring-2028", "name": "Spring 2028", "address": "spring-2028", "segments_before_language": 1,
	}, 403)

	// Site admin copies Spring 2027 -> Spring 2028 with publish_copies=true!
	rec = deskCall(http.MethodPost, "/api/v1/gardens/"+spring27.GardenID.String()+"/copy", adminSess.Token, "", map[string]any{
		"key": "spring-2028", "name": "Spring 2028", "address": "spring-2028",
		"segments_before_language": 1, "publish_copies": true,
	}, 201)
	var copied storage.CopyGardenResult
	must(json.Unmarshal(rec.Body.Bytes(), &copied))
	if copied.Garden.Key != "spring-2028" || copied.ArticlesCopied != 1 || copied.ArticlesPublished != 1 {
		t.Fatalf("unexpected copy result: %+v", copied)
	}

	// Duplicate key/address returns 409 Conflict.
	deskCall(http.MethodPost, "/api/v1/gardens/"+spring27.GardenID.String()+"/copy", adminSess.Token, "", map[string]any{
		"key": "spring-2028", "name": "Spring 2028 Again", "address": "spring-2028", "segments_before_language": 1,
	}, 409)
}
