package httpapi

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/access"
	"pressprout/internal/storage"
)

func TestCrawlerReadinessHTTPContract(t *testing.T) {
	store, ctx := editorialAITestStore(t), t.Context()
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	if err := store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "core", Key: "post", Label: "Post"}); err != nil {
		t.Fatal(err)
	}
	identity := access.New(store)
	login := func(name string, role access.Role, locale string) string {
		t.Helper()
		password := uuid.NewString()
		if _, err := identity.CreateUser(ctx, site, name, password, role, locale, uuid.Nil, role == access.Admin); err != nil {
			t.Fatal(err)
		}
		session, err := identity.SignIn(ctx, site, name, password)
		if err != nil {
			t.Fatal(err)
		}
		return session.Token
	}
	operator := login("readiness-operator", access.Admin, "")
	editor := login("readiness-editor", access.Editor, "en")
	publisher := login("readiness-publisher", access.Publisher, "")
	scoped := login("readiness-scoped", access.Translator, "uk")
	origin, _ := url.Parse("https://desk.example")
	public, _ := url.Parse("https://public.example")
	config := Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: public}
	api, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	request := editorialAIRequest(t, &api, origin)
	const path = "/api/v1/site/crawler-readiness"
	request("GET", path, "", "", nil, 401)
	for _, token := range []string{editor, publisher, scoped} {
		request("GET", path, token, "", nil, 403)
	}
	request("GET", path+"?", operator, "", nil, 400)
	request("GET", path+"?origin=https://other.test", operator, "", nil, 400)
	request("POST", path, operator, "", nil, 405)
	var report crawlerReadinessResponse
	if err := json.Unmarshal(request("GET", path, operator, "", nil, 200).Body.Bytes(), &report); err != nil || report.Runtime != nil {
		t.Fatalf("unreported runtime %+v %v", report, err)
	}
	config.CrawlerReadiness = &CrawlerReadinessConfig{}
	api, err = New(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(request("GET", path, operator, "", nil, 200).Body.Bytes(), &report); err != nil || report.Runtime == nil || report.Runtime.PublicContentAPI {
		t.Fatalf("disabled runtime %+v %v", report, err)
	}
	config.CrawlerReadiness = &CrawlerReadinessConfig{PublicContentAPI: true, LLMSTXT: true, SelectedPaths: []string{"/missing-configured-route"}}
	api, err = New(config)
	if err != nil {
		t.Fatal(err)
	}
	config.CrawlerReadiness.SelectedPaths[0] = "/mutated"
	if err := json.Unmarshal(request("GET", path, operator, "", nil, 200).Body.Bytes(), &report); err != nil || report.Runtime == nil || len(report.Runtime.ConfiguredRoutes) != 1 || report.Runtime.ConfiguredRoutes[0].Path != "/missing-configured-route" {
		t.Fatalf("enabled runtime %+v %v", report, err)
	}
	before, err := store.SiteSEOSettings(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	request("GET", path, operator, "", nil, 200)
	after, err := store.SiteSEOSettings(ctx, site)
	if err != nil || before.Version != after.Version || !before.Settings.Equal(after.Settings) {
		t.Fatal("readiness changed saved SEO settings")
	}
}
