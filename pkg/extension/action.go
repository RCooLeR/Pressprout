package extension

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/google/uuid"
)

var (
	ErrUnknownAction = errors.New("unknown module action")
	ErrInvalidInput  = errors.New("invalid module action input")
	ErrActionFailed  = errors.New("module action failed")
)

// Article is prepared by the host after granting access to the exact published
// revision. It contains text and scoped identity, with no service credentials.
type Article struct {
	SiteID, ActorID, ContentID uuid.UUID
	TypeKey, Locale, Text      string
	Revision, Generation       int64
}

// Action computes a JSON object from prepared data. Make actions repeatable
// and honor context cancellation. Only the host records success.
type Action func(context.Context, Article) (json.RawMessage, error)

// Run invokes an action after the host has checked the declared permission.
func (r *Registry) Run(ctx context.Context, id string, article Article) (json.RawMessage, error) {
	binding, ok := r.actions[id]
	if !ok {
		return nil, ErrUnknownAction
	}
	if article.SiteID == uuid.Nil || article.ActorID == uuid.Nil || article.ContentID == uuid.Nil ||
		article.Revision <= 0 || article.Generation <= 0 || len(article.Text) > 2<<20 ||
		binding.spec.ContentType != "" && binding.spec.ContentType != article.TypeKey {
		return nil, ErrInvalidInput
	}
	record := diagnostics.StartModuleAction(ctx, binding.owner, binding.spec.ID)
	result, err := r.runHook(ctx, false, func(ctx context.Context) (json.RawMessage, error) {
		return binding.run(ctx, article)
	})
	if record != nil {
		record(err)
	}
	return result, err
}

func (r *Registry) runHook(ctx context.Context, allowAbsent bool, call func(context.Context) (json.RawMessage, error)) (json.RawMessage, error) {
	return runBoundedHook(ctx, r.slots, ErrActionFailed, func(ctx context.Context) (json.RawMessage, error) {
		data, err := call(ctx)
		if err != nil || len(data) > 64<<10 {
			return nil, ErrActionFailed
		}
		if allowAbsent && len(data) == 0 {
			return nil, nil
		}
		data = bytes.TrimSpace(data)
		if len(data) == 0 || data[0] != '{' || !json.Valid(data) {
			return nil, ErrActionFailed
		}
		return bytes.Clone(data), nil
	})
}

type hookResult[T any] struct {
	data T
	err  error
}

func runBoundedHook[T any](ctx context.Context, slots chan struct{}, failure error, call func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return zero, ctx.Err()
	}
	result := make(chan hookResult[T], 1)
	go func() {
		outcome := hookResult[T]{err: failure}
		defer func() {
			// Release the slot only after the module returns or unwinds.
			if recover() != nil {
				outcome = hookResult[T]{err: failure}
			}
			<-slots
			result <- outcome
		}()
		if ctx.Err() == nil {
			if data, err := call(ctx); err == nil {
				outcome = hookResult[T]{data: data}
			} else if failure == ErrManagementFailed && err == ErrPublicAggregateTooLarge {
				// Only the known size limit can cross this boundary. Keep module errors private.
				outcome.err = ErrPublicAggregateTooLarge
			}
		}
	}()
	select {
	case value := <-result:
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		return value.data, value.err
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}
