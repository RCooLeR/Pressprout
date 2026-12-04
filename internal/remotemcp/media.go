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
	"pressprout/internal/mediaservice"
	"pressprout/internal/storage"
)

type mediaInput struct {
	FileID     *string `json:"file_id"`
	Before     *string `json:"before"`
	Limit      *int    `json:"limit"`
	View       *string `json:"view"`
	Type       *string `json:"type"`
	Month      *string `json:"month"`
	Unattached *string `json:"unattached"`
	Prefix     *string `json:"prefix"`
}

func mediaInputFields(op string) (map[string]any, []string) {
	if mediaMetadataOperation(op) {
		return mediaMetadataFields(op)
	}
	fields := map[string]any{
		"before":     map[string]any{"type": "string", "format": "uuid"},
		"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
		"type":       map[string]any{"type": "string", "enum": []string{"image", "audio", "video", "document", "archive", "other"}},
		"month":      map[string]any{"type": "string", "pattern": "^[0-9]{4}-[0-9]{2}$"},
		"unattached": map[string]any{"type": "string", "enum": []string{"1", "true"}},
		"prefix":     map[string]any{"type": "string", "maxLength": 255},
	}
	if op == "listMedia" {
		fields["view"] = map[string]any{"type": "string", "enum": []string{"files"}}
		return fields, nil
	}
	fields["file_id"] = map[string]any{"type": "string", "format": "uuid"}
	return fields, []string{"file_id"}
}
func parseMediaInput(op string, raw []byte) (storage.MediaLibraryQuery, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var input *mediaInput
	var fields map[string]json.RawMessage
	if len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || json.Unmarshal(raw, &fields) != nil {
		return storage.MediaLibraryQuery{}, storage.ErrInvalid
	}
	for _, value := range fields {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return storage.MediaLibraryQuery{}, storage.ErrInvalid
		}
	}
	if op != "listMedia" && op != "listMediaVersions" || op == "listMedia" && input.FileID != nil || op == "listMediaVersions" && (input.FileID == nil || input.View != nil) {
		return storage.MediaLibraryQuery{}, storage.ErrInvalid
	}
	values := url.Values{}
	for name, value := range map[string]*string{"before": input.Before, "view": input.View, "type": input.Type, "month": input.Month, "unattached": input.Unattached, "prefix": input.Prefix} {
		if value != nil {
			values.Set(name, *value)
		}
	}
	if input.Limit != nil {
		values.Set("limit", strconv.Itoa(*input.Limit))
	}
	query, err := mediaservice.ParseQuery(values)
	if err != nil {
		return query, err
	}
	if input.FileID != nil {
		query.FileID, err = uuid.Parse(*input.FileID)
		if err != nil || query.FileID == uuid.Nil {
			return query, storage.ErrInvalid
		}
	}
	return query, nil
}
func (s *Server) mediaTool(ctx context.Context, remote storage.RemoteMCPAuthority, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if mediaMetadataOperation(op) {
		return s.mediaMetadataTool(ctx, remote, op, req)
	}
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, op)
	if err != nil {
		return toolFailure("The media operation is unavailable."), nil
	}
	query, err := parseMediaInput(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid media arguments."), nil
	}
	result, err := mediaservice.List(ctx, s.Store, authority, op, query)
	if err != nil {
		return toolFailure("The media operation is unavailable."), nil
	}
	body, err := mediaservice.EncodeAndFence(ctx, s.Store, result)
	if err != nil {
		return toolFailure("The media operation is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
