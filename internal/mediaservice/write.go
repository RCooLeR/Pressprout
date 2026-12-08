package mediaservice

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"strconv"
)

const DescriptionWriteLimit = 8 << 10
const RightsWriteLimit = 20 << 10

// RightsInput replaces native terms; omitted values clear them. Only the two dates accept null.
type RightsInput storage.MediaRightsTerms

func (input *RightsInput) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &fields) != nil || fields == nil {
		return storage.ErrInvalid
	}
	for _, name := range []string{"creator", "credit", "license", "source", "use_scope"} {
		if v, ok := fields[name]; ok && bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return storage.ErrInvalid
		}
	}
	type plain RightsInput
	var value plain
	if jsonv2.Unmarshal(raw, &value, jsonv2.RejectUnknownMembers(true)) != nil {
		return storage.ErrInvalid
	}
	*input = RightsInput(value)
	return nil
}

type DescriptionInput struct {
	Description *string `json:"description"`
}
type ImageDescriptionReceipt struct {
	VersionID uuid.UUID `json:"version_id"`
	storage.ImageDescription
}
type MetadataWriteResult struct {
	Data     any
	Revision int64
	Conflict bool
	Release  storage.OperationRelease
}

func WriteDescription(ctx context.Context, store *storage.Store, a storage.OperationAuthority, version uuid.UUID, expected int64, input DescriptionInput) (MetadataWriteResult, error) {
	if input.Description == nil {
		return MetadataWriteResult{}, storage.ErrInvalid
	}
	result, err := store.WriteOperationImageDescription(ctx, a, version, expected, *input.Description)
	if err != nil {
		return MetadataWriteResult{}, err
	}
	return MetadataWriteResult{Data: ImageDescriptionReceipt{VersionID: version, ImageDescription: result.Description}, Revision: result.Revision, Conflict: result.Conflict, Release: result.Release}, nil
}
func WriteRights(ctx context.Context, store *storage.Store, a storage.OperationAuthority, version uuid.UUID, expected int64, territory string, input storage.MediaRightsTerms) (MetadataWriteResult, error) {
	result, err := store.WriteOperationMediaRights(ctx, a, version, expected, territory, input)
	if err != nil {
		return MetadataWriteResult{}, err
	}
	return MetadataWriteResult{Data: result.Rights, Revision: result.Revision, Conflict: result.Conflict, Release: result.Release}, nil
}
func EncodeWriteAndFence(ctx context.Context, store *storage.Store, result MetadataWriteResult, envelope bool) ([]byte, error) {
	var data any = result.Data
	if result.Conflict {
		data = map[string]any{"conflict": true, "etag": WriteVersionTag(result.Revision)}
	} else if envelope {
		data = map[string]any{"data": data, "etag": WriteVersionTag(result.Revision)}
	}
	body, err := json.Marshal(data)
	if fence := store.FenceOperationRelease(ctx, result.Release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > BodyLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
func WriteVersionTag(revision int64) string { return "\"" + strconv.FormatInt(revision, 10) + "\"" }
