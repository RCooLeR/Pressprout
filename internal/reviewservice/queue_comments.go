package reviewservice

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type CommentInput struct {
	RequestID uuid.UUID `json:"request_id"`
	Body      string    `json:"body"`
}

func EncodeQueueAndFence(ctx context.Context, store *storage.Store, result storage.ReviewQueueResult, data any) ([]byte, error) {
	body, err := json.Marshal(data)
	if fence := store.FenceReviewQueueRelease(ctx, result.Access); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > ResponseLimit {
		return nil, storage.ErrReviewResponseTooLarge
	}
	return body, nil
}
func PrepareComment(ctx context.Context, store *storage.Store, a storage.OperationAuthority, op string, id uuid.UUID, revision int64) (storage.ReviewCommentAccess, error) {
	target, err := store.PrepareReviewOperation(ctx, a, op, id)
	if err != nil {
		return storage.ReviewCommentAccess{}, err
	}
	result, err := store.PrepareReviewComment(ctx, a, op, id, revision)
	if err != nil {
		if fence := store.FenceReviewRelease(ctx, target); fence != nil {
			return storage.ReviewCommentAccess{}, fence
		}
	}
	return result, err
}
func AppendComment(ctx context.Context, store *storage.Store, a storage.OperationAuthority, prepared storage.ReviewCommentAccess, id uuid.UUID, revision int64, input CommentInput) (storage.ReviewCommentResult, error) {
	result, err := store.WriteReviewCommentOperation(ctx, a, id, revision, input.RequestID, input.Body)
	if err != nil && !errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		if fence := store.FenceReviewCommentRelease(ctx, prepared); fence != nil {
			return storage.ReviewCommentResult{}, fence
		}
	}
	return result, err
}
func EncodeCommentAndFence(ctx context.Context, store *storage.Store, result storage.ReviewCommentResult, data any) ([]byte, error) {
	body, err := json.Marshal(data)
	if fence := store.FenceReviewCommentRelease(ctx, result.Access); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > ResponseLimit {
		return nil, storage.ErrReviewResponseTooLarge
	}
	return body, nil
}
