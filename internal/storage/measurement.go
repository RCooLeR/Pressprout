package storage

import (
	"context"
	"database/sql"
	"errors"
	"regexp"

	"github.com/google/uuid"
)

// MeasurementSetting is an operator-controlled, site-wide GA4 destination.
type MeasurementSetting struct {
	Enabled bool      `json:"enabled"`
	ID      string    `json:"measurement_id"`
	Version int64     `json:"version"`
	Epoch   uuid.UUID `json:"-"`
}

var ga4MeasurementID = regexp.MustCompile("^G-[A-Z0-9]{1,32}$")

const maxMeasurementVersion int64 = 9007199254740991

// ValidGA4MeasurementID accepts only a bounded GA4 measurement identifier.
func ValidGA4MeasurementID(id string) bool { return ga4MeasurementID.MatchString(id) }

// GetMeasurementSetting reads a site's disabled-by-default measurement setting.
func (s *Store) GetMeasurementSetting(ctx context.Context, site uuid.UUID) (MeasurementSetting, error) {
	return s.measurementSetting(ctx, s.db, site)
}
func (s *Store) measurementSetting(ctx context.Context, q rowQueryer, site uuid.UUID) (MeasurementSetting, error) {
	if site == uuid.Nil {
		return MeasurementSetting{}, ErrInvalid
	}
	var out MeasurementSetting
	err := q.QueryRowContext(ctx, s.bind("SELECT enabled,measurement_id,settings_version FROM measurement_settings WHERE site_id=?"), s.id(site)).Scan(&out.Enabled, &out.ID, &out.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return MeasurementSetting{}, nil
	}
	if err != nil {
		return MeasurementSetting{}, err
	}
	if out.Version < 1 || out.Version > maxMeasurementVersion || (out.ID != "" && !ValidGA4MeasurementID(out.ID)) || (out.Enabled && out.ID == "") {
		return MeasurementSetting{}, ErrInvalid
	}
	return out, nil
}

func (s *Store) readyForMeasurementTx(ctx context.Context, tx *sql.Tx) error {
	var phase string
	err := tx.QueryRowContext(ctx, "SELECT phase FROM "+s.restoreTable()+" WHERE singleton=1 FOR UPDATE").Scan(&phase)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if phase != "ready" {
		return ErrRestoreMaintenance
	}
	return nil
}

func validMeasurementChange(site uuid.UUID, expected int64, enabled bool, id string) bool {
	return site != uuid.Nil && expected >= 0 && expected < maxConsentRevision && (id == "" || ValidGA4MeasurementID(id)) && (!enabled || id != "")
}

// SetMeasurementSetting updates configuration and its immutable consent policy
// together, without replaying an unacknowledged commit.
func (s *Store) SetMeasurementSetting(ctx context.Context, site uuid.UUID, expected int64, enabled bool, id string) (MeasurementSetting, error) {
	if !validMeasurementChange(site, expected, enabled, id) {
		return MeasurementSetting{}, ErrInvalid
	}
	var result MeasurementSetting
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.setMeasurementSettingTx(ctx, tx, site, expected, enabled, id)
		return err
	})
	if err != nil {
		return MeasurementSetting{}, err
	}
	return result, nil
}

