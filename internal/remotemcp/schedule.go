package remotemcp

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/scheduleservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type scheduleArguments struct {
	ContentID uuid.UUID `json:"content_id"`
	IfMatch   string    `json:"if_match"`
	scheduleservice.Input
}

func scheduleInputFields(op string) (map[string]any, []string) {
	fields := map[string]any{"content_id": map[string]any{"type": "string", "format": "uuid"}}
	required := []string{"content_id"}
	if op == "schedule" {
		fields["if_match"] = map[string]any{"type": "string", "maxLength": 32}
		fields["action"] = map[string]any{"type": "string", "enum": []string{"publish", "replace", "withdraw"}}
		fields["revision"] = map[string]any{"type": "integer"}
		fields["path"] = map[string]any{"type": "string", "maxLength": 1536}
		fields["visibility"] = map[string]any{"type": "string", "enum": []string{"public", "private"}}
		fields["due_at"] = map[string]any{"type": "string", "format": "date-time"}
		fields["end_at"] = map[string]any{"type": []string{"string", "null"}, "format": "date-time"}
		fields["timezone"] = map[string]any{"type": "string", "maxLength": 64}
		fields["expected_public_revision"] = map[string]any{"type": "integer"}
		fields["expected_publication_generation"] = map[string]any{"type": "integer"}
		required = append(required, "if_match", "due_at")
	}
	if op != "getSchedule" {
		fields["expected_generation"] = map[string]any{"type": "integer"}
		required = append(required, "expected_generation")
	}
	return fields, required
}
func parseScheduleArguments(op string, raw []byte) (scheduleArguments, error) {
	limit := scheduleservice.InputLimit
	if op == "cancelSchedule" {
		limit = 1024
	}
	if op == "getSchedule" {
		limit = 1024
	}
	var in *scheduleArguments
	var fields map[string]json.RawMessage
	if len(raw) == 0 || len(raw) > limit || jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil || in == nil || jsonv2.Unmarshal(raw, &fields) != nil || in.ContentID == uuid.Nil {
		return scheduleArguments{}, storage.ErrInvalid
	}
	allowed, required := scheduleInputFields(op)
	if op != "getSchedule" && op != "schedule" && op != "cancelSchedule" {
		return scheduleArguments{}, storage.ErrInvalid
	}
	for name, value := range fields {
		if _, ok := allowed[name]; !ok || string(value) == "null" && !(op == "schedule" && name == "end_at") {
			return scheduleArguments{}, storage.ErrInvalid
		}
	}
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return scheduleArguments{}, storage.ErrInvalid
		}
	}
	return *in, nil
}
func (s *Server) scheduleTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("Schedule is unavailable."), nil
	}
	return s.runSchedule(ctx, authority, op, req.Params.Arguments)
}

// runSchedule reads or changes a schedule with an already prepared authority.
func (s *Server) runSchedule(ctx context.Context, authority storage.OperationAuthority, op string, raw []byte) (*mcp.CallToolResult, error) {
	in, err := parseScheduleArguments(op, raw)
	if err != nil {
		return toolFailure("Invalid schedule arguments."), nil
	}
	var expected int64
	if op == "schedule" {
		if len(in.IfMatch) < 3 {
			return toolFailure("Use the current strong article ETag."), nil
		}
		expected, err = strconv.ParseInt(in.IfMatch[1:len(in.IfMatch)-1], 10, 64)
		if err != nil || expected < 1 || strongDraftTag(expected) != in.IfMatch {
			return toolFailure("Use the current strong article ETag."), nil
		}
	}
	current, err := s.Store.PrepareScheduleOperation(ctx, authority, op, in.ContentID)
	if err != nil {
		return toolFailure("Schedule is unavailable."), nil
	}
	if err = s.Store.FenceScheduleAuthority(ctx, current); err != nil {
		return toolFailure("Schedule is unavailable."), nil
	}
	if op == "getSchedule" {
		result, e := s.Store.ReadScheduleOperation(ctx, current)
		if e != nil {
			if s.Store.FenceScheduleAuthority(ctx, current) != nil {
				return toolFailure("Schedule is unavailable."), nil
			}
			if errors.Is(e, storage.ErrNotFound) {
				return jsonResult(map[string]any{"content_id": in.ContentID, "state": "unscheduled", "generation": 0})
			}
			return toolFailure(`{"code":"unavailable"}`), nil
		}
		body, e := scheduleservice.EncodeAndFence(ctx, s.Store, result)
		if e != nil {
			return toolFailure("Schedule is unavailable."), nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
	}
	if op == "schedule" && expected != current.Publication.Status.Version {
		return toolFailure(`{"conflict":true,"etag":` + strconv.Quote(strongDraftTag(current.Publication.Status.Version)) + `}`), nil
	}
	hostID := current.Publication.Status.GardenID
	if hostID == uuid.Nil {
		hostID = s.HostID
	}
	result, err := s.Store.WriteScheduleOperation(ctx, authority, op, in.ContentID, in.Input.Storage(hostID, expected), in.ExpectedGeneration)
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		return toolFailure("Schedule may have changed. Read it before retrying."), nil
	}
	if err != nil {
		if s.Store.FenceScheduleAuthority(ctx, current) != nil {
			return toolFailure("Schedule is unavailable."), nil
		}
		switch {
		case errors.Is(err, storage.ErrReviewRequired):
			return toolFailure(`{"code":"review_required"}`), nil
		case errors.Is(err, storage.ErrConflict):
			return toolFailure(`{"code":"conflict"}`), nil
		case errors.Is(err, storage.ErrNotFound):
			return toolFailure(`{"code":"not-found"}`), nil
		case errors.Is(err, storage.ErrReservedPath):
			return toolFailure(storage.ReservedPathMessage), nil
		case errors.Is(err, storage.ErrInvalid):
			return toolFailure(`{"code":"invalid"}`), nil
		case errors.Is(err, storage.ErrForbidden), errors.Is(err, storage.ErrScheduleForbidden):
			return toolFailure(`{"code":"forbidden"}`), nil
		}
		return toolFailure(`{"code":"unavailable"}`), nil
	}
	body, err := scheduleservice.EncodeAndFence(ctx, s.Store, result)
	if err != nil {
		return toolFailure("Schedule may have changed. Read it before retrying."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
