package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/google/uuid"
)

// DelegatedGeneralSettings contains only date conventions. Administration
// email remains a native session setting and has no delegated wire member.
type DelegatedGeneralSettings struct {
	Version    int64  `json:"version"`
	TimeZone   string `json:"time_zone"`
	DateFormat string `json:"date_format"`
	TimeFormat string `json:"time_format"`
	WeekStart  int    `json:"week_start"`
}

func (settings SiteGeneralSettings) Delegated() DelegatedGeneralSettings {
	return DelegatedGeneralSettings{Version: settings.Version, TimeZone: settings.TimeZone, DateFormat: settings.DateFormat, TimeFormat: settings.TimeFormat, WeekStart: settings.WeekStart}
}
func (settings DelegatedGeneralSettings) native() SiteGeneralSettings {
	return SiteGeneralSettings{TimeZone: settings.TimeZone, DateFormat: settings.DateFormat, TimeFormat: settings.TimeFormat, WeekStart: settings.WeekStart}
}

type OperationGeneralSettingsResult struct {
	Settings DelegatedGeneralSettings
	Conflict bool
	Release  OperationRelease
}
type OperationNativeGeneralSettingsResult struct {
	Settings SiteGeneralSettings
	Conflict bool
	Release  OperationRelease
}

// WriteOperationGeneralSettings holds current issuing authority through the
// native settings CAS, cache invalidation, audit and commit-time expiry check.
func (s *Store) WriteOperationGeneralSettings(ctx context.Context, a OperationAuthority, expected int64, input DelegatedGeneralSettings) (OperationGeneralSettingsResult, error) {
	result, err := s.writeOperationGeneralSettings(ctx, a, expected, input.native(), true, AdminEmailChange{})
	return OperationGeneralSettingsResult{Settings: result.Settings.Delegated(), Conflict: result.Conflict, Release: result.Release}, err
}

// WriteSessionGeneralSettings retains the full native Desk DTO. Delegated
// callers cannot select this entry point with a machine issuing authority.
func (s *Store) WriteSessionGeneralSettings(ctx context.Context, a OperationAuthority, expected int64, input SiteGeneralSettings) (OperationNativeGeneralSettingsResult, error) {
	return s.ChangeSessionGeneralSettings(ctx, a, expected, input, AdminEmailChange{})
}

func (s *Store) ChangeSessionGeneralSettings(ctx context.Context, a OperationAuthority, expected int64, input SiteGeneralSettings, change AdminEmailChange) (OperationNativeGeneralSettingsResult, error) {
	if a.Kind != EditorialSession {
		return OperationNativeGeneralSettingsResult{}, ErrEditorialCredentials
	}
	return s.writeOperationGeneralSettings(ctx, a, expected, input, false, change)
}
func (s *Store) writeOperationGeneralSettings(ctx context.Context, a OperationAuthority, expected int64, input SiteGeneralSettings, preserveEmail bool, change AdminEmailChange) (OperationNativeGeneralSettingsResult, error) {
	if expected < 0 || expected == math.MaxInt64 {
		return OperationNativeGeneralSettingsResult{}, ErrInvalid
	}
	if err := ValidateSiteGeneralSettings(input); err != nil {
		return OperationNativeGeneralSettingsResult{}, err
	}
	var result OperationNativeGeneralSettingsResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		result = OperationNativeGeneralSettingsResult{}
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, "setGeneralSettings")
		if err != nil {
			return err
		}
		result.Release = OperationRelease{store: s, authority: a, operation: "setGeneralSettings", access: grant.Access(), key: key, oauth: oauth, correlation: uuid.New()}
		current, err := scanSiteGeneral(tx.QueryRowContext(ctx, s.bind(readSiteGeneral+" FOR UPDATE"), s.id(a.SiteID)))
		if err != nil {
			return err
		}
		replacement := input
		replacement.PendingAdminEmail = ""
		var pending pendingAdminEmail
		// Preserve the current email under the same lock and version check as the
		// delegated date-convention replacement; never copy a pre-read snapshot.
		if preserveEmail {
			replacement.AdminEmail = current.AdminEmail
		} else if current.Version == expected {
			pending, err = s.prepareAdminEmailTx(ctx, tx, a.SiteID, current.AdminEmail, &replacement, change)
			if err != nil {
				return err
			}
		}
		result.Settings, err = s.saveSiteGeneralCurrentTx(ctx, tx, a.SiteID, expected, current, replacement, pending.changed)
		if errors.Is(err, ErrConflict) {
			result.Settings, err = scanSiteGeneral(tx.QueryRowContext(ctx, s.bind(readSiteGeneral+" FOR UPDATE"), s.id(a.SiteID)))
			result.Conflict = true
		}
		if err != nil {
			return err
		}
		if !result.Conflict {
			if pending.changed {
				if err := s.savePendingAdminEmailTx(ctx, tx, a.SiteID, pending); err != nil {
					return err
				}
			}
			result.Settings.PendingAdminEmail = pending.address
			result.Release.committed = true
			if err := s.siteOperationEvent(ctx, tx, result.Release, "operation_committed", "committed"); err != nil {
				return err
			}
		}
		if err := s.provisionPoint("general-settings-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return OperationNativeGeneralSettingsResult{}, err
	}
	return result, nil
}
