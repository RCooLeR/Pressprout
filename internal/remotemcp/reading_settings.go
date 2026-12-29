package remotemcp

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/readingservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type readingInput struct {
	readingservice.Input
	IfMatch string `json:"if_match"`
}
type readingEnvelope struct {
	Data storage.ReadingSettings `json:"data"`
	ETag string                  `json:"etag"`
}

func readingInputFields(op string) (map[string]any, []string) {
	if op == "listReadingTargets" {
		return readingTargetsInputFields()
	}
	fields := map[string]any{}
	if op != "setReadingSettings" {
		return fields, nil
	}
	fields["if_match"] = map[string]any{"type": "string"}
	fields["default_locale"] = map[string]any{"type": "string", "maxLength": 35}
	for _, name := range []string{"posts_per_page", "feed_items"} {
		fields[name] = map[string]any{"type": "integer", "minimum": 1, "maximum": content.MaxArchivePageSize}
	}
	fields["feed_content"] = map[string]any{"type": "string", "enum": []string{"links", "excerpt", "full"}}
	locale := map[string]any{
		"locale":        map[string]any{"type": "string", "maxLength": 35},
		"content_id":    map[string]any{"type": "string", "format": "uuid", "description": "New selection must be public on the configured host and same locale. Omission selects the locale archive."},
		"posts_page_id": map[string]any{"anyOf": []any{map[string]any{"type": "string", "format": "uuid"}, map[string]any{"type": "null"}}},
		"site_title":    map[string]any{"type": "string", "maxLength": 120},
		"tagline":       map[string]any{"type": "string", "maxLength": 280},
	}
	fields["locales"] = map[string]any{"type": "array", "minItems": 1, "maxItems": 100, "items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"locale"}, "properties": locale}}
	return fields, []string{"if_match", "default_locale", "locales"}
}
func parseReadingInput(op string, raw []byte) (readingInput, storage.ReadingSettingsChange, error) {
	var input *readingInput
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if len(raw) > readingservice.BodyLimit {
		return readingInput{}, storage.ReadingSettingsChange{}, readingservice.ErrInput
	}
	if op == "getReadingSettings" {
		var fields map[string]json.RawMessage
		if jsonv2.Unmarshal(raw, &fields) != nil || fields == nil || len(fields) != 0 {
			return readingInput{}, storage.ReadingSettingsChange{}, readingservice.ErrInput
		}
		return readingInput{}, storage.ReadingSettingsChange{}, nil
	}
	if op != "setReadingSettings" || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || input.IfMatch == "" {
		return readingInput{}, storage.ReadingSettingsChange{}, readingservice.ErrInput
	}
	change, err := input.Change()
	return *input, change, err
}
func readingToolResult[T any](ctx context.Context, s *Server, data T, release storage.OperationRelease) (*mcp.CallToolResult, error) {
	body, err := readingservice.EncodeAndFence(ctx, readingservice.Service{Store: s.Store, HostID: s.HostID}, readingservice.Result[T]{Data: data, Release: release})
	if err != nil {
		return toolFailure("The Reading settings operation is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
func (s *Server) readingTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("The Reading settings operation is unavailable."), nil
	}
	if op == "listReadingTargets" {
		return s.readingTargetsTool(ctx, authority, req.Params.Arguments)
	}
	input, change, err := parseReadingInput(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid Reading settings arguments."), nil
	}
	service := readingservice.Service{Store: s.Store, HostID: s.HostID}
	if op == "getReadingSettings" {
		result, err := service.Read(ctx, authority, op)
		if err != nil {
			return toolFailure("The Reading settings operation is unavailable."), nil
		}
		return readingToolResult(ctx, s, readingEnvelope{Data: result.Data, ETag: strongDraftTag(result.Data.Version)}, result.Release)
	}
	if len(input.IfMatch) < 3 {
		return toolFailure("Use the current strong Reading settings ETag."), nil
	}
	expected, err := strconv.ParseInt(input.IfMatch[1:len(input.IfMatch)-1], 10, 64)
	if err != nil || expected < 0 || strongDraftTag(expected) != input.IfMatch {
		return toolFailure("Use the current strong Reading settings ETag."), nil
	}
	result, err := service.Write(ctx, authority, expected, change)
	if err != nil {
		return toolFailure("The Reading settings could not be saved."), nil
	}
	if result.Conflict {
		out, err := readingToolResult(ctx, s, map[string]any{"conflict": true, "etag": strongDraftTag(result.Settings.Version)}, result.Release)
		if out != nil {
			out.IsError = true
		}
		return out, err
	}
	out, err := readingToolResult(ctx, s, readingEnvelope{Data: result.Settings, ETag: strongDraftTag(result.Settings.Version)}, result.Release)
	if err != nil || out.IsError {
		return toolFailure(`{"outcome":"unknown","message":"Reading settings may have been saved. Read them before retrying."}`), nil
	}
	return out, nil
}
