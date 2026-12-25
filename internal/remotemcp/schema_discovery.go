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
	"github.com/RCooLeR/Pressprout/internal/schemaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type schemaInput struct {
	TypeID *string `json:"type_id"`
	After  *string `json:"after"`
	Limit  *int    `json:"limit"`
	View   *string `json:"view"`
}

func schemaInputFields(op string) (map[string]any, []string) {
	if op == "listTypes" {
		return map[string]any{"after": map[string]any{"type": "string", "format": "uuid"}, "limit": map[string]any{"type": "integer", "minimum": 1}}, nil
	}
	fields := map[string]any{"type_id": map[string]any{"type": "string", "format": "uuid"}}
	if op == "typeSchema" {
		fields["view"] = map[string]any{
			"type":        "string",
			"enum":        []string{"full", "summary"},
			"default":     "full",
			"description": "Use summary for compact field IDs, parent_id hierarchy, kinds, choices and validation limits without Desk presentation metadata, or full (default) for the complete schema.",
		}
	}
	return fields, []string{"type_id"}
}
func parseSchemaInput(op string, raw []byte) (schemaInput, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var in *schemaInput
	if len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil || in == nil {
		return schemaInput{}, storage.ErrInvalid
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return schemaInput{}, storage.ErrInvalid
	}
	for _, v := range fields {
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return schemaInput{}, storage.ErrInvalid
		}
	}
	switch op {
	case "listTypes":
		if in.TypeID != nil || in.View != nil {
			return schemaInput{}, storage.ErrInvalid
		}
	case "typeSchema":
		if in.TypeID == nil || in.After != nil || in.Limit != nil {
			return schemaInput{}, storage.ErrInvalid
		}
		if in.View != nil && *in.View != "full" && *in.View != "summary" {
			return schemaInput{}, storage.ErrInvalid
		}
	case "listEditorialModuleFields":
		if in.TypeID == nil || in.After != nil || in.Limit != nil || in.View != nil {
			return schemaInput{}, storage.ErrInvalid
		}
	default:
		return schemaInput{}, storage.ErrInvalid
	}
	return *in, nil
}
func (s *Server) schemaTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("Schema discovery is unavailable."), nil
	}
	input, err := parseSchemaInput(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid schema arguments."), nil
	}
	var body []byte
	if op == "listTypes" {
		q := url.Values{}
		if input.After != nil {
			q.Set("after", *input.After)
		}
		if input.Limit != nil {
			q.Set("limit", strconv.Itoa(*input.Limit))
		}
		after, limit, e := schemaservice.ParsePage(q.Encode())
		if e != nil {
			return toolFailure("Invalid schema arguments."), nil
		}
		result, e := schemaservice.List(ctx, s.Store, authority, after, limit)
		err = e
		if err == nil {
			body, err = schemaservice.EncodeAndFence(ctx, s.Store, result)
		}
	} else {
		id, e := uuid.Parse(*input.TypeID)
		if e != nil || id == uuid.Nil {
			return toolFailure("Invalid schema arguments."), nil
		}
		if op == "typeSchema" {
			result, e := schemaservice.Read(ctx, s.Store, authority, id)
			err = e
			if err == nil {
				var payload any = result.Data
				if input.View != nil && *input.View == "summary" {
					payload = schemaservice.Summarize(result.Data.TypeSchemaStatus)
				}
				wrapped := schemaservice.Result[any]{Data: map[string]any{"data": payload, "etag": strongDraftTag(result.Data.Version)}, Proof: result.Proof}
				body, err = schemaservice.EncodeAndFence(ctx, s.Store, wrapped)
			}
		} else {
			result, e := schemaservice.Modules(ctx, s.Store, authority, id)
			err = e
			if err == nil {
				body, err = schemaservice.EncodeAndFence(ctx, s.Store, result)
			}
		}
	}
	if err != nil {
		return toolFailure("Schema discovery is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
