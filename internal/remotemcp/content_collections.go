package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/contentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func contentCollectionFields(op string) (map[string]any, []string) {
	fields := map[string]any{
		"type_id":  map[string]any{"type": "string", "format": "uuid"},
		"type_key": map[string]any{"type": "string", "maxLength": 64},
		"locale":   map[string]any{"type": "string", "maxLength": 35},
	}
	if op == "listArticles" {
		fields["after"] = map[string]any{"type": "string", "description": "Keyset cursor UUID (without page)."}
		fields["limit"] = map[string]any{"type": "integer", "minimum": 1, "description": "Keyset page size (1–100, without page)."}
		fields["state"] = map[string]any{"type": "string", "enum": []string{"active", "trash", "redirect-destinations"}, "description": "Keyset mode filter (without page): active, trash, or redirect-destinations."}
		fields["page"] = map[string]any{"type": "integer", "minimum": 1, "description": "Numbered page (1-based). Required when using status, author, category, month, orderby, order, or per_page."}
		fields["per_page"] = map[string]any{"type": "integer", "minimum": 1, "description": "Items per numbered page (1–100). Needs page."}
		fields["status"] = map[string]any{"type": "string", "enum": []string{"mine", "published", "drafts", "scheduled", "private", "trash"}, "description": "Filter by status (needs page): mine, published, drafts, scheduled, private, or trash."}
		fields["author"] = map[string]any{"type": "string", "description": "Filter by owner user_id UUID (needs page)."}
		fields["category"] = map[string]any{"type": "string", "description": "Filter by category term_id UUID (needs page)."}
		fields["month"] = map[string]any{"type": "string", "description": "Filter by YYYY-MM month (needs page)."}
		fields["orderby"] = map[string]any{"type": "string", "enum": []string{"date", "title", "author"}, "description": "Sort column (needs page): date, title, or author."}
		fields["order"] = map[string]any{"type": "string", "enum": []string{"asc", "desc"}, "description": "Sort direction (needs page): asc or desc."}
		fields["view"] = map[string]any{"type": "string", "enum": []string{"compact", "full"}, "description": "AI agents get compact rows by default: IDs, type, title, path and a state unless published. Use full for every member."}
		fields["q"] = map[string]any{"type": "string", "description": "Native current-draft search; up to 256 UTF-8 bytes and eight native terms."}
	} else if op == "listArticleFilters" {
		fields["after"] = map[string]any{"type": "string", "maxLength": 2048}
	}
	return fields, nil
}
func parseContentCollectionInput(op string, raw []byte) (string, string, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if len(raw) > 64<<10 {
		return "", "", storage.ErrInvalid
	}
	var fields map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &fields) != nil || fields == nil {
		return "", "", storage.ErrInvalid
	}
	allowed, _ := contentCollectionFields(op)
	values := url.Values{}
	view := ""
	for name, value := range fields {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return "", "", storage.ErrInvalid
		}
		if name == "limit" || name == "page" || name == "per_page" {
			var n int
			if json.Unmarshal(value, &n) != nil {
				return "", "", storage.ErrInvalid
			}
			values.Set(name, strconv.Itoa(n))
		} else {
			var text string
			if json.Unmarshal(value, &text) != nil {
				return "", "", storage.ErrInvalid
			}
			if name == "view" {
				if text != "compact" && text != "full" {
					return "", "", storage.ErrInvalid
				}
				view = text
				continue
			}
			values.Set(name, text)
		}
	}
	return values.Encode(), view, nil
}
func (s *Server) contentCollectionTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("The content collection is unavailable."), nil
	}
	raw, view, err := parseContentCollectionInput(op, req.Params.Arguments)
	if err != nil {
		fields, required := contentCollectionFields(op)
		return invalidArguments(req.Params.Arguments, fields, required, "Invalid content collection arguments. Check filter names and pagination."), nil
	}
	service := contentservice.Service{Store: s.Store, SiteID: s.Site, HostID: s.HostID, OriginHostID: s.HostID, PublicOrigin: s.PublicOrigin}
	var body []byte
	if op == "listArticles" {
		result, e := service.List(ctx, authority, raw)
		err = e
		if err == nil && (view == "compact" || view == "" && !remote.personalKey()) {
			body, err = service.EncodeListAs(ctx, result, compactArticles(result, s.PublicOrigin != nil))
		} else if err == nil {
			body, err = service.EncodeList(ctx, result)
		}
	} else if op == "listArticleFilters" {
		result, e := service.Filters(ctx, authority, raw)
		err = e
		if err == nil {
			body, err = service.EncodeFilters(ctx, result)
		}
	} else {
		err = storage.ErrInvalid
	}
	if err != nil {
		if queryErr, ok := errors.AsType[*contentservice.QueryError](err); ok {
			return toolFailure(queryErr.Detail), nil
		}
		return toolFailure("The content collection is unavailable or its arguments are invalid."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
