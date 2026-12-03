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
	"pressprout/internal/storage"
	"pressprout/internal/translationservice"
)

type translationInput struct {
	ContentID string  `json:"content_id"`
	After     *string `json:"after"`
	Limit     *int    `json:"limit"`
}

func translationInputFields() (map[string]any, []string) {
	return map[string]any{"content_id": map[string]any{"type": "string", "format": "uuid"}, "after": map[string]any{"type": "string", "format": "uuid"}, "limit": map[string]any{"type": "integer", "minimum": 1}}, []string{"content_id"}
}
func parseTranslationInput(raw []byte) (translationInput, error) {
	var input *translationInput
	var fields map[string]json.RawMessage
	if len(raw) == 0 || len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || json.Unmarshal(raw, &fields) != nil {
		return translationInput{}, storage.ErrInvalid
	}
	for _, v := range fields {
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return translationInput{}, storage.ErrInvalid
		}
	}
	id, err := uuid.Parse(input.ContentID)
	if err != nil || id == uuid.Nil || id.String() != input.ContentID {
		return translationInput{}, storage.ErrInvalid
	}
	return *input, nil
}
func (s *Server) translationTool(ctx context.Context, remote storage.RemoteMCPAuthority, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, "listTranslations")
	if err != nil {
		return toolFailure("Translation discovery is unavailable."), nil
	}
	input, err := parseTranslationInput(req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid translation arguments."), nil
	}
	source, _ := uuid.Parse(input.ContentID)
	q := url.Values{}
	if input.After != nil {
		q.Set("after", *input.After)
	}
	if input.Limit != nil {
		q.Set("limit", strconv.Itoa(*input.Limit))
	}
	result, err := translationservice.List(ctx, s.Store, authority, source, q.Encode())
	if err != nil {
		return toolFailure("Translation discovery is unavailable or its arguments are invalid."), nil
	}
	body, err := translationservice.EncodeAndFence(ctx, s.Store, result)
	if err != nil {
		return toolFailure("Translation discovery is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
