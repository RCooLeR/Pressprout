package remotemcp

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Build the tool list once per request. Prompts and initialization instructions
// use the same names as tools/list, including configured integrations.
type toolRegistrar interface {
	AddTool(*mcp.Tool, mcp.ToolHandler)
}

type registeredTool struct {
	tool   *mcp.Tool
	handle mcp.ToolHandler
}

type toolCatalog struct {
	items     []registeredTool
	names     map[string]bool
	hiddenUse map[string]string
}

func (c *toolCatalog) AddTool(tool *mcp.Tool, handle mcp.ToolHandler) {
	c.items = append(c.items, registeredTool{tool, handle})
	c.names[tool.Name] = true
}

func (c *toolCatalog) instructions(profile mcpProfile) string {
	text := " Tool profile: " + string(profile) + ". Use /mcp for all available tools or append ?profile=start, ?profile=editorial, ?profile=builder or ?profile=ops to focus discovery."
	if profile == profileStart {
		text = " The tool list shows the most used tools. For anything else, such as redirects, menus, uploads, schedules or statistics, search with find_tools and call the tool with use_read_tool or use_write_tool."
	}
	if c.names["get_article"] && c.names["save_article"] {
		text += " For targeted edits use get_article with view=content, block, or find (or view=summary for metadata), then save_article with content_id, if_match from etag, and changes (set_values, add_values, remove_values)."
	}
	if c.names["get_approval_request"] {
		text += " If a tool returns a pending request_id, check get_approval_request before reporting completion."
	}
	return text
}

// These operations need more context than the verb in the route name.
// The registration code adds the approval workflow for the current caller.
var operationHelp = map[string]string{
	"getAnalyticsSummary":       "Read headline traffic totals for the current site.",
	"getAnalyticsOverview":      "Summarize site traffic over an inclusive date range.",
	"getAnalyticsArticle":       "Read traffic for one article by content_id and date range.",
	"listAnalyticsArticles":     "Rank articles by traffic. Filter by locale and page through results.",
	"listAnalyticsListings":     "Compare traffic to listing pages during the selected dates.",
	"listAnalyticsReferrers":    "List referring sites for the date range, one page at a time.",
	"listAnalyticsSearches":     "List search queries and outcomes over the selected dates.",
	"getAnalyticsNotFound":      "Inspect requests for missing pages to identify broken links.",
	"getAnalyticsSettings":      "Read traffic measurement settings and their etag before changing exclusions.",
	"setAnalyticsSettings":      "Update the 404 monitor and excluded IPs with the current settings etag as if_match.",
	"exportAnalytics":           "Export a page of analytics rows. Pass the returned cursor unchanged for the next page.",
	"listArticles":              "List or search (q) articles. An article's public address is public_urls[garden_id] plus path, or its own public_url; every_item holds what all rows share. Find articles in keyset mode (after, limit, state) or numbered mode (page=1 with status, author, category, month, orderby, order, or per_page). Filters status, author, category, month, orderby, order, and per_page require page. Use content_id from a result to read a draft.",
	"typeSchema":                "Read a content type's field definitions and etag. The outline has one line per field: key, ID, kind, limits. Use view=summary for the same as JSON, or view=full for complete definitions. For nested values in save_article, prefer changes.add_values: [{\"field_id\":\"<layout-or-container-id>\",\"children\":[{\"field_id\":\"<child-id>\",\"text_value\":\"...\"}]}]; for flat values in createDraft, link children via parent_value_id to their container's value_id.",
	"listNavigationMenus":       "Find menu keys in a locale. Pass the last cursor as after for the next page.",
	"getNavigationMenu":         "Read one menu by locale and key, including entries and the etag needed for changes.",
	"saveNavigationMenu":        "Replace the complete menu tree for a locale and key. Preserve unchanged entries. Pass the current menu etag as if_match, or quoted zero to create.",
	"deleteNavigationMenu":      "Remove a menu by locale and key using the current menu etag as if_match.",
	"getNavigationLocations":    "List theme menu locations and current assignments for a locale.",
	"assignNavigationLocations": "Update menu assignments by location. Use the current menu key as expected_menu_key for each change.",
	"publish":                   "Publish the specified draft revision at path with the chosen visibility. Use the article's current etag and draft_revision. Check publication state before retrying.",
	"unpublish":                 "Withdraw the published article while keeping the draft. Use the current etag. Check publication state before retrying.",
}
