package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/operationcatalog"
)

type moduleSwitches map[string]bool

func (m moduleSwitches) ModuleOn(_ context.Context, id string) bool { return m[id] }

// Every operation whose OpenAPI classification names a built-in module is
// wrapped: while the module is off it answers 404 module_disabled before its
// handler runs. Core operations are never wrapped.
func TestModuleRouteGate(t *testing.T) {
	catalog, err := OperationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	switches := moduleSwitches{}
	mux := &operationMux{editorialMux: http.NewServeMux(), catalog: catalog, modules: switches}
	tagged, core := 0, 0
	for _, operation := range catalog.Operations() {
		mux.HandleFunc(operation.Pattern(), func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
		path := regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(operation.Path, "x")
		request := func() *httptest.ResponseRecorder {
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, httptest.NewRequest(operation.Method, operationcatalog.BasePath+path, nil))
			return response
		}
		module := operation.Metadata.Module
		if module == "" {
			core++
			if response := request(); response.Code != http.StatusTeapot {
				t.Fatalf("core operation %s was gated: %d", operation.ID, response.Code)
			}
			continue
		}
		tagged++
		switches[module] = false
		if response := request(); response.Code != http.StatusNotFound || !strings.Contains(response.Body.String(), "urn:pressprout:problem:module_disabled") {
			t.Fatalf("%s with %s off: %d %s", operation.ID, module, response.Code, response.Body)
		}
		switches[module] = true
		if response := request(); response.Code != http.StatusTeapot {
			t.Fatalf("%s with %s on: %d", operation.ID, module, response.Code)
		}
	}
	if tagged < 130 || core < 200 {
		t.Fatalf("module operations %d, core operations %d", tagged, core)
	}
}

// The catalog's own module tags cannot show that one is missing, so this table
// states independently which operations a switch must stop.
func TestModuleOperationOwnership(t *testing.T) {
	catalog, err := OperationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	domains := map[operationcatalog.Domain]string{
		"ai": builtinmodules.AIAssistant, "comments": builtinmodules.Discussion, "consent": builtinmodules.Consent,
		"downloads": builtinmodules.Downloads, "forms": builtinmodules.Forms, "imports": builtinmodules.Import,
		"measurement": builtinmodules.Consent, "network": builtinmodules.Network, "quality": builtinmodules.Quality,
	}
	operations := map[string]string{"createMediaPackage": builtinmodules.Downloads}
	for _, operation := range catalog.Operations() {
		want, owned := operations[operation.ID]
		if !owned {
			want, owned = domains[operation.Metadata.Domain]
		}
		if owned && operation.Metadata.Module != want {
			t.Errorf("%s belongs to %q, want %q", operation.ID, operation.Metadata.Module, want)
		}
		delete(operations, operation.ID)
	}
	if len(operations) != 0 {
		t.Errorf("operations missing from the catalog: %v", operations)
	}
}

// The machine operations of an off module leave agent tool lists and key
// scopes; each names the module its desk route names.
func TestModuleMachineOperations(t *testing.T) {
	catalog, err := OperationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range catalog.Operations() {
		if relation := operation.Metadata.AdminMCPRelation; relation != nil {
			if got := machineops.ModuleOf(relation.Tool); got != operation.Metadata.Module {
				t.Errorf("machine operation %s belongs to %q, its route %s to %q", relation.Tool, got, operation.ID, operation.Metadata.Module)
			}
		}
	}
}

