package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"math"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/seowriteservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type seoWriteArguments struct {
	ContentID string          `json:"content_id"`
	IfMatch   string          `json:"if_match"`
	Patch     json.RawMessage `json:"patch"`
	Phrases   json.RawMessage `json:"phrases"`
	Related   json.RawMessage `json:"related"`
	Settings  json.RawMessage `json:"settings"`
}

func seoWriteFields(op string) (map[string]any, []string) {
	fields := map[string]any{"if_match": map[string]any{"type": "string", "maxLength": 21}}
	required := []string{"if_match"}
	if op != "setSiteSEOSettings" {
		fields["content_id"] = map[string]any{"type": "string", "format": "uuid"}
		required = append(required, "content_id")
	}
	switch op {
	case "saveEditorialSEO":

		properties := map[string]any{}
		for _, name := range []string{"title", "description", "social_title", "social_description", "twitter_title", "twitter_description"} {
			limit := 256
			if name == "description" || name == "social_description" || name == "twitter_description" {
				limit = 512
			}
			properties[name] = map[string]any{"type": "string", "maxLength": limit, "description": "Native limit is characters; empty clears this override."}
		}
		properties["noindex"] = map[string]any{"type": "boolean"}
		properties["nofollow"] = map[string]any{"type": "boolean"}
		fields["patch"] = map[string]any{"type": "object", "additionalProperties": false, "minProperties": 1, "properties": properties}

		required = append(required, "patch")
	case "setArticleSEOFocus":
		fields["phrases"] = map[string]any{"type": "array", "maxItems": 6, "items": map[string]any{"type": "string", "maxLength": 256}}
		fields["related"] = map[string]any{"type": "array", "maxItems": 32, "items": map[string]any{"type": "array", "minItems": 1, "maxItems": 6, "items": map[string]any{"type": "string", "maxLength": 256}}}
		required = append(required, "phrases")
	case "setSiteSEOSettings":
		fields["settings"] = siteSEOWriteSchema()
		required = append(required, "settings")
	}
	return fields, required
}

// The native SiteSEO validator remains authoritative for character and byte limits,
// title placeholders, paired organization values and public rendition checks.
func siteSEOWriteSchema() map[string]any {
	text := func(limit int) map[string]any {
		return map[string]any{"type": "string", "maxLength": limit, "description": "Native text limit is measured in characters; omission restores the default."}
	}
	robots := map[string]any{}
	for _, name := range []string{"noindex", "nofollow", "noarchive", "nosnippet", "noimageindex"} {
		robots[name] = map[string]any{"type": "boolean"}
	}
	verification := map[string]any{}
	for service := range content.VerificationServices {
		verification[service] = map[string]any{"type": "string", "minLength": 1, "maxLength": 128, "pattern": "^[A-Za-z0-9_.:=+/-]{1,128}$"}
	}
	properties := map[string]any{
		"title_pattern": text(256), "title_separator": map[string]any{"type": "string", "maxLength": 8, "description": "Up to eight characters and 32 UTF-8 bytes, without surrounding spaces or braces."},
		"description": text(512), "social_title": text(256), "social_description": text(512), "organization_name": text(256),
		"organization_url":     map[string]any{"type": "string", "maxLength": 2048, "description": "Empty or a native valid HTTPS organization URL. Required together with a nonempty organization_name."},
		"x_username":           map[string]any{"type": "string", "maxLength": 15, "pattern": "^$|^[A-Za-z0-9_]{1,15}$"},
		"social_image":         map[string]any{"type": "string", "maxLength": 36, "description": "Empty or a lowercase media-version UUID. A newly selected version must have a public rendition."},
		"organization_logo":    map[string]any{"type": "string", "maxLength": 36, "description": "Empty or a lowercase public media-version UUID; requires organization_url."},
		"organization_same_as": map[string]any{"type": "array", "maxItems": 10, "uniqueItems": true, "items": map[string]any{"type": "string", "maxLength": 2048}, "description": "Distinct HTTPS profile URLs; requires organization_url."},
		"verification":         map[string]any{"type": "object", "additionalProperties": false, "properties": verification},
		"robots_txt":           map[string]any{"type": "string", "maxLength": 8192, "description": "Native maximum 8 KiB of UTF-8 robots rules; line endings are normalized."},
		"types": map[string]any{"type": "object", "maxProperties": 256, "propertyNames": map[string]any{"type": "string", "minLength": 1, "maxLength": 64}, "additionalProperties": map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
			"title_pattern": text(256), "description": text(512), "robots": map[string]any{"type": "object", "additionalProperties": false, "properties": robots}, "schema_type": map[string]any{"type": "string", "enum": []string{"", content.SchemaArticle, content.SchemaBlogPosting, content.SchemaNewsArticle, content.SchemaWebPage}},
		}}},
	}
	return map[string]any{"type": "object", "additionalProperties": false, "properties": properties, "description": "Complete native site SEO replacement. Omitted settings restore defaults. Changes affect existing public SEO immediately; title_pattern requires {title} exactly once and accepts {site}/{sep}. Administration email, identity and deployment configuration are excluded."}
}

