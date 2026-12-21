package remotemcp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

type stubCache struct {
	stats   httpserver.CacheStats
	cleared int
}

func (c *stubCache) CacheStats() httpserver.CacheStats { return c.stats }
func (c *stubCache) ClearCache() int {
	c.cleared++
	return 7
}

func TestM3ToolsStrictSchemasAndGating(t *testing.T) {
	cache := &stubCache{}
	srv := &Server{
		Site:            uuid.New(),
		HostID:          uuid.New(),
		PrivateFilesDir: "/tmp/private",
		Themes:          &themes.Repository{},
		Traces:          diagnostics.NewStore(16, time.Minute),
		Logs:            diagnostics.NewLogStore(32),
		Cache:           cache,
	}
	allModules := builtinmodules.Everything()
	adminGrant := callerGrant{
		ActorID: uuid.New(),
		Account: "admin",
		Scopes:  storage.AgentScopeNames(),
		Direct:  false,
	}

	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{PageSize: 250})
	srv.registerSchemaAndDesignTools(mcpSrv, caller{}, adminGrant, false)
	srv.registerSiteConfigTools(mcpSrv, caller{}, adminGrant, allModules)
	srv.registerOpsTools(mcpSrv, caller{}, adminGrant, allModules, false)

	tools := listRegisteredTools(t, mcpSrv)
	byName := map[string]*mcp.Tool{}
	for _, tool := range tools {
		byName[tool.Name] = tool
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal schema for %s: %v", tool.Name, err)
		}
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("unmarshal schema for %s: %v", tool.Name, err)
		}
		if problems := strictSchemaProblems(decoded, tool.Name); len(problems) > 0 {
			t.Fatalf("non-strict schema for %s: %v", tool.Name, problems)
		}
	}

	expected := []string{
		"export_schema", "create_content_type", "update_content_type_schema", "set_type_settings",
		"list_theme_releases", "get_theme_selection", "get_site_design", "save_site_design",
		"define_field_group", "list_option_pages", "get_option_edition", "save_option_edition",
		"get_permalink_bases", "save_permalink_bases", "get_operational_settings",
		"list_public_forms", "submit_public_form", "save_public_form", "delete_public_form",
		"list_diagnostic_logs", "list_diagnostic_traces", "get_diagnostic_trace",
		"get_cache_stats", "purge_cache", "list_audit_log",
		"get_queue_overview", "list_queue_jobs", "get_queue_job", "retry_queue_job", "run_scheduled_task_now",
		"list_webhooks", "create_webhook", "test_webhook", "list_webhook_deliveries",
		"get_mail_health", "list_mail_queue", "list_mail_templates", "get_mail_template", "save_mail_template", "preview_mail_template", "send_test_email",
		"list_download_packages", "get_download_package", "get_download_statistics", "create_download_package", "create_download_bundle", "add_download_file", "set_public_download",
	}
	for _, name := range expected {
		if byName[name] == nil {
			t.Fatalf("expected M3 tool %q to be registered", name)
		}
	}

	// Verify Approval Inbox descriptions mention approval when direct == false.
	for _, approvalTool := range []string{"purge_cache", "save_site_design", "create_content_type", "update_content_type_schema"} {
		if !strings.Contains(strings.ToLower(byName[approvalTool].Description), "approval inbox") {
			t.Fatalf("expected %q description to mention approval inbox when direct=false, got: %s", approvalTool, byName[approvalTool].Description)
		}
	}

	// Verify personal key D5 restriction: zero write tools in M3.
	pkGrant := adminGrant
	pkGrant.PersonalKey = true
	pkSrv := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{PageSize: 250})
	srv.registerSchemaAndDesignTools(pkSrv, caller{Key: storage.EditorialAuthority{Kind: storage.EditorialPersonalKey}}, pkGrant, false)
	srv.registerSiteConfigTools(pkSrv, caller{Key: storage.EditorialAuthority{Kind: storage.EditorialPersonalKey}}, pkGrant, allModules)
	srv.registerOpsTools(pkSrv, caller{Key: storage.EditorialAuthority{Kind: storage.EditorialPersonalKey}}, pkGrant, allModules, false)

	pkTools := map[string]bool{}
	for _, tool := range listRegisteredTools(t, pkSrv) {
		pkTools[tool.Name] = true
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("personal key must not receive non-readonly M3 tool %q", tool.Name)
		}
	}
	for _, allowed := range []string{"export_schema", "get_theme_selection", "list_diagnostic_logs", "get_queue_overview", "list_webhooks", "get_mail_health"} {
		if !pkTools[allowed] {
			t.Fatalf("personal key expected read tool %q", allowed)
		}
	}

	// Verify built-in module gating hides forms & downloads tools when modules are off.
	noModSrv := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{PageSize: 250})
	srv.registerSiteConfigTools(noModSrv, caller{}, adminGrant, builtinmodules.Set{})
	srv.registerOpsTools(noModSrv, caller{}, adminGrant, builtinmodules.Set{}, true)
	noModTools := map[string]bool{}
	for _, tool := range listRegisteredTools(t, noModSrv) {
		noModTools[tool.Name] = true
	}
	for _, hidden := range []string{"list_public_forms", "submit_public_form", "save_public_form", "delete_public_form", "list_download_packages", "get_download_package", "get_download_statistics", "create_download_package", "create_download_bundle", "add_download_file", "set_public_download"} {
		if noModTools[hidden] {
			t.Fatalf("tool %q must be hidden when its module is off", hidden)
		}
	}

	// A local controller alone cannot invalidate the other processes.
	res, err := srv.runPurgeCache(t.Context())
	if err != nil || !res.IsError || cache.cleared != 0 {
		t.Fatalf("purge without a store: err=%v isError=%v cleared=%d", err, res.IsError, cache.cleared)
	}
}

