package remotemcp

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func draftCreationInputFields() (map[string]any, []string) {
	return map[string]any{
		"type_id": map[string]any{"type": "string", "format": "uuid"},
		"locale":  map[string]any{"type": "string"},
		"title":   map[string]any{"type": "string"}, "slug": map[string]any{"type": "string"},
		"body":                      map[string]any{"description": "Native editor document. Omit it, or send [], for an empty draft."},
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

func (s *Server) createDraftTool(ctx context.Context, remote caller, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, "createDraft")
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
	switch {
	case errors.Is(err, editorialservice.ErrInvalidLayout):
		return "layout_key is not a layout the active theme offers; read listLayouts, or omit it."
	case errors.Is(err, storage.ErrArticleReferenceUnavailable):
		return "A referenced article is unavailable to you; check the article references in values and body."
	case errors.Is(err, storage.ErrMediaReferenceUnavailable):
		return "A referenced image is unavailable to you; check featured_image_version_id and the images in values and body (listMedia)."
	case errors.Is(err, storage.ErrForbidden), errors.Is(err, storage.ErrNotFound):
		return "You cannot create drafts of this type in this language: check type_id (listTypes) and locale against your role."
	case errors.Is(err, storage.ErrInvalid):
		return "The draft creation input is invalid: check type_id (listTypes), locale, title, slug (lowercase words joined by hyphens), body (a native editor document; omit it for an empty draft), values (typeSchema), term_ids (listTaxonomyTerms) and module_overrides."
	}
	return "Creation may have completed. Check the article list before creating again."
}
