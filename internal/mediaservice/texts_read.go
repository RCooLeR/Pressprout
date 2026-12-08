package mediaservice

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const TextReadLimit = 64 << 10

type TextReadResult struct {
	Data    TextReceipt
	Release storage.MediaTextsReadRelease
}

func ReadTexts(ctx context.Context, store *storage.Store, a storage.OperationAuthority, version uuid.UUID, locale string) (TextReadResult, error) {
	data, release, err := store.ReadOperationMediaTexts(ctx, a, version, locale)
	return TextReadResult{Data: TextReceipt{VersionID: version, MediaTexts: data}, Release: release}, err
}

func EncodeTextsReadAndFence(ctx context.Context, store *storage.Store, result TextReadResult, tool bool) ([]byte, error) {
	var value any = result.Data
	if tool {
		value = struct {
			Data TextReceipt `json:"data"`
			ETag string      `json:"etag"`
		}{result.Data, `"` + strconv.FormatInt(result.Data.Revision, 10) + `"`}
	}
	body, err := json.Marshal(value)
	if fence := store.FenceMediaTextsRead(ctx, result.Release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > TextReadLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
