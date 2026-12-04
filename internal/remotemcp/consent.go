package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"strconv"

	"github.com/RCooLeR/consent"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pressprout/internal/consentservice"
	"pressprout/internal/storage"
)

type consentInput struct {
	IfMatch              string                    `json:"if_match"`
	Enabled              *bool                     `json:"enabled"`
	Notices              map[string]consent.Notice `json:"notices"`
	ChoiceTTLDays        int                       `json:"choice_ttl_days"`
	ReceiptRetentionDays int                       `json:"receipt_retention_days"`
	Services             []consent.Service         `json:"services"`
	Regional             *consent.RegionalPolicy   `json:"regional"`
}

func consentInputFields(op string) (map[string]any, []string) {
	fields := map[string]any{}
	if op != "setConsentSettings" {
		return fields, nil
	}
	fields["if_match"] = map[string]any{"type": "string"}
	fields["enabled"] = map[string]any{"type": "boolean"}
	text := func(limit int) map[string]any { return map[string]any{"type": "string", "maxLength": limit} }
	object := func(properties map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	}
	notice := object(map[string]any{"title": text(120), "description": text(4000), "privacy_url": text(2048)}, "title", "description", "privacy_url")
	decl := object(map[string]any{"name": text(128), "type": map[string]any{"type": "string", "enum": []string{"cookie", "localStorage"}}, "domain": text(253), "path": text(512)}, "name", "type")
	processing := object(map[string]any{"sale": map[string]any{"type": "boolean"}, "sharing": map[string]any{"type": "boolean"}, "targeted_advertising": map[string]any{"type": "boolean"}, "sensitive_data": map[string]any{"type": "boolean"}}, "sale", "sharing", "targeted_advertising", "sensitive_data")
	service := object(map[string]any{"id": text(64), "name": text(120), "description": text(4000), "provider": text(200), "category": map[string]any{"type": "string", "enum": []string{"preferences", "analytics", "marketing"}}, "kind": map[string]any{"type": "string", "enum": []string{"iframe", "script", "custom"}}, "destination": text(2048), "measurement_id": text(34), "policy_url": text(2048), "storage": map[string]any{"type": "array", "maxItems": 32, "items": decl}, "processing": processing}, "id", "name", "description", "provider", "category", "kind", "policy_url", "storage")
	rights := object(map[string]any{"request_url": text(2048), "appeal_url": text(2048)})
	regional := object(map[string]any{"rules_version": map[string]any{"type": "string"}, "applicable_profiles": map[string]any{"type": "array", "maxItems": 32, "uniqueItems": true, "items": text(64)}, "notices": map[string]any{"type": "object", "maxProperties": 32, "additionalProperties": map[string]any{"type": "object", "maxProperties": 20, "additionalProperties": notice}}, "rights": map[string]any{"type": "object", "maxProperties": 20, "additionalProperties": rights}}, "rules_version", "applicable_profiles")
	fields["notices"] = map[string]any{"type": "object", "minProperties": 1, "maxProperties": 20, "additionalProperties": notice}
	fields["choice_ttl_days"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 730}
	fields["receipt_retention_days"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 3650}
	fields["services"] = map[string]any{"type": "array", "maxItems": 64, "items": service}
	fields["regional"] = map[string]any{"anyOf": []any{regional, map[string]any{"type": "null"}}}
	return fields, []string{"if_match", "enabled", "notices", "choice_ttl_days", "receipt_retention_days", "services"}
}
func parseConsentInput(op string, raw []byte) (consentInput, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if len(raw) > consent.MaxPolicyBytes+(64<<10) {
		return consentInput{}, storage.ErrInvalid
	}
	var input *consentInput
	var supplied map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || json.Unmarshal(raw, &supplied) != nil {
		return consentInput{}, storage.ErrInvalid
	}
	fields, required := consentInputFields(op)
	for name, value := range supplied {
		if _, ok := fields[name]; !ok || (name != "regional" && bytes.Equal(bytes.TrimSpace(value), []byte("null"))) {
			return consentInput{}, storage.ErrInvalid
		}
	}
	for _, name := range required {
		if _, ok := supplied[name]; !ok {
			return consentInput{}, storage.ErrInvalid
		}
	}
	var value map[string]any
	if json.Unmarshal(raw, &value) != nil {
		return consentInput{}, storage.ErrInvalid
	}
	if value["regional"] == nil {
		delete(value, "regional")
	}
	if hasConsentNull(value) {
		return consentInput{}, storage.ErrInvalid
	}
	return *input, nil
}
func hasConsentNull(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case map[string]any:
		for _, item := range v {
			if hasConsentNull(item) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if hasConsentNull(item) {
				return true
			}
		}
	}
	return false
}
func consentToolResult[T any](ctx context.Context, s *Server, service consentservice.Service, result consentservice.Result[T]) (*mcp.CallToolResult, error) {
	body, err := consentservice.EncodeAndFence(ctx, service, result)
	if err != nil {
		return toolFailure("The consent operation is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
func (s *Server) consentTool(ctx context.Context, remote storage.RemoteMCPAuthority, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, op)
	if err != nil {
		return toolFailure("The consent operation is unavailable."), nil
	}
	input, err := parseConsentInput(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid consent arguments."), nil
	}
	service := consentservice.Service{Store: s.Store, CurrentTheme: s.CurrentTheme}
	switch op {
	case "getConsentSettings":
		result, e := service.Read(ctx, authority)
		if e != nil {
			return toolFailure("The consent operation is unavailable."), nil
		}
		return consentToolResult(ctx, s, service, consentservice.Result[any]{Data: map[string]any{"data": result.Data, "etag": strongDraftTag(result.Data.Version)}, Release: result.Release})
	case "getConsentPolicies":
		result, e := service.HistoryPolicies(ctx, authority)
		if e != nil {
			return toolFailure("The consent operation is unavailable."), nil
		}
		return consentToolResult(ctx, s, service, result)
	case "getConsentReceipts":
		result, e := service.HistoryReceipts(ctx, authority)
		if e != nil {
			return toolFailure("The consent operation is unavailable."), nil
		}
		return consentToolResult(ctx, s, service, result)
	case "setConsentSettings":
		if len(input.IfMatch) < 3 {
			return toolFailure("Use the current strong consent settings ETag."), nil
		}
		expected, e := strconv.ParseInt(input.IfMatch[1:len(input.IfMatch)-1], 10, 64)
		if e != nil || expected < 0 || strongDraftTag(expected) != input.IfMatch {
			return toolFailure("Use the current strong consent settings ETag."), nil
		}
		setting, e := (consentservice.Input{Enabled: input.Enabled, Notices: input.Notices, ChoiceTTLDays: input.ChoiceTTLDays, ReceiptRetentionDays: input.ReceiptRetentionDays, Services: input.Services, Regional: input.Regional}).Setting()
		if e != nil {
			return toolFailure("Invalid consent settings."), nil
		}
		result, conflict, e := service.Write(ctx, authority, expected, setting)
		if errors.Is(e, storage.ErrWriteOutcomeUnknown) {
			return toolFailure(`{"outcome":"unknown","message":"Consent settings may have been saved. Read them before retrying."}`), nil
		}
		if e != nil {
			return toolFailure("Consent settings could not be saved."), nil
		}
		if conflict {
			out, e := consentToolResult(ctx, s, service, consentservice.Result[any]{Data: map[string]any{"conflict": true, "etag": strongDraftTag(result.Data.Version)}, Release: result.Release})
			if out != nil {
				out.IsError = true
			}
			return out, e
		}
		out, e := consentToolResult(ctx, s, service, consentservice.Result[any]{Data: map[string]any{"data": result.Data, "etag": strongDraftTag(result.Data.Version)}, Release: result.Release})
		if e != nil || out.IsError {
			return toolFailure(`{"outcome":"unknown","message":"Consent settings may have been saved. Read them before retrying."}`), nil
		}
		return out, nil
	}
	return toolFailure("Unsupported consent operation."), nil
}
