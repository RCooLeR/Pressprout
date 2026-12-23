package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"github.com/RCooLeR/Pressprout/internal/formservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/url"
	"strconv"
)

type formSubmissionInput struct {
	FormKey string  `json:"form_key"`
	ID      string  `json:"submission_id"`
	Start   *string `json:"start"`
	End     *string `json:"end"`
	After   *string `json:"after"`
	Limit   *int    `json:"limit"`
}

func formSubmissionFields(op string) (map[string]any, []string) {
	if op == "getFormSubmission" {
		return map[string]any{"form_key": map[string]any{"type": "string", "pattern": "^[a-z][a-z0-9-]{0,62}$"}, "submission_id": map[string]any{"type": "string", "format": "uuid"}}, []string{"form_key", "submission_id"}
	}
	return map[string]any{
		"form_key": map[string]any{"type": "string", "pattern": "^[a-z][a-z0-9-]{0,62}$"},
		"start":    map[string]any{"type": "string", "format": "date", "description": "First site date to include."},
		"end":      map[string]any{"type": "string", "format": "date", "description": "First site date to leave out."},
		"after":    map[string]any{"type": "string", "maxLength": 134},
		"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
	}, nil
}

func parseFormSubmissionInput(op string, raw []byte) (formSubmissionInput, error) {
	var in formSubmissionInput
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var members map[string]json.RawMessage
	if (op != "listFormSubmissions" && op != "getFormSubmission") || len(raw) > 4096 || jsonv2.Unmarshal(raw, &members) != nil || members == nil {
		return in, storage.ErrInvalid
	}
	fields, required := formSubmissionFields(op)
	for name, value := range members {
		if _, ok := fields[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return in, storage.ErrInvalid
		}
	}
	for _, name := range required {
		if _, ok := members[name]; !ok {
			return in, storage.ErrInvalid
		}
	}
	if jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil {
		return in, storage.ErrInvalid
	}
	if in.Limit != nil && (*in.Limit < 1 || *in.Limit > 100) {
		return in, storage.ErrInvalid
	}
	if op == "getFormSubmission" {
		if _, ok := formservice.ParseTarget(in.FormKey, in.ID); !ok {
			return in, storage.ErrInvalid
		}
	} else if _, ok := members["form_key"]; ok && in.FormKey == "" {
		return in, storage.ErrInvalid
	}
	return in, nil
}

func (s *Server) formSubmissionTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("The form submission operation is unavailable."), nil
	}
	in, err := parseFormSubmissionInput(op, req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid form submission arguments."), nil
	}
	var result formservice.Result
	if op == "listFormSubmissions" {
		values := url.Values{}
		if in.FormKey != "" {
			values.Set("form_key", in.FormKey)
		}
		for name, value := range map[string]*string{"start": in.Start, "end": in.End, "after": in.After} {
			if value != nil {
				values.Set(name, *value)
			}
		}
		if in.Limit != nil {
			values.Set("limit", strconv.Itoa(*in.Limit))
		}
		page, parseErr := formservice.ParsePage(values)
		if parseErr != nil {
			return toolFailure("Invalid form submission filter or pagination."), nil
		}
		result, err = formservice.List(ctx, s.Store, authority, page)
	} else {
		result, err = formservice.Read(ctx, s.Store, authority, in.FormKey, uuid.MustParse(in.ID))
	}
	if err != nil {
		return toolFailure("The form submission operation is unavailable."), nil
	}
	body, err := formservice.EncodeAndFence(ctx, s.Store, result)
	if err != nil {
		return toolFailure("The form submission operation is unavailable."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
