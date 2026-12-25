package remotemcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestM4ResourcesAndPrompts(t *testing.T) {
	srv := &Server{
		Site:   uuid.New(),
		HostID: uuid.New(),
		Logs:   diagnostics.NewLogStore(32),
	}
	allModules := builtinmodules.Everything()
	adminGrant := callerGrant{
		ActorID: uuid.New(),
		Account: "admin",
		Scopes:  storage.AgentScopeNames(),
		Access:  storage.AccessFromCapabilities("", storage.AgentScopeNames()),
		Direct:  true,
	}

	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{Capabilities: statelessCapabilities()})
	srv.registerResources(mcpSrv, caller{}, adminGrant, allModules)
	srv.registerPrompts(mcpSrv, adminGrant, map[string]bool{
		"createDraft": true, "get_article": true, "listTranslations": true, "createTranslation": true, "save_article": true,
		"getSEOOverview": true, "list_not_found_report": true, "getSiteHealth": true,
	})

	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	if _, err := mcpSrv.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server.Connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}
	defer session.Close()

	resList, err := session.ListResources(ctx, &mcp.ListResourcesParams{})
	if err != nil {
		t.Fatalf("ListResources: %v", err)
	}
	gotResources := map[string]bool{}
	for _, r := range resList.Resources {
		gotResources[r.URI] = true
	}
	for _, want := range []string{"pressprout://site/overview", "pressprout://types", "pressprout://page-tree", "pressprout://diagnostics/logs", "pressprout://queue/overview"} {
		if !gotResources[want] {
			t.Fatalf("expected resource %q in resources/list", want)
		}
	}

	tmplList, err := session.ListResourceTemplates(ctx, &mcp.ListResourceTemplatesParams{})
	if err != nil {
		t.Fatalf("ListResourceTemplates: %v", err)
	}
	gotTemplates := map[string]bool{}
	for _, tmpl := range tmplList.ResourceTemplates {
		gotTemplates[tmpl.URITemplate] = true
	}
	for _, want := range []string{"pressprout://types/{id}/schema", "pressprout://writing-guides/{locale}", "pressprout://articles/{id}"} {
		if !gotTemplates[want] {
			t.Fatalf("expected resource template %q", want)
		}
	}

	promptList, err := session.ListPrompts(ctx, &mcp.ListPromptsParams{})
	if err != nil {
		t.Fatalf("ListPrompts: %v", err)
	}
	gotPrompts := map[string]bool{}
	for _, p := range promptList.Prompts {
		gotPrompts[p.Name] = true
	}
	for _, want := range []string{"draft-article", "translate-article", "seo-audit", "triage-404s", "site-health-check"} {
		if !gotPrompts[want] {
			t.Fatalf("expected prompt %q in prompts/list", want)
		}
	}

	gotDraft, err := session.GetPrompt(ctx, &mcp.GetPromptParams{
		Name:      "draft-article",
		Arguments: map[string]string{"locale": "en", "topic": "Go 1.26 performance"},
	})
	if err != nil || len(gotDraft.Messages) != 1 {
		t.Fatalf("GetPrompt draft-article failed: err=%v msgs=%d", err, len(gotDraft.Messages))
	}
	if txt, ok := gotDraft.Messages[0].Content.(*mcp.TextContent); !ok || !strings.Contains(txt.Text, "Go 1.26 performance") {
		t.Fatalf("unexpected prompt content: %#v", gotDraft.Messages[0].Content)
	}

	gotHealth, err := session.GetPrompt(ctx, &mcp.GetPromptParams{Name: "site-health-check"})
	if err != nil || len(gotHealth.Messages) != 1 {
		t.Fatalf("GetPrompt site-health-check failed: %v", err)
	}
}

