package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type lifecycleInput struct {
	ContentID string `json:"content_id"`
	IfMatch   string `json:"if_match"`
}

func lifecycleInputFields() (map[string]any, []string) {
	return map[string]any{"content_id": map[string]any{"type": "string", "format": "uuid"}, "if_match": map[string]any{"type": "string", "maxLength": 32, "description": "Use the article etag. For restoration quote the version from trashArticle or the trashed article list."}}, []string{"content_id", "if_match"}
}
func parseLifecycleInput(raw []byte) (lifecycleInput, int64, error) {
	var in *lifecycleInput
	var fields map[string]json.RawMessage
	if len(raw) == 0 || len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil || in == nil || json.Unmarshal(raw, &fields) != nil {
		return lifecycleInput{}, 0, storage.ErrInvalid
	}
	for _, v := range fields {
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return lifecycleInput{}, 0, storage.ErrInvalid
		}
	}
	id, err := uuid.Parse(in.ContentID)
	if err != nil || id == uuid.Nil || id.String() != in.ContentID || len(in.IfMatch) < 3 {
		return lifecycleInput{}, 0, storage.ErrInvalid
	}
	expected, err := strconv.ParseInt(in.IfMatch[1:len(in.IfMatch)-1], 10, 64)
	if err != nil || expected < 1 || strongDraftTag(expected) != in.IfMatch {
		return lifecycleInput{}, 0, storage.ErrInvalid
	}
	return *in, expected, nil
}
func (s *Server) lifecycleTool(ctx context.Context, remote caller, op string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	a, err := s.operation(ctx, remote, op)
	if err != nil {
		return toolFailure("Article lifecycle operation is unavailable."), nil
	}
	return s.runLifecycle(ctx, a, op, req.Params.Arguments)
}

// runLifecycle trashes or restores an article with an already prepared authority.
func (s *Server) runLifecycle(ctx context.Context, a storage.OperationAuthority, op string, raw []byte) (*mcp.CallToolResult, error) {
	in, expected, err := parseLifecycleInput(raw)
	if err != nil {
		return toolFailure("Use an article ID and its current strong ETag."), nil
	}
	id, _ := uuid.Parse(in.ContentID)
	current, err := s.Store.PrepareLifecycleOperation(ctx, a, op, id)
	if err != nil {
		return toolFailure("Article lifecycle operation is unavailable."), nil
	}
	if err = s.Store.FenceLifecycleAuthority(ctx, current); err != nil {
		return toolFailure("Article lifecycle operation is unavailable."), nil
	}
	if current.Status.Version != expected {
		return toolFailure(`{"conflict":true,"etag":` + strconv.Quote(strongDraftTag(current.Status.Version)) + `}`), nil
	}
	result, err := s.Store.WriteLifecycleOperation(ctx, a, op, id, expected)
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		return toolFailure(`{"outcome":"unknown"}`), nil
	}
	if err != nil {
		if fence := s.Store.FenceLifecycleAuthority(ctx, current); fence != nil {
			return toolFailure("Article lifecycle operation is unavailable."), nil
		}
		latest, fence := s.Store.PrepareLifecycleOperation(ctx, a, op, id)
		if fence == nil {
			fence = s.Store.FenceLifecycleAuthority(ctx, latest)
		}
		if fence != nil {
			return toolFailure("Article lifecycle operation is unavailable."), nil
		}
		if errors.Is(err, storage.ErrConflict) {
			if latest.Status.Version != expected {
				return toolFailure(`{"conflict":true,"etag":` + strconv.Quote(strongDraftTag(latest.Status.Version)) + `}`), nil
			}
			return toolFailure(`{"code":"conflict"}`), nil
		}
		return toolFailure("Article lifecycle operation is unavailable or invalid."), nil
	}
	body, err := (editorialservice.Service{Store: s.Store}).EncodeLifecycleAndFence(ctx, result)
	if err != nil {
		return toolFailure(`{"outcome":"unknown"}`), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
