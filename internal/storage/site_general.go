package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// SiteGeneralSettings are the WordPress General settings Pressprout keeps per
// site: the time zone and formats public dates use, the first day of the week
// and the administration email shown to operators. Version zero means the site
// never saved them and every value is its default.
type SiteGeneralSettings struct {
	Version           int64  `json:"version"`
	TimeZone          string `json:"time_zone"`
	DateFormat        string `json:"date_format"`
	TimeFormat        string `json:"time_format"`
	WeekStart         int    `json:"week_start"`
	AdminEmail        string `json:"admin_email"`
	PendingAdminEmail string `json:"pending_admin_email,omitempty"`
}

// DefaultSiteGeneralSettings are the values of a site that never saved them.
func DefaultSiteGeneralSettings() SiteGeneralSettings {
	return SiteGeneralSettings{TimeZone: content.DefaultTimeZone, DateFormat: content.DefaultDateFormat,
		TimeFormat: content.DefaultTimeFormat, WeekStart: content.DefaultWeekStart}
}

// ValidateSiteGeneralSettings checks the limits the desk and the API share.
func ValidateSiteGeneralSettings(settings SiteGeneralSettings) error {
	if _, ok := content.LoadTimeZone(settings.TimeZone); !ok {
		return fmt.Errorf("%w: choose a time zone by its IANA name, such as Europe/Kyiv or UTC", ErrInvalid)
	}
	if !content.ValidDateFormat(settings.DateFormat) {
		return fmt.Errorf("%w: the date format is one line of at most %d characters with at least one format letter", ErrInvalid, content.MaxDateFormatRunes)
	}
	if !content.ValidDateFormat(settings.TimeFormat) {
		return fmt.Errorf("%w: the time format is one line of at most %d characters with at least one format letter", ErrInvalid, content.MaxDateFormatRunes)
	}
	if settings.WeekStart < 0 || settings.WeekStart > 6 {
		return fmt.Errorf("%w: the week starts on a day from 0 (Sunday) to 6 (Saturday)", ErrInvalid)
	}
	if settings.AdminEmail != "" && !ValidMailAddress(settings.AdminEmail) {
		return fmt.Errorf("%w: the administration email is one plain address such as owner@example.com", ErrInvalid)
	}
	return nil
}

// Dates returns the theme date helper for these settings.
func (g SiteGeneralSettings) Dates() content.SiteDates {
	dates, ok := content.NewSiteDates(g.TimeZone, g.DateFormat, g.TimeFormat, g.WeekStart)
	if !ok {
		dates, _ = content.NewSiteDates("", "", "", content.DefaultWeekStart)
	}
	return dates
}

const readSiteGeneral = `SELECT version,time_zone,date_format,time_format,week_start,admin_email FROM site_general_settings WHERE site_id=?`

// SiteGeneral reads the site's General settings, or the defaults before the first save.
func (s *Store) SiteGeneral(ctx context.Context, site uuid.UUID) (SiteGeneralSettings, error) {
	if site == uuid.Nil {
		return SiteGeneralSettings{}, ErrInvalid
	}
	return scanSiteGeneral(s.db.QueryRowContext(ctx, s.bind(readSiteGeneral), s.id(site)))
}

// SiteDates is the public date helper of the site, for themes and archives.
func (s *Store) SiteDates(ctx context.Context, site uuid.UUID) (content.SiteDates, error) {
	settings, err := s.SiteGeneral(ctx, site)
	if err != nil {
		return content.SiteDates{}, err
	}
	return settings.Dates(), nil
}

func scanSiteGeneral(row *sql.Row) (SiteGeneralSettings, error) {
	settings := DefaultSiteGeneralSettings()
	err := row.Scan(&settings.Version, &settings.TimeZone, &settings.DateFormat, &settings.TimeFormat, &settings.WeekStart, &settings.AdminEmail)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSiteGeneralSettings(), nil
	}
	if err != nil {
		return SiteGeneralSettings{}, err
	}
	if err := ValidateSiteGeneralSettings(settings); err != nil {
		return SiteGeneralSettings{}, fmt.Errorf("stored general settings are invalid: %w", err)
	}
	return settings, nil
}