func TestM4ProfilesAndDCRValidation(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "https://desk.example.com/mcp", nil)
	if parseMCPProfile(req) != profileAll {
		t.Fatal("default profile must be all")
	}
	req.Header.Set("X-Pressprout-MCP-Profile", "Editorial")
	if p := parseMCPProfile(req); p != profileEditorial || !p.includesEditorial() || p.includesOps() || p.includesBuilder() {
		t.Fatalf("unexpected editorial profile behavior: %v", p)
	}
	req.Header.Set("X-Pressprout-MCP-Profile", "ops")
	if p := parseMCPProfile(req); p != profileOps || !p.includesOps() || p.includesEditorial() {
		t.Fatalf("unexpected ops profile behavior: %v", p)
	}
	if !profileEditorial.allowsMachineOp(machineops.Definition{Domain: "content"}) || profileEditorial.allowsMachineOp(machineops.Definition{Domain: "analytics"}) {
		t.Fatal("editorial profile machineops filter mismatch")
	}
	if !profileOps.allowsMachineOp(machineops.Definition{Domain: "diagnostics"}) || profileOps.allowsMachineOp(machineops.Definition{Domain: "content"}) {
		t.Fatal("ops profile machineops filter mismatch")
	}

	// Loopback DCR URI validation & client ID rules
	for _, valid := range []string{"http://127.0.0.1:8765/callback", "http://localhost:3000/cb", "http://[::1]:9000/oauth"} {
		if _, err := storage.ValidateLoopbackRedirectURI(valid); err != nil {
			t.Fatalf("expected valid loopback URI %q, got %v", valid, err)
		}
	}
	for _, invalid := range []string{"https://evil.example.com/cb", "http://192.168.1.5/cb", "http://127.0.0.1/cb#frag", "http://user@127.0.0.1/cb", "javascript:alert(1)"} {
		if _, err := storage.ValidateLoopbackRedirectURI(invalid); err == nil {
			t.Fatalf("expected invalid loopback URI %q to be rejected", invalid)
		}
	}

	dcrID := storage.DCRClientIDPrefix + "0123456789abcdef0123456789abcdef"
	if !storage.IsDCRClientID(dcrID) || storage.IsDCRClientID("dcr1_short") {
		t.Fatal("IsDCRClientID validation mismatch")
	}
	if (storage.AgentSettings{AllowLoopbackDCR: false}).AllowsClient(dcrID) {
		t.Fatal("DCR client must be rejected when AllowLoopbackDCR is false")
	}
	if !(storage.AgentSettings{AllowLoopbackDCR: true}).AllowsClient(dcrID) {
		t.Fatal("DCR client must be allowed when AllowLoopbackDCR is true")
	}

	// RegistrationHandler rejects non-loopback redirect URIs and confidential clients before hitting DB.
	local := &Server{Origin: "http://localhost:8080", host: "localhost:8080", slots: make(chan struct{}, 1)}
	sameHost := httptest.NewRequest(http.MethodPost, local.Origin+"/oauth/register", strings.NewReader(`{"redirect_uris":["http://localhost:9000/cb"]}`))
	refused := httptest.NewRecorder()
	local.RegistrationHandler().ServeHTTP(refused, sameHost)
	if refused.Code != http.StatusBadRequest || !strings.Contains(refused.Body.String(), "invalid_redirect_uri") {
		t.Fatalf("same-host loopback registration returned %d", refused.Code)
	}
	srv := &Server{Origin: "https://desk.example.com", host: "desk.example.com", slots: make(chan struct{}, 2)}
	h := srv.RegistrationHandler()

	badRedirect := httptest.NewRequest(http.MethodPost, "https://desk.example.com/oauth/register", strings.NewReader(`{"client_name":"Bad","redirect_uris":["https://evil.example.com/cb"]}`))
	badRedirect.Host = "desk.example.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, badRedirect)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-loopback redirect_uri, got %d: %s", rec.Code, rec.Body.String())
	}

	badAuth := httptest.NewRequest(http.MethodPost, "https://desk.example.com/oauth/register", strings.NewReader(`{"client_name":"Bad","redirect_uris":["http://127.0.0.1:8080/cb"],"token_endpoint_auth_method":"client_secret_basic"}`))
	badAuth.Host = "desk.example.com"
	rec2 := httptest.NewRecorder()
	// Reset admission timer for immediate second unit call
	srv.nextRegistration = srv.nextRegistration.Add(-1000000000)
	h.ServeHTTP(rec2, badAuth)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for confidential auth method, got %d: %s", rec2.Code, rec2.Body.String())
	}
}

func TestM4ModuleMCPBridge(t *testing.T) {
	files := fstest.MapFS{
		"module.json": &fstest.MapFile{Data: []byte(`{
			"id": "acme.crm",
			"version": "1.0.0",
			"extension_api": "^1.3.0",
			"kind": "trusted-go",
			"capabilities": ["jobs.enqueue"],
			"jobs": [
				{"id": "acme.crm.sync-contacts", "queue": "default", "mcp_expose": true, "description": "Sync CRM contacts."},
				{"id": "acme.crm.internal-cleanup", "queue": "bulk", "mcp_expose": false}
			]
		}`)},
	}
	b := extension.NewBuilder()
	err := b.ModuleWithHandlers(files, extension.Handlers{
		Jobs: map[string]extension.JobHandler{
			"acme.crm.sync-contacts":    func(context.Context, extension.JobInput) error { return nil },
			"acme.crm.internal-cleanup": func(context.Context, extension.JobInput) error { return nil },
		},
	})
	if err != nil {
		t.Fatalf("ModuleWithHandlers: %v", err)
	}
	reg, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	srv := &Server{Site: uuid.New(), Modules: reg}
	adminGrant := callerGrant{ActorID: uuid.New(), Account: "admin", Scopes: storage.AgentScopeNames(), Access: storage.AccessFromCapabilities("", storage.AgentScopeNames()), Direct: true}
	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{PageSize: 100})
	srv.registerModuleMCPTools(context.Background(), mcpSrv, caller{}, adminGrant)

	tools := listRegisteredTools(t, mcpSrv)
	if len(tools) != 1 || tools[0].Name != "module_acme_crm_sync_contacts" {
		t.Fatalf("expected only opted-in module tool, got %d tools", len(tools))
	}
	raw, _ := json.Marshal(tools[0].InputSchema)
	var decoded any
	_ = json.Unmarshal(raw, &decoded)
	if problems := strictSchemaProblems(decoded, tools[0].Name); len(problems) > 0 {
		t.Fatalf("non-strict schema for module tool: %v", problems)
	}
}

func TestProfileURLs(t *testing.T) {
	for _, profile := range []mcpProfile{profileAll, profileEditorial, profileBuilder, profileOps} {
		req := httptest.NewRequest(http.MethodPost, "/mcp?profile="+string(profile), nil)
		req.Header.Set("X-Pressprout-MCP-Profile", "ops")
		if !validProfileQuery(req) || parseMCPProfile(req) != profile {
			t.Errorf("URL profile %s ignored", profile)
		}
	}
	for _, query := range []string{"?", "?profile=no", "?profile=ops&profile=editorial", "?profile=ops&foo=bar"} {
		if validProfileQuery(httptest.NewRequest(http.MethodPost, "/mcp"+query, nil)) {
			t.Errorf("accepted %s", query)
		}
	}
}
