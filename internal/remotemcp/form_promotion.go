package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pressprout/internal/formservice"
	"pressprout/internal/storage"
)

func formPromotionFields() (map[string]any, []string) {
	fields, required := formSubmissionFields("getFormSubmission")
	fields["title"] = map[string]any{"type": "string"}
	fields["slug"] = map[string]any{"type": "string"}
	fields["locale"] = map[string]any{"type": "string"}
	return fields, append(required, "title", "slug")
}

func parseFormPromotion(raw []byte) (string, string, formservice.PromotionInput, error) {
	var fields map[string]json.RawMessage
	if len(raw) > 4096 || jsonv2.Unmarshal(raw, &fields) != nil || fields == nil {
		return "", "", formservice.PromotionInput{}, storage.ErrInvalid
	}
	allowed, required := formPromotionFields()
	for name, value := range fields {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return "", "", formservice.PromotionInput{}, storage.ErrInvalid
		}
	}
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return "", "", formservice.PromotionInput{}, storage.ErrInvalid
		}
	}
	var in struct {
		FormKey string `json:"form_key"`
		ID      string `json:"submission_id"`
		Title   string `json:"title"`
		Slug    string `json:"slug"`
		Locale  string `json:"locale"`
	}
	if jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil {
		return "", "", formservice.PromotionInput{}, storage.ErrInvalid
	}
	if _, ok := formservice.ParseTarget(in.FormKey, in.ID); !ok {
		return "", "", formservice.PromotionInput{}, storage.ErrInvalid
	}
	return in.FormKey, in.ID, formservice.PromotionInput{Title: in.Title, Slug: in.Slug, Locale: in.Locale}, nil
}

func (s *Server) formPromotionTool(ctx context.Context, remote storage.RemoteMCPAuthority, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, "createDraftFromFormSubmission")
	if err != nil {
		return toolFailure("Form submission promotion is unavailable."), nil
	}
	key, value, input, err := parseFormPromotion(req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid form submission promotion arguments."), nil
	}
	id, _ := formservice.ParseTarget(key, value)
	result, _, err := formservice.Promote(ctx, s.Store, authority, key, id, input)
	unknown := func() *mcp.CallToolResult {
		return toolFailure(`{"outcome":"unknown","retry":"inspect_receipt_before_retry"}`)
	}
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		return unknown(), nil
	}
	if err != nil {
		return toolFailure("Form submission promotion is unavailable."), nil
	}
	body, err := formservice.EncodeAndFence(ctx, s.Store, result)
	if err != nil {
		if result.Release.Committed() {
			return unknown(), nil
		}
		return toolFailure("Form submission promotion is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
