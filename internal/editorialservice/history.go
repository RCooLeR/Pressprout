package editorialservice

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Revision preserves the native historical response rather than presenting a
// past snapshot as the current draft. Its media/reference IDs grant no delivery.
type Revision struct {
	storage.RevisionSummary
	PurgedSection        bool                         `json:"purged_section,omitempty"`
	WordPressAttribution storage.WordPressAttribution `json:"wordpress_attribution,omitzero"`
	ContentID            uuid.UUID                    `json:"content_id"`
	Slug                 string                       `json:"slug"`
	Body                 json.RawMessage              `json:"body"`
	Values               []storage.FieldValue         `json:"values"`
	TermIDs              []uuid.UUID                  `json:"term_ids"`
	LayoutKey            string                       `json:"layout_key"`
	ModuleOverrides      map[string]int64             `json:"module_overrides,omitempty"`
}

func RevisionView(snap storage.Snapshot) Revision {
	summary := storage.RevisionSummary{Revision: snap.Revision, SchemaVersion: snap.SchemaVersion, CreatedAt: snap.CreatedAt.UTC(), Title: snap.Title, FeaturedImageVersionID: snap.FeaturedImageVersionID}
	if snap.SharedEditionID != uuid.Nil {
		summary.SharedEditionID = new(snap.SharedEditionID)
	}
	return Revision{RevisionSummary: summary, WordPressAttribution: snap.Attribution, ContentID: snap.ContentID, Slug: snap.Slug, Body: snap.Body, Values: snap.Values, TermIDs: snap.TermIDs, LayoutKey: snap.LayoutKey, ModuleOverrides: snap.ModuleOverrides}
}
func (s Service) ReadRevisions(ctx context.Context, a storage.EditorialAuthority, id uuid.UUID, before int64, limit int) (storage.EditorialHistoryResult, error) {
	return s.Store.ReadEditorialRevisions(ctx, a, id, before, limit)
}
func (s Service) ReadRevision(ctx context.Context, a storage.EditorialAuthority, id uuid.UUID, revision int64) (storage.EditorialRevisionResult, error) {
	return s.Store.ReadEditorialRevision(ctx, a, id, revision)
}
func (s Service) EncodeRevisionsAndFence(ctx context.Context, result storage.EditorialHistoryResult) ([]byte, error) {
	if len(result.Items) > 100 {
		return nil, storage.ErrInvalid
	}
	for _, item := range result.Items {
		if len(item.Title) > 1024 {
			return nil, storage.ErrInvalid
		}
	}
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(struct {
		Items []storage.RevisionSummary `json:"items"`
		Next  int64                     `json:"next,omitempty"`
	}{result.Items, result.Next}); err != nil {
		return nil, err
	}
	if body.Len() > 1<<20 {
		return nil, storage.ErrInvalid
	}
	if err := s.Store.FenceEditorialDraftRelease(ctx, result.Release); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}
func (s Service) EncodeRevisionAndFence(ctx context.Context, result storage.EditorialRevisionResult) ([]byte, error) {
	if !result.Found {
		if err := s.Store.FenceEditorialDraftRelease(ctx, result.Release); err != nil {
			return nil, err
		}
		return nil, storage.ErrNotFound
	}
	var body bytes.Buffer
	view := RevisionView(result.Snapshot)
	view.PurgedSection = result.PurgedSection
	if err := json.NewEncoder(&body).Encode(view); err != nil {
		return nil, err
	}
	if body.Len() > storage.MaxFieldsDocumentBytes+6*storage.MaxJSONBytes+(1<<20) {
		return nil, storage.ErrInvalid
	}
	if err := s.Store.FenceEditorialDraftRelease(ctx, result.Release); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}
