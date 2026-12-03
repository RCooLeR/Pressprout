package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"net/url"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"pressprout/internal/seoreadservice"
	"pressprout/internal/storage"
)

type seoReadInput struct {
	ContentID *string `json:"content_id"`
	After     *string `json:"after"`
	Limit     *int    `json:"limit"`
	Locale    *string `json:"locale"`
	Type      *string `json:"type"`
}

func seoReadFields(op string) (map[string]any, []string) {
	fields := map[string]any{}
	if op == "getArticleSEOFocus" {
		fields["content_id"] = map[string]any{"type": "string", "format": "uuid"}
		return fields, []string{"content_id"}
	}
	if op == "listEditorialSEODrafts" {
		fields["after"] = map[string]any{"type": "string", "format": "uuid"}
		fields["limit"] = map[string]any{"type": "integer", "minimum": 1}
		fields["locale"] = map[string]any{"type": "string"}
		fields["type"] = map[string]any{"type": "string"}
	}
	return fields, nil
}
func parseSEOReadInput(op string, raw []byte) (uuid.UUID, string, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if len(raw) > 8<<10 {
		return uuid.Nil, "", storage.ErrInvalid
	}
	var input *seoReadInput
	var fields map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || json.Unmarshal(raw, &fields) != nil {
		return uuid.Nil, "", storage.ErrInvalid
	}
	allowed, _ := seoReadFields(op)
	for name, v := range fields {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return uuid.Nil, "", storage.ErrInvalid
		}
	}
	target := uuid.Nil
	if op == "getArticleSEOFocus" {
		if input.ContentID == nil {
			return target, "", storage.ErrInvalid
		}
		var err error
		target, err = uuid.Parse(*input.ContentID)
		if err != nil || target == uuid.Nil || target.String() != *input.ContentID {
			return uuid.Nil, "", storage.ErrInvalid
		}
	}
	q := url.Values{}
	for _, field := range []struct {
		name  string
		value *string
	}{{"after", input.After}, {"locale", input.Locale}, {"type", input.Type}} {
		if field.value != nil {
			q.Set(field.name, *field.value)
		}
	}
	if input.Limit != nil {
		q.Set("limit", strconv.Itoa(*input.Limit))
	}
	if op == "listEditorialSEODrafts" {
		if _, _, _, err := seoreadservice.ParseDraftQuery(q.Encode()); err != nil {
			return uuid.Nil, "", err
		}
	}
	return target, q.Encode(), nil
}
func (s *Server) seoReadTool(ctx context.Context, remote storage.RemoteMCPAuthority, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, op)
	if err != nil {
		return toolFailure("The SEO operation is unavailable."), nil
	}
	target, query, err := parseSEOReadInput(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid SEO arguments."), nil
	}
	result, err := seoreadservice.Read(ctx, s.Store, authority, op, target, query, false)
	if err != nil {
		return toolFailure("The SEO operation is unavailable or its arguments are invalid."), nil
	}
	if result.Version != nil {
		result.Data = struct {
			Data any    `json:"data"`
			ETag string `json:"etag"`
		}{result.Data, strongDraftTag(*result.Version)}
	}
	body, err := seoreadservice.EncodeAndFence(ctx, s.Store, result)
	if err != nil {
		return toolFailure("The SEO operation is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
