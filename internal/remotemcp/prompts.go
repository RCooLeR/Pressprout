package remotemcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Workflow steps are assembled from this connection's tools. Optional steps
// disappear when their module, profile or the necessary grant is absent.
func (s *Server) registerPrompts(server *mcp.Server, grant callerGrant, tools map[string]bool, hiddenUse ...map[string]string) {
	var hidden map[string]string
	if len(hiddenUse) > 0 {
		hidden = hiddenUse[0]
	}
	step := func(name, action string) string {
		if !tools[name] {
			return ""
		}
		if via := hidden[name]; via != "" {
			return "\n- " + action + " with " + name + " (inspect via find_tools and call through " + via + ")."
		}
		return "\n- " + action + " with " + name + "."
	}
	add := func(name, description string, args []*mcp.PromptArgument, build func(map[string]string) string) {
		server.AddPrompt(&mcp.Prompt{Name: name, Description: description, Arguments: args}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return &mcp.GetPromptResult{Description: description, Messages: []*mcp.PromptMessage{{
				Role: "user", Content: &mcp.TextContent{Text: build(req.Params.Arguments)},
			}}}, nil
		})
	}
	if grant.Access.Anywhere(storage.CapContent) && tools["createDraft"] {
		add("draft-article", "Create an unpublished article using the available writing guides and type information.", []*mcp.PromptArgument{
			{Name: "locale", Description: "BCP 47 language tag.", Required: true},
			{Name: "topic", Description: "Topic, angle or brief.", Required: true},
			{Name: "type_key", Description: "Optional content type key."},
		}, func(args map[string]string) string {
			kind := strings.TrimSpace(args["type_key"])
			if kind == "" {
				kind = "the primary editorial type"
			}
			return fmt.Sprintf("Draft an article in %q about %q using %s.", args["locale"], args["topic"], kind) +
				step("get_writing_guide", "Read the locale writing guide") +
				step("listTypes", "Find the content type") +
				step("typeSchema", "Inspect its fields") +
				step("listTaxonomyTerms", "Check available terms") +
				step("listLayouts", "Check available layouts") +
				step("createDraft", "Save a draft with clear headings and native blocks") +
				step("saveEditorialSEO", "Add concise SEO metadata") +
				step("check_article_quality", "Review the saved draft")
		})
	}
	if grant.Access.Anywhere(storage.CapContent) && tools["get_article"] && tools["listTranslations"] && tools["createTranslation"] && tools["save_article"] {
		add("translate-article", "Translate an existing article and preserve shared fields and media.", []*mcp.PromptArgument{
			{Name: "content_id", Description: "Source article UUID.", Required: true},
			{Name: "target_locale", Description: "Target BCP 47 language tag.", Required: true},
		}, func(args map[string]string) string {
			return fmt.Sprintf("Translate article %s into %q.", args["content_id"], args["target_locale"]) +
				step("get_article", "Read the source draft") +
				step("listTranslations", "Check for an existing target translation") +
				step("get_writing_guide", "Read the target locale writing guide") +
				step("createTranslation", "Only if the target is missing, create a linked draft") +
				step("get_article", "Read the target draft and its etag") +
				step("save_article", "Save the translated fields using the target etag and preserving shared media and internal links") +
				step("saveEditorialSEO", "Update localized SEO metadata")
		})
	}
	if grant.Access.Anywhere(storage.CapSEO) && (tools["getSEOOverview"] || tools["listEditorialSEODrafts"] || tools["getSiteSEOSettings"]) {
		add("seo-audit", "Review site and article SEO and prioritize improvements.", []*mcp.PromptArgument{
			{Name: "locale", Description: "Optional BCP 47 language tag."},
		}, func(args map[string]string) string {
			scope := strings.TrimSpace(args["locale"])
			if scope == "" {
				scope = "all locales"
			}
			return "Audit SEO for " + scope + "." +
				step("getSEOOverview", "Read the SEO overview") +
				step("listEditorialSEODrafts", "Inspect draft titles and descriptions") +
				step("getSiteSEOSettings", "Check site defaults") +
				step("list_not_found_report", "Review broken links") +
				step("getCrawlerReadiness", "Check crawler readiness") +
				"\nPrioritize missing metadata, duplicates and broken URLs, with a concrete fix for each."
		})
	}
	if grant.Access.AnyPlace(storage.CapSEO) && tools["list_not_found_report"] {
		add("triage-404s", "Identify broken links and suggest redirects.", nil, func(map[string]string) string {
			return "Triage broken URLs, separating automated probes from human visits." +
				step("list_not_found_report", "Inspect the top 404 paths") +
				step("listArticles", "Identify possible published destinations") +
				step("listSiteRedirects", "Check existing redirects") +
				step("listPrefixRedirects", "Check existing prefix rules") +
				"\nPresent proposed redirects with reasons before applying any changes."
		})
	}
	if grant.Access.Site(storage.CapSettings) && (tools["getSiteHealth"] || tools["get_queue_overview"] || tools["get_operational_settings"]) {
		add("site-health-check", "Inspect operational health and summarize actionable problems.", nil, func(map[string]string) string {
			return "Check site health." +
				step("getSiteHealth", "Read the health report") +
				step("get_operational_settings", "Inspect operational settings") +
				step("list_diagnostic_logs", "Check recent errors") +
				step("list_diagnostic_traces", "Inspect slow requests") +
				step("get_queue_overview", "Check queue health") +
				step("list_queue_jobs", "Investigate failed jobs") +
				step("get_cache_stats", "Review cache efficiency") +
				step("get_mail_health", "Check outbound mail") +
				step("getCrawlerReadiness", "Check crawler readiness") +
				"\nSummarize issues, their impact and next steps."
		})
	}
}
