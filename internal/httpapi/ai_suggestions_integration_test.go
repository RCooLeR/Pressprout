package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"pressprout/internal/access"
	"pressprout/internal/editorialai"
	"pressprout/internal/storage"
)

func TestEditorialAIHTTPContract(t *testing.T) {
	ctx := t.Context()
	store := editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: typ, Namespace: "qa", Key: "review", Label: "Review"}))
	identity := access.New(store)
	password := uuid.NewString()
	_, err := identity.CreateUser(ctx, site, "review-admin", password, access.Admin, "", uuid.Nil, true)
	must(err)
	create := func(username string, role access.Role, locale string) (uuid.UUID, string) {
		t.Helper()
		id, err := identity.CreateUser(ctx, site, username, password, role, locale, uuid.Nil, false)
		must(err)
		session, err := identity.SignIn(ctx, site, username, password)
		must(err)
		return id, session.Token
	}
	author, authorCookie := create("review-author", access.Translator, "en")
	_, deniedCookie := create("review-publisher", access.Publisher, "")
	_, otherCookie := create("review-other-locale", access.Translator, "uk")
	paragraph, heading := uuid.NewString(), uuid.NewString()
	body := json.RawMessage(`{"format":"pressprout.blocks","version":1,"seo":{"social_title":"Saved social override","twitter_title":"Unselected Twitter override"},"blocks":[{"id":"` + paragraph + `","type":"core.paragraph","version":1,"attrs":{"text":"Selected paragraph"}},{"id":"` + heading + `","type":"core.heading","version":1,"attrs":{"text":"Private heading","level":2}}]}`)
	item, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: typ, OwnerID: author, EditorID: author, Locale: "en", Title: "Review this draft", Slug: "review",
		Body: body,
	})
	must(err)
	origin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	calls := 0
	var captured editorialai.Input
	var providerErr error
	providerValue := "Suggested title"
	var duringProvider func()
	assistant := editorialAITestAssistant(func(_ context.Context, in editorialai.Input) ([]editorialai.Change, error) {
		calls++
		captured = in
		if duringProvider != nil {
			duringProvider()
		}
		return []editorialai.Change{{Field: "title", Value: providerValue}}, providerErr
	})
	api, err := New(Config{TextAssistant: assistant, AssistantRoles: []string{"translator"}, SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: publicOrigin})
	must(err)
	request := editorialAIRequest(t, &api, origin)

	path := "/api/v1/content/" + item.ContentID.String()
	input := map[string]any{"brief": "Improve this title", "fields": []string{"title", "seo_title", "seo_description", "social_title", "block:" + paragraph}}
	request(http.MethodPost, path+"/ai-suggestions", "", versionTag(item.Version), input, 401)
	request(http.MethodPost, path+"/ai-suggestions", deniedCookie, versionTag(item.Version), input, 403)
	request(http.MethodPost, path+"/ai-suggestions", otherCookie, versionTag(item.Version), input, 404)
	request(http.MethodPost, path+"/ai-suggestions", authorCookie, "", input, 428)
	request(http.MethodPost, path+"/ai-suggestions", authorCookie, versionTag(item.Version+1), input, 412)
	if calls != 0 {
		t.Fatal("unauthorized or stale request reached provider")
	}
	before := request(http.MethodGet, path, authorCookie, "", nil, 200)
	var proposal struct {
		Revision int64                `json:"revision"`
		Changes  []editorialai.Change `json:"changes"`
	}
	must(json.Unmarshal(request(http.MethodPost, path+"/ai-suggestions", authorCookie, versionTag(item.Version), input, 200).Body.Bytes(), &proposal))
	if proposal.Revision != item.Revision || !reflect.DeepEqual(proposal.Changes, []editorialai.Change{{Field: "title", Value: "Suggested title"}}) {
		t.Fatalf("unexpected proposal: %+v", proposal)
	}
	want := map[string]string{"title": "Review this draft", "seo_title": "", "seo_description": "", "social_title": "Saved social override", "block:" + paragraph: "Selected paragraph"}
	if calls != 1 || captured.Locale != "en" || captured.Brief != "Improve this title" || !reflect.DeepEqual(captured.Fields, want) {
		t.Fatalf("provider received unexpected selection: %+v", captured)
	}
	after := request(http.MethodGet, path, authorCookie, "", nil, 200)
	if !bytes.Equal(before.Body.Bytes(), after.Body.Bytes()) || before.Header().Get("ETag") != after.Header().Get("ETag") {
		t.Fatal("AI request saved content")
	}
	providerErr = errors.New("private provider endpoint and credential detail")
	failed := request(http.MethodPost, path+"/ai-suggestions", authorCookie, versionTag(item.Version), input, 502)
	if bytes.Contains(failed.Body.Bytes(), []byte("private provider")) {
		t.Fatal("provider error was disclosed")
	}
	providerErr = nil
	// The same locale does not override an explicit object restriction.
	must(identity.ChangeGrant(ctx, site, "review-other-locale", access.Translator, "en", uuid.New()))
	objectSession, err := identity.SignIn(ctx, site, "review-other-locale", password)
	must(err)
	otherCookie = objectSession.Token
	request(http.MethodPost, path+"/ai-suggestions", otherCookie, versionTag(item.Version), input, 404)
	// A heading is selectable independently; no neighboring text is sent.
	request(http.MethodPost, path+"/ai-suggestions", authorCookie, versionTag(item.Version), map[string]any{"brief": "Improve heading", "fields": []string{"title", "block:" + heading}}, 200)
	if !reflect.DeepEqual(captured.Fields, map[string]string{"title": "Review this draft", "block:" + heading: "Private heading"}) {
		t.Fatal("heading selection included neighboring text")
	}
	for _, field := range []string{"block:" + uuid.NewString(), "slug"} {
		request(http.MethodPost, path+"/ai-suggestions", authorCookie, versionTag(item.Version), map[string]any{"brief": "Improve", "fields": []string{field}}, 422)
	}
	legacy, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: author, EditorID: author, Locale: "en", Title: "Legacy", Slug: "legacy", Body: []byte(`[{"type":"paragraph","text":"Legacy opaque text"}]`)})
	must(err)
	request(http.MethodPost, "/api/v1/content/"+legacy.ContentID.String()+"/ai-suggestions", authorCookie, versionTag(legacy.Version), map[string]any{"brief": "Improve", "fields": []string{"block:" + paragraph}}, 422)
	var session map[string]json.RawMessage
	must(json.Unmarshal(request(http.MethodGet, "/api/v1/session", authorCookie, "", nil, 200).Body.Bytes(), &session))
	if len(session["ai_assistance"]) == 0 {
		t.Fatal("allowed account missing AI capability")
	}
	disabled, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: publicOrigin})
	must(err)
	api = disabled
	request(http.MethodPost, path+"/ai-suggestions", authorCookie, versionTag(item.Version), input, 403)
	// Applying just the title uses the ordinary revision-checked save path.
	saved := request(http.MethodPut, path, authorCookie, versionTag(item.Version), map[string]any{"title": "Suggested title", "slug": "review", "body": body}, 200)
	var article article
	must(json.Unmarshal(saved.Body.Bytes(), &article))
	if article.Title != "Suggested title" || article.DraftRevision != item.Revision+1 {
		t.Fatal("ordinary selective save changed unapproved content")
	}
	var originalBody, savedBody any
	must(json.Unmarshal(body, &originalBody))
	must(json.Unmarshal(article.Body, &savedBody))
	if !reflect.DeepEqual(originalBody, savedBody) {
		t.Fatal("selective save changed body")
	}
	api, err = New(Config{TextAssistant: assistant, AssistantRoles: []string{"translator"}, SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: publicOrigin})
	must(err)
	providerValue = "A further suggestion"
	duringProvider = func() {
		request(http.MethodPut, path, authorCookie, saved.Header().Get("ETag"), map[string]any{"title": "Concurrent edit", "slug": "review", "body": body}, 200)
	}
	request(http.MethodPost, path+"/ai-suggestions", authorCookie, saved.Header().Get("ETag"), input, 412)
	current := request(http.MethodGet, path, authorCookie, "", nil, 200)
	duringProvider = func() { must(identity.Revoke(ctx, site, authorCookie)) }
	request(http.MethodPost, path+"/ai-suggestions", authorCookie, current.Header().Get("ETag"), input, 401)
}

