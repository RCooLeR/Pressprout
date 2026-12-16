package storage

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"time"

	"github.com/google/uuid"
)

// DatabaseStatus names the database engine and its server version.
type DatabaseStatus struct {
	Engine Engine `json:"engine"`
	// ServerVersion is the leading dotted number the server reports, such as
	// 17.2 or 11.4.2, without build or distribution details.
	ServerVersion string `json:"server_version"`
}

// CoreSchemaStatus compares the core migration journal with the version this
// binary requires. Serving starts only when they match, so a difference means
// another binary migrated the database while this one runs.
type CoreSchemaStatus struct {
	Version  int64 `json:"version"`
	Required int64 `json:"required"`
	Dirty    bool  `json:"dirty"`
}

// DatabaseHealth is the read-only database part of the desk's site health.
type DatabaseHealth struct {
	OverduePublication *time.Time       `json:"overdue_publication,omitempty"`
	Database           DatabaseStatus   `json:"database"`
	Schema             CoreSchemaStatus `json:"schema"`
}

var serverVersionNumber = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*`)

// DatabaseHealth reads the core migration journal and the server version with
// the runtime credentials, which CheckSchema already uses at startup.
func (s *Store) DatabaseHealth(ctx context.Context, site uuid.UUID) (DatabaseHealth, error) {
	health := DatabaseHealth{Database: DatabaseStatus{Engine: s.engine}, Schema: CoreSchemaStatus{Required: coreSchemaVersion}}
	version, dirty, count, err := readCoreJournal(ctx, s.db)
	if err != nil {
		return health, err
	}
	if count != 1 {
		return health, errors.New("core migration journal must contain exactly one version")
	}
	health.Schema.Version, health.Schema.Dirty = version, dirty
	query := "SELECT VERSION()"
	if s.engine == PostgreSQL {
		query = "SELECT current_setting('server_version')"
	}
	var reported string
	if err = s.db.QueryRowContext(ctx, query).Scan(&reported); err != nil {
		return health, err
	}
	health.Database.ServerVersion = serverVersionNumber.FindString(reported)
	// Allow five minutes for ordinary scheduling and worker pickup.
	var due time.Time
	err = s.db.QueryRowContext(ctx, s.bind("SELECT due_at FROM publication_schedules WHERE site_id=? AND state='pending' AND due_at<? ORDER BY due_at LIMIT 1"),
		s.id(site), s.now().UTC().Add(-5*time.Minute)).Scan(&due)
	if err == nil {
		health.OverduePublication = &due
	} else if !errors.Is(err, sql.ErrNoRows) {
		return health, err
	}
	return health, nil
}
