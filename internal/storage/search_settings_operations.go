package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/google/uuid"
)

// ErrSearchProfileUnavailable preserves the native profile-approval error while
// keeping deployment origins, credentials and provider errors private.
var ErrSearchProfileUnavailable = errors.New("search profile unavailable")

type OperationSearchSettingsResult struct {
	Settings SearchSettings
	Conflict bool
	Release  OperationRelease
}

// WriteOperationSearchSettings holds the current issuing credential through the
// native host-bound CAS and commit-time expiry check. provisionedProfile is the
// immutable server runtime fingerprint, never a caller-selected configuration.
func (s *Store) WriteOperationSearchSettings(ctx context.Context, a OperationAuthority, host uuid.UUID, expected int64, settings SearchSettings, provisionedProfile string) (OperationSearchSettingsResult, error) {
	if host == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return OperationSearchSettingsResult{}, ErrInvalid
	}
	if err := ValidateSearchSettings(settings); err != nil {
		return OperationSearchSettingsResult{}, err
	}
	var result OperationSearchSettingsResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		result = OperationSearchSettingsResult{}
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, "setSearchSettings")
		if err != nil {
			return err
		}
		if settings.Mode == "hybrid" && (provisionedProfile == "" || provisionedProfile != settings.ProfileID) {
			return ErrSearchProfileUnavailable
		}
		result.Release = OperationRelease{store: s, authority: a, operation: "setSearchSettings", access: grant.Access(), key: key, oauth: oauth, correlation: uuid.New()}
		current, err := scanSearchSettings(tx.QueryRowContext(ctx, s.bind(readSearchSettings+" FOR UPDATE"), s.id(a.SiteID), s.id(host)))
		if err != nil {
			return err
		}
		result.Settings, err = s.saveSearchSettingsTx(ctx, tx, a.SiteID, host, expected, current, settings)
		if errors.Is(err, ErrConflict) {
			result.Settings, err = scanSearchSettings(tx.QueryRowContext(ctx, s.bind(readSearchSettings+" FOR UPDATE"), s.id(a.SiteID), s.id(host)))
			result.Conflict = true
		}
		if err != nil {
			return err
		}
		if !result.Conflict {
			result.Release.committed = true
			if err := s.siteOperationEvent(ctx, tx, result.Release, "operation_committed", "committed"); err != nil {
				return err
			}
		}
		if err := s.provisionPoint("search-settings-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return OperationSearchSettingsResult{}, err
	}
	return result, nil
}
