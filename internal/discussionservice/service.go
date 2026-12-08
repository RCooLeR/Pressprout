package discussionservice

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type Service struct{ Store *storage.Store }
type Result[T any] struct {
	Data    T
	Release storage.OperationRelease
}
type Mutation[T any] struct {
	Result[T]
	Version  int64
	Conflict bool
}
type Page struct {
	Items []Item `json:"items"`
	Next  string `json:"next,omitempty"`
}

func (s Service) Prepare(ctx context.Context, a storage.OperationAuthority, operation string, id uuid.UUID) (storage.OperationRelease, error) {
	return s.Store.PrepareDiscussionOperation(ctx, a, operation, id)
}
func read[T any](ctx context.Context, s Service, a storage.OperationAuthority, op string, id uuid.UUID, query func() (T, error)) (Result[T], error) {
	release, err := s.Prepare(ctx, a, op, id)
	if err != nil {
		return Result[T]{}, err
	}
	data, err := query()
	if err != nil {
		if fence := s.Store.FenceOperationRelease(ctx, release); fence != nil {
			return Result[T]{}, fence
		}
		return Result[T]{}, err
	}
	return Result[T]{data, release}, nil
}
func EncodeAndFence[T any](ctx context.Context, s Service, result Result[T]) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	if err != nil {
		return nil, err
	}
	if len(body) > 8<<20 {
		return nil, storage.ErrInvalid
	}
	if err = s.Store.FenceOperationRelease(ctx, result.Release); err != nil {
		return nil, err
	}
	return body, nil
}
func (s Service) List(ctx context.Context, a storage.OperationAuthority, id uuid.UUID, q storage.DiscussionQuery) (Result[Page], error) {
	return read(ctx, s, a, "listDiscussion", id, func() (Page, error) {
		q.SiteID = a.SiteID
		q.ContentID = id
		page, err := s.Store.ListDiscussion(ctx, q)
		if err != nil {
			return Page{}, err
		}
		out := Page{Items: make([]Item, 0, len(page.Comments))}
		for _, comment := range page.Comments {
			out.Items = append(out.Items, View(comment))
		}
		if page.Next != nil {
			out.Next = Cursor(*page.Next)
		}
		return out, nil
	})
}
func (s Service) Policy(ctx context.Context, a storage.OperationAuthority, op string, id uuid.UUID) (Result[storage.DiscussionPolicy], error) {
	if op != "getDiscussionPolicy" && op != "setDiscussionPolicy" {
		return Result[storage.DiscussionPolicy]{}, storage.ErrInvalid
	}
	return read(ctx, s, a, op, id, func() (storage.DiscussionPolicy, error) { return s.Store.GetDiscussionPolicy(ctx, a.SiteID, id) })
}
func (s Service) Comment(ctx context.Context, a storage.OperationAuthority, id, comment uuid.UUID) (Result[Item], error) {
	return read(ctx, s, a, "moderateDiscussion", id, func() (Item, error) {
		c, err := s.Store.GetDiscussionComment(ctx, a.SiteID, id, comment)
		return View(c), err
	})
}
func (s Service) Settings(ctx context.Context, a storage.OperationAuthority, op string) (Result[storage.DiscussionRatePolicy], error) {
	if op != "getDiscussionSettings" && op != "setDiscussionSettings" {
		return Result[storage.DiscussionRatePolicy]{}, storage.ErrInvalid
	}
	return read(ctx, s, a, op, uuid.Nil, func() (storage.DiscussionRatePolicy, error) { return s.Store.GetDiscussionRatePolicy(ctx, a.SiteID) })
}
func (s Service) Moderate(ctx context.Context, a storage.OperationAuthority, id, comment uuid.UUID, expected int64, status storage.DiscussionStatus) (Mutation[Item], error) {
	r, err := s.Store.WriteOperationDiscussion(ctx, a, "moderateDiscussion", storage.OperationDiscussionChange{ContentID: id, CommentID: comment, ExpectedVersion: expected, Status: status})
	return Mutation[Item]{Result[Item]{View(r.Comment), r.Release}, r.Version, r.Conflict}, err
}
func (s Service) WritePolicy(ctx context.Context, a storage.OperationAuthority, id uuid.UUID, expected int64, open bool) (Mutation[storage.DiscussionPolicy], error) {
	r, err := s.Store.WriteOperationDiscussion(ctx, a, "setDiscussionPolicy", storage.OperationDiscussionChange{ContentID: id, ExpectedVersion: expected, CommentsOpen: open})
	return Mutation[storage.DiscussionPolicy]{Result[storage.DiscussionPolicy]{r.Policy, r.Release}, r.Version, r.Conflict}, err
}
func (s Service) WriteSettings(ctx context.Context, a storage.OperationAuthority, expected int64, client, site int) (Mutation[storage.DiscussionRatePolicy], error) {
	r, err := s.Store.WriteOperationDiscussion(ctx, a, "setDiscussionSettings", storage.OperationDiscussionChange{ExpectedVersion: expected, ClientLimit: client, SiteLimit: site})
	return Mutation[storage.DiscussionRatePolicy]{Result[storage.DiscussionRatePolicy]{r.Settings, r.Release}, r.Version, r.Conflict}, err
}
