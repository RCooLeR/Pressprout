package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/url"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/navigationservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type navigationInput struct {
	Locale      string                       `json:"locale"`
	Key         string                       `json:"key"`
	After       *string                      `json:"after"`
	Limit       *int                         `json:"limit"`
	IfMatch     string                       `json:"if_match"`
	Entries     []storage.NavigationEntry    `json:"entries"`
	Name        *string                      `json:"name"`
	Assignments []storage.NavigationLocation `json:"assignments"`
}
type navigationEnvelope struct {
	Data storage.NavigationMenu `json:"data"`
	ETag string                 `json:"etag"`
}

func navigationInputFields(op string) (map[string]any, []string) {
	fields := map[string]any{"locale": map[string]any{"type": "string", "maxLength": 35}}
	required := []string{"locale"}
	switch op {
	case "listNavigationMenus":
		fields["after"] = map[string]any{"type": "string", "maxLength": 48}
		fields["limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 100}
	case "getNavigationLocations":
	case "assignNavigationLocations":
		fields["assignments"] = map[string]any{"type": "array", "maxItems": storage.MaxNavigationLocations, "items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"location", "menu_key"}, "properties": map[string]any{"location": map[string]any{"type": "string", "maxLength": 48}, "menu_key": map[string]any{"type": "string", "maxLength": 48}, "expected_menu_key": map[string]any{"type": "string", "maxLength": 48}}}}
		required = append(required, "assignments")
	default:
		fields["key"] = map[string]any{"type": "string", "maxLength": 48}
		required = append(required, "key")
		if op == "saveNavigationMenu" || op == "deleteNavigationMenu" {
			fields["if_match"] = map[string]any{"type": "string"}
			required = append(required, "if_match")
		}
		if op == "saveNavigationMenu" {
			fields["name"] = map[string]any{"anyOf": []any{map[string]any{"type": "string", "maxLength": 160}, map[string]any{"type": "null"}}}
			fields["entries"] = map[string]any{"type": "array", "maxItems": 2000, "items": map[string]any{"type": "object"}, "description": "Native navigation entry trees within the site's configured item and depth limits."}
			required = append(required, "entries")
		}
	}
	return fields, required
}
func parseNavigationInput(op string, raw []byte) (navigationInput, error) {
	return parseNavigationInputWithLimit(op, raw, navigationservice.InputLimit)
}

func parseNavigationInputWithLimit(op string, raw []byte, saveLimit int) (navigationInput, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var input *navigationInput
	var fields map[string]json.RawMessage
	limit := 64 << 10
	if op == "saveNavigationMenu" {
		limit = max(navigationservice.InputLimit, saveLimit)
	}
	if op == "assignNavigationLocations" {
		limit = navigationservice.LocationsInputLimit
	}
	if len(raw) > limit || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || json.Unmarshal(raw, &fields) != nil {
		return navigationInput{}, storage.ErrInvalid
	}
	allowed := map[string]bool{"locale": true}
	if op == "listNavigationMenus" {
		allowed["after"] = true
		allowed["limit"] = true
	} else if op == "getNavigationMenu" || op == "saveNavigationMenu" || op == "deleteNavigationMenu" {
		allowed["key"] = true
	} else if op == "getNavigationLocations" {
	} else if op == "assignNavigationLocations" {
		allowed["assignments"] = true
	} else {
		return navigationInput{}, storage.ErrInvalid
	}
	if op == "deleteNavigationMenu" {
		allowed["if_match"] = true
	}
	if op == "saveNavigationMenu" {
		allowed["if_match"] = true
		allowed["name"] = true
		allowed["entries"] = true
	}
	for key, value := range fields {
		if !allowed[key] || (string(value) == "null" && !(op == "saveNavigationMenu" && key == "name")) {
			return navigationInput{}, storage.ErrInvalid
		}
	}
	if op == "assignNavigationLocations" {
		var rows []json.RawMessage
		if json.Unmarshal(fields["assignments"], &rows) != nil {
			return navigationInput{}, storage.ErrInvalid
		}
		for _, raw := range rows {
			var row map[string]json.RawMessage
			if json.Unmarshal(raw, &row) != nil || row == nil {
				return navigationInput{}, storage.ErrInvalid
			}
			for _, name := range []string{"location", "menu_key"} {
				value, present := row[name]
				if !present || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
					return navigationInput{}, storage.ErrInvalid
				}
			}
		}
	}
	needsKey := op == "getNavigationMenu" || op == "saveNavigationMenu" || op == "deleteNavigationMenu"
	if input.Locale == "" || needsKey && input.Key == "" || op == "assignNavigationLocations" && input.Assignments == nil || op == "deleteNavigationMenu" && input.IfMatch == "" || (op == "saveNavigationMenu" && (input.IfMatch == "" || input.Entries == nil)) {
		return navigationInput{}, storage.ErrInvalid
	}
	return *input, nil
}
func (s *Server) navigationTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("The navigation operation is unavailable."), nil
	}
	navLimit := max(navigationservice.InputLimit, s.limits().MaxMenuItems*4096)
	input, err := parseNavigationInputWithLimit(op, req.Params.Arguments, navLimit)
	if err != nil {
		fields, required := navigationInputFields(op)
		return invalidArguments(req.Params.Arguments, fields, required, "Invalid navigation arguments. Check locale, menu key, entries and if_match."), nil
	}
	if op == "getNavigationLocations" || op == "assignNavigationLocations" {
		return s.navigationLocationsTool(ctx, authority, op, input)
	}
	if op == "deleteNavigationMenu" {
		return s.deleteNavigationTool(ctx, authority, input)
	}
	encode := func(data any, release storage.OperationRelease) (*mcp.CallToolResult, error) {
		body, err := navigationservice.EncodeAndFence(ctx, s.Store, navigationservice.Result[any]{Data: data, Release: release})
		if err != nil {
			return toolFailure("The navigation operation is unavailable."), nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
	}
	if op == "listNavigationMenus" {
		q := url.Values{}
		if input.After != nil {
			q.Set("after", *input.After)
		}
		if input.Limit != nil {
			q.Set("limit", strconv.Itoa(*input.Limit))
		}
		after, limit, invalid := navigationservice.ParsePage(q.Encode())
		if invalid != "" {
			return toolFailure("Invalid navigation arguments."), nil
		}
		result, err := navigationservice.List(ctx, s.Store, authority, input.Locale, after, limit)
		if err != nil {
			return toolFailure("The navigation operation is unavailable."), nil
		}
		return encode(result.Data, result.Release)
	}
	if op == "getNavigationMenu" {
		result, err := navigationservice.Read(ctx, s.Store, authority, input.Locale, input.Key, op)
		if err != nil {
			return toolFailure("The navigation operation is unavailable."), nil
		}
		return encode(navigationEnvelope{Data: result.Data, ETag: strongDraftTag(result.Data.Version)}, result.Release)
	}
	if len(input.IfMatch) < 3 {
		return toolFailure("Use the current strong menu ETag."), nil
	}
	expected, err := strconv.ParseInt(input.IfMatch[1:len(input.IfMatch)-1], 10, 64)
	if err != nil || expected < 0 || strongDraftTag(expected) != input.IfMatch {
		return toolFailure("Use the current strong menu ETag."), nil
	}
	current, err := navigationservice.Read(ctx, s.Store, authority, input.Locale, input.Key, op)
	if err != nil {
		return toolFailure("The navigation operation is unavailable."), nil
	}
	if current.Data.Version != expected {
		out, err := encode(map[string]any{"conflict": true, "etag": strongDraftTag(current.Data.Version)}, current.Release)
		if out != nil {
			out.IsError = true
		}
		return out, err
	}
	result, err := s.Store.WriteOperationNavigationMenu(ctx, authority, input.Locale, input.Key, expected, input.Entries, input.Name)
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			return toolFailure(`{"outcome":"unknown","message":"The menu may have been saved. Read it before retrying."}`), nil
		}
		return toolFailure("The navigation operation could not be saved."), nil
	}
	if result.Conflict {
		out, err := encode(map[string]any{"conflict": true, "etag": strongDraftTag(result.Menu.Version)}, result.Release)
		if out != nil {
			out.IsError = true
		}
		return out, err
	}
	out, err := encode(navigationEnvelope{Data: result.Menu, ETag: strongDraftTag(result.Menu.Version)}, result.Release)
	if err != nil || out.IsError {
		return toolFailure(`{"outcome":"unknown","message":"The menu may have been saved. Read it before retrying."}`), nil
	}
	return out, nil
}
