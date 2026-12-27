package editorialservice

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const CreateBodyLimit = storage.MaxFieldsDocumentBytes + storage.MaxJSONBytes + (1 << 20)

type CreateDraft struct {
	Draft
	GardenID uuid.UUID `json:"garden_id,omitempty"`
	TypeID   uuid.UUID `json:"type_id"`
	Locale   string    `json:"locale"`
}

// EmptyBody is the body of a new draft created without one.
var EmptyBody = json.RawMessage(`[]`)

// creationBody gives a draft created without a body, or with a null one, an
// empty document, as the desk does.
func creationBody(body json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return EmptyBody
	}
	return body
}

func (s Service) Create(ctx context.Context, authority storage.OperationAuthority, in CreateDraft) (storage.DraftCreationResult, error) {
	in.Body = creationBody(in.Body)
	locale, err := storage.CanonicalLocale(in.Locale)
	if err != nil {
		return storage.DraftCreationResult{}, err
	}
	if in.TypeID == uuid.Nil {
		return storage.DraftCreationResult{}, storage.ErrInvalid
	}
	prepared, err := s.Store.PrepareDraftCreationInGarden(ctx, authority, in.GardenID, in.TypeID, locale)
	if err != nil {
		return storage.DraftCreationResult{}, err
	}
	if in.LayoutKey != nil && *in.LayoutKey != "" {
		valid := false
		if content.ValidLayoutKey(*in.LayoutKey) && s.Layouts != nil {
			layouts, layoutErr := s.Layouts(ctx)
			err = layoutErr
			for _, layout := range layouts {
				if layout.Key == *in.LayoutKey {
					valid = true
					break
				}
			}
		}
		if err != nil || !valid {
			if fenceErr := s.Store.FenceDraftCreationRelease(ctx, prepared); fenceErr != nil {
				return storage.DraftCreationResult{}, fenceErr
			}
			if err != nil {
				return storage.DraftCreationResult{}, err
			}
			return storage.DraftCreationResult{}, ErrInvalidLayout
		}
	}
	return s.Store.CreateEditorialDraft(ctx, authority, storage.EditorialDraftCreation{GardenID: in.GardenID, TypeID: in.TypeID, Locale: locale,
		EditorialDraftChange: storage.EditorialDraftChange{Title: in.Title, Slug: in.Slug, Body: in.Body, Values: in.Values, TermIDs: in.TermIDs,
			LayoutKey: in.LayoutKey, FeaturedImageVersionID: in.FeaturedImage.VersionID, ModuleOverrides: in.ModuleOverrides}})
}

func (s Service) EncodeCreatedAndFence(ctx context.Context, result storage.DraftCreationResult) ([]byte, error) {
	article := View(result.Status, result.Snapshot)
	article.PublicURL = s.PublicURL(ctx, result.Status)
	article.HiddenRichTextFields = HiddenRichTextFields(result.RetainedFields, result.ActiveFields, result.Snapshot.Values)
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(article); err != nil {
		return nil, err
	}
	if body.Len() > storage.MaxFieldsDocumentBytes+6*storage.MaxJSONBytes+(1<<20) {
		return nil, storage.ErrInvalid
	}
	if err := s.Store.FenceDraftCreationRelease(ctx, result.Release); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}
