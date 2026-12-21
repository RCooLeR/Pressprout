package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"github.com/RCooLeR/Pressprout/internal/mediaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"strconv"
)

type mediaMetadataWriteInput struct {
	VersionID   string  `json:"version_id"`
	IfMatch     string  `json:"if_match"`
	Description *string `json:"description"`
	Territory   *string `json:"territory"`
	storage.MediaRightsTerms
}

func mediaMetadataWriteFields(operation string) (map[string]any, []string) {
	fields := map[string]any{"version_id": map[string]any{"type": "string", "format": "uuid"}, "if_match": map[string]any{"type": "string", "description": "Quote the revision from getImageDescription or rights_revision from getMediaRights, including zero. For example, send \"0\" with the quote characters."}}
	required := []string{"version_id", "if_match"}
	if operation == "setImageDescription" {
		fields["description"] = map[string]any{"type": "string", "maxLength": storage.MaxImageDescriptionBytes}
		required = append(required, "description")
	} else {
		fields["territory"] = map[string]any{"type": "string", "pattern": "^(GLOBAL|[A-Z]{2})$"}
		for _, name := range []string{"creator", "credit", "license", "source", "use_scope"} {
			limit := 255
			if name == "source" || name == "use_scope" {
				limit = 1024
			}
			fields[name] = map[string]any{"type": "string", "maxLength": limit}
		}
		for _, name := range []string{"valid_from", "expires_at"} {
			fields[name] = map[string]any{"anyOf": []any{map[string]any{"type": "string", "format": "date-time"}, map[string]any{"type": "null"}}}
		}
	}
	return fields, required
}
func parseMediaMetadataWrite(raw []byte, operation string) (mediaMetadataWriteInput, uuid.UUID, int64, error) {
	invalid := func() (mediaMetadataWriteInput, uuid.UUID, int64, error) {
		return mediaMetadataWriteInput{}, uuid.Nil, 0, storage.ErrInvalid
	}
	if operation != "setImageDescription" && operation != "saveMediaRights" {
		return invalid()
	}
	limit := mediaservice.RightsWriteLimit
	if operation == "setImageDescription" {
		limit = mediaservice.DescriptionWriteLimit
	}
	var input *mediaMetadataWriteInput
	var supplied map[string]json.RawMessage
	if len(raw) == 0 || len(raw) > limit || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || jsonv2.Unmarshal(raw, &supplied) != nil {
		return invalid()
	}
	fields, required := mediaMetadataWriteFields(operation)
	for name, value := range supplied {
		_, ok := fields[name]
		if !ok || name != "valid_from" && name != "expires_at" && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return invalid()
		}
	}
	for _, name := range required {
		if _, ok := supplied[name]; !ok {
			return invalid()
		}
	}
	version, err := uuid.Parse(input.VersionID)
	if err != nil || version == uuid.Nil || version.String() != input.VersionID {
		return invalid()
	}
	if len(input.IfMatch) < 3 {
		return invalid()
	}
	expected, err := strconv.ParseInt(input.IfMatch[1:len(input.IfMatch)-1], 10, 64)
	if err != nil || expected < 0 || strongDraftTag(expected) != input.IfMatch {
		return invalid()
	}
	if input.Territory != nil && !storage.ValidMediaRightsTerritory(*input.Territory) {
		return invalid()
	}
	return *input, version, expected, nil
}
func mediaMetadataToolUnknown() *mcp.CallToolResult {
	return toolFailure(`{"outcome":"unknown","message":"The media metadata may have been saved. Read it before retrying."}`)
}
func (s *Server) mediaMetadataWriteTool(ctx context.Context, remote caller, operation string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, operation)
	if err != nil {
		return toolFailure("The media metadata operation is unavailable."), nil
	}
	input, version, expected, err := parseMediaMetadataWrite(req.Params.Arguments, operation)
	if err != nil {
		return toolFailure("Invalid media metadata arguments."), nil
	}
	var result mediaservice.MetadataWriteResult
	if operation == "setImageDescription" {
		result, err = mediaservice.WriteDescription(ctx, s.Store, authority, version, expected, mediaservice.DescriptionInput{Description: input.Description})
	} else {
		territory := "GLOBAL"
		if input.Territory != nil {
			territory = *input.Territory
		}
		result, err = mediaservice.WriteRights(ctx, s.Store, authority, version, expected, territory, input.MediaRightsTerms)
	}
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			return mediaMetadataToolUnknown(), nil
		}
		return toolFailure("The media metadata could not be saved."), nil
	}
	body, err := mediaservice.EncodeWriteAndFence(ctx, s.Store, result, true)
	if err != nil {
		if result.Release.Committed() {
			return mediaMetadataToolUnknown(), nil
		}
		return toolFailure("The media metadata operation is unavailable."), nil
	}
	if result.Conflict {
		return toolFailure(string(body)), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
