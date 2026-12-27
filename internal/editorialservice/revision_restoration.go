package editorialservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (s Service) RestoreRevision(ctx context.Context, a storage.OperationAuthority, prepared storage.RevisionRestorationResult, id uuid.UUID, revision, expected int64) (storage.RevisionRestorationResult, error) {
	result, err := s.Store.RestoreEditorialRevision(ctx, a, id, revision, expected)
	if err != nil {
		if fence := s.Store.FenceRevisionRestoration(ctx, prepared.Release); fence != nil {
			// A failed post-error authority probe must not erase the unknown-write
			// marker and make a potentially committed append appear safe to retry.
			if errors.Is(err, storage.ErrWriteOutcomeUnknown) {
				return storage.RevisionRestorationResult{}, errors.Join(err, fence)
			}
			return storage.RevisionRestorationResult{}, fence
		}
	}
	return result, err
}

func (s Service) EncodeRestorationAndFence(ctx context.Context, result storage.RevisionRestorationResult) ([]byte, error) {
	article := View(result.Status, result.Snapshot)
	article.PublicURL = s.PublicURL(ctx, result.Status)
	var body bytes.Buffer
	err := json.NewEncoder(&body).Encode(article)
	if fence := s.Store.FenceRevisionRestoration(ctx, result.Release); fence != nil {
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
