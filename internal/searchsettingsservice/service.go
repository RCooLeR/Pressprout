// Package searchsettingsservice shares native host-bound Search settings and
// runtime readiness between Desk sessions, integration keys and delegated MCP.
// Deployment configuration and inference remain outside this operation surface.
package searchsettingsservice

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const BodyLimit = 1024
const ResultBodyLimit = 16 << 10

type Input struct {
	Mode      string `json:"mode"`
	ProfileID string `json:"profile_id"`
}

func (input Input) Settings() storage.SearchSettings {
	return storage.SearchSettings{Mode: input.Mode, ProfileID: input.ProfileID}
}

type Service struct {
	Store  *storage.Store
	HostID uuid.UUID
	Search *semantic.Search
}
type Result[T any] struct {
	Data    T
	Release storage.OperationRelease
}
type WriteResult struct {
	Status   semantic.SettingsStatus
	Release  storage.OperationRelease
	Conflict bool
}

func (s Service) status(ctx context.Context, site uuid.UUID) (semantic.SettingsStatus, error) {
	if s.Search != nil {
		return s.Search.SettingsStatus(ctx, site, s.HostID)
	}
	settings, err := s.Store.SearchSettings(ctx, site, s.HostID)
	status := semantic.SettingsStatus{SearchSettings: settings, EffectiveMode: "keyword", Reason: "runtime_unavailable", Indexes: []semantic.LocaleIndexStatus{}}
	if settings.Mode == "keyword" {
		status.Reason = "keyword_only"
	}
	return status, err
}
func (s Service) Read(ctx context.Context, a storage.OperationAuthority) (Result[semantic.SettingsStatus], error) {
	if s.HostID == uuid.Nil {
		return Result[semantic.SettingsStatus]{}, storage.ErrInvalid
	}
	release, err := s.Store.PrepareSiteOperation(ctx, a, "getSearchSettings")
	if err != nil {
		return Result[semantic.SettingsStatus]{}, err
	}
	status, err := s.status(ctx, a.SiteID)
	if err != nil {
		if fence := s.Store.FenceOperationRelease(ctx, release); fence != nil {
			return Result[semantic.SettingsStatus]{}, fence
		}
		return Result[semantic.SettingsStatus]{}, err
	}
	return Result[semantic.SettingsStatus]{Data: status, Release: release}, nil
}
func (s Service) Write(ctx context.Context, a storage.OperationAuthority, expected int64, input Input) (WriteResult, error) {
	profile := ""
	if s.Search != nil {
		profile = s.Search.ProfileInfo().ID
	}
	written, err := s.Store.WriteOperationSearchSettings(ctx, a, s.HostID, expected, input.Settings(), profile)
	if err != nil {
		return WriteResult{}, err
	}
	result := WriteResult{Status: semantic.SettingsStatus{SearchSettings: written.Settings}, Release: written.Release, Conflict: written.Conflict}
	if result.Conflict {
		return result, nil
	}
	// Preserve the native response: report current policy and index readiness
	// after saving, without asking the embedding model to perform inference.
	result.Status, err = s.status(ctx, a.SiteID)
	return result, err
}
func EncodeAndFence[T any](ctx context.Context, s Service, result Result[T]) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	if s.Store == nil {
		return nil, storage.ErrEditorialCredentials
	}
	// Size and encoding errors also describe private data; authorize their release.
	if fence := s.Store.FenceOperationRelease(ctx, result.Release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > ResultBodyLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