func TestAgentPublicationOutcome(t *testing.T) {
	if status, warning := agentOutcome(nil, storage.ErrWriteOutcomeUnknown); status != "unconfirmed" || warning != storage.PublicationUnconfirmed {
		t.Fatalf("lost publication receipt: %s %s", status, warning)
	}
	if status, _ := agentOutcome(toolFailure(`{"conflict":true}`), nil); status != "failed" {
		t.Fatalf("stale version: %s", status)
	}
}

func TestApprovedDesignReceipt(t *testing.T) {
	repo, err := themes.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := Server{Site: uuid.New(), Themes: repo}
	design := themes.DefaultVisualDesign()
	design.Parts = &themes.VisualParts{HeaderCopy: map[string]string{"en": strings.Repeat("a", 190), "fr": strings.Repeat("b", 190), "de": strings.Repeat("c", 190)}}
	raw, err := json.Marshal(map[string]any{"design": design})
	if err != nil {
		t.Fatal(err)
	}
	status, outcome := s.RunAgentRequest(t.Context(), storage.OperationAuthority{}, storage.AgentRequest{Operation: "saveSiteDesign", Arguments: raw})
	if status != "approved" || len(outcome) > 512 {
		t.Fatalf("invalid receipt: %s", outcome)
	}
	var receipt struct {
		Release themes.Reference `json:"release"`
	}
	if err := json.Unmarshal([]byte(outcome), &receipt); err != nil {
		t.Fatal(err)
	}
	candidate, err := repo.VisualDesign(s.Site, receipt.Release)
	if err != nil || candidate.Parts == nil || candidate.Parts.HeaderCopy["fr"] != design.Parts.HeaderCopy["fr"] {
		t.Fatalf("candidate unavailable or changed: %v", err)
	}
}

func TestSiteApprovalOperationsValidation(t *testing.T) {
	for _, op := range []string{"purgeCache", "saveSiteDesign", "createContentType", "updateContentTypeSchema"} {
		if !storage.AgentNeedsApproval(op) || !storage.AgentSiteApprovalOperation(op) {
			t.Fatalf("expected %s to be a site-wide approval operation", op)
		}
	}
	if storage.AgentSiteApprovalOperation("publish") {
		t.Fatal("publish is article-scoped, not site-wide")
	}
	if err := validateSiteApprovalPayload("purgeCache", []byte(`{}`)); err != nil {
		t.Fatalf("purgeCache valid payload rejected: %v", err)
	}
	if err := validateSiteApprovalPayload("saveSiteDesign", []byte(`{}`)); err == nil {
		t.Fatal("saveSiteDesign missing design should fail")
	}
	if err := validateSiteApprovalPayload("createContentType", []byte(`{"definition":{"namespace":"site","key":"book"}}`)); err != nil {
		t.Fatalf("createContentType valid payload rejected: %v", err)
	}
	if err := validateSiteApprovalPayload("updateContentTypeSchema", []byte(`{"type_id":"`+uuid.NewString()+`","expected_version":1,"definition":{"namespace":"site","key":"book"}}`)); err != nil {
		t.Fatalf("updateContentTypeSchema valid payload rejected: %v", err)
	}
}
