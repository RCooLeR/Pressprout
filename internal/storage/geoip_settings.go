package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// GeoIPSettings stores non-secret MaxMind automatic update preferences for a site.
// The MaxMind license key itself never enters SQL; it lives only in a private file on disk.
type GeoIPSettings struct {
	AutoUpdate    bool      `json:"auto_update"`
	AccountID     string    `json:"account_id"`
	Edition       string    `json:"edition"`
	IntervalHours int       `json:"interval_hours"`
	Version       int64     `json:"version"`
	UpdatedAt     time.Time `json:"updated_at,omitzero"`
}

const (
	DefaultGeoIPEdition       = "GeoLite2-City"
	DefaultGeoIPIntervalHours = 6
	MinGeoIPIntervalHours     = 1
	MaxGeoIPIntervalHours     = 168
)

var (
	geoIPAccountIDPattern = regexp.MustCompile(`^[0-9]{1,20}$`)
	geoIPEditionPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)
)

// DefaultGeoIPSettings returns the unsaved defaults (version 0) for a site.
func DefaultGeoIPSettings() GeoIPSettings {
	return GeoIPSettings{
		AutoUpdate:    false,
		Edition:       DefaultGeoIPEdition,
		IntervalHours: DefaultGeoIPIntervalHours,
	}
}

// ValidateGeoIPSettings normalizes and validates non-secret MaxMind update preferences.
func ValidateGeoIPSettings(in GeoIPSettings) (GeoIPSettings, error) {
	in.AccountID = strings.TrimSpace(in.AccountID)
	in.Edition = strings.TrimSpace(in.Edition)
	if in.Edition == "" {
		in.Edition = DefaultGeoIPEdition
	}
	if in.IntervalHours == 0 {
		in.IntervalHours = DefaultGeoIPIntervalHours
	}
	if !geoIPEditionPattern.MatchString(in.Edition) {
		return GeoIPSettings{}, fmt.Errorf("%w: edition must be a MaxMind edition ID such as GeoLite2-City", ErrInvalid)
	}
	if in.IntervalHours < MinGeoIPIntervalHours || in.IntervalHours > MaxGeoIPIntervalHours {
		return GeoIPSettings{}, fmt.Errorf("%w: interval_hours must be between %d and %d", ErrInvalid, MinGeoIPIntervalHours, MaxGeoIPIntervalHours)
	}
	if in.AccountID != "" && !geoIPAccountIDPattern.MatchString(in.AccountID) {
		return GeoIPSettings{}, fmt.Errorf("%w: account_id must be a numeric MaxMind account ID", ErrInvalid)
	}
	if in.AutoUpdate && in.AccountID == "" {
		return GeoIPSettings{}, fmt.Errorf("%w: account_id is required when automatic updates are enabled", ErrInvalid)
	}
	return in, nil
}

// ReadGeoIPSettings returns the site's MaxMind automatic update preferences, or defaults (version 0).
func (s *Store) ReadGeoIPSettings(ctx context.Context, siteID uuid.UUID) (GeoIPSettings, error) {
	if siteID == uuid.Nil {
		return GeoIPSettings{}, ErrInvalid
	}
	var out GeoIPSettings
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT auto_update, account_id, edition, interval_hours, version, updated_at
		FROM site_geoip_settings WHERE site_id = ?`), s.id(siteID)).Scan(
		&out.AutoUpdate, &out.AccountID, &out.Edition, &out.IntervalHours, &out.Version, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultGeoIPSettings(), nil
	}
	if err != nil {
		return GeoIPSettings{}, err
	}
	if out.Edition == "" {
		out.Edition = DefaultGeoIPEdition
	}
	if out.IntervalHours < MinGeoIPIntervalHours {
		out.IntervalHours = DefaultGeoIPIntervalHours
	}
	return out, nil
}

// SaveGeoIPSettings updates the site's MaxMind automatic update preferences with optimistic locking.
func (s *Store) SaveGeoIPSettings(ctx context.Context, siteID uuid.UUID, expectedVersion int64, in GeoIPSettings) (GeoIPSettings, error) {
	if siteID == uuid.Nil || expectedVersion < 0 {
		return GeoIPSettings{}, ErrInvalid
	}
	clean, err := ValidateGeoIPSettings(in)
	if err != nil {
		return GeoIPSettings{}, err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	site := s.id(siteID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return GeoIPSettings{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if expectedVersion == 0 {
		var existing int64
		err = tx.QueryRowContext(ctx, s.bind(`SELECT version FROM site_geoip_settings WHERE site_id = ?`), site).Scan(&existing)
		if err == nil {
			return GeoIPSettings{}, ErrConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return GeoIPSettings{}, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_geoip_settings
			(site_id, auto_update, account_id, edition, interval_hours, version, updated_at)
			VALUES (?, ?, ?, ?, ?, 1, ?)`),
			site, clean.AutoUpdate, clean.AccountID, clean.Edition, clean.IntervalHours, now); err != nil {
			if uniqueViolation(err) {
				return GeoIPSettings{}, ErrConflict
			}
			return GeoIPSettings{}, err
		}
		clean.Version = 1
	} else {
		res, err := tx.ExecContext(ctx, s.bind(`UPDATE site_geoip_settings
			SET auto_update = ?, account_id = ?, edition = ?, interval_hours = ?, version = version + 1, updated_at = ?
			WHERE site_id = ? AND version = ?`),
			clean.AutoUpdate, clean.AccountID, clean.Edition, clean.IntervalHours, now, site, expectedVersion)
		if err != nil {
			return GeoIPSettings{}, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return GeoIPSettings{}, err
		}
		if n == 0 {
			return GeoIPSettings{}, ErrConflict
		}
		clean.Version = expectedVersion + 1
	}
	clean.UpdatedAt = now
	if err := tx.Commit(); err != nil {
		return GeoIPSettings{}, err
	}
	return clean, nil
}
