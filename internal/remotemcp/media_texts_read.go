package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pressprout/internal/mediaservice"
	"pressprout/internal/storage"
)

func mediaTextsReadFields() (map[string]any, []string) {
	return map[string]any{"version_id": map[string]any{"type": "string", "format": "uuid"}, "locale": map[string]any{"type": "string", "maxLength": 35}}, []string{"version_id", "locale"}
}

func parseMediaTextsRead(raw []byte) (uuid.UUID, string, error) {
	var fields map[string]json.RawMessage
	var input struct {
		VersionID string `json:"version_id"`
		Locale    string `json:"locale"`
	}
	if len(raw) > 4096 || jsonv2.Unmarshal(raw, &fields) != nil || len(fields) != 2 || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil {
		return uuid.Nil, "", storage.ErrInvalid
	}
	for _, value := range fields {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return uuid.Nil, "", storage.ErrInvalid
		}
	}
	version, err := uuid.Parse(input.VersionID)
	if err != nil || version == uuid.Nil || version.String() != input.VersionID || input.Locale == "" {
		return uuid.Nil, "", storage.ErrInvalid
	}
	return version, input.Locale, nil
}

func (s *Server) mediaTextsReadTool(ctx context.Context, remote storage.RemoteMCPAuthority, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, "getMediaTexts")
	if err != nil {
		return toolFailure("The media text operation is unavailable."), nil
	}
	version, locale, err := parseMediaTextsRead(req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid media text arguments."), nil
	}
	result, err := mediaservice.ReadTexts(ctx, s.Store, authority, version, locale)
	if err != nil {
		return toolFailure("The media texts are unavailable."), nil
	}
	body, err := mediaservice.EncodeTextsReadAndFence(ctx, s.Store, result, true)
	if err != nil {
		return toolFailure("The media text operation is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
