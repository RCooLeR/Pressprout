package remotemcp

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type publicationInput struct {
	ContentID  uuid.UUID `json:"content_id"`
	IfMatch    string    `json:"if_match"`
	Revision   int64     `json:"revision"`
	Path       string    `json:"path"`
	Visibility string    `json:"visibility"`
}

func publicationInputFields(op string) (map[string]any, []string) {
	fields := map[string]any{"content_id": map[string]any{"type": "string", "format": "uuid"}, "if_match": map[string]any{"type": "string", "maxLength": 32}}
	required := []string{"content_id", "if_match"}
	if op == "publish" {
		fields["revision"] = map[string]any{"type": "integer", "minimum": 1, "description": "The current draft_revision of the article, distinct from the etag."}
		fields["path"] = map[string]any{"type": "string", "maxLength": 4096, "description": "Public site path beginning with a slash. Keep any existing custom path."}
		fields["visibility"] = map[string]any{"type": "string", "enum": []string{"public", "private"}}
		required = append(required, "revision", "path", "visibility")
	}
	return fields, required
}
func parsePublicationInput(op string, raw []byte) (publicationInput, error) {
	var in *publicationInput
	if len(raw) == 0 || len(raw) > 8<<10 || jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil || in == nil || in.ContentID == uuid.Nil || in.IfMatch == "" {
		return publicationInput{}, storage.ErrInvalid
	}
	var fields map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &fields) != nil {
		return publicationInput{}, storage.ErrInvalid
	}
	for key, value := range fields {
		if string(value) == "null" || (key != "content_id" && key != "if_match" && (op != "publish" || key != "revision" && key != "path" && key != "visibility")) {
			return publicationInput{}, storage.ErrInvalid
		}
	}
	if op == "publish" && (in.Revision < 1 || in.Path == "" || in.Visibility == "") || op != "publish" && op != "unpublish" {
		return publicationInput{}, storage.ErrInvalid
	}
	return *in, nil
}
func (s *Server) publicationTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("Publication is unavailable."), nil
	}
	result, err := s.runPublication(ctx, authority, op, req.Params.Arguments)
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		return toolFailure(storage.PublicationUnconfirmed), nil
	}
	return result, err
}

// runPublication publishes or unpublishes with an already prepared authority:
// the agent connection's own, or the desk session of the person approving
// the agent's request.
func (s *Server) runPublication(ctx context.Context, authority storage.OperationAuthority, op string, raw []byte) (*mcp.CallToolResult, error) {
	in, err := parsePublicationInput(op, raw)
	if err != nil {
		fields, required := publicationInputFields(op)
		return invalidArguments(raw, fields, required, "Invalid publication arguments. Check the article UUID, version and publication fields."), nil
	}
	if len(in.IfMatch) < 3 {
		return toolFailure("Use the current strong article ETag."), nil
	}
	expected, err := strconv.ParseInt(in.IfMatch[1:len(in.IfMatch)-1], 10, 64)
	if err != nil || expected < 1 || strongDraftTag(expected) != in.IfMatch {
		return toolFailure("Use the current strong article ETag."), nil
	}
	current, err := s.Store.PreparePublicationOperation(ctx, authority, op, in.ContentID)
	if err != nil {
		return toolFailure("Publication is unavailable."), nil
	}
	if err = s.Store.FencePublicationRelease(ctx, current); err != nil {
		return toolFailure("Publication is unavailable."), nil
	}
	if current.Status.Version != expected {
		return toolFailure(`{"conflict":true,"etag":` + strconv.Quote(strongDraftTag(current.Status.Version)) + `}`), nil
	}
	hostID := current.Status.GardenID
	if hostID == uuid.Nil {
		hostID = s.HostID
	}
	service := s.editorialService()
	result, err := service.WritePublication(ctx, authority, op, current, storage.PublicationOperationInput{ContentID: in.ContentID, ExpectedVersion: expected, HostID: hostID, Revision: in.Revision, Path: in.Path, Visibility: in.Visibility})
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		return nil, storage.ErrWriteOutcomeUnknown
	}
	if err != nil {
		var stale *editorialservice.StalePublication
		var unavailable *editorialservice.PublicationRecheck
		if errors.As(err, &unavailable) {
			return toolFailure("Publication is unavailable."), nil
		}
		if errors.As(err, &stale) {
			return toolFailure(`{"conflict":true,"etag":` + strconv.Quote(strongDraftTag(stale.Version)) + `}`), nil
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
			if fv, ok := errors.AsType[*storage.FieldValidationError](err); ok {
				return inputProblem(fv.FieldKey, fv.Reason).result(), nil
			}
			return toolFailure(`{"code":"invalid"}`), nil
		case errors.Is(err, storage.ErrForbidden):
			return toolFailure(`{"code":"forbidden"}`), nil
		}
		return toolFailure(`{"code":"unavailable"}`), nil
	}
	body, err := service.EncodePublicationAndFence(ctx, result)
	if err != nil {
		return nil, storage.ErrWriteOutcomeUnknown
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
