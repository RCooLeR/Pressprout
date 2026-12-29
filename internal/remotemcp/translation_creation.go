package remotemcp

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type translationCreationInput struct {
	editorialservice.TranslationCreation
	ContentID       string `json:"content_id"`
	ExpectedVersion int64  `json:"expected_version"`
}

func translationCreationFields() (map[string]any, []string) {
	fields, _ := draftCreationInputFields()
	delete(fields, "type_id")
	delete(fields, "garden_id")
	delete(fields, "layout_key")
	fields["content_id"] = map[string]any{"type": "string", "format": "uuid", "description": "Current readable source identity; destination identity is generated."}
	fields["expected_version"] = map[string]any{"type": "integer", "minimum": 1, "description": "Strong current source version, independent of source_revision."}
	fields["source_revision"] = map[string]any{"type": "integer", "minimum": 1, "description": "Must equal the source current draft revision at commit time. Retained-source revisions are unsupported; history consent does not widen this operation."}
	fields["locale"] = map[string]any{"type": "string", "maxLength": 35, "description": "New locale in the source translation group. Locale/article-restricted credentials cannot create translations; a type restriction applies to source, destination and picker references."}
	fields["title"] = map[string]any{"type": "string", "maxLength": 1024}
	fields["slug"] = map[string]any{"type": "string", "maxLength": 512}
	fields["values"] = map[string]any{"type": []string{"array", "null"}, "maxItems": storage.MaxFieldValues, "items": map[string]any{"type": "object"}, "description": "Supplied translated fields only. Permitted copy_once/shared values are seeded from current source; hidden/restricted seeds or inaccessible picker/media targets reject the operation."}
	return fields, []string{"content_id", "expected_version", "source_revision", "locale"}
}
func parseTranslationCreation(raw []byte) (translationCreationInput, error) {
	return parseTranslationCreationWithLimit(raw, editorialservice.CreateBodyLimit)
}

func parseTranslationCreationWithLimit(raw []byte, maxBytes int) (translationCreationInput, error) {
	if maxBytes < editorialservice.CreateBodyLimit {
		maxBytes = editorialservice.CreateBodyLimit
	}
	if len(raw) == 0 || len(raw) > maxBytes {
		return translationCreationInput{}, storage.ErrInvalid
	}
	var in *translationCreationInput
	if err := jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)); err != nil {
		return translationCreationInput{}, err
	}
	if in == nil {
		return translationCreationInput{}, storage.ErrInvalid
	}
	id, err := uuid.Parse(in.ContentID)
	if err != nil || id == uuid.Nil || id.String() != in.ContentID || in.ExpectedVersion < 1 || in.SourceRevision < 1 {
		return translationCreationInput{}, storage.ErrInvalid
	}
	if len(in.Body) == 0 || string(in.Body) == "null" {
		in.Body = editorialservice.EmptyBody
	}
	return *in, fillNewFieldValues(raw, in.Values)
}
func (s *Server) createTranslationTool(ctx context.Context, remote caller, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	authority, err := s.operation(ctx, remote, "createTranslation")
	if err != nil {
		return toolFailure("Translation creation is unavailable."), nil
	}
	createLimit := max(editorialservice.CreateBodyLimit, storage.MaxFieldsDocumentBytes+s.limits().MaxArticleBodyBytes()+(1<<20))
	raw := []byte(req.Params.Arguments)
	var sourceRef struct {
		ContentID string `json:"content_id"`
	}
	var prepared storage.TranslationCreationRelease
	var preparedDone bool
	if len(raw) <= createLimit && json.Unmarshal(raw, &sourceRef) == nil {
		if srcID, pErr := uuid.Parse(sourceRef.ContentID); pErr == nil && srcID != uuid.Nil && srcID.String() == sourceRef.ContentID {
			if prep, prepErr := s.Store.PrepareTranslationCreation(ctx, authority, srcID); prepErr == nil {
				prepared, preparedDone = prep, true
				if editorialservice.MayHaveShortIDs(raw) {
					if schema, sErr := s.Store.TypeSchemaStatus(ctx, s.Site, prep.TypeID()); sErr == nil {
						expanded, unknown := editorialservice.ExpandShortIDs(raw, editorialservice.ShortIDs{}, editorialservice.FieldShortIDs(schema.Definition.Fields))
						if unknown != nil {
							return inputProblem(unknown.Pointer, unknown.Reason).result(), nil
						}
						raw = expanded
					}
				}
			}
		}
	}
	in, err := parseTranslationCreationWithLimit(raw, createLimit)
	if err != nil {
		return jsonDecodeProblem(err, "Invalid current-draft translation arguments.").result(), nil
	}
	source, _ := uuid.Parse(in.ContentID)
	if !preparedDone {
		prepared, err = s.Store.PrepareTranslationCreation(ctx, authority, source)
		if err != nil {
			return toolFailure("Translation creation is unavailable."), nil
		}
	}
	service := s.editorialService()
	result, err := service.CreateTranslation(ctx, authority, prepared, source, in.ExpectedVersion, in.TranslationCreation)
	if err != nil {
		if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
			return toolFailure("Translation creation may have completed. Check readable translations before creating again."), nil
		}
		if detail := editorialservice.FormatFieldValidationError(err, "/values"); detail != nil {
			return inputProblem(detail.Pointer, detail.Error()).result(), nil
		}
		if errors.Is(err, storage.ErrMediaReferenceUnavailable) {
			return toolFailure(unavailableMedia), nil
		}
		if reason := storage.RefusalReason(err); reason != "" {
			return toolFailure(reason), nil
		}
		return toolFailure("Translation creation is unavailable or its current-source arguments are invalid."), nil
	}
	body, err := service.EncodeTranslationAndFence(ctx, result)
	if err != nil {
		return toolFailure("Translation creation receipt is unavailable. Check readable translations before creating again."), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}
