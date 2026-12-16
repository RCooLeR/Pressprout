// Package generalsettingsservice shares General settings authority and native
// versioned storage between Desk, personal integration keys and delegated MCP.
package generalsettingsservice

import (
	"context"
	"encoding/json"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type Service struct{ Store *storage.Store }
type Result[T any] struct {
	Data    T
	Release storage.OperationRelease
}

func (s Service) Read(ctx context.Context, a storage.OperationAuthority) (Result[storage.DelegatedGeneralSettings], error) {
	result, err := s.readNative(ctx, a)
	return Result[storage.DelegatedGeneralSettings]{Data: result.Data.Delegated(), Release: result.Release}, err
}
func (s Service) ReadSession(ctx context.Context, a storage.OperationAuthority) (Result[storage.SiteGeneralSettings], error) {
	if a.Kind != storage.EditorialSession {
		return Result[storage.SiteGeneralSettings]{}, storage.ErrEditorialCredentials
	}
	result, err := s.readNative(ctx, a)
	if err == nil && result.Data.Version > 0 {
		result.Data.PendingAdminEmail, err = s.Store.PendingAdminEmail(ctx, a.SiteID, result.Data.Version)
	}
	return result, err
}
func (s Service) readNative(ctx context.Context, a storage.OperationAuthority) (Result[storage.SiteGeneralSettings], error) {
	release, err := s.Store.PrepareSiteOperation(ctx, a, "getGeneralSettings")
	if err != nil {
		return Result[storage.SiteGeneralSettings]{}, err
	}
	data, err := s.Store.SiteGeneral(ctx, a.SiteID)
	if err != nil {
		if fence := s.Store.FenceOperationRelease(ctx, release); fence != nil {
			return Result[storage.SiteGeneralSettings]{}, fence
		}
		return Result[storage.SiteGeneralSettings]{}, err
	}
	return Result[storage.SiteGeneralSettings]{Data: data, Release: release}, nil
}
func (s Service) Write(ctx context.Context, a storage.OperationAuthority, expected int64, input storage.DelegatedGeneralSettings) (storage.OperationGeneralSettingsResult, error) {
	return s.Store.WriteOperationGeneralSettings(ctx, a, expected, input)
}
func (s Service) WriteSession(ctx context.Context, a storage.OperationAuthority, expected int64, input storage.SiteGeneralSettings, change storage.AdminEmailChange) (storage.OperationNativeGeneralSettingsResult, error) {
	return s.Store.ChangeSessionGeneralSettings(ctx, a, expected, input, change)
}
func EncodeAndFence[T any](ctx context.Context, s Service, result Result[T]) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	if err != nil {
		return nil, err
	}
	if len(body) > 8<<10 {
		return nil, storage.ErrInvalid
	}
	if err := s.Store.FenceOperationRelease(ctx, result.Release); err != nil {
		return nil, err
	}
	return body, nil
}
