package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"

	"github.com/google/uuid"
)

const mailRoutesGenerationScope = "mail-routes"

// MailRoutesSnapshot is a single-statement view of the routes and their
// durable change counter. The counter survives removal of the document.
type MailRoutesSnapshot struct {
	Version    int64
	Generation int64
	Document   json.RawMessage
}

func (s *Store) MailRoutesSnapshot(ctx context.Context, site uuid.UUID) (MailRoutesSnapshot, error) {
	if site == uuid.Nil {
		return MailRoutesSnapshot{}, ErrInvalid
	}
	var snapshot MailRoutesSnapshot
	var document sql.NullString
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT
		COALESCE((SELECT version FROM mail_routes WHERE site_id=?),0),
		(SELECT document FROM mail_routes WHERE site_id=?),
		COALESCE((SELECT generation FROM dependency_generations WHERE site_id=? AND scope=? AND scope_key=''),0)`),
		s.id(site), s.id(site), s.id(site), mailRoutesGenerationScope).Scan(&snapshot.Version, &document, &snapshot.Generation)
	if err != nil {
		return MailRoutesSnapshot{}, err
	}
	if document.Valid {
		snapshot.Document = json.RawMessage(document.String)
	}
	return snapshot, nil
}

// lockMailRoutesGeneration serializes all route changes even when the routes
// row is absent. A failed transaction rolls the increment back.
func (s *Store) lockMailRoutesGeneration(ctx context.Context, tx *sql.Tx, site uuid.UUID) (int64, error) {
	if err := s.advanceDependency(ctx, tx, site, mailRoutesGenerationScope, ""); err != nil {
		return 0, err
	}
	var generation int64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT generation FROM dependency_generations
		WHERE site_id=? AND scope=? AND scope_key='' FOR UPDATE`), s.id(site), mailRoutesGenerationScope).Scan(&generation)
	return generation, err
}

func (s *Store) setMailRoutesGeneration(ctx context.Context, tx *sql.Tx, site uuid.UUID, generation int64) error {
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE dependency_generations SET generation=? WHERE site_id=? AND scope=? AND scope_key=''`),
		generation, s.id(site), mailRoutesGenerationScope)
	return err
}

// ReloadMailRoutes advances the version without changing the routes document.
// Workers use it to reread credential files after an operator rotates them.
func (s *Store) ReloadMailRoutes(ctx context.Context, site, actor uuid.UUID, expected int64) (MailRoutes, error) {
	if site == uuid.Nil || expected <= 0 {
		return MailRoutes{}, ErrInvalid
	}
	var saved MailRoutes
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		generation, err := s.lockMailRoutesGeneration(ctx, tx, site)
		if err != nil {
			return err
		}
		current, err := s.mailRoutesTx(ctx, tx, site)
		if errors.Is(err, sql.ErrNoRows) || err == nil && current.Version != expected {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if generation <= current.Version {
			if current.Version == math.MaxInt64 {
				return ErrConflict
			}
			generation = current.Version + 1
			if err := s.setMailRoutesGeneration(ctx, tx, site, generation); err != nil {
				return err
			}
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE mail_routes SET version=?,updated_at=?,updated_by=? WHERE site_id=? AND version=?`),
			generation, now, s.nullableID(actor), s.id(site), expected)
		if err != nil {
			return err
		}
		saved = current
		saved.Version, saved.UpdatedAt, saved.UpdatedBy = generation, &now, nil
		if actor != uuid.Nil {
			saved.UpdatedBy = &actor
		}
		return nil
	})
	return saved, err
}