func (s *Store) setMeasurementSettingTx(ctx context.Context, tx *sql.Tx, site uuid.UUID, expected int64, enabled bool, id string) (MeasurementSetting, error) {
	if err := s.readyForMeasurementTx(ctx, tx); err != nil {
		return MeasurementSetting{}, err
	}
	if err := s.ensureConsentSettingsTx(ctx, tx, site); err != nil {
		return MeasurementSetting{}, err
	}
	out := MeasurementSetting{Enabled: enabled, ID: id, Version: expected + 1}
	var version int64
	err := tx.QueryRowContext(ctx, s.bind("SELECT settings_version FROM measurement_settings WHERE site_id=? FOR UPDATE"), s.id(site)).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		if expected != 0 {
			return MeasurementSetting{}, ErrConflict
		}
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO measurement_settings(site_id,enabled,measurement_id,settings_version) VALUES (?,?,?,?)"), s.id(site), enabled, id, out.Version)
		if uniqueViolation(err) {
			return MeasurementSetting{}, ErrConflict
		}
	} else if err == nil {
		if version != expected {
			return MeasurementSetting{}, ErrConflict
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE measurement_settings SET enabled=?,measurement_id=?,settings_version=? WHERE site_id=?"), enabled, id, out.Version, s.id(site))
	}
	if err != nil {
		return MeasurementSetting{}, err
	}
	if err = s.publishConsentPolicyTx(ctx, tx, site); err != nil {
		return MeasurementSetting{}, err
	}
	return out, nil
}

// MeasurementPublicSetting rechecks site configuration and public article eligibility
// in one read snapshot. It deliberately excludes redirects and posts archives.
func (s *Store) MeasurementPublicSetting(ctx context.Context, site, host uuid.UUID, path string) (MeasurementSetting, PublishedItem, error) {
	if site == uuid.Nil || host == uuid.Nil {
		return MeasurementSetting{}, PublishedItem{}, ErrInvalid
	}
	normalized, err := normalizePath(path)
	if err != nil {
		return MeasurementSetting{}, PublishedItem{}, err
	}
	modules := s.Modules(ctx)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return MeasurementSetting{}, PublishedItem{}, err
	}
	defer tx.Rollback()
	epoch, err := s.downloadPasswordEpoch(ctx, tx, site)
	if err != nil {
		return MeasurementSetting{}, PublishedItem{}, err
	}
	var setting MeasurementSetting
	err = tx.QueryRowContext(ctx, s.bind("SELECT enabled,measurement_id,settings_version FROM measurement_settings WHERE site_id=?"), s.id(site)).Scan(&setting.Enabled, &setting.ID, &setting.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return MeasurementSetting{}, PublishedItem{}, ErrNotFound
	}
	if err != nil {
		return MeasurementSetting{}, PublishedItem{}, err
	}
	if !setting.Enabled || !ValidGA4MeasurementID(setting.ID) || setting.Version < 1 || setting.Version > maxMeasurementVersion {
		return MeasurementSetting{}, PublishedItem{}, ErrNotFound
	}
	setting.Epoch = epoch
	gate, err := s.readPublicGate(ctx, tx, modules, site, host, normalized, nil, true)
	if err != nil {
		return MeasurementSetting{}, PublishedItem{}, err
	}
	if gate.Redirect || gate.IsPostsPage || gate.Item.Path != normalized {
		return MeasurementSetting{}, PublishedItem{}, ErrNotFound
	}
	if err = tx.Commit(); err != nil {
		return MeasurementSetting{}, PublishedItem{}, err
	}
	return setting, gate.Item, nil
}

// VerifyMeasurementSettings validates bounded configuration before restore release.
func (s *Store) VerifyMeasurementSettings(ctx context.Context) error {
	var after uuid.UUID
	have := false
	for {
		query := "SELECT site_id,enabled,measurement_id,settings_version FROM measurement_settings"
		var args []any
		if have {
			query += " WHERE site_id>?"
			args = []any{s.id(after)}
		}
		query += " ORDER BY site_id LIMIT 128"
		rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		n := 0
		for rows.Next() {
			var site uuid.UUID
			var setting MeasurementSetting
			if err = rows.Scan(&site, &setting.Enabled, &setting.ID, &setting.Version); err != nil {
				rows.Close()
				return err
			}
			if site == uuid.Nil || setting.Version < 1 || setting.Version > maxMeasurementVersion ||
				(setting.ID != "" && !ValidGA4MeasurementID(setting.ID)) || (setting.Enabled && setting.ID == "") {
				rows.Close()
				return errors.New("invalid measurement settings")
			}
			after, have, n = site, true, n+1
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
		if n < 128 {
			return nil
		}
	}
}
