package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"net/url"
	"strconv"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/mediaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func mediaSelectionFields(op string) (map[string]any, []string) {
	if op == "mediaSelectionSummaries" {
		return map[string]any{"version_ids": map[string]any{"type": "array", "minItems": 1, "maxItems": 100, "items": map[string]any{"type": "string", "format": "uuid"}}}, []string{"version_ids"}
	}
	return map[string]any{"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}, "before": map[string]any{"type": "string", "format": "uuid"}, "prefix": map[string]any{"type": "string", "maxLength": 255}, "kind": map[string]any{"type": "string", "enum": []string{"file", "image", "video"}}}, nil
}
func parseMediaSelection(op string, raw []byte) (string, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if len(raw) > 8192 {
		return "", storage.ErrInvalid
	}
	var fields map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &fields) != nil || fields == nil {
		return "", storage.ErrInvalid
	}
	allowed, required := mediaSelectionFields(op)
	if op != "mediaSelectionSummaries" && op != "listMediaSelections" {
		return "", storage.ErrInvalid
	}
	q := url.Values{}
	for name, v := range fields {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return "", storage.ErrInvalid
		}
		switch name {
		case "limit":
			var n int
			if json.Unmarshal(v, &n) != nil {
				return "", storage.ErrInvalid
			}
			q.Set(name, strconv.Itoa(n))
		case "version_ids":
			var ids []string
			if json.Unmarshal(v, &ids) != nil || len(ids) < 1 || len(ids) > 100 {
				return "", storage.ErrInvalid
			}
			for _, value := range ids {
				id, e := uuid.Parse(value)
				if e != nil || id == uuid.Nil || id.String() != value {
					return "", storage.ErrInvalid
				}
			}
			q.Set("ids", strings.Join(ids, ","))
		default:
			var text string
			if json.Unmarshal(v, &text) != nil {
				return "", storage.ErrInvalid
			}
			if name == "before" {
				id, e := uuid.Parse(text)
				if e != nil || id == uuid.Nil || id.String() != text {
					return "", storage.ErrInvalid
				}
			}
			q.Set(name, text)
		}
	}
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return "", storage.ErrInvalid
		}
	}
	encoded := q.Encode()
	if _, err := mediaservice.ParseSelectionQuery(op, encoded, true); err != nil {
		return "", err
	}
	return encoded, nil
}
func (s *Server) mediaSelectionTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("Media selections are unavailable."), nil
	}
	raw, err := parseMediaSelection(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid media selection arguments."), nil
	}
	result, err := mediaservice.ReadSelections(ctx, s.Store, authority, op, raw, true)
	if err != nil {
		return toolFailure("Media selections are unavailable."), nil
	}
	body, err := mediaservice.EncodeSelectionsAndFence(ctx, s.Store, result)
	if err != nil {
		return toolFailure("Media selections are unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