// TestBuiltinModuleHTTPContract covers Settings › Modules, the session's module
// list and the 404 module_disabled answer of a switched-off module's routes,
// including integration-key calls while the api-keys module is off.
func TestBuiltinModuleHTTPContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	identity := access.New(store)
	login := func(name string, role access.Role) string {
		t.Helper()
		password := uuid.NewString()
		_, err := identity.CreateUser(ctx, site, name, password, role, "", role == access.Admin)
		must(err)
		session, err := identity.SignIn(ctx, site, name, password)
		must(err)
		return session.Token
	}
	admin, editor := login("modules-admin", access.Admin), login("modules-editor", access.Editor)
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: store, AdminOrigin: origin, PublicOrigin: origin,
		ModuleConfigured: func(id string) bool { return id != builtinmodules.Downloads }})
	must(err)
	request := editorialAIRequest(t, &api, origin)
	type listedModule struct {
		ID           string   `json:"id"`
		On           bool     `json:"on"`
		Configured   bool     `json:"configured"`
		Default      bool     `json:"default"`
		Dependencies []string `json:"dependencies"`
		ServerConfig []string `json:"server_config"`
	}
	type listedCompiled struct {
		ID      string `json:"id"`
		Kind    string `json:"kind"`
		Enabled bool   `json:"enabled"`
	}
	type listed struct {
		Modules  []listedModule   `json:"modules"`
		Compiled []listedCompiled `json:"compiled"`
	}
	read := func(reply *httptest.ResponseRecorder) listed {
		t.Helper()
		var out listed
		must(json.Unmarshal(reply.Body.Bytes(), &out))
		return out
	}
	request("GET", "/api/v1/site/modules", "", "", nil, 401)
	request("GET", "/api/v1/site/modules", editor, "", nil, 403)
	request("PUT", "/api/v1/site/modules/forms", editor, "", map[string]bool{"on": false}, 403)
	list := read(request("GET", "/api/v1/site/modules", admin, "", nil, 200))
	if len(list.Modules) != len(builtinmodules.All()) {
		t.Fatalf("listed %d modules", len(list.Modules))
	}
	for _, m := range list.Modules {
		switch m.ID {
		case builtinmodules.Downloads:
			if !m.On || m.Configured || !slices.Equal(m.ServerConfig, []string{"private-files-dir"}) {
				t.Fatalf("downloads %+v", m)
			}
		case builtinmodules.Agents:
			if !slices.Equal(m.Dependencies, []string{builtinmodules.APIKeys}) || m.Default {
				t.Fatalf("agents %+v", m)
			}
		case builtinmodules.HeadlessAPI, builtinmodules.Sections, builtinmodules.Announcements:
			if m.On {
				t.Fatalf("%s is on after the migration", m.ID)
			}
		}
	}
	if !slices.ContainsFunc(list.Compiled, func(c listedCompiled) bool {
		return c.ID == "core.content" && c.Kind == "host" && c.Enabled
	}) {
		t.Fatalf("compiled modules %+v", list.Compiled)
	}
	session := func() []string {
		t.Helper()
		var out struct {
			Modules []string `json:"modules"`
		}
		must(json.Unmarshal(request("GET", "/api/v1/session", editor, "", nil, 200).Body.Bytes(), &out))
		return out.Modules
	}
	if modules := session(); !slices.Contains(modules, builtinmodules.Forms) || slices.Contains(modules, builtinmodules.Sections) {
		t.Fatalf("session modules %v", modules)
	}
	request("PUT", "/api/v1/site/modules/blog", admin, "", map[string]bool{"on": true}, 404)
	request("PUT", "/api/v1/site/modules/forms", admin, "", map[string]any{}, 422)
	if body := request("PUT", "/api/v1/site/modules/api-keys", admin, "", map[string]bool{"on": false}, 409).Body.String(); !strings.Contains(body, "module-required") {
		t.Fatalf("api-keys off while agents is on: %s", body)
	}
	list = read(request("PUT", "/api/v1/site/modules/forms", admin, "", map[string]bool{"on": false}, 200))
	if i := slices.IndexFunc(list.Modules, func(m listedModule) bool {
		return m.ID == builtinmodules.Forms
	}); list.Modules[i].On {
		t.Fatal("forms is still on")
	}
	if slices.Contains(session(), builtinmodules.Forms) {
		t.Fatal("the session still lists forms")
	}

	// A switched-off module's desk routes answer 404 module_disabled; core routes do not.
	off := func(path string) {
		t.Helper()
		if body := request("GET", path, admin, "", nil, 404).Body.String(); !strings.Contains(body, "module_disabled") {
			t.Fatalf("%s: %s", path, body)
		}
	}
	off("/api/v1/form-submissions")
	off("/api/v1/form-submissions.csv")
	off("/api/v1/forms")
	off("/api/v1/recaptcha/settings")
	for method, path := range map[string]string{"PUT": "/api/v1/forms/contact", "DELETE": "/api/v1/forms/contact", "POST": "/api/v1/forms/contact/disable"} {
		if body := request(method, path, admin, "", map[string]any{"expected_version": 1}, 404).Body.String(); !strings.Contains(body, "module_disabled") {
			t.Fatalf("%s %s with forms off: %s", method, path, body)
		}
	}
	t.Run("announcements", func(t *testing.T) {
		const path = "/api/v1/site/announcements"
		const report = "/api/v1/analytics/announcements"
		off(path)
		off(report)
		request("PUT", "/api/v1/site/modules/announcements", admin, "", map[string]bool{"on": true}, 200)
		request("GET", path, "", "", nil, 401)
		request("GET", path, editor, "", nil, 403)
		request("GET", report, "", "", nil, 401)
		request("GET", report, editor, "", nil, 403)
		request("GET", report+"?from=bad", admin, "", nil, 422)
		request("GET", report+"?to=today&to=yesterday", admin, "", nil, 422)
		if reply := request("GET", path, admin, "", nil, 200); reply.Header().Get("ETag") != versionTag(0) {
			t.Fatal("missing initial announcements version")
		}
		body := map[string]any{"items": []map[string]any{{"message": "Launch", "placement": "bar", "enabled": true}}}
		request("PUT", path, editor, versionTag(0), body, 403)
		request("PUT", path, admin, "", body, 428)
		request("PUT", path, admin, versionTag(0), map[string]any{}, 422)
		request("PUT", path, admin, versionTag(0), body, 200)
		request("PUT", path, admin, versionTag(0), body, 409)
		request("PUT", path, admin, versionTag(1), body, 200)
		request("PUT", path, admin, versionTag(1), body, 409)
		reply := request("GET", path, admin, "", nil, 200)
		if reply.Header().Get("ETag") != versionTag(2) || !strings.Contains(reply.Body.String(), "Launch") ||
			!strings.Contains(reply.Body.String(), `"id":`) || !strings.Contains(reply.Body.String(), `"statistics":{}`) {
			t.Fatal("lost announcement or wrong version")
		}
		daily := request("GET", report, admin, "", nil, 200)
		if !strings.Contains(daily.Body.String(), `"label":"Launch"`) || !strings.Contains(daily.Body.String(), `"days":[]`) ||
			strings.Contains(daily.Body.String(), `"message"`) || !strings.Contains(daily.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("unexpected announcement report: %s", daily.Body)
		}
		request("PUT", "/api/v1/site/modules/analytics", admin, "", map[string]bool{"on": false}, 200)
		off(report)
		if strings.Contains(request("GET", path, admin, "", nil, 200).Body.String(), `"statistics"`) {
			t.Fatal("statistics exposed with analytics off")
		}
		request("PUT", "/api/v1/site/modules/analytics", admin, "", map[string]bool{"on": true}, 200)
		request("PUT", "/api/v1/site/modules/announcements", admin, "", map[string]bool{"on": false}, 200)
		off(path)
	})
	for _, module := range []string{builtinmodules.Discussion, builtinmodules.Quality, builtinmodules.Downloads, builtinmodules.Analytics, builtinmodules.Consent} {
		_, err := store.SetModule(ctx, module, false)
		must(err)
	}
	off("/api/v1/site/discussion")
	off("/api/v1/quality")
	off("/api/v1/downloads/packages")
	off("/api/v1/analytics/overview")
	off("/api/v1/consent/settings")
	off("/api/v1/measurement/settings")
	request("GET", "/api/v1/site/general", admin, "", nil, 200)
	_, err = store.SetModule(ctx, builtinmodules.Analytics, true)
	must(err)
	request("GET", "/api/v1/analytics/overview", admin, "", nil, 200)

	// Integration keys are the api-keys module: every key call answers 404 while it is off.
	keyed := func(status int) string {
		t.Helper()
		req := httptest.NewRequest("GET", origin.String()+"/api/v1/analytics/summary", nil)
		req.Header.Set("Authorization", "Bearer pp_invalid")
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("key call: %d %s", res.Code, res.Body)
		}
		return res.Body.String()
	}
	keyed(http.StatusUnauthorized)
	_, err = store.SetModule(ctx, builtinmodules.Agents, false)
	must(err)
	list = read(request("PUT", "/api/v1/site/modules/api-keys", admin, "", map[string]bool{"on": false}, 200))
	if body := keyed(http.StatusNotFound); !strings.Contains(body, "module_disabled") {
		t.Fatalf("key call with api-keys off: %s", body)
	}
	off("/api/v1/session/integration-keys")
	if body := request("PUT", "/api/v1/site/modules/agents", admin, "", map[string]bool{"on": true}, 409).Body.String(); !strings.Contains(body, "module-required") {
		t.Fatalf("agents on without api-keys: %s", body)
	}
	if reply := request("GET", "/api/v1/session", admin, "", nil, 200).Body.String(); strings.Contains(reply, `"remote_mcp"`) || strings.Contains(reply, `"external_editorial"`) {
		t.Fatalf("session advertises agents while the module is off: %s", reply)
	}
}
