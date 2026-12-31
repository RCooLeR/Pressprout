package httpapi

import (
	"bytes"
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/mp4/mp4test"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TestLivePagePicturesContract covers the ways to take a picture off a live
// page that a withdrawn rendition does not: deleting a file that only the page's
// SEO settings name, and removing a video's poster. Both need the right to
// publish that page. A file stored before uploads had an owner belongs to nobody.
func TestLivePagePicturesContract(t *testing.T) {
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
	installed, err := store.InstallSite(ctx, "live-owner", "fixture-verifier", builtinmodules.Defaults())
	must(err)
	site, garden := installed.SiteID, installed.HostID
	film := uuid.New()
	lesson := uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: lesson, Namespace: "live", Key: "lesson", Label: "Lesson",
		Fields: []storage.FieldDefinition{{ID: film, Key: "film", Kind: "reference", ReferenceEditor: "video", Public: true}}}))

	origin, _ := url.Parse("https://desk.example")
	dir := t.TempDir()
	api, err := New(Config{SiteID: site, HostID: garden, Store: store, AdminOrigin: origin, PublicOrigin: origin, PrivateFilesDir: dir})
	must(err)
	desk := editorialAIRequest(t, &api, origin)
	identity := access.New(store)
	password := uuid.NewString()
	admin, err := identity.CreateUser(ctx, site, "live-admin", password, access.Admin, "", false)
	must(err)
	signIn := func(name string) string {
		t.Helper()
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return session.Token
	}
	adminToken := signIn("live-admin")
	desk(http.MethodPost, "/api/v1/users/roles", adminToken, "", map[string]any{"id": "custom:pictures", "label": "Pictures", "capabilities": []string{"content", "seo", "media"}}, 201)
	desk(http.MethodPost, "/api/v1/users/roles", adminToken, "", map[string]any{"id": "custom:publisher", "label": "Publisher", "capabilities": []string{"content", "seo", "media", "publish"}}, 201)
	account := func(name string, grant storage.Grant) string {
		t.Helper()
		grant.Gardens, grant.AllTypes = []uuid.UUID{garden}, true
		desk(http.MethodPost, "/api/v1/users", adminToken, "", map[string]any{"username": name, "password": password, "grants": []storage.Grant{grant}}, 201)
		return signIn(name)
	}
	korean := account("live-ko", storage.Grant{Role: "custom:pictures", Locales: []string{"ko"}})
	editor := account("live-editor", storage.Grant{Role: "custom:pictures", AllLocales: true})
	publisher := account("live-publisher", storage.Grant{Role: "custom:publisher", AllLocales: true})

	upload := func(token, name string, body []byte) storage.PrivateFileVersion {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, origin.String()+"/api/v1/media/files?name="+name, bytes.NewReader(body))
		r.Header.Set("Origin", origin.String())
		r.Header.Set("Content-Type", "application/octet-stream")
		r.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		var version storage.PrivateFileVersion
		if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &version) != nil {
			t.Fatalf("upload %s: HTTP %d %s", name, w.Code, w.Body)
		}
		return version
	}
	publish := func(slug string, in storage.CreateDraftInput) {
		t.Helper()
		in.SiteID, in.GardenID, in.OwnerID, in.EditorID, in.Locale, in.Title, in.Slug, in.CanSelectPrivateMedia = site, garden, admin, admin, "ko", slug, slug, true
		draft, err := store.CreateDraft(ctx, in)
		must(err)
		_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: admin, ExpectedVersion: draft.Version},
			HostID: garden, Revision: draft.Revision, Path: "/ko/" + slug, Visibility: "public"})
		must(err)
	}

	// A picture that only the SEO settings of a live page name.
	share := upload(korean, "share.png", tinyTestPNG(t, color.RGBA{10, 20, 30, 255}))
	desk(http.MethodPut, "/api/v1/media/versions/"+share.ID.String()+"/featured-rendition", adminToken, "", map[string]any{"enabled": true}, 200)
	body, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{}, "seo": map[string]any{"image_version_id": share.ID}})
	must(err)
	publish("share", storage.CreateDraftInput{TypeID: installed.PageTypeID, Body: body})
	for _, token := range []string{korean, editor} {
		desk(http.MethodDelete, "/api/v1/media/files/"+share.FileID.String(), token, "", nil, 403)
	}
	desk(http.MethodDelete, "/api/v1/media/files/"+share.FileID.String(), publisher, "", nil, 204)

	// Changing either the poster or subtitles of a live video requires publishing rights.
	movie := upload(korean, "film.mp4", mp4test.Movie(mp4test.Options{Width: 320, Height: 180}))
	poster := upload(korean, "poster.png", tinyTestPNG(t, color.RGBA{40, 50, 60, 255}))
	subtitles := upload(korean, "film.vtt", []byte("WEBVTT\n\n00:00.000 --> 00:01.500\nHello\n"))
	desk(http.MethodPut, "/api/v1/media/versions/"+movie.ID.String()+"/public-video", adminToken, "", map[string]any{"enabled": true}, 200)
	desk(http.MethodPut, "/api/v1/media/versions/"+poster.ID.String()+"/inline-rendition", adminToken, "", map[string]any{"enabled": true}, 200)
	companions := "/api/v1/media/versions/" + movie.ID.String() + "/video-companions"
	desk(http.MethodPut, companions, korean, "", map[string]any{"poster_version_id": poster.ID, "subtitles": []any{}}, 200)
	publish("lesson", storage.CreateDraftInput{TypeID: lesson, Body: []byte("[]"),
		Values: []storage.FieldValue{{ID: uuid.New(), FieldID: film, Kind: "reference", State: "scalar", Reference: &movie.ID}}})
	for i, token := range []string{korean, editor} {
		desk(http.MethodPut, companions, token, "", map[string]any{"poster_version_id": nil, "subtitles": []any{}}, 403)
		desk(http.MethodPut, companions, token, "", map[string]any{"poster_version_id": poster.ID,
			"subtitles": []map[string]any{{"version_id": subtitles.ID, "locale": "ko", "label": []string{"Korean", "한국어"}[i]}}}, 403)
	}
	desk(http.MethodPut, companions, publisher, "", map[string]any{"poster_version_id": poster.ID,
		"subtitles": []map[string]any{{"version_id": subtitles.ID, "locale": "ko", "label": "Korean"}}}, 200)
	desk(http.MethodPut, companions, publisher, "", map[string]any{"poster_version_id": nil, "subtitles": []any{}}, 200)

	// Files from before the update have no known uploader.
	old, err := downloads.ImportToGarden(ctx, dir, store, site, garden, uuid.Nil, "old.png", "", bytes.NewReader(tinyTestPNG(t, color.RGBA{70, 80, 90, 255})))
	must(err)
	version := "/api/v1/media/versions/" + old.ID.String()
	desk(http.MethodPut, version+"/description", korean, `"0"`, map[string]any{"description": "Not mine"}, 403)
	desk(http.MethodPut, version+"/editorial", korean, "", map[string]any{"editorial": true}, 403)
	desk(http.MethodDelete, "/api/v1/media/files/"+old.FileID.String(), korean, "", nil, 403)
	desk(http.MethodPut, version+"/texts?locale=ko", korean, `"0"`, map[string]any{"alt": "설명", "caption": ""}, 200)
	desk(http.MethodPut, version+"/description", editor, `"0"`, map[string]any{"description": "Old picture"}, 200)
	desk(http.MethodPut, version+"/editorial", editor, "", map[string]any{"editorial": true}, 200)
	desk(http.MethodDelete, "/api/v1/media/files/"+old.FileID.String(), editor, "", nil, 204)
}
