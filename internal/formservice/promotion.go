package formservice

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type PromotionInput storage.PromoteFormSubmissionInput

func (in *PromotionInput) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &fields) != nil || fields == nil {
		return storage.ErrInvalid
	}
	for name, value := range fields {
		if (name != "title" && name != "slug" && name != "locale") || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return storage.ErrInvalid
		}
	}
	if _, ok := fields["title"]; !ok {
		return storage.ErrInvalid
	}
	if _, ok := fields["slug"]; !ok {
		return storage.ErrInvalid
	}
	type wire PromotionInput
	var value wire
	if jsonv2.Unmarshal(raw, &value, jsonv2.RejectUnknownMembers(true)) != nil {
		return storage.ErrInvalid
	}
	*in = PromotionInput(value)
	return nil
}

func Promote(ctx context.Context, store *storage.Store, a storage.OperationAuthority, key string, id uuid.UUID, input PromotionInput) (Result, bool, error) {
	result, err := store.PromoteOperationFormSubmission(ctx, a, key, id, storage.PromoteFormSubmissionInput(input))
	if err != nil {
		return Result{}, false, err
	}
	return Result{Data: struct {
		ContentID uuid.UUID `json:"content_id"`
	}{result.ContentID}, Release: result.Release}, result.Created, nil
}
