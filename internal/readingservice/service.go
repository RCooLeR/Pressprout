// Package readingservice shares the native host-bound Reading settings
// contract across Desk sessions, personal integration keys and delegated MCP.
package readingservice

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type Service struct {
	Store  *storage.Store
	HostID uuid.UUID
}
type Result[T any] struct {
	Data    T
	Release storage.OperationRelease
}

func (s Service) Read(ctx context.Context, a storage.OperationAuthority, op string) (Result[storage.ReadingSettings], error) {
	if (op != "getReadingSettings" && op != "setReadingSettings") || s.HostID == uuid.Nil {
		return Result[storage.ReadingSettings]{}, storage.ErrInvalid
	}
	release, err := s.Store.PrepareSiteOperation(ctx, a, op)
	if err != nil {
		return Result[storage.ReadingSettings]{}, err
	}
	if !release.Access().Place(storage.CapSettings, storage.PlaceIn(s.HostID)) {
		if fence := s.Store.FenceOperationRelease(ctx, release); fence != nil {
			return Result[storage.ReadingSettings]{}, fence
		}
		return Result[storage.ReadingSettings]{}, storage.ErrForbidden
	}
	data, err := s.Store.ReadingSettings(ctx, a.SiteID, s.HostID)
	if err != nil {
		if fence := s.Store.FenceOperationRelease(ctx, release); fence != nil {
			return Result[storage.ReadingSettings]{}, fence
		}
		return Result[storage.ReadingSettings]{}, err
	}
	return Result[storage.ReadingSettings]{Data: data, Release: release}, nil
}
func (s Service) Write(ctx context.Context, a storage.OperationAuthority, expected int64, input storage.ReadingSettingsChange) (storage.OperationReadingSettingsResult, error) {
	return s.Store.WriteOperationReadingSettings(ctx, a, s.HostID, expected, input)
}
func EncodeAndFence[T any](ctx context.Context, s Service, result Result[T]) ([]byte, error) {
	return encodeAndFence(ctx, s, result, BodyLimit)
}
func encodeAndFence[T any](ctx context.Context, s Service, result Result[T], limit int) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	if err != nil {
		return nil, err
	}
	if len(body) > limit {
		return nil, storage.ErrInvalid
	}
	if err = s.Store.FenceOperationRelease(ctx, result.Release); err != nil {
		return nil, err
	}
	return body, nil
}
