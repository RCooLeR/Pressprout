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

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/schemaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type schemaInput struct {
	TypeID *string `json:"type_id"`
	After  *string `json:"after"`
	Limit  *int    `json:"limit"`
	View   *string `json:"view"`
	Under  *string `json:"under"`
}

func schemaInputFields(op string) (map[string]any, []string) {
	if op == "listTypes" {
		return map[string]any{"after": map[string]any{"type": "string", "format": "uuid"}, "limit": map[string]any{"type": "integer", "minimum": 1}}, nil
	}
	fields := map[string]any{"type_id": map[string]any{"type": "string", "format": "uuid"}}
	if op == "typeSchema" {
		fields["view"] = map[string]any{
			"type":        "string",
			"enum":        []string{"outline", "summary", "full"},
			"description": "outline (default for AI agents) is one short line per field, summary a JSON list of fields without Desk presentation, full the complete schema (default for personal keys).",
		}
		fields["under"] = map[string]any{
			"type":        "string",
			"description": "With view=outline: only the fields below this field ID or top-level key. Large types show nested blocks closed until you name one.",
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
		if in.TypeID != nil || in.View != nil || in.Under != nil {
			return schemaInput{}, storage.ErrInvalid
		}
	case "typeSchema":
		if in.TypeID == nil || in.After != nil || in.Limit != nil {
			return schemaInput{}, storage.ErrInvalid
		}
		if in.View != nil && *in.View != "full" && *in.View != "summary" && *in.View != "outline" ||
			in.Under != nil && (*in.Under == "" || in.View != nil && *in.View != "outline") {
			return schemaInput{}, storage.ErrInvalid
		}
	case "listEditorialModuleFields":
		if in.TypeID == nil || in.After != nil || in.Limit != nil || in.View != nil || in.Under != nil {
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
				view := "full"
				if input.View != nil {
					view = *input.View
				} else if input.Under != nil || !remote.personalKey() {
					view = "outline"
				}
				switch view {
				case "summary":
					payload = schemaservice.Summarize(result.Data.TypeSchemaStatus)
				case "outline":
					fields := result.Data.Definition.Fields
					short := editorialservice.FieldShortIDs(fields)
					under := uuid.Nil
					if input.Under != nil {
						if under = schemaservice.FindField(fields, *input.Under); under == uuid.Nil {
							under, _ = short.Resolve(*input.Under)
						}
						if under == uuid.Nil {
							under = uuid.Max // An unknown name must not show the whole type.
						}
					}
					outline, found := schemaservice.BuildOutline(result.Data.TypeSchemaStatus, under, short.Of)
					if !found {
						payload = map[string]string{"error": "This type has no such field. Read the outline without under."}
					} else {
						payload = outline
					}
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
