package remotemcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// registerPrompts registers curated, capability-fenced MCP Prompts that guide
// AI clients through common Pressprout editorial, SEO, and operational workflows.
func (s *Server) registerPrompts(server *mcp.Server, grant callerGrant, modules builtinmodules.Set) {
	if grant.Has("content") {
		server.AddPrompt(&mcp.Prompt{
			Name:        "draft-article",
			Description: "Draft a new Pressprout article following the site's locale writing guide, content type schema, and SEO best practices.",
			Arguments: []*mcp.PromptArgument{
				{Name: "locale", Description: "BCP 47 language tag (e.g. en, uk, de).", Required: true},
				{Name: "topic", Description: "Topic, angle, or brief for the article.", Required: true},
				{Name: "type_key", Description: "Optional content type key (defaults to core/article or post).", Required: false},
			},
		}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			locale := strings.TrimSpace(req.Params.Arguments["locale"])
			topic := strings.TrimSpace(req.Params.Arguments["topic"])
			typeKey := strings.TrimSpace(req.Params.Arguments["type_key"])
			if typeKey == "" {
				typeKey = "core/article (or the primary editorial type from list_types)"
			}
			text := fmt.Sprintf(
				"Draft a new Pressprout article in locale %q about: %s.\n\n"+
					"Workflow:\n"+
					"1. Read the site writing guide for %q using get_writing_guide (or resource pressprout://writing-guides/%s).\n"+
					"2. Inspect available content types using list_types and read the schema for %s with type_schema.\n"+
					"3. Check existing taxonomy terms (list_taxonomy_terms) and layouts (list_layouts) so categories/tags and layout match the site.\n"+
					"4. Create the draft via create_draft (never publish automatically unless explicitly requested). Include well-structured blocks, clear headings, and concise SEO metadata via save_editorial_seo.\n"+
					"5. If the content quality module is enabled, run check_article_quality on the created draft and fix any findings before reporting back.",
				locale, topic, locale, locale, typeKey,
			)
			return &mcp.GetPromptResult{
				Description: "Guided article drafting workflow using Pressprout writing guides and schemas.",
				Messages: []*mcp.PromptMessage{{
					Role:    "user",
					Content: &mcp.TextContent{Text: text},
				}},
			}, nil
		})

		server.AddPrompt(&mcp.Prompt{
			Name:        "translate-article",
			Description: "Translate an existing Pressprout article into a target locale following that locale's writing guide and copy policy.",
			Arguments: []*mcp.PromptArgument{
				{Name: "content_id", Description: "UUID of the source article to translate.", Required: true},
				{Name: "target_locale", Description: "Target BCP 47 language tag (e.g. uk, de, fr).", Required: true},
			},
		}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			contentID := strings.TrimSpace(req.Params.Arguments["content_id"])
			target := strings.TrimSpace(req.Params.Arguments["target_locale"])
			text := fmt.Sprintf(
				"Translate Pressprout article %s into locale %q.\n\n"+
					"Workflow:\n"+
					"1. Read the source article draft with get_article (content_id=%s) and inspect existing translations with list_translations.\n"+
					"2. Read the target locale's writing guide with get_writing_guide (locale=%q).\n"+
					"3. If no translation exists in %q, create a linked draft with create_translation; otherwise load the existing translation with get_article.\n"+
					"4. Save the localized title, blocks, and custom fields with save_article (using the current strong ETag), preserving shared media and internal links.\n"+
					"5. Update localized SEO metadata via save_editorial_seo. Do not publish unless the user explicitly asks.",
				contentID, target, contentID, target, target,
			)
			return &mcp.GetPromptResult{
				Description: "Guided article translation workflow.",
				Messages: []*mcp.PromptMessage{{
					Role:    "user",
					Content: &mcp.TextContent{Text: text},
				}},
			}, nil
		})
	}

	if grant.Has("seo") {
		server.AddPrompt(&mcp.Prompt{
			Name:        "seo-audit",
			Description: "Audit Pressprout SEO health: site defaults, missing meta descriptions, focus keywords, redirects, and 404s.",
			Arguments: []*mcp.PromptArgument{
				{Name: "locale", Description: "Optional BCP 47 locale to narrow the audit.", Required: false},
			},
		}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			locale := strings.TrimSpace(req.Params.Arguments["locale"])
			scopeNote := "all locales"
			if locale != "" {
				scopeNote = fmt.Sprintf("locale %q", locale)
			}
			text := fmt.Sprintf(
				"Run a Pressprout SEO audit covering %s.\n\n"+
					"Workflow:\n"+
					"1. Read SEO overview and article SEO summaries using list_editorial_seo / get_seo_overview (and get_site_seo_settings if available).\n"+
					"2. Check top 404 hits with list_not_found_report and existing redirects with list_site_redirects / list_prefix_redirects.\n"+
					"3. Check crawler readiness (get_crawler_readiness) if available.\n"+
					"4. Produce a prioritized report grouped by: (a) missing/duplicate titles & descriptions, (b) broken URLs needing redirects, (c) focus keyword gaps, and (d) concrete next actions.",
				scopeNote,
			)
			return &mcp.GetPromptResult{
				Description: "Structured Pressprout SEO audit workflow.",
				Messages: []*mcp.PromptMessage{{
					Role:    "user",
					Content: &mcp.TextContent{Text: text},
				}},
			}, nil
		})

		if grant.SiteWide("seo") && modules.On(builtinmodules.Analytics) {
			server.AddPrompt(&mcp.Prompt{
				Name:        "triage-404s",
				Description: "Inspect the top 404 Not Found hits, filter out bot probes, and propose exact or prefix redirects to live articles.",
			}, func(_ context.Context, _ *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
				text := "Triage the site's 404 Not Found report.\n\n" +
					"Workflow:\n" +
					"1. Call list_not_found_report to inspect top 404 paths.\n" +
					"2. Separate obvious vulnerability scanner probes (.env, wp-login.php, xmlrpc.php, etc.) from real human/broken-link paths.\n" +
					"3. For real broken paths, search published content via list_articles and existing rules via list_site_redirects / list_prefix_redirects.\n" +
					"4. Present a clear table of proposed 301/308 redirects (exact via set_article_redirect or prefix via set_prefix_redirect) and ask before applying bulk changes."
				return &mcp.GetPromptResult{
					Description: "404 Not Found triage and redirect recommendation workflow.",
					Messages: []*mcp.PromptMessage{{
						Role:    "user",
						Content: &mcp.TextContent{Text: text},
					}},
				}, nil
			})
		}
	}

	if grant.SiteWide("settings") {
		server.AddPrompt(&mcp.Prompt{
			Name:        "site-health-check",
			Description: "Inspect overall Pressprout operational health: warnings/errors log, job queue, HTML cache, mail health, and crawler readiness.",
		}, func(_ context.Context, _ *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			text := "Perform a complete Pressprout site health check.\n\n" +
				"Workflow:\n" +
				"1. Read pressprout://site/overview and call get_site_health and get_operational_settings.\n" +
				"2. Check recent server warnings and errors via list_diagnostic_logs and slow/errored traces via list_diagnostic_traces.\n" +
				"3. Check background queue health via get_queue_overview (and list_queue_jobs with state=failed if any jobs failed).\n" +
				"4. Check HTML cache efficiency via get_cache_stats and outbound mail health via get_mail_health.\n" +
				"5. Check crawler readiness via get_crawler_readiness.\n" +
				"6. Summarize status (Healthy / Needs attention / Action required) with concrete remediation steps."
			return &mcp.GetPromptResult{
				Description: "Comprehensive Pressprout operational health check.",
				Messages: []*mcp.PromptMessage{{
					Role:    "user",
					Content: &mcp.TextContent{Text: text},
				}},
			}, nil
		})
	}
}