// SaveSiteGeneral replaces the General settings when expected names the
// current version (zero before the first save). A change advances the site's
// settings generation, so cached pages render dates again; saving the same
// values keeps the version.
func (s *Store) SaveSiteGeneral(ctx context.Context, site uuid.UUID, expected int64, settings SiteGeneralSettings) (SiteGeneralSettings, error) {
	if site == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return SiteGeneralSettings{}, ErrInvalid
	}
	if err := ValidateSiteGeneralSettings(settings); err != nil {
		return SiteGeneralSettings{}, err
	}
	var saved SiteGeneralSettings
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		saved, err = s.saveSiteGeneralTx(ctx, tx, site, expected, settings)
		return err
	})
	if err != nil {
		return SiteGeneralSettings{}, err
	}
	return saved, nil
}

func (s *Store) saveSiteGeneralTx(ctx context.Context, tx *sql.Tx, site uuid.UUID, expected int64, settings SiteGeneralSettings) (SiteGeneralSettings, error) {
	current, err := scanSiteGeneral(tx.QueryRowContext(ctx, s.bind(readSiteGeneral+" FOR UPDATE"), s.id(site)))
	if err != nil {
		return SiteGeneralSettings{}, err
	}
	return s.saveSiteGeneralCurrentTx(ctx, tx, site, expected, current, settings, false)
}

func (s *Store) saveSiteGeneralCurrentTx(ctx context.Context, tx *sql.Tx, site uuid.UUID, expected int64, current, settings SiteGeneralSettings, forceVersion bool) (SiteGeneralSettings, error) {
	var err error
	if current.Version != expected {
		return SiteGeneralSettings{}, ErrConflict
	}
	settings.Version = expected
	if expected > 0 && current == settings && !forceVersion {
		return current, nil
	}
	settings.Version = expected + 1
	if expected == 0 {
		if err := s.provisionPoint("site-general:before-first-insert"); err != nil {
			return SiteGeneralSettings{}, err
		}
		query := `INSERT INTO site_general_settings(site_id,version,time_zone,date_format,time_format,week_start,admin_email)
			VALUES (?,?,?,?,?,?,?)`
		// Keep a concurrent first save readable for a fenced conflict response.
		if s.engine == PostgreSQL {
			query += " ON CONFLICT(site_id) DO NOTHING"
		}
		var result sql.Result
		result, err = tx.ExecContext(ctx, s.bind(query), s.id(site), settings.Version, settings.TimeZone, settings.DateFormat, settings.TimeFormat, settings.WeekStart, settings.AdminEmail)
		if uniqueViolation(err) {
			return SiteGeneralSettings{}, ErrConflict
		}
		if err == nil {
			var count int64
			count, err = result.RowsAffected()
			if err == nil && count == 0 {
				return SiteGeneralSettings{}, ErrConflict
			}
		}
	} else {
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE site_general_settings SET version=?,time_zone=?,date_format=?,time_format=?,week_start=?,admin_email=?
		WHERE site_id=? AND version=?`), settings.Version, settings.TimeZone, settings.DateFormat, settings.TimeFormat, settings.WeekStart, settings.AdminEmail,
			s.id(site), expected)
	}
	if err != nil {
		return SiteGeneralSettings{}, err
	}
	if err := s.advanceSettingsGeneration(ctx, tx, site); err != nil {
		return SiteGeneralSettings{}, err
	}
	return settings, nil
}

// advanceSettingsGeneration moves the site-wide settings counter every cached
// page reads (docs/platform-services.md, Caching).
func (s *Store) advanceSettingsGeneration(ctx context.Context, tx *sql.Tx, site uuid.UUID) error {
	query := "INSERT INTO dependency_generations(site_id,scope,scope_key,generation) VALUES (?,'settings','',1)"
	if s.engine == PostgreSQL {
		query += " ON CONFLICT(site_id,scope,scope_key) DO UPDATE SET generation=dependency_generations.generation+1"
	} else {
		query += " ON DUPLICATE KEY UPDATE generation=generation+1"
	}
	_, err := tx.ExecContext(ctx, s.bind(query), s.id(site))
	return err
}
