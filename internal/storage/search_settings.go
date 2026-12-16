package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"

	"github.com/google/uuid"
)

// SearchSettings selects reader search and automatic indexing policy on one public host. Runtime
// preserves deployment configuration until an operator explicitly chooses a mode.
type SearchSettings struct {
	Version   int64  `json:"version"`
	Mode      string `json:"mode"`
	ProfileID string `json:"profile_id"`
}

var searchProfileID = regexp.MustCompile(`^[a-f0-9]{64}$`)

func ValidateSearchSettings(settings SearchSettings) error {
	switch settings.Mode {
	case "runtime", "keyword":
		if settings.ProfileID == "" {
			return nil
		}
	case "hybrid":
		if searchProfileID.MatchString(settings.ProfileID) {
			return nil
		}
	}
	return fmt.Errorf("%w: choose runtime, keyword, or hybrid with an approved profile", ErrInvalid)
}

// AllowsProfile intersects the saved choice with an available runtime profile.
func (settings SearchSettings) AllowsProfile(profile string) bool {
	return profile != "" && (settings.Mode == "runtime" || settings.Mode == "hybrid" && settings.ProfileID == profile)
}

const readSearchSettings = `SELECT version,mode,profile_id FROM search_settings WHERE site_id=? AND host_id=?`

func (s *Store) SearchSettings(ctx context.Context, site, host uuid.UUID) (SearchSettings, error) {
	if site == uuid.Nil || host == uuid.Nil {
		return SearchSettings{}, ErrInvalid
	}
	return scanSearchSettings(s.db.QueryRowContext(ctx, s.bind(readSearchSettings), s.id(site), s.id(host)))
}

func scanSearchSettings(row *sql.Row) (SearchSettings, error) {
	var settings SearchSettings
	err := row.Scan(&settings.Version, &settings.Mode, &settings.ProfileID)
	if errors.Is(err, sql.ErrNoRows) {
		return SearchSettings{Mode: "runtime"}, nil
	}
	if err != nil {
		return SearchSettings{}, err
	}
	if settings.Version < 1 || ValidateSearchSettings(settings) != nil {
		return SearchSettings{}, errors.New("stored search settings are invalid")
	}
	return settings, nil
}

// SaveSearchSettings replaces one host's choice using optimistic concurrency.
// Search responses are not cached, so readers observe the saved choice directly.
func (s *Store) SaveSearchSettings(ctx context.Context, site, host uuid.UUID, expected int64, settings SearchSettings) (SearchSettings, error) {
	if site == uuid.Nil || host == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return SearchSettings{}, ErrInvalid
	}
	if err := ValidateSearchSettings(settings); err != nil {
		return SearchSettings{}, err
	}
	var saved SearchSettings
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		current, err := scanSearchSettings(tx.QueryRowContext(ctx, s.bind(readSearchSettings+" FOR UPDATE"), s.id(site), s.id(host)))
		if err != nil {
			return err
		}
		saved, err = s.saveSearchSettingsTx(ctx, tx, site, host, expected, current, settings)
		return err
	})
	if err != nil {
		return SearchSettings{}, err
	}
	return saved, nil
}

func (s *Store) saveSearchSettingsTx(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, expected int64, current, settings SearchSettings) (SearchSettings, error) {
	if current.Version != expected {
		return SearchSettings{}, ErrConflict
	}
	settings.Version = expected
	if expected > 0 && settings == current {
		return current, nil
	}
	settings.Version++
	if expected == 0 {
		if err := s.provisionPoint("site-search:before-first-insert"); err != nil {
			return SearchSettings{}, err
		}
		query := `INSERT INTO search_settings(site_id,host_id,version,mode,profile_id) VALUES (?,?,?,?,?)`
		if s.engine == PostgreSQL {
			query += " ON CONFLICT(site_id,host_id) DO NOTHING"
		}
		inserted, err := tx.ExecContext(ctx, s.bind(query), s.id(site), s.id(host), settings.Version, settings.Mode, settings.ProfileID)
		if uniqueViolation(err) {
			return SearchSettings{}, ErrConflict
		}
		if err != nil {
			return SearchSettings{}, err
		}
		count, err := inserted.RowsAffected()
		if err != nil {
			return SearchSettings{}, err
		}
		if count == 0 {
			return SearchSettings{}, ErrConflict
		}
	} else {
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE search_settings SET version=?,mode=?,profile_id=? WHERE site_id=? AND host_id=?`), settings.Version, settings.Mode, settings.ProfileID, s.id(site), s.id(host)); err != nil {
			return SearchSettings{}, err
		}
	}
	return settings, nil
}

// VerifySearchSettings checks restored choices without requiring the optional
// model or rebuildable vector database to exist on the restored installation.
func (s *Store) VerifySearchSettings(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT site_id,host_id,version,mode,profile_id FROM search_settings`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var site, host uuid.UUID
		var settings SearchSettings
		if err := rows.Scan(&site, &host, &settings.Version, &settings.Mode, &settings.ProfileID); err != nil {
			return err
		}
		if site == uuid.Nil || host == uuid.Nil || settings.Version < 1 || ValidateSearchSettings(settings) != nil {
			return errors.New("restored search settings are invalid")
		}
	}
	return rows.Err()
}
