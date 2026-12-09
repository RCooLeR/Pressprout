package storage

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
)

// DBStats exposes database connection pool statistics for operational metrics.
func (s *Store) DBStats() sql.DBStats {
	if s == nil || s.db == nil {
		return sql.DBStats{}
	}
	return s.db.Stats()
}

// BumpSiteCacheGeneration advances the site's settings dependency generation so
// every serving instance invalidates cached anonymous HTML for the site without
// cross-node invalidation messages.
func (s *Store) BumpSiteCacheGeneration(ctx context.Context, siteID uuid.UUID) (int64, error) {
	if siteID == uuid.Nil {
		return 0, ErrInvalid
	}
	var gen int64
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.advanceDependency(ctx, tx, siteID, "settings", ""); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, s.bind(`SELECT generation FROM dependency_generations WHERE site_id=? AND scope='settings' AND scope_key=''`),
			s.id(siteID)).Scan(&gen)
	})
	return gen, err
}
