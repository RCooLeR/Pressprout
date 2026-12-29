package remotemcp

import (
	"cmp"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A client reads the whole tool list before its first call. In recorded work
// these tools made 92 % of the calls, so the start profile lists only them.
// The others stay within reach: an agent finds them by name and calls them
// through one tool that reads or one that writes. The two are apart so that a
// client can still ask its person before a change.
var startTools = map[string]bool{
	"listArticles": true, "get_article": true, "listTypes": true, "typeSchema": true, "list_gardens": true,
	"save_article": true, "createDraft": true, "createTranslation": true, "create_preview_link": true, "get_writing_guide": true,
	"publish": true, "get_approval_request": true, "saveEditorialSEO": true, "read_media_file": true,
	"listMediaSelections": true, "listTaxonomyTerms": true, "check_article_quality": true,
}

const maxFoundTools = 12

// foundTool describes a tool on request. Without details, input is left out.
type foundTool struct {
	Name        string `json:"name"`
	Use         string `json:"use"`
	Description string `json:"description,omitempty"`
	Input       any    `json:"input,omitempty"`
}

// start moves the tools outside the starting set behind find_tools.
func (c *toolCatalog) start() {
	var listed, hidden []registeredTool
	for _, item := range c.items {
		if startTools[item.tool.Name] {
			listed = append(listed, item)
		} else {
			hidden = append(hidden, item)
		}
	}
	if len(hidden) == 0 {
		return
	}
	c.items = listed
	slices.SortFunc(hidden, func(a, b registeredTool) int { return cmp.Compare(a.tool.Name, b.tool.Name) })
	byName := make(map[string]registeredTool, len(hidden))
	c.hiddenUse = make(map[string]string, len(hidden))
	reads, writes := false, false
	for _, item := range hidden {
		byName[item.tool.Name] = item
		c.hiddenUse[item.tool.Name] = useOf(item.tool)
		if readsOnly(item.tool) {
			reads = true
		} else {
			writes = true
		}
	}
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	c.AddTool(&mcp.Tool{
		Name: "find_tools",
		Description: "Find further tools: media, redirects, menus, page tree, reviews, campaigns, schedules, trash, forms, settings, statistics and more. " +
			"Without arguments it lists all names. query searches names and descriptions. names returns the complete description and input of up to 12 tools; read it before the first use. Call a found tool with use_read_tool or use_write_tool, as its use says.",
		InputSchema: objectSchema(map[string]any{
			"query": map[string]any{"type": "string", "maxLength": 200},
			"names": map[string]any{"type": "array", "maxItems": maxFoundTools, "items": map[string]any{"type": "string"}},
		}),
		Annotations: readonly,
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		in, ok := decodeListTool[struct {
			Query string   `json:"query"`
			Names []string `json:"names"`
		}](req.Params.Arguments, 4<<10)
		if !ok || len(in.Names) > maxFoundTools {
			return toolFailure("Provide query, or up to 12 names."), nil
		}
		return jsonAnswer(findTools(hidden, byName, in.Query, in.Names)), nil
	})
	use := func(name, description string, write bool, annotations *mcp.ToolAnnotations) {
		c.AddTool(&mcp.Tool{Name: name, Description: description, Annotations: annotations,
			InputSchema: objectSchema(map[string]any{
				"name":      map[string]any{"type": "string", "description": "A tool name from find_tools."},
				"arguments": map[string]any{"type": "object", "description": "The input of that tool.", "additionalProperties": true},
			}, "name"),
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var in struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := jsonv2.Unmarshal(req.Params.Arguments, &in, jsonv2.RejectUnknownMembers(true)); err != nil || in.Name == "" {
				return toolFailure("Provide only name and arguments (pass tool parameters inside arguments)."), nil
			}
			item, ok := byName[in.Name]
			switch {
			case !ok && startTools[in.Name]:
				return toolFailure("Call " + in.Name + " directly."), nil
			case !ok:
				return toolFailure("There is no tool " + in.Name + " for this connection. Search with find_tools."), nil
			case write == readsOnly(item.tool):
				return toolFailure(in.Name + " needs " + useOf(item.tool) + "."), nil
			}
			if len(in.Arguments) == 0 || string(in.Arguments) == "null" {
				in.Arguments = json.RawMessage("{}")
			}
			inner, params := *req, *req.Params
			params.Name, params.Arguments = in.Name, in.Arguments
			inner.Params = &params
			return item.handle(ctx, &inner)
		})
	}
	if reads {
		use("use_read_tool", "Call a tool from find_tools that only reads.", false, readonly)
	}
	if writes {
		use("use_write_tool", "Call a tool from find_tools that changes something. The same rights and approvals apply as for every other tool.", true,
			&mcp.ToolAnnotations{DestructiveHint: new(true), OpenWorldHint: new(true)})
	}
}

func readsOnly(tool *mcp.Tool) bool { return tool.Annotations != nil && tool.Annotations.ReadOnlyHint }

func useOf(tool *mcp.Tool) string {
	if readsOnly(tool) {
		return "use_read_tool"
	}
	return "use_write_tool"
}

func findTools(hidden []registeredTool, byName map[string]registeredTool, query string, names []string) any {
	if len(names) > 0 {
		found, unknown := []foundTool{}, []string{}
		for _, name := range names {
			item, ok := byName[name]
			if !ok {
				unknown = append(unknown, name)
				continue
			}
			found = append(found, foundTool{item.tool.Name, useOf(item.tool), item.tool.Description, item.tool.InputSchema})
		}
		answer := map[string]any{"tools": found}
		if len(unknown) > 0 {
			answer["unknown"] = unknown
		}
		return answer
	}
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		all := map[string][]string{}
		for _, item := range hidden {
			all[useOf(item.tool)] = append(all[useOf(item.tool)], item.tool.Name)
		}
		return all
	}
	// The tool with most of the words comes first; a word in the name counts double.
	type match struct {
		tool  foundTool
		score int
	}
	var matches []match
	for _, item := range hidden {
		name, text := strings.ToLower(item.tool.Name), strings.ToLower(item.tool.Description)
		score := 0
		for _, word := range words {
			// "redirects" finds listRedirects and setArticleRedirect.
			word = strings.TrimSuffix(word, "s")
			if strings.Contains(name, word) {
				score += 2
			} else if strings.Contains(text, word) {
				score++
			}
		}
		if score > 0 {
			matches = append(matches, match{foundTool{Name: item.tool.Name, Use: useOf(item.tool), Description: firstSentence(item.tool.Description)}, score})
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(b.score, a.score) })
	tools := make([]foundTool, 0, maxFoundTools)
	for _, match := range matches[:min(len(matches), maxFoundTools)] {
		tools = append(tools, match.tool)
	}
	answer := map[string]any{"tools": tools}
	if len(matches) > maxFoundTools {
		answer["more"] = len(matches) - maxFoundTools
	}
	return answer
}

func firstSentence(text string) string {
	if end := strings.Index(text, ". "); end >= 0 {
		return text[:end+1]
	}
	return text
}
