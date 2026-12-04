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

func mediaMetadataOperation(op string) bool {
	return op == "listMediaMonths" || op == "getImageDescription" || op == "getMediaRights" || op == "listMediaRightsHistory"
}

func mediaMetadataFields(op string) (map[string]any, []string) {
	fields := map[string]any{}
	if op == "listMediaMonths" {
		return fields, nil
	}
	fields["version_id"] = map[string]any{"type": "string", "format": "uuid"}
	if op == "getMediaRights" || op == "listMediaRightsHistory" {
		fields["territory"] = map[string]any{"type": "string", "pattern": "^(GLOBAL|[A-Z]{2})$"}
	}
	if op == "listMediaRightsHistory" {
		fields["before"] = map[string]any{"type": "integer", "minimum": 1}
		fields["limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 100}
	}
	return fields, []string{"version_id"}
}

func parseMediaMetadata(op string, raw []byte) (mediaservice.MetadataQuery, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var members map[string]json.RawMessage
	if !mediaMetadataOperation(op) || len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &members) != nil || members == nil {
		return mediaservice.MetadataQuery{}, storage.ErrInvalid
	}
	allowed, required := mediaMetadataFields(op)
	for name, value := range members {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return mediaservice.MetadataQuery{}, storage.ErrInvalid
		}
	}
	for _, name := range required {
		if _, ok := members[name]; !ok {
			return mediaservice.MetadataQuery{}, storage.ErrInvalid
		}
	}
	var in struct {
		VersionID string `json:"version_id"`
		Territory string `json:"territory"`
		Before    int64  `json:"before"`
		Limit     int    `json:"limit"`
	}
	if jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil {
		return mediaservice.MetadataQuery{}, storage.ErrInvalid
	}
	values := url.Values{}
	if _, ok := members["territory"]; ok {
		values.Set("territory", in.Territory)
	}
	if _, ok := members["before"]; ok {
		values.Set("before", strconv.FormatInt(in.Before, 10))
	}
	if _, ok := members["limit"]; ok {
		values.Set("limit", strconv.Itoa(in.Limit))
	}
	q, err := mediaservice.ParseMetadataQuery(op, values)
	if err != nil {
		return q, err
	}
	if op != "listMediaMonths" {
		q.VersionID, err = uuid.Parse(in.VersionID)
		if err != nil || q.VersionID == uuid.Nil || q.VersionID.String() != in.VersionID {
			return q, storage.ErrInvalid
		}
	}
	return q, nil
}

func (s *Server) mediaMetadataTool(ctx context.Context, remote storage.RemoteMCPAuthority, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, op)
	if err != nil {
		return toolFailure("The media metadata operation is unavailable."), nil
	}
	q, err := parseMediaMetadata(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid media metadata arguments."), nil
	}
	result, err := mediaservice.ReadMetadata(ctx, s.Store, authority, op, q)
	if err != nil {
		return toolFailure("The media metadata operation is unavailable."), nil
	}
	body, err := mediaservice.EncodeMetadataAndFence(ctx, s.Store, result)
	if err != nil {
		return toolFailure("The media metadata operation is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
