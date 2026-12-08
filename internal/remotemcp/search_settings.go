package remotemcp

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/searchsettingsservice"
	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type searchSettingsInput struct {
	searchsettingsservice.Input
	IfMatch string `json:"if_match"`
}
type searchSettingsEnvelope struct {
	Data semantic.SettingsStatus `json:"data"`
	ETag string                  `json:"etag"`
}

func searchSettingsInputFields(op string) (map[string]any, []string) {
	fields := map[string]any{}
	if op != "setSearchSettings" {
		return fields, nil
	}
	fields["if_match"] = map[string]any{"type": "string"}
	fields["mode"] = map[string]any{"type": "string", "enum": []string{"runtime", "keyword", "hybrid"}}
	fields["profile_id"] = map[string]any{"type": "string", "maxLength": 64, "description": "Exact provisioned fingerprint for hybrid; empty or omitted for runtime and keyword."}
	return fields, []string{"if_match", "mode"}
}
func parseSearchSettingsInput(op string, raw []byte) (searchSettingsInput, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if len(raw) > searchsettingsservice.BodyLimit {
		return searchSettingsInput{}, storage.ErrInvalid
	}
	if op == "getSearchSettings" {
		var fields map[string]json.RawMessage
		if jsonv2.Unmarshal(raw, &fields) != nil || fields == nil || len(fields) != 0 {
			return searchSettingsInput{}, storage.ErrInvalid
		}
		return searchSettingsInput{}, nil
	}
	var input *searchSettingsInput
	if op != "setSearchSettings" || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || input.IfMatch == "" || storage.ValidateSearchSettings(input.Settings()) != nil {
		return searchSettingsInput{}, storage.ErrInvalid
	}
	return *input, nil
}
func searchSettingsToolResult[T any](ctx context.Context, s *Server, data T, release storage.OperationRelease) (*mcp.CallToolResult, error) {
	body, err := searchsettingsservice.EncodeAndFence(ctx, searchsettingsservice.Service{Store: s.Store}, searchsettingsservice.Result[T]{Data: data, Release: release})
	if err != nil {
		return toolFailure("The Search settings operation is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
func (s *Server) searchSettingsTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("The Search settings operation is unavailable."), nil
	}
	input, err := parseSearchSettingsInput(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid Search settings arguments."), nil
	}
	service := searchsettingsservice.Service{Store: s.Store, HostID: s.HostID, Search: s.Search}
	if op == "getSearchSettings" {
		result, err := service.Read(ctx, authority)
		if err != nil {
			return toolFailure("The Search settings operation is unavailable."), nil
		}
		return searchSettingsToolResult(ctx, s, searchSettingsEnvelope{Data: result.Data, ETag: strongDraftTag(result.Data.Version)}, result.Release)
	}
	if len(input.IfMatch) < 3 {
		return toolFailure("Use the current strong Search settings ETag."), nil
	}
	expected, err := strconv.ParseInt(input.IfMatch[1:len(input.IfMatch)-1], 10, 64)
	if err != nil || expected < 0 || strongDraftTag(expected) != input.IfMatch {
		return toolFailure("Use the current strong Search settings ETag."), nil
	}
	result, err := service.Write(ctx, authority, expected, input.Input)
	unknown := func() (*mcp.CallToolResult, error) {
		return toolFailure(`{"outcome":"unknown","message":"Search settings may have been saved. Read them before retrying."}`), nil
	}
	if err != nil {
		if result.Release.Committed() {
			return unknown()
		}
		return toolFailure("The Search settings could not be saved."), nil
	}
	if result.Conflict {
		out, err := searchSettingsToolResult(ctx, s, map[string]any{"conflict": true, "etag": strongDraftTag(result.Status.Version)}, result.Release)
		if out != nil {
			out.IsError = true
		}
		return out, err
	}
	out, err := searchSettingsToolResult(ctx, s, searchSettingsEnvelope{Data: result.Status, ETag: strongDraftTag(result.Status.Version)}, result.Release)
	if err != nil || out.IsError {
		return unknown()
	}
	return out, nil
}
