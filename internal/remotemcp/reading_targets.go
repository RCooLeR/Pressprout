package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/readingservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type readingTargetsInput struct {
	Locale    string  `json:"locale"`
	Text      *string `json:"q"`
	After     *string `json:"after"`
	Limit     *int    `json:"limit"`
	Kind      *string `json:"kind"`
	ContentID *string `json:"content_id"`
}

func readingTargetsInputFields() (map[string]any, []string) {
	return map[string]any{
		"locale":     map[string]any{"type": "string", "maxLength": 35},
		"q":          map[string]any{"type": "string", "maxLength": 256, "description": "Native published-revision search; an empty query is permitted."},
		"after":      map[string]any{"type": "string", "format": "uuid"},
		"limit":      map[string]any{"type": "integer", "minimum": 1, "default": 50, "description": "Positive page size; values above 100 are clamped to 100, matching native HTTP."},
		"kind":       map[string]any{"type": "string", "enum": []string{"posts-page"}},
		"content_id": map[string]any{"type": "string", "format": "uuid", "description": "Exact known selection lookup; incompatible with q or after, even an empty q."},
	}, []string{"locale"}
}
func parseReadingTargetsInput(raw []byte) (readingservice.TargetQuery, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var input *readingTargetsInput
	var fields map[string]json.RawMessage
	if len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || json.Unmarshal(raw, &fields) != nil {
		return readingservice.TargetQuery{}, readingservice.ErrTargetQuery
	}
	for _, value := range fields {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return readingservice.TargetQuery{}, readingservice.ErrTargetQuery
		}
	}
	values := url.Values{"locale": {input.Locale}}
	for name, value := range map[string]*string{"q": input.Text, "after": input.After, "kind": input.Kind, "content_id": input.ContentID} {
		if value != nil {
			values.Set(name, *value)
		}
	}
	if input.Limit != nil {
		values.Set("limit", strconv.Itoa(*input.Limit))
	}
	return readingservice.ParseTargetQuery(values.Encode())
}
func (s *Server) readingTargetsTool(ctx context.Context, authority storage.OperationAuthority, raw []byte) (*mcp.CallToolResult, error) {
	query, err := parseReadingTargetsInput(raw)
	if err != nil {
		return toolFailure("Invalid Reading target arguments."), nil
	}
	service := readingservice.Service{Store: s.Store, HostID: s.HostID}
	result, err := service.Targets(ctx, authority, query)
	if err != nil {
		return toolFailure("The Reading targets are unavailable."), nil
	}
	body, err := readingservice.EncodeTargetsAndFence(ctx, service, result)
	if err != nil {
		return toolFailure("The Reading targets are unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
