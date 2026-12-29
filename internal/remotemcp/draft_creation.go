package remotemcp

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func draftCreationInputFields() (map[string]any, []string) {
	return map[string]any{
		"garden_id": map[string]any{"type": "string", "format": "uuid", "description": "Target garden UUID (use list_gardens). Optional when your account covers all gardens (defaults to the main garden) or exactly one garden (selected automatically)."},
		"type_id":   map[string]any{"type": "string", "format": "uuid"},
		"locale":    map[string]any{"type": "string"},
		"title":     map[string]any{"type": "string"}, "slug": map[string]any{"type": "string"},
		"body":                      map[string]any{"description": "Native editor document. Omit it, or send [], for an empty draft."},
		"values":                    map[string]any{"type": []string{"array", "null"}, "description": "New custom fields use field_id from typeSchema, kind, state (usually scalar) and the matching typed value e.g. text_value or integer_value. Omit value_id to allocate one. Omit all ordinals to use array order, or give siblings distinct zero-based ordinals.", "items": map[string]any{"type": "object", "required": []string{"field_id", "kind", "state"}}},
		"term_ids":                  map[string]any{"type": []string{"array", "null"}, "items": map[string]any{"type": "string"}},
		"layout_key":                map[string]any{"type": []string{"string", "null"}},
		"featured_image_version_id": map[string]any{"type": []string{"string", "null"}},
		"module_overrides":          map[string]any{"type": []string{"object", "null"}},
	}, []string{"type_id", "locale"}
}

func parseDraftCreation(raw []byte) (editorialservice.CreateDraft, error) {
	return parseDraftCreationWithLimit(raw, editorialservice.CreateBodyLimit)
}

func parseDraftCreationWithLimit(raw []byte, maxBytes int) (editorialservice.CreateDraft, error) {
	if maxBytes < editorialservice.CreateBodyLimit {
		maxBytes = editorialservice.CreateBodyLimit
	}
	if len(raw) == 0 || len(raw) > maxBytes {
		return editorialservice.CreateDraft{}, storage.ErrInvalid
	}
	var in *editorialservice.CreateDraft
	if err := jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)); err != nil {
		return editorialservice.CreateDraft{}, err
	}
	if in == nil {
		return editorialservice.CreateDraft{}, storage.ErrInvalid
	}
	return *in, fillNewFieldValues(raw, in.Values)
}

// Allocate missing value IDs. Preserve explicit sibling ordering, including zero.
func fillNewFieldValues(raw []byte, values []storage.FieldValue) error {
	if len(values) == 0 {
		return nil
	}
	var positions struct {
		Values []struct {
			Ordinal *int64 `json:"ordinal"`
		} `json:"values"`
	}
	if jsonv2.Unmarshal(raw, &positions) != nil || len(positions.Values) != len(values) {
		return storage.ErrInvalid
	}
	automatic := true
	for _, v := range positions.Values {
		if v.Ordinal != nil {
			automatic = false
			break
		}
	}
	next := map[uuid.UUID]int64{}
	for i := range values {
		v := &values[i]
		if v.ID == uuid.Nil {
			id, err := uuid.NewV7()
			if err != nil {
				return err
			}
			v.ID = id
		}
		if v.State == "container" && (v.RowID == nil || *v.RowID == uuid.Nil) {
			rowID, err := uuid.NewV7()
			if err != nil {
				return err
			}
			v.RowID = &rowID
		}
		if automatic {
			var parent uuid.UUID
			if v.ParentID != nil {
				parent = *v.ParentID
			}
			v.Ordinal = next[parent]
			next[parent]++
		}
	}
	return nil
}

func (s *Server) createDraftTool(ctx context.Context, remote caller, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, "createDraft")
	if err != nil {
		return toolFailure("Draft creation is unavailable."), nil
	}
	raw := []byte(req.Params.Arguments)
	if editorialservice.MayHaveShortIDs(raw) {
		var selected struct {
			TypeID uuid.UUID `json:"type_id"`
		}
		if json.Unmarshal(raw, &selected) == nil && selected.TypeID != uuid.Nil {
			if live, gErr := s.readCallerGrant(ctx, remote); gErr == nil && live.Access.Reach(storage.CapContent).CoversType(selected.TypeID) {
				if schema, err := s.Store.TypeSchemaStatus(ctx, s.Site, selected.TypeID); err == nil {
					expanded, unknown := editorialservice.ExpandShortIDs(raw, editorialservice.ShortIDs{}, editorialservice.FieldShortIDs(schema.Definition.Fields))
					if unknown != nil {
						return inputProblem(unknown.Pointer, unknown.Reason).result(), nil
					}
					raw = expanded
				}
			}
		}
	}
	createLimit := max(editorialservice.CreateBodyLimit, storage.MaxFieldsDocumentBytes+s.limits().MaxArticleBodyBytes()+(1<<20))
	in, err := parseDraftCreationWithLimit(raw, createLimit)
	if err != nil {
		return jsonDecodeProblem(err, "Invalid draft creation arguments.").result(), nil
	}
	if in.GardenID == uuid.Nil {
		if canonLocale, locErr := storage.CanonicalLocale(in.Locale); locErr == nil && in.TypeID != uuid.Nil {
			if live, gErr := s.readCallerGrant(ctx, remote); gErr == nil {
				resolvedGarden, msg := s.resolveDraftGarden(ctx, live.Access, canonLocale, in.TypeID)
				if msg != "" {
					return toolFailure(msg), nil
				}
				if resolvedGarden != uuid.Nil {
					in.GardenID = resolvedGarden
				}
			}
		}
	}
	service := s.editorialService()
	result, err := service.Create(ctx, authority, in)
	if err != nil {
		if !errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			if detail := editorialservice.FormatFieldValidationError(err, "/values"); detail != nil {
				return inputProblem(detail.Pointer, detail.Error()).result(), nil
			}
		}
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
	if detail := editorialservice.FormatFieldValidationError(err, "/values"); detail != nil {
		return detail.Error()
	}
	switch {
	case errors.Is(err, editorialservice.ErrInvalidLayout):
		return "layout_key is not a layout the active theme offers; read listLayouts, or omit it."
	case errors.Is(err, storage.ErrArticleReferenceUnavailable):
		return "A referenced article is unavailable to you; check the article references in values and body."
	case errors.Is(err, storage.ErrMediaReferenceUnavailable):
		return "A referenced image is unavailable to you; check featured_image_version_id and the images in values and body (listMedia)." + privateMediaHint
	case errors.Is(err, storage.ErrForbidden), errors.Is(err, storage.ErrNotFound):
		return "You cannot create drafts of this type in this language and garden: check garden_id (list_gardens), type_id (listTypes), and locale against your role."
	case storage.RefusalReason(err) != "":
		return storage.RefusalReason(err)
	case errors.Is(err, storage.ErrInvalid):
		return "The draft creation input is invalid: check type_id (listTypes), locale, title, slug (lowercase words joined by hyphens), body (a native editor document; omit it for an empty draft), values (typeSchema), term_ids (listTaxonomyTerms) and module_overrides."
	}
	return "Creation may have completed. Check the article list before creating again."
}
