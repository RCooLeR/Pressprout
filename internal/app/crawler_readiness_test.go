package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestCrawlerReadinessSiteContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	if err := storage.Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	if err := store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "core", Key: "post", Label: "Post"}); err != nil {
		t.Fatal(err)
	}
	identity := access.New(store)
	password := uuid.NewString()
	if _, err := identity.CreateUser(ctx, site, "readiness-operator", password, access.Admin, "", true); err != nil {
		t.Fatal(err)
	}
	session, err := identity.SignIn(ctx, site, "readiness-operator", password)
	if err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{false, true} {
		config := siteConfig{public: "https://public.example", admin: "https://desk.example", themesDir: t.TempDir()}
		if _, err := store.SetModule(ctx, builtinmodules.HeadlessAPI, enabled); err != nil {
			t.Fatal(err)
		}
		if enabled {
			config.llmsPaths = []string{"/uk/Україна", "/spaced%20path"}
		}
		handler, err := siteHandler(ctx, site, host, store, config)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest("GET", "https://desk.example/api/v1/site/crawler-readiness", nil)
		request.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: session.Token})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != 200 {
			t.Fatalf("runtime wiring: %d %s", response.Code, response.Body)
		}
		var report struct {
			Runtime *struct {
				PublicContentAPI bool `json:"public_content_api"`
				LLMSTXT          bool `json:"llms_txt"`
				Routes           []struct {
					Path string `json:"path"`
				} `json:"configured_routes"`
			} `json:"runtime"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &report); err != nil || report.Runtime == nil || report.Runtime.PublicContentAPI != enabled || report.Runtime.LLMSTXT != enabled || len(report.Runtime.Routes) != len(config.llmsPaths) {
			t.Fatalf("incorrect runtime flags: %s %v", response.Body, err)
		}
	}
}
