package editorialservice

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (s Service) EncodeLifecycleAndFence(ctx context.Context, result storage.LifecycleOperationResult) ([]byte, error) {
	article := View(result.Access.Status, result.Snapshot)
	article.PublicURL = s.PublicURL(ctx, result.Access.Status)
	article.PublicationEventID = result.EventID
	var body bytes.Buffer
	encodeErr := json.NewEncoder(&body).Encode(article)
	if err := s.Store.FenceLifecycleRelease(ctx, result.Access); err != nil {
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
