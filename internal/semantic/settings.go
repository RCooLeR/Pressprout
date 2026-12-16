package semantic

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// ProfileInfo is the operator-visible identity of a deployment-provisioned
// encoder. It contains no service origin or database credentials.
type ProfileInfo struct {
	ID         string `json:"id"`
	Model      string `json:"model"`
	Dimensions int    `json:"dimensions"`
}

type buildHistory interface {
	lastBuild(context.Context, Scope) (int64, error)
}
type LocaleIndexStatus struct {
	LastSuccessfulBuild time.Time `json:"last_successful_build,omitzero"`
	Locale              string    `json:"locale"`
	Ready               bool      `json:"ready"`
}

type SettingsStatus struct {
	storage.SearchSettings
	RuntimeProfile *ProfileInfo        `json:"runtime_profile,omitempty"`
	EffectiveMode  string              `json:"effective_mode"`
	Reason         string              `json:"reason"`
	Indexes        []LocaleIndexStatus `json:"indexes"`
}

func (s *Search) ProfileInfo() ProfileInfo {
	return ProfileInfo{ID: s.encoder.Profile(), Model: s.encoder.model, Dimensions: s.encoder.dimensions}
}

// HybridEnabled checks saved host policy. Index or provider failure remains a
// request-level keyword fallback, rather than changing the operator's choice.
func (s *Search) HybridEnabled(ctx context.Context, site, host uuid.UUID) (bool, error) {
	settings, err := s.store.SearchSettings(ctx, site, host)
	return settings.AllowsProfile(s.encoder.Profile()), err
}

// SettingsStatus checks index readiness without running the model. It does not
// claim that a ready vector index proves the inference provider is healthy.
func (s *Search) SettingsStatus(ctx context.Context, site, host uuid.UUID) (SettingsStatus, error) {
	settings, err := s.store.SearchSettings(ctx, site, host)
	if err != nil {
		return SettingsStatus{}, err
	}
	profile := s.ProfileInfo()
	status := SettingsStatus{SearchSettings: settings, RuntimeProfile: &profile, EffectiveMode: "keyword", Indexes: []LocaleIndexStatus{}}
	if settings.Mode == "keyword" {
		status.Reason = "keyword_only"
		return status, nil
	}
	if !settings.AllowsProfile(profile.ID) {
		status.Reason = "profile_unavailable"
		return status, nil
	}
	layout, err := s.store.LanguageLayout(ctx, site, host)
	if err != nil {
		return SettingsStatus{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	status.Reason = "index_unready"
	readyCount := 0
	for _, locale := range layout.Locales {
		ready, err := s.index.Ready(ctx, s.scope(site, host, locale))
		if err != nil {
			status.Reason = "index_unavailable"
			ready = false
		}
		entry := LocaleIndexStatus{Locale: locale, Ready: ready}
		// A reader may still be using an older index until the next writer prepares it.
		if history, ok := s.index.(buildHistory); ready && ok {
			if stamp, err := history.lastBuild(ctx, s.scope(site, host, locale)); err == nil && stamp > 0 {
				entry.LastSuccessfulBuild = time.UnixMicro(stamp).UTC()
			}
		}
		status.Indexes = append(status.Indexes, entry)
		if ready {
			readyCount++
		}
	}
	if readyCount > 0 {
		status.EffectiveMode = "hybrid"
		status.Reason = "index_ready"
		if readyCount < len(status.Indexes) {
			status.Reason = "index_partial"
		}
	}
	return status, nil
}
