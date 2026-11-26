package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/httpserver"
	"pressprout/internal/rendering"
	"pressprout/internal/storage"
)

func TestArticleSEOFocusHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ, id := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "desk", Key: "article", Label: "Article"}))
	identity := access.New(store)
	password := uuid.NewString()
	login := func(name string, role access.Role, locale string, object uuid.UUID) (uuid.UUID, string) {
		t.Helper()
		user, err := identity.CreateUser(ctx, site, name, password, role, locale, object, role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return user, session.Token
	}
	adminID, admin := login("focus-admin", access.Admin, "", uuid.Nil)
	author, editor := login("focus-editor", access.Translator, "en", id)
	_, reader := login("focus-reader", access.Publisher, "", uuid.Nil)
	_, otherLocale := login("focus-other-locale", access.Translator, "uk", uuid.Nil)
	_, otherObject := login("focus-other-object", access.Translator, "en", uuid.New())
	makeDraft := func(id, group uuid.UUID, locale string) storage.Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, ContentID: id,
			OwnerID: author, EditorID: author, Locale: locale, Slug: "focus-fixture", Title: "Fixture article",
			TranslationGroupID: group, Body: json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`)})
		must(err)
		return draft
	}
	first := makeDraft(id, uuid.Nil, "en")
	sibling := makeDraft(uuid.New(), first.TranslationGroupID, "uk")
	desk, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://reader.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: desk, PublicOrigin: public})
	must(err)
	request := editorialAIRequest(t, &api, desk)
	article := "/api/v1/content/" + id.String()
	path := article + "/seo-focus"
	siblingPath := "/api/v1/content/" + sibling.ContentID.String() + "/seo-focus"
	const phrase = "private fixture focus"
	input := map[string]any{"phrases": []string{phrase}}
	empty := func(reply *httptest.ResponseRecorder, version int64) {
		t.Helper()
		var focus storage.SEOFocus
		must(json.Unmarshal(reply.Body.Bytes(), &focus))
		if focus.Version != version || reply.Header().Get("ETag") != versionTag(version) || focus.Phrases == nil || len(focus.Phrases) != 0 || len(focus.Related) != 0 {
			t.Fatalf("expected empty phrases at version %d, got %s", version, reply.Body)
		}
	}
	request("GET", path, "", "", nil, 401)
	request("GET", path, otherLocale, "", nil, 404)
	request("GET", path, otherObject, "", nil, 404)
	request("GET", siblingPath, editor, "", nil, 404)
	request("PUT", path, otherLocale, versionTag(0), input, 404)
	request("PUT", path, reader, versionTag(0), input, 403)
	empty(request("GET", path, editor, "", nil, 200), 0)
	empty(request("GET", path, reader, "", nil, 200), 0)
	request("PUT", path, editor, "", input, 428)
	request("PUT", path, editor, `W/"0"`, input, 412)
	for _, invalid := range []string{`{}`, `null`, `{"phrases":null}`, `{"phrases":[null]}`, `{"phrases":[1]}`, `{"phrases":[],"extra":true}`, `{"phrases":[],"phrases":[]}`,
		`{"phrases":["one"],"related":null}`, `{"phrases":["one"],"related":["other"]}`, `{"phrases":["one"],"related":[null]}`, `{"phrases":["one"],"related":[[null]]}`} {
		request("PUT", path, editor, versionTag(0), json.RawMessage(invalid), 400)
	}
	request("PUT", path, editor, versionTag(0), map[string]any{"phrases": []string{strings.Repeat("a", 320<<10)}}, 413)
	for _, check := range []struct {
		origin, media string
		status        int
	}{{"https://foreign.example", "application/json", 403}, {desk.String(), "text/plain", 415}} {
		req := httptest.NewRequest(http.MethodPut, desk.String()+path, strings.NewReader(`{"phrases":[]}`))
		req.Header.Set("Origin", check.origin)
		req.Header.Set("Content-Type", check.media)
		req.Header.Set("If-Match", versionTag(0))
		req.AddCookie(&http.Cookie{Name: api.cookie, Value: editor})
		reply := httptest.NewRecorder()
		api.ServeHTTP(reply, req)
		if reply.Code != check.status {
			t.Fatalf("expected %d, got %d", check.status, reply.Code)
		}
	}
	saved := request("PUT", path, editor, versionTag(0), input, 200)
	if saved.Header().Get("ETag") != versionTag(1) || !strings.Contains(saved.Body.String(), phrase) {
		t.Fatal("save did not advance the focus version or return its phrases")
	}
	for _, reply := range []*httptest.ResponseRecorder{
		request("PUT", path, editor, versionTag(0), input, 412),
		request("PUT", path, editor, versionTag(1), input, 200),
		request("GET", path, editor, "", nil, 200),
	} {
		if reply.Body.String() != saved.Body.String() || reply.Header().Get("ETag") != versionTag(1) {
			t.Fatal("retry or read returned a different focus representation")
		}
	}
	const related = "independent editorial target"
	grouped := map[string]any{"phrases": []string{phrase}, "related": [][]string{{related, "another word form"}}}
	groups := request("PUT", path, editor, versionTag(1), grouped, 200)
	legacy := request("PUT", path, editor, versionTag(2), input, 200)
	stale := request("PUT", path, editor, versionTag(1), grouped, 412)
	if groups.Header().Get("ETag") != versionTag(2) || !strings.Contains(groups.Body.String(), related) ||
		legacy.Body.String() != groups.Body.String() || stale.Body.String() != groups.Body.String() {
		t.Fatal("legacy edit or conflict lost a related focus group")
	}
	request("PUT", path, editor, versionTag(2), map[string]any{"phrases": []string{}}, 422)
	empty(request("GET", siblingPath, admin, "", nil, 200), 0)
	for _, target := range []string{article, "/api/v1/seo/drafts"} {
		if reply := request("GET", target, admin, "", nil, 200); strings.Contains(reply.Body.String(), phrase) || strings.Contains(reply.Body.String(), related) {
			t.Fatal("private focus appeared in a general draft representation")
		}
	}
	const publicPath = "/en/focus-fixture"
	publication, err := store.Publish(ctx, storage.PublishInput{
		PublicationChange: storage.PublicationChange{SiteID: site, ContentID: id, ActorID: adminID, ExpectedVersion: first.Version},
		HostID:            host, Path: publicPath, Revision: first.Revision, Visibility: "private",
	})
	must(err)
	verifier, err := access.NewPasswordVerifier(password)
	must(err)
	must(store.SetArticlePassword(ctx, storage.PublicationChange{SiteID: site, ContentID: id, ActorID: adminID, ExpectedVersion: first.Version + 1}, verifier))
	theme, err := rendering.Load("")
	must(err)
	renderProtected := httpserver.NewPasswordArticleRenderer(store, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
		return theme, nil
	}, nil, nil)
	handler, err := httpserver.NewPublicWithThemes(site, host, public.String(), store, func(_ context.Context) (*rendering.Renderer, error) {
		return theme, nil
	}, httpserver.PublicPageOptions{PasswordAccess: httpserver.NewArticlePasswordAccess(site, host, *public, store, renderProtected)})
	must(err)
	getPublic := func(cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, public.String()+publicPath, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		reply := httptest.NewRecorder()
		handler.ServeHTTP(reply, req)
		if strings.Contains(reply.Body.String(), phrase) || strings.Contains(reply.Body.String(), related) {
			t.Fatal("private focus appeared on the public host")
		}
		return reply
	}
	if reply := getPublic(nil); strings.Contains(reply.Body.String(), "Fixture article") {
		t.Fatal("password gate exposed the article before unlock")
	}
	unlock := httptest.NewRequest(http.MethodPost, public.String()+publicPath, strings.NewReader(url.Values{"password": {password}}.Encode()))
	unlock.Header.Set("Origin", public.String())
	unlock.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	unlocked := httptest.NewRecorder()
	handler.ServeHTTP(unlocked, unlock)
	cookies := unlocked.Result().Cookies()
	if unlocked.Code != http.StatusSeeOther || len(cookies) != 1 || strings.Contains(unlocked.Body.String(), phrase) {
		t.Fatalf("expected a reader cookie from unlock, got status %d", unlocked.Code)
	}
	if reply := getPublic(cookies[0]); reply.Code != http.StatusOK || !strings.Contains(reply.Body.String(), "Fixture article") {
		t.Fatalf("expected the unlocked article, got status %d", reply.Code)
	}
	empty(request("PUT", path, editor, versionTag(2), map[string]any{"phrases": []string{}, "related": [][]string{}}, 200), 3)
	t.Run("fully populated escaped selection", func(t *testing.T) {
		// Some export clients ASCII-escape JSON. Exercise the real body limit
		// with every group and variant present at the maximum phrase size.
		groups := make([][]string, storage.MaxSEORelatedTargets+1)
		for i := range groups {
			for variant := range 6 {
				prefix := fmt.Sprintf("%02d%d", i, variant)
				groups[i] = append(groups[i], prefix+strings.Repeat("x", storage.MaxSEOFocusPhraseBytes-len(prefix)))
			}
		}
		raw, err := json.Marshal(map[string]any{"phrases": groups[0], "related": groups[1:]})
		must(err)
		escaped := strings.ReplaceAll(string(raw), "x", `\u0078`)
		reply := request("PUT", path, editor, versionTag(3), json.RawMessage(escaped), 200)
		var saved storage.SEOFocus
		must(json.Unmarshal(reply.Body.Bytes(), &saved))
		if saved.Version != 4 || len(saved.Related) != len(groups)-1 || saved.Related[len(saved.Related)-1][5] != groups[len(groups)-1][5] {
			t.Fatal("maximum-size selection lost the last target or its variants")
		}
	})
	current, err := store.ContentStatus(ctx, site, id)
	must(err)
	if current.DraftRevision != first.Revision || current.PublishedRevision == nil || *current.PublishedRevision != publication.Revision {
		t.Fatal("a focus edit changed the draft or published revision")
	}
}
