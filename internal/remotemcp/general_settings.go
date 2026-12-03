package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"pressprout/internal/generalsettingsservice"
	"pressprout/internal/storage"
)

type generalSettingsInput struct {
	IfMatch    string `json:"if_match"`
	TimeZone   string `json:"time_zone"`
	DateFormat string `json:"date_format"`
	TimeFormat string `json:"time_format"`
	WeekStart  int    `json:"week_start"`
}
type generalSettingsEnvelope struct {
	Data storage.DelegatedGeneralSettings `json:"data"`
	ETag string                           `json:"etag"`
}

func generalSettingsInputFields(op string) (map[string]any, []string) {
	fields := map[string]any{}
	if op != "setGeneralSettings" {
		return fields, nil
	}
	fields["if_match"] = map[string]any{"type": "string"}
	for _, name := range []string{"time_zone", "date_format", "time_format"} {
		fields[name] = map[string]any{"type": "string", "maxLength": 64}
	}
	fields["week_start"] = map[string]any{"type": "integer", "minimum": 0, "maximum": 6}
	return fields, []string{"if_match", "time_zone", "date_format", "time_format", "week_start"}
}
func parseGeneralSettingsInput(op string, raw []byte) (generalSettingsInput, error) {
	if op != "getGeneralSettings" && op != "setGeneralSettings" {
		return generalSettingsInput{}, storage.ErrInvalid
	}
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var input *generalSettingsInput
	var supplied map[string]json.RawMessage
	if len(raw) > 8<<10 || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || json.Unmarshal(raw, &supplied) != nil {
		return generalSettingsInput{}, storage.ErrInvalid
	}
	fields, required := generalSettingsInputFields(op)
	for name, value := range supplied {
		if _, ok := fields[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return generalSettingsInput{}, storage.ErrInvalid
		}
	}
	for _, name := range required {
		if _, ok := supplied[name]; !ok {
			return generalSettingsInput{}, storage.ErrInvalid
		}
	}
	return *input, nil
}
func generalSettingsToolResult[T any](ctx context.Context, s *Server, data T, release storage.OperationRelease) (*mcp.CallToolResult, error) {
	body, err := generalsettingsservice.EncodeAndFence(ctx, generalsettingsservice.Service{Store: s.Store}, generalsettingsservice.Result[T]{Data: data, Release: release})
	if err != nil {
		return toolFailure("The General settings operation is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
func (s *Server) generalSettingsTool(ctx context.Context, remote storage.RemoteMCPAuthority, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, op)
	if err != nil {
		return toolFailure("The General settings operation is unavailable."), nil
	}
	input, err := parseGeneralSettingsInput(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid tool arguments."), nil
	}
	service := generalsettingsservice.Service{Store: s.Store}
	if op == "getGeneralSettings" {
		result, err := service.Read(ctx, authority)
		if err != nil {
			return toolFailure("The General settings operation is unavailable."), nil
		}
		return generalSettingsToolResult(ctx, s, generalSettingsEnvelope{Data: result.Data, ETag: strongDraftTag(result.Data.Version)}, result.Release)
	}
	if len(input.IfMatch) < 3 {
		return toolFailure("Use the current strong General settings ETag."), nil
	}
	expected, err := strconv.ParseInt(input.IfMatch[1:len(input.IfMatch)-1], 10, 64)
	if err != nil || expected < 0 || strongDraftTag(expected) != input.IfMatch {
		return toolFailure("Use the current strong General settings ETag."), nil
	}
	result, err := service.Write(ctx, authority, expected, storage.DelegatedGeneralSettings{TimeZone: input.TimeZone, DateFormat: input.DateFormat, TimeFormat: input.TimeFormat, WeekStart: input.WeekStart})
	if err != nil {
		return toolFailure("The General settings could not be saved."), nil
	}
	if result.Conflict {
		out, err := generalSettingsToolResult(ctx, s, map[string]any{"conflict": true, "etag": strongDraftTag(result.Settings.Version)}, result.Release)
		if out != nil {
			out.IsError = true
		}
		return out, err
	}
	out, err := generalSettingsToolResult(ctx, s, generalSettingsEnvelope{Data: result.Settings, ETag: strongDraftTag(result.Settings.Version)}, result.Release)
	if err != nil || out.IsError {
		return toolFailure(`{"outcome":"unknown","message":"General settings may have been saved. Read them before retrying."}`), nil
	}
	return out, nil
}
