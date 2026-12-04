package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pressprout/internal/mediaservice"
	"pressprout/internal/storage"
	"strconv"
)

type mediaTextsInput struct {
	VersionID string  `json:"version_id"`
	Locale    string  `json:"locale"`
	IfMatch   string  `json:"if_match"`
	Alt       *string `json:"alt"`
	Caption   *string `json:"caption"`
}

func mediaTextsFields() (map[string]any, []string) {
	return map[string]any{"version_id": map[string]any{"type": "string", "format": "uuid"}, "locale": map[string]any{"type": "string", "maxLength": 35}, "if_match": map[string]any{"type": "string"}, "alt": map[string]any{"type": "string", "maxLength": storage.MaxMediaAltBytes}, "caption": map[string]any{"type": "string", "maxLength": storage.MaxMediaCaptionBytes}}, []string{"version_id", "locale", "if_match", "alt", "caption"}
}
func parseMediaTexts(raw []byte) (mediaTextsInput, uuid.UUID, int64, error) {
	invalid := func() (mediaTextsInput, uuid.UUID, int64, error) {
		return mediaTextsInput{}, uuid.Nil, 0, storage.ErrInvalid
	}
	var input *mediaTextsInput
	var fields map[string]json.RawMessage
	if len(raw) == 0 || len(raw) > mediaservice.TextWriteLimit || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || jsonv2.Unmarshal(raw, &fields) != nil {
		return invalid()
	}
	allowed, required := mediaTextsFields()
	for name, value := range fields {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return invalid()
		}
	}
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return invalid()
		}
	}
	id, err := uuid.Parse(input.VersionID)
	if err != nil || id == uuid.Nil || id.String() != input.VersionID || input.Locale == "" || len(input.IfMatch) < 3 {
		return invalid()
	}
	expected, err := strconv.ParseInt(input.IfMatch[1:len(input.IfMatch)-1], 10, 64)
	if err != nil || expected < 0 || strongDraftTag(expected) != input.IfMatch {
		return invalid()
	}
	return *input, id, expected, nil
}
func (s *Server) mediaTextsWriteTool(ctx context.Context, remote storage.RemoteMCPAuthority, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, "setMediaTexts")
	if err != nil {
		return toolFailure("The media text operation is unavailable."), nil
	}
	input, version, expected, err := parseMediaTexts(req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid media text arguments."), nil
	}
	result, err := mediaservice.WriteTexts(ctx, s.Store, authority, version, input.Locale, expected, mediaservice.TextInput{Alt: input.Alt, Caption: input.Caption})
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			return mediaMetadataToolUnknown(), nil
		}
		return toolFailure("The media texts could not be saved."), nil
	}
	body, err := mediaservice.EncodeWriteAndFence(ctx, s.Store, result, true)
	if err != nil {
		if result.Release.Committed() {
			return mediaMetadataToolUnknown(), nil
		}
		return toolFailure("The media text operation is unavailable."), nil
	}
	if result.Conflict {
		return toolFailure(string(body)), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
