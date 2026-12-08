// Package measurementservice shares the native GA4 settings contract across
// Desk, personal integration keys and delegated MCP.
package measurementservice

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const BodyLimit = 1024

type Service struct {
	Store        *storage.Store
	CurrentTheme func(context.Context) (*rendering.Renderer, error)
}
type Input struct {
	Enabled *bool   `json:"enabled"`
	ID      *string `json:"measurement_id"`
}

func (i Input) Validate() error {
	if i.Enabled == nil || i.ID == nil || (*i.Enabled && !storage.ValidGA4MeasurementID(*i.ID)) || (*i.ID != "" && !storage.ValidGA4MeasurementID(*i.ID)) {
		return storage.ErrInvalid
	}
	return nil
}

type Settings struct {
	storage.MeasurementSetting
	DefaultArticleSlot string `json:"default_article_slot"`
}
type Result struct {
	Data    Settings
	Release storage.OperationRelease
}

func (s Service) settings(ctx context.Context, setting storage.MeasurementSetting) Settings {
	slot := "unknown"
	if s.CurrentTheme != nil {
		if theme, err := s.CurrentTheme(ctx); err == nil && theme != nil {
			if present, err := theme.DefaultConsentSlot(); err == nil {
				slot = "missing"
				if present {
					slot = "present"
				}
			}
		}
	}
	return Settings{MeasurementSetting: setting, DefaultArticleSlot: slot}
}
func (s Service) Read(ctx context.Context, a storage.OperationAuthority) (Result, error) {
	release, err := s.Store.PrepareSiteOperation(ctx, a, "getMeasurementSettings")
	if err != nil {
		return Result{}, err
	}
	data, err := s.Store.GetMeasurementSetting(ctx, a.SiteID)
	if err != nil {
		if fence := s.Store.FenceOperationRelease(ctx, release); fence != nil {
			return Result{}, fence
		}
		return Result{}, err
	}
	return Result{Data: s.settings(ctx, data), Release: release}, nil
}
func (s Service) Write(ctx context.Context, a storage.OperationAuthority, expected int64, input Input) (Result, bool, error) {
	if err := input.Validate(); err != nil {
		return Result{}, false, err
	}
	result, err := s.Store.WriteOperationMeasurement(ctx, a, expected, *input.Enabled, *input.ID)
	if err != nil {
		return Result{}, false, err
	}
	return Result{Data: s.settings(ctx, result.Setting), Release: result.Release}, result.Conflict, nil
}
func EncodeAndFence(ctx context.Context, s Service, result Result, envelope bool) ([]byte, error) {
	var data any = result.Data
	if envelope {
		data = struct {
			Data Settings `json:"data"`
			ETag string   `json:"etag"`
		}{result.Data, VersionTag(result.Data.Version)}
	}
	body, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	if err = s.Store.FenceOperationRelease(ctx, result.Release); err != nil {
		return nil, err
	}
	if len(body) > BodyLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
func VersionTag(version int64) string { return "\"" + strconv.FormatInt(version, 10) + "\"" }
