package remotemcp

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pressprout/internal/editorialservice"
	"pressprout/internal/storage"
)

type revisionRestorationInput struct {
	ContentID       string `json:"content_id"`
	Revision        int64  `json:"revision"`
	ExpectedVersion int64  `json:"expected_version"`
}

func revisionRestorationFields() (map[string]any, []string) {
	return map[string]any{
		"content_id":       map[string]any{"type": "string", "format": "uuid"},
		"revision":         map[string]any{"type": "integer", "minimum": 1, "description": "Immutable retained source revision of this same item."},
		"expected_version": map[string]any{"type": "integer", "minimum": 1, "description": "Strong current item version; publication is not changed."},
	}, []string{"content_id", "revision", "expected_version"}
}

func parseRevisionRestoration(raw []byte) (revisionRestorationInput, error) {
	var in *revisionRestorationInput
	if len(raw) == 0 || len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil || in == nil {
		return revisionRestorationInput{}, storage.ErrInvalid
	}
	id, err := uuid.Parse(in.ContentID)
	if err != nil || id == uuid.Nil || id.String() != in.ContentID || in.Revision < 1 || in.ExpectedVersion < 1 {
		return revisionRestorationInput{}, storage.ErrInvalid
	}
	return *in, nil
}

func (s *Server) restoreRevisionTool(ctx context.Context, remote storage.RemoteMCPAuthority, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	a, err := s.Store.LookupRemoteMCPOperation(ctx, remote, "restoreRevision")
	if err != nil {
		return toolFailure("Revision restoration is unavailable."), nil
	}
	in, err := parseRevisionRestoration(req.Params.Arguments)
	if err != nil {
		return toolFailure("Use an article ID, retained revision and current item version."), nil
	}
	id, _ := uuid.Parse(in.ContentID)
	current, err := s.Store.PrepareRevisionRestoration(ctx, a, id)
	if err != nil {
		return toolFailure("Revision restoration is unavailable."), nil
	}
	service := editorialservice.Service{Store: s.Store}
	result, err := service.RestoreRevision(ctx, a, current, id, in.Revision, in.ExpectedVersion)
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			return toolFailure(`{"outcome":"unknown"}`), nil
		}
		if errors.Is(err, storage.ErrConflict) {
			latest, fence := s.Store.PrepareRevisionRestoration(ctx, a, id)
			if fence == nil {
				fence = s.Store.FenceRevisionRestoration(ctx, latest.Release)
			}
			if fence == nil && latest.Status.Version != in.ExpectedVersion {
				return toolFailure(`{"conflict":true,"etag":` + strconv.Quote(strongDraftTag(latest.Status.Version)) + `}`), nil
			}
		}
		return toolFailure("Revision restoration is unavailable or the selected revision is invalid."), nil
	}
	body, err := service.EncodeRestorationAndFence(ctx, result)
	if err != nil {
		return toolFailure(`{"outcome":"unknown"}`), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
