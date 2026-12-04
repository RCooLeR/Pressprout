package remotemcp

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pressprout/internal/schemaservice"
	"pressprout/internal/storage"
	"strconv"
)

func schemaConfigurationFields(operation string) (map[string]any, []string) {
	if operation == "getTypeSettings" {
		return map[string]any{"type_id": map[string]any{"type": "string", "format": "uuid"}}, []string{"type_id"}
	}
	return map[string]any{"location": map[string]any{"type": "string", "enum": []string{"options", "category", "tag", "users"}}, "key": map[string]any{"type": "string", "minLength": 1, "maxLength": 64}}, []string{"location", "key"}
}
func parseSchemaConfiguration(operation string, raw []byte) (schemaservice.ConfigurationTarget, error) {
	var target schemaservice.ConfigurationTarget
	if len(raw) == 0 || len(raw) > 2048 || operation != "getTypeSettings" && operation != "getFieldGroup" {
		return target, storage.ErrInvalid
	}
	var fields map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &fields) != nil || fields == nil {
		return target, storage.ErrInvalid
	}
	allowed, required := schemaConfigurationFields(operation)
	if len(fields) != len(required) {
		return target, storage.ErrInvalid
	}
	for name, value := range fields {
		if _, ok := allowed[name]; !ok {
			return target, storage.ErrInvalid
		}
		var text string
		if jsonv2.Unmarshal(value, &text) != nil || text == "" {
			return target, storage.ErrInvalid
		}
		switch name {
		case "type_id":
			id, err := uuid.Parse(text)
			if err != nil || id == uuid.Nil || id.String() != text {
				return target, storage.ErrInvalid
			}
			target.TypeID = id
		case "location":
			if !schemaservice.ValidFieldGroupLocation(text) {
				return target, storage.ErrInvalid
			}
			target.Location = text
		case "key":
			if !storage.ValidOptionPageKey(text) {
				return target, storage.ErrInvalid
			}
			target.Key = text
		}
	}
	return target, nil
}
func (s *Server) schemaConfigurationTool(ctx context.Context, remote storage.RemoteMCPAuthority, operation string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, operation)
	if err != nil {
		return toolFailure("Schema configuration is unavailable."), nil
	}
	target, err := parseSchemaConfiguration(operation, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid schema configuration arguments."), nil
	}
	result, err := schemaservice.ReadConfiguration(ctx, s.Store, authority, operation, target)
	if err != nil {
		return toolFailure("Schema configuration is unavailable."), nil
	}
	body, err := schemaservice.EncodeConfigurationAndFence(ctx, s.Store, result)
	if err != nil {
		return toolFailure("Schema configuration is unavailable."), nil
	}
	body, err = json.Marshal(map[string]any{"data": json.RawMessage(body), "etag": strconv.Quote(strconv.FormatInt(result.Version, 10))})
	if err != nil {
		return toolFailure("Schema configuration is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
