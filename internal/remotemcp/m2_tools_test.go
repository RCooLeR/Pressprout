package remotemcp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func listRegisteredTools(t *testing.T, server *mcp.Server) []*mcp.Tool {
	t.Helper()
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server.Connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}
	defer session.Close()
	res, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	return res.Tools
}

func TestM2ToolsStrictSchemasAndGating(t *testing.T) {
	srv := &Server{
		Site:            uuid.New(),
		HostID:          uuid.New(),
		PrivateFilesDir: "/tmp/private",
	}
	allModules := builtinmodules.Everything()
	adminGrant := callerGrant{
		ActorID: uuid.New(),
		Account: "admin",
		Scopes:  storage.AgentScopeNames(),
		Access:  storage.AccessFromCapabilities("", storage.AgentScopeNames()),
		Direct:  true,
	}

	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{PageSize: 250})
	srv.registerMediaWorkflowTools(mcpSrv, caller{}, adminGrant)
	srv.registerEditorialExtraTools(mcpSrv, caller{}, adminGrant, allModules)
	srv.registerSiteStructureTools(mcpSrv, caller{}, adminGrant, allModules)
	srv.registerRedirectAnd404Tools(mcpSrv, caller{}, adminGrant, allModules)

	tools := listRegisteredTools(t, mcpSrv)
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal schema for %s: %v", tool.Name, err)
		}
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("unmarshal schema for %s: %v", tool.Name, err)
		}
		if tool.Name == "get_page_tree" {
			var schema struct {
				Properties map[string]struct{ Format string } `json:"properties"`
			}
			if err := json.Unmarshal(raw, &schema); err != nil || schema.Properties["outside_after"].Format != "uuid" {
				t.Fatalf("missing page tree cursor in %s", raw)
			}
		}
		if problems := strictSchemaProblems(decoded, tool.Name); len(problems) > 0 {
			t.Fatalf("non-strict schema for %s: %v", tool.Name, problems)
		}
	}

	expected := []string{
		"read_media_file", "set_media_editorial", "set_featured_rendition", "set_inline_rendition", "set_public_video", "get_video_companions", "set_video_companions", "list_media_version_usage", "list_expiring_media_rights",
		"get_writing_guide", "set_writing_guide", "list_quality_queue", "list_article_quality_findings", "check_article_quality",
		"get_article_quality_policy", "set_article_quality_policy", "list_editorial_calendar", "count_articles_by_type", "list_recent_edits", "list_article_reference_usage",
		"get_page_tree", "place_page_tree_node", "remove_page_tree_node", "list_site_sections", "get_site_section", "save_site_section", "delete_site_section",
		"list_block_patterns", "get_block_pattern", "create_block_pattern", "rename_block_pattern", "delete_block_pattern", "list_reusable_sections",
		"list_not_found_report", "list_article_redirects", "set_article_redirect", "delete_article_redirect", "set_prefix_redirect", "remove_prefix_redirect",
	}
	for _, name := range expected {
		if !names[name] {
			t.Fatalf("expected M2 tool %q to be registered for full admin", name)
		}
	}

	// Verify personal key D5 restriction: no public-affecting mutations registered.
	pkGrant := adminGrant
	pkGrant.PersonalKey = true
	pkSrv := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{PageSize: 250})
	srv.registerMediaWorkflowTools(pkSrv, caller{Key: storage.EditorialAuthority{Kind: storage.EditorialPersonalKey}}, pkGrant)
	srv.registerEditorialExtraTools(pkSrv, caller{Key: storage.EditorialAuthority{Kind: storage.EditorialPersonalKey}}, pkGrant, allModules)
	srv.registerSiteStructureTools(pkSrv, caller{Key: storage.EditorialAuthority{Kind: storage.EditorialPersonalKey}}, pkGrant, allModules)
	srv.registerRedirectAnd404Tools(pkSrv, caller{Key: storage.EditorialAuthority{Kind: storage.EditorialPersonalKey}}, pkGrant, allModules)

	pkTools := map[string]bool{}
	for _, tool := range listRegisteredTools(t, pkSrv) {
		pkTools[tool.Name] = true
	}
	forbiddenForPK := []string{
		"set_media_editorial", "set_featured_rendition", "set_inline_rendition", "set_public_video", "set_video_companions",
		"set_writing_guide", "place_page_tree_node", "remove_page_tree_node",
		"save_site_section", "delete_site_section",
		"set_article_redirect", "delete_article_redirect", "set_prefix_redirect", "remove_prefix_redirect",
	}
	for _, name := range forbiddenForPK {
		if pkTools[name] {
			t.Fatalf("personal key must not receive public-mutating tool %q", name)
		}
	}
	for _, allowed := range []string{"get_writing_guide", "get_page_tree", "list_not_found_report", "check_article_quality", "create_block_pattern"} {
		if !pkTools[allowed] {
			t.Fatalf("personal key expected read/draft tool %q", allowed)
		}
	}

	// Verify built-in module gating hides module-owned tools when modules are off.
	noModSrv := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{PageSize: 250})
	srv.registerEditorialExtraTools(noModSrv, caller{}, adminGrant, builtinmodules.Set{})
	srv.registerSiteStructureTools(noModSrv, caller{}, adminGrant, builtinmodules.Set{})
	srv.registerRedirectAnd404Tools(noModSrv, caller{}, adminGrant, builtinmodules.Set{})
	noModTools := map[string]bool{}
	for _, tool := range listRegisteredTools(t, noModSrv) {
		noModTools[tool.Name] = true
	}
	for _, hidden := range []string{"list_quality_queue", "check_article_quality", "list_site_sections", "save_site_section", "list_not_found_report"} {
		if noModTools[hidden] {
			t.Fatalf("tool %q must be hidden when its built-in module is off", hidden)
		}
	}
	if !noModTools["get_page_tree"] || !noModTools["get_writing_guide"] {
		t.Fatalf("core tools should remain available when optional modules are off")
	}
}

func TestM2Helpers(t *testing.T) {
	if v, ok := parseVersionTag(`"12"`, 0); !ok || v != 12 {
		t.Fatalf("parseVersionTag quoted: %d %v", v, ok)
	}
	if v, ok := parseVersionTag("0", 0); !ok || v != 0 {
		t.Fatalf("parseVersionTag zero: %d %v", v, ok)
	}
	if _, ok := parseVersionTag("0", 1); ok {
		t.Fatal("parseVersionTag accepted below min")
	}
	if _, ok := parseVersionTag("abc", 0); ok {
		t.Fatal("parseVersionTag accepted non-integer")
	}

	use := storage.ReferenceUse{ContentID: uuid.New(), Revision: 9, Ordinal: 3}
	cur := encodeUsageCursor(use)
	got, ok := decodeUsageCursor(cur)
	if !ok || got.ContentID != use.ContentID || got.Revision != 9 || got.Ordinal != 3 {
		t.Fatalf("usage cursor round-trip mismatch: %+v", got)
	}

	cal := storage.EditorialCalendarItem{ScheduleID: uuid.New(), DueAt: time.Date(2026, 12, 10, 14, 30, 0, 0, time.UTC)}
	ccur := encodeCalendarCursor(cal)
	cgot, ok := decodeCalendarCursor(ccur)
	if !ok || cgot.ScheduleID != cal.ScheduleID || !cgot.DueAt.Equal(cal.DueAt) {
		t.Fatalf("calendar cursor round-trip mismatch: %+v", cgot)
	}
}
