package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/consentservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/consent"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type consentInput struct {
	Cursor               string                    `json:"cursor"`
	IfMatch              string                    `json:"if_match"`
	Notices              map[string]consent.Notice `json:"notices"`
	ChoiceTTLDays        int                       `json:"choice_ttl_days"`
	RememberUntilChange  bool                      `json:"remember_until_change,omitempty"`
	ReceiptRetentionDays int                       `json:"receipt_retention_days"`
	Services             []consent.Service         `json:"services"`
	Regional             *consent.RegionalPolicy   `json:"regional"`
	Vendors              *consent.VendorSettings   `json:"vendors"`
}

// consentServiceKinds are the service kinds an operator may declare: the generic
// loaders and the built-in vendor adapters. GA4 stays with measurement settings.
var consentServiceKinds = []string{"iframe", "script", "custom", "gtm", "google_ads", "clarity", "uet", "meta_pixel", "tiktok_pixel", "linkedin_insight", "pinterest_tag", "x_pixel", "reddit_pixel", "snapchat_pixel", "plausible", "matomo", "umami", "posthog", "hotjar", "cloudflare_analytics", "youtube", "google_maps"}

func consentInputFields(op string) (map[string]any, []string) {
	fields := map[string]any{}
	if op == "getConsentPolicies" || op == "getConsentReceipts" {
		fields["cursor"] = map[string]any{"type": "string", "maxLength": 512}
	}
	if op != "setConsentSettings" {
		return fields, nil
	}
	fields["if_match"] = map[string]any{"type": "string"}
	text := func(limit int) map[string]any { return map[string]any{"type": "string", "maxLength": limit} }
	// JSON Schema wants required as an array; an object without required members
	// omits it, since strict clients such as Claude drop a tool whose schema says null.
	object := func(properties map[string]any, required ...string) map[string]any {
		schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
		if len(required) > 0 {
			schema["required"] = required
		}
		return schema
	}
	notice := object(map[string]any{"title": text(120), "description": text(4000), "privacy_url": text(2048)}, "title", "description", "privacy_url")
	decl := object(map[string]any{"name": text(128), "type": map[string]any{"type": "string", "enum": []string{"cookie", "localStorage"}}, "domain": text(253), "path": text(512)}, "name", "type")
	processing := object(map[string]any{"sale": map[string]any{"type": "boolean"}, "sharing": map[string]any{"type": "boolean"}, "targeted_advertising": map[string]any{"type": "boolean"}, "sensitive_data": map[string]any{"type": "boolean"}}, "sale", "sharing", "targeted_advertising", "sensitive_data")
	service := object(map[string]any{"id": text(64), "name": text(120), "description": text(4000), "descriptions": map[string]any{"type": "object", "maxProperties": 256, "additionalProperties": text(4000)}, "provider": text(200), "category": map[string]any{"type": "string", "enum": []string{"preferences", "analytics", "marketing"}}, "kind": map[string]any{"type": "string", "enum": consentServiceKinds}, "destination": text(2048), "measurement_id": text(34), "tag_id": text(253), "policy_url": text(2048), "storage": map[string]any{"type": "array", "maxItems": 32, "items": decl}, "processing": processing, "requires_authorization": map[string]any{"type": "boolean"}}, "id", "name", "description", "provider", "category", "kind", "policy_url", "storage")
	rights := object(map[string]any{"request_url": text(2048), "appeal_url": text(2048)})
	profiles := len(consent.RegionalProfiles())
	byProfile := func(item map[string]any) map[string]any {
		return map[string]any{"type": "object", "maxProperties": profiles, "additionalProperties": item}
	}
	links := map[string]any{"type": "object", "maxProperties": 256, "additionalProperties": rights}
	notices := map[string]any{"type": "object", "minProperties": 1, "maxProperties": 256, "additionalProperties": notice}
	regional := object(map[string]any{
		"rules_version":       map[string]any{"type": "string", "enum": []string{consent.RegionalRulesVersion, "2026-12-03"}},
		"applicable_profiles": map[string]any{"type": "array", "maxItems": profiles, "uniqueItems": true, "items": text(64)},
		"notices":             byProfile(notices), "rights": links, "profile_rights": byProfile(links),
		"blocked_services": byProfile(map[string]any{"type": "array", "minItems": 1, "maxItems": 64, "uniqueItems": true, "items": text(63)}),
	}, "rules_version", "applicable_profiles")
	fields["notices"] = notices
	fields["choice_ttl_days"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 730}
	fields["remember_until_change"] = map[string]any{"type": "boolean"}
	fields["receipt_retention_days"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 3650}
	fields["services"] = map[string]any{"type": "array", "maxItems": 64, "items": service}
	fields["regional"] = map[string]any{"anyOf": []any{regional, map[string]any{"type": "null"}}}
	regionDefault := object(map[string]any{"regions": map[string]any{"type": "array", "minItems": 1, "maxItems": 64, "uniqueItems": true, "items": text(6)},
		"granted": map[string]any{"type": "array", "minItems": 1, "uniqueItems": true, "items": map[string]any{"type": "string", "enum": []string{"ad_storage", "ad_user_data", "ad_personalization", "analytics_storage", "functionality_storage", "personalization_storage"}}}}, "regions", "granted")
	google := object(map[string]any{"ga4_delivery": map[string]any{"type": "string", "enum": []string{consent.GA4DeliveryDirect, consent.GA4DeliveryGTM}},
		"wait_for_update_ms": map[string]any{"type": "integer", "minimum": 0, "maximum": 10000}, "ads_data_redaction": map[string]any{"type": "boolean"},
		"url_passthrough": map[string]any{"type": "boolean"}, "region_defaults": map[string]any{"type": "array", "maxItems": 20, "items": regionDefault}})
	vendors := object(map[string]any{"mode": map[string]any{"type": "string", "enum": []string{consent.VendorModeBasic, consent.VendorModeAdvanced}}, "google": google}, "mode")
	fields["vendors"] = map[string]any{"anyOf": []any{vendors, map[string]any{"type": "null"}}}
	return fields, []string{"if_match", "notices", "choice_ttl_days", "receipt_retention_days", "services"}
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
		if _, ok := fields[name]; !ok || (name != "regional" && name != "vendors" && bytes.Equal(bytes.TrimSpace(value), []byte("null"))) {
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
	for _, nullable := range []string{"regional", "vendors"} {
		if value[nullable] == nil {
			delete(value, nullable)
		}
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
func (s *Server) consentTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, op)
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
		result, e := service.HistoryPolicies(ctx, authority, input.Cursor)
		if e != nil {
			return toolFailure("The consent operation is unavailable."), nil
		}
		return consentToolResult(ctx, s, service, result)
	case "getConsentReceipts":
		result, e := service.HistoryReceipts(ctx, authority, input.Cursor)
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
		setting, e := (consentservice.Input{Notices: input.Notices, ChoiceTTLDays: input.ChoiceTTLDays, RememberUntilChange: input.RememberUntilChange, ReceiptRetentionDays: input.ReceiptRetentionDays, Services: input.Services, Regional: input.Regional, Vendors: input.Vendors}).Setting()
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
