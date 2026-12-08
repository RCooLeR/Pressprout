package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestWordPressClassicReviewContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || engine == "" || dsn == "" {
		t.Skip("Classic review requires a disposable database")
	}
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
	t.Cleanup(func() { _ = store.Close() })
	site, kind, host := uuid.New(), uuid.New(), uuid.New()
	identity := access.New(store)
	password := uuid.NewString()
	admin, err := identity.CreateUser(ctx, site, "classic-admin", password, access.Admin, "", true)
	must(err)
	editorPassword := uuid.NewString()
	_, err = identity.CreateUser(ctx, site, "other-locale", editorPassword, access.Editor, "uk", false)
	must(err)
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Key: "article", Namespace: "classic", Label: "Article"}))
	create := func(title, html string) storage.Snapshot {
		raw, err := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{map[string]any{
			"id": uuid.New(), "type": "wordpress.source", "version": 1,
			"attrs": map[string]string{"post_id": "10", "source_html": html, "title": title},
		}}})
		must(err)
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: admin, EditorID: admin,
			Locale: "en", Title: title, Slug: "classic", Body: raw})
		must(err)
		return draft
	}
	draft := create("Classic source fixture", "A <strong>first paragraph</strong>.\n\n<h2>Classic heading</h2><ul><li>First item</li></ul>")
	held := create("Held source fixture", "<p>Sample</p><script>window.wordpressClassicUnsafe = true</script>")
	const path = "/en/classic"
	_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID,
		ActorID: admin, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: path, Visibility: "public"})
	must(err)
	status, err := store.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	origin := "http://" + server.Listener.Addr().String()
	handler, err := siteHandler(ctx, site, host, store, siteConfig{admin: origin, public: "https://public.example", preview: "https://preview.example", themesDir: t.TempDir()})
	must(err)
	server.Config.Handler = handler
	server.Start()
	session, err := identity.SignIn(ctx, site, "classic-admin", password)
	must(err)
	restricted, err := identity.SignIn(ctx, site, "other-locale", editorPassword)
	must(err)
	call := func(method, route, token string, version int64, payload any, expected int) []byte {
		t.Helper()
		raw, err := json.Marshal(payload)
		must(err)
		request := httptest.NewRequest(method, origin+route, bytes.NewReader(raw))
		request.Header.Set("Origin", origin)
		request.Header.Set("Content-Type", "application/json")
		if version != 0 {
			request.Header.Set("If-Match", strconv.Quote(strconv.FormatInt(version, 10)))
		}
		request.AddCookie(&http.Cookie{Name: "pressprout_dev", Value: token})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != expected {
			t.Fatalf("%s returned %d instead of %d", method, response.Code, expected)
		}
		return response.Body.Bytes()
	}
	article := "/api/v1/content/" + draft.ContentID.String()
	endpoint := article + "/wordpress-classic-preview"
	call("POST", endpoint, session.Token, 0, nil, 428)
	call("POST", endpoint, session.Token, status.Version+1, nil, 412)
	call("POST", endpoint, restricted.Token, status.Version, nil, 404)
	var preview importer.ClassicReview
	must(json.Unmarshal(call("POST", endpoint, session.Token, status.Version, nil, 200), &preview))
	if preview.Blocks != 3 || preview.Held != "" {
		t.Fatalf("unexpected preview: %d blocks, %s", preview.Blocks, preview.Held)
	}
	afterPreview, err := store.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	if afterPreview.Version != status.Version || afterPreview.DraftRevision != status.DraftRevision {
		t.Fatal("preview wrote a draft")
	}
	if browser := os.Getenv("PRESSPROUT_TEST_CLASSIC_BROWSER"); browser != "" {
		input, err := json.Marshal(map[string]string{"origin": origin, "password": password})
		must(err)
		command := exec.CommandContext(ctx, "node", browser)
		command.Stdin = bytes.NewReader(input)
		if _, err := command.Output(); err != nil {
			if exit, ok := err.(*exec.ExitError); ok {
				t.Log(strings.ReplaceAll(string(exit.Stderr), password, "[redacted]"))
			}
			t.Fatalf("Chromium Classic conversion failed: %v", err)
		}
	} else {
		call("PUT", article, session.Token, status.Version, map[string]any{
			"title": "Editorial local title", "slug": draft.Slug, "body": preview.Body, "values": []any{},
		}, 200)
	}
	var blocked importer.ClassicReview
	must(json.Unmarshal(call("POST", "/api/v1/content/"+held.ContentID.String()+"/wordpress-classic-preview",
		session.Token, held.Version, nil, 200), &blocked))
	if blocked.Held == "" || len(blocked.Body) != 0 {
		t.Fatal("unsupported source was converted")
	}
	current, err := store.ContentStatus(ctx, site, draft.ContentID)
	must(err)
	saved, err := store.GetRevision(ctx, draft.ContentID, kind, current.DraftRevision)
	must(err)
	public, _, err := store.ResolvePublic(ctx, site, host, path)
	must(err)
	if saved.Title != "Editorial local title" || current.DraftRevision <= draft.Revision || public.Revision != draft.Revision ||
		!bytes.Contains(saved.Body, []byte(`"type":"wordpress.source"`)) || !bytes.Contains(saved.Body, []byte(`"type":"core.list"`)) {
		t.Fatal("conversion did not preserve the local title, source or live selection")
	}
}
