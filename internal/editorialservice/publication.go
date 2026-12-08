package editorialservice

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// EncodePublicationAndFence checks authority after encoding, including failures.
func (s Service) EncodePublicationAndFence(ctx context.Context, result storage.PublicationOperationResult) ([]byte, error) {
	article := View(result.Access.Status, result.Snapshot)
	article.PublicationEventID = result.EventID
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
