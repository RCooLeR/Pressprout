package editorialservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// EncodePublicationAndFence checks authority after encoding, including failures.
func (s Service) EncodePublicationAndFence(ctx context.Context, result storage.PublicationOperationResult) ([]byte, error) {
	article := View(result.Access.Status, result.Snapshot)
	article.PublicURL = s.PublicURL(ctx, result.Access.Status)
	article.PublicationEventID = result.EventID
	article.UnpreparedPictures = result.Unprepared
	article.HiddenRichTextFields = HiddenRichTextFields(result.RetainedFields, result.ActiveFields, result.Snapshot.Values)
	var body bytes.Buffer
	encodeErr := json.NewEncoder(&body).Encode(article)
	if err := s.Store.FencePublicationRelease(ctx, result.Access); err != nil {
		return nil, err
	}
	if encodeErr != nil {
		return nil, encodeErr
	}
	if body.Len() > storage.MaxFieldsDocumentBytes+6*storage.MaxJSONBytes+(1<<20) {
		return nil, storage.ErrInvalid
	}
	return body.Bytes(), nil
}

// StalePublication contains the latest version confirmed after a failed write.
type StalePublication struct{ Version int64 }

func (e *StalePublication) Error() string { return "article changed before publication" }

// PublicationRecheck keeps an unavailable result distinct from an ordinary
// workflow error that may be described to the caller.
type PublicationRecheck struct{ Err error }

func (e *PublicationRecheck) Error() string { return e.Err.Error() }
func (e *PublicationRecheck) Unwrap() error { return e.Err }

// WritePublication attempts the prepared write exactly once. Error details are
// released only after rechecking both the original and current access.
func (s Service) WritePublication(ctx context.Context, authority storage.OperationAuthority, op string, current storage.PublicationAccess, input storage.PublicationOperationInput) (storage.PublicationOperationResult, error) {
	result, err := s.Store.WritePublicationOperation(ctx, authority, op, input)
	if err == nil || errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		return result, err
	}
	if check := s.Store.FencePublicationRelease(ctx, current); check != nil {
		return storage.PublicationOperationResult{}, &PublicationRecheck{check}
	}
	latest, check := s.Store.PreparePublicationOperation(ctx, authority, op, input.ContentID)
	if check == nil {
		check = s.Store.FencePublicationRelease(ctx, latest)
	}
	if check != nil {
		return storage.PublicationOperationResult{}, &PublicationRecheck{check}
	}
	if errors.Is(err, storage.ErrConflict) && latest.Status.Version != current.Status.Version {
		return storage.PublicationOperationResult{}, &StalePublication{latest.Status.Version}
	}
	return storage.PublicationOperationResult{}, err
}
