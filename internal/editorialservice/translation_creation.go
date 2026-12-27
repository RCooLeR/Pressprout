package editorialservice

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TranslationCreation deliberately has no layout, identity or ownership input.
// Delegated source_revision must name the source's current draft at commit time.
type TranslationCreation struct {
	DraftFields
	Locale         string `json:"locale"`
	SourceRevision int64  `json:"source_revision"`
}

func (s Service) CreateTranslation(ctx context.Context, a storage.OperationAuthority, prepared storage.TranslationCreationRelease, source uuid.UUID, expected int64, in TranslationCreation) (storage.TranslationCreationResult, error) {
	result, err := s.Store.CreateEditorialTranslation(ctx, a, storage.TranslationDraftInput{SourceContentID: source, SourceRevision: in.SourceRevision, ExpectedSourceVersion: expected, Locale: in.Locale, Title: in.Title, Slug: in.Slug, Body: in.Body, Values: in.Values, TermIDs: in.TermIDs, FeaturedImageVersionID: in.FeaturedImage.VersionID, ModuleOverrides: in.ModuleOverrides})
	if err != nil {
		if fence := s.Store.FenceTranslationCreation(ctx, prepared); fence != nil {
			return storage.TranslationCreationResult{}, fence
		}
	}
	return result, err
}

func (s Service) EncodeTranslationAndFence(ctx context.Context, result storage.TranslationCreationResult) ([]byte, error) {
	article := View(result.Status, result.Snapshot)
	article.PublicURL = s.PublicURL(ctx, result.Status)
	var body bytes.Buffer
	err := json.NewEncoder(&body).Encode(article)
	// A lost credential always wins over encoding or size errors.
	if fence := s.Store.FenceTranslationCreation(ctx, result.Release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if body.Len() > storage.MaxFieldsDocumentBytes+6*storage.MaxJSONBytes+(1<<20) {
		return nil, storage.ErrInvalid
	}
	return body.Bytes(), nil
}
