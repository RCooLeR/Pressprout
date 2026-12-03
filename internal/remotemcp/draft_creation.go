package remotemcp

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pressprout/internal/editorialservice"
	"pressprout/internal/storage"
)

func draftCreationInputFields() (map[string]any, []string) {
	return map[string]any{
		"type_id": map[string]any{"type": "string", "format": "uuid"},
		"locale":  map[string]any{"type": "string"},
		"title":   map[string]any{"type": "string"}, "slug": map[string]any{"type": "string"},
		"body":                      map[string]any{"description": "Native editor document."},
		"values":                    map[string]any{"type": []string{"array", "null"}, "items": map[string]any{"type": "object"}},
		"term_ids":                  map[string]any{"type": []string{"array", "null"}, "items": map[string]any{"type": "string"}},
		"layout_key":                map[string]any{"type": []string{"string", "null"}},
		"featured_image_version_id": map[string]any{"type": []string{"string", "null"}},
		"module_overrides":          map[string]any{"type": []string{"object", "null"}},
	}, []string{"type_id", "locale"}
}

func parseDraftCreation(raw []byte) (editorialservice.CreateDraft, error) {
	var in *editorialservice.CreateDraft
	if len(raw) == 0 || len(raw) > editorialservice.CreateBodyLimit || jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil || in == nil {
		return editorialservice.CreateDraft{}, storage.ErrInvalid
	}
	return *in, nil
}

func (s *Server) createDraftTool(ctx context.Context, remote storage.RemoteMCPAuthority, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.Store.LookupRemoteMCPOperation(ctx, remote, "createDraft")
	if err != nil {
		return toolFailure("Draft creation is unavailable."), nil
	}
	in, err := parseDraftCreation(req.Params.Arguments)
	if err != nil {
		return toolFailure("Invalid draft creation arguments."), nil
	}
	service := editorialservice.Service{Store: s.Store, Layouts: s.Layouts}
	result, err := service.Create(ctx, authority, in)
	if err != nil {
		return toolFailure(draftCreationErrorMessage(err)), nil
	}
	body, err := service.EncodeCreatedAndFence(ctx, result)
	if err != nil {
		return toolFailure("Creation may have completed. Check the article list before creating again."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}

func draftCreationErrorMessage(err error) string {
	if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		return "Creation may have completed. Check the article list before creating again."
	}
	if errors.Is(err, editorialservice.ErrInvalidLayout) || errors.Is(err, storage.ErrInvalid) || errors.Is(err, storage.ErrForbidden) || errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrArticleReferenceUnavailable) || errors.Is(err, storage.ErrMediaReferenceUnavailable) {
		return "The draft creation input is invalid or unavailable."
	}
	return "Creation may have completed. Check the article list before creating again."
}