func parseSEOWriteArguments(op string, raw []byte) (uuid.UUID, int64, storage.SEOWriteInput, error) {
	invalid := func() (uuid.UUID, int64, storage.SEOWriteInput, error) {
		return uuid.Nil, 0, storage.SEOWriteInput{}, storage.ErrInvalid
	}
	if len(raw) == 0 || int64(len(raw)) > seowriteservice.BodyLimit(op)+(8<<10) {
		return invalid()
	}
	var input *seoWriteArguments
	var members map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || json.Unmarshal(raw, &members) != nil {
		return invalid()
	}
	fields, required := seoWriteFields(op)
	for name, value := range members {
		if _, ok := fields[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return invalid()
		}
	}
	for _, name := range required {
		if _, ok := members[name]; !ok {
			return invalid()
		}
	}
	target := uuid.Nil
	if op != "setSiteSEOSettings" {
		var err error
		target, err = uuid.Parse(input.ContentID)
		if err != nil || target == uuid.Nil || target.String() != input.ContentID {
			return invalid()
		}
	}
	if len(input.IfMatch) < 3 || len(input.IfMatch) > 21 {
		return invalid()
	}
	expected, err := strconv.ParseInt(input.IfMatch[1:len(input.IfMatch)-1], 10, 64)
	if err != nil || expected < 0 || expected == math.MaxInt64 || strongDraftTag(expected) != input.IfMatch || op == "saveEditorialSEO" && expected < 1 {
		return invalid()
	}
	var body []byte
	switch op {
	case "saveEditorialSEO":
		body = input.Patch
	case "setSiteSEOSettings":
		body = input.Settings
	case "setArticleSEOFocus":
		object := map[string]json.RawMessage{"phrases": input.Phrases}
		if input.Related != nil {
			object["related"] = input.Related
		}
		body, err = json.Marshal(object)
	default:
		return invalid()
	}
	if err != nil {
		return invalid()
	}
	parsed, err := seowriteservice.Parse(op, body)
	if err != nil {
		return invalid()
	}
	return target, expected, parsed, nil
}
func (s *Server) seoWriteTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("The SEO operation is unavailable."), nil
	}
	target, expected, input, err := parseSEOWriteArguments(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid SEO mutation arguments or ETag."), nil
	}
	release, err := s.Store.PrepareSEOWrite(ctx, authority, op, target)
	if err != nil {
		return toolFailure("The SEO operation is unavailable."), nil
	}
	result, err := s.Store.WriteSEOOperation(ctx, authority, op, target, expected, input)
	unknown := func() (*mcp.CallToolResult, error) {
		return toolFailure(`{"outcome":"unknown","message":"SEO settings may have changed. Read them before retrying."}`), nil
	}
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		return unknown()
	}
	if err != nil {
		if fence := s.Store.FenceOperationRelease(ctx, release); fence != nil {
			return toolFailure("The SEO operation is unavailable."), nil
		}
		return toolFailure("SEO settings could not be saved; read the resource and check its native input rules."), nil
	}
	data := map[string]any{"data": result.Data, "etag": strongDraftTag(result.Version)}
	if result.Conflict {
		data["conflict"] = true
		if op == "setSiteSEOSettings" {
			delete(data, "data")
		}
	}
	body, err := seowriteservice.EncodeAndFence(ctx, s.Store, result, op, data)
	if err != nil {
		if result.Changed {
			return unknown()
		}
		return toolFailure("The SEO operation is unavailable."), nil
	}
	return &mcp.CallToolResult{IsError: result.Conflict, Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
