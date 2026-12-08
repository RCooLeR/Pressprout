package mediaservice

import (
	"context"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const TextWriteLimit = 16 << 10

type TextInput struct {
	Alt     *string `json:"alt"`
	Caption *string `json:"caption"`
}
type TextReceipt struct {
	VersionID uuid.UUID `json:"version_id"`
	storage.MediaTexts
}

func WriteTexts(ctx context.Context, store *storage.Store, a storage.OperationAuthority, version uuid.UUID, locale string, expected int64, input TextInput) (MetadataWriteResult, error) {
	if input.Alt == nil || input.Caption == nil {
		return MetadataWriteResult{}, storage.ErrInvalid
	}
	result, err := store.WriteOperationMediaTexts(ctx, a, version, locale, expected, *input.Alt, *input.Caption)
	if err != nil {
		return MetadataWriteResult{}, err
	}
	return MetadataWriteResult{Data: TextReceipt{VersionID: version, MediaTexts: result.Texts}, Revision: result.Revision, Conflict: result.Conflict, Release: result.Release}, nil
}