type editorialAITestAssistant func(context.Context, editorialai.Input) ([]editorialai.Change, error)

func (f editorialAITestAssistant) Suggest(ctx context.Context, in editorialai.Input) ([]editorialai.Change, error) {
	return f(ctx, in)
}

func editorialAITestStore(t *testing.T) *storage.Store {
	t.Helper()
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("editorial AI HTTP contracts require a disposable database")
	}
	ctx := t.Context()
	database, dsn := os.Getenv("PRESSPROUT_TEST_DATABASE"), os.Getenv("PRESSPROUT_TEST_DSN")
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	if database == "pressprout_review_fixture" && engine == "" {
		engine = storage.PostgreSQL
	}
	if database != "pressprout_review_fixture" && database != "pressprout_editorial_qa" && !regexp.MustCompile(`^ps_[a-f0-9]{32}$`).MatchString(database) {
		t.Fatal("expected a dedicated disposable editorial AI database")
	}
	switch engine {
	case storage.PostgreSQL:
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil || cfg.Host != "127.0.0.1" || cfg.Database != database || len(cfg.Fallbacks) != 0 {
			t.Fatal("expected a disposable loopback PostgreSQL connection")
		}
	case storage.MySQL, storage.MariaDB:
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil || cfg.Net != "tcp" || cfg.DBName != database {
			t.Fatal("expected a disposable MySQL-family test connection")
		}
		if host, _, err := net.SplitHostPort(cfg.Addr); err != nil || host != "127.0.0.1" {
			t.Fatal("expected a loopback MySQL-family test connection")
		}
	default:
		t.Fatal("unsupported editorial AI test engine")
	}
	if err := storage.Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, engine, dsn)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func editorialAIRequest(t *testing.T, api **API, origin *url.URL) func(string, string, string, string, any, int) *httptest.ResponseRecorder {
	t.Helper()
	return func(method, path, token, tag string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		var raw []byte
		if body != nil {
			var err error
			raw, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, origin.String()+path, bytes.NewReader(raw))
		req.Header.Set("Origin", origin.String())
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: token})
		}
		if tag != "" {
			req.Header.Set("If-Match", tag)
		}
		res := httptest.NewRecorder()
		(*api).ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s = HTTP %d, want %d: %s", method, path, res.Code, status, res.Body)
		}
		if res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("editorial AI response was cacheable")
		}
		return res
	}
}
