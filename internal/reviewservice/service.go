// Package reviewservice shares bounded native review contracts across credentials.
package reviewservice

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"pressprout/internal/storage"
)

const InputLimit = 6*storage.MaxEditorialReviewNoteBytes + 1024
const ResponseLimit = 2 << 20

type Request struct {
	Revision   int64     `json:"revision"`
	ReviewerID uuid.UUID `json:"reviewer_id"`
	Note       string    `json:"note"`
}
type Decision struct {
	Decision string `json:"decision"`
	Note     string `json:"note"`
}
type Page[T any] struct {
	Items []T       `json:"items"`
	Next  uuid.UUID `json:"next,omitzero"`
}

func Paginate[T any](items []T, limit int, id func(T) uuid.UUID) Page[T] {
	p := Page[T]{Items: items}
	if len(items) > limit {
		p.Items = items[:limit]
		p.Next = id(p.Items[limit-1])
	}
	if p.Items == nil {
		p.Items = []T{}
	}
	return p
}

type PageError struct{ Category, Detail string }

func (e *PageError) Error() string { return e.Detail }
func ParsePage(raw string) (uuid.UUID, int, error) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return uuid.Nil, 0, &PageError{"query", "Invalid query encoding."}
	}
	for name, values := range q {
		if len(values) != 1 || values[0] == "" || name != "after" && name != "limit" {
			return uuid.Nil, 0, &PageError{"query", "Invalid review filter."}
		}
	}
	after := uuid.Nil
	limit := 50
	if value := q.Get("after"); value != "" {
		after, err = uuid.Parse(value)
		if err != nil || after == uuid.Nil {
			return uuid.Nil, 0, &PageError{"cursor", "Invalid page cursor."}
		}
	}
	if value := q.Get("limit"); value != "" {
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 {
			return uuid.Nil, 0, &PageError{"limit", "Invalid page size."}
		}
	}
	return after, min(limit, 100), nil
}

type CommandError struct {
	Cause       error
	Version     int64
	ReviewStale bool
}

func (e *CommandError) Error() string { return e.Cause.Error() }
func (e *CommandError) Unwrap() error { return e.Cause }
func Command(ctx context.Context, store *storage.Store, a storage.OperationAuthority, prepared storage.ReviewAccess, op string, id uuid.UUID, revision, expected int64, reviewer uuid.UUID, decision, note string) (storage.ReviewOperationResult, error) {
	result, err := store.WriteReviewOperation(ctx, a, op, id, revision, expected, reviewer, decision, note)
	if err == nil || errors.Is(err, storage.ErrWriteOutcomeUnknown) {
		return result, err
	}
	if fence := store.FenceReviewRelease(ctx, prepared); fence != nil {
		return storage.ReviewOperationResult{}, fence
	}
	if op == "decideEditorialReview" && (errors.Is(err, storage.ErrReviewStale) || errors.Is(err, storage.ErrConflict)) {
		current, fence := store.CurrentReviewDecision(ctx, a, id, revision)
		if fence == nil {
			fence = store.FenceReviewRelease(ctx, current.Access)
		}
		if fence != nil {
			return storage.ReviewOperationResult{}, fence
		}
		if errors.Is(err, storage.ErrReviewStale) {
			return storage.ReviewOperationResult{}, &CommandError{Cause: err, Version: current.Review.Version, ReviewStale: true}
		}
	}
	if op == "requestEditorialReview" && errors.Is(err, storage.ErrConflict) {
		current, fence := store.PrepareReviewOperation(ctx, a, op, id)
		if fence == nil {
			fence = store.FenceReviewRelease(ctx, current)
		}
		if fence != nil {
			return storage.ReviewOperationResult{}, fence
		}
		if current.Status.Version != prepared.Status.Version {
			return storage.ReviewOperationResult{}, &CommandError{Cause: err, Version: current.Status.Version}
		}
	}
	return storage.ReviewOperationResult{}, err
}
func EncodeAndFence(ctx context.Context, store *storage.Store, access storage.ReviewAccess, data any) ([]byte, error) {
	body, err := json.Marshal(data)
	if fence := store.FenceReviewRelease(ctx, access); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > ResponseLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
