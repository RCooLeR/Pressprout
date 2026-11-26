package storage

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/diagnostics"
)

type ThemeReference struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

type ThemeState struct {
	Generation int64           `json:"generation"`
	Active     *ThemeReference `json:"active"`
	Previous   *ThemeReference `json:"previous"`
	ActorID    *uuid.UUID      `json:"actor_id,omitempty"`
}

func (s *Store) ThemeStatus(ctx context.Context, siteID uuid.UUID) (ThemeState, error) {
	return s.readThemeStatus(ctx, s.db, siteID)
}

func (s *Store) readThemeStatus(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, siteID uuid.UUID) (ThemeState, error) {
	if siteID == uuid.Nil {
		return ThemeState{}, ErrInvalid
	}
	rows, err := db.QueryContext(ctx, s.bind(`SELECT generation,theme_id,theme_version,release_digest,actor_id
		FROM theme_activations WHERE site_id=? ORDER BY generation DESC LIMIT 2`), s.id(siteID))
	if err != nil {
		return ThemeState{}, err
	}
	defer rows.Close()
	var state ThemeState
	for rows.Next() {
		var gen int64
		var actor uuid.NullUUID
		ref := new(ThemeReference)
		if err := rows.Scan(&gen, &ref.ID, &ref.Version, &ref.Digest, &actor); err != nil {
			return ThemeState{}, err
		}
		if ref.ID == "" {
			ref = nil
		}
		if state.Generation == 0 {
			state.Generation, state.Active = gen, ref
			if actor.Valid {
				state.ActorID = &actor.UUID
			}
		} else {
			state.Previous = ref
		}
	}
	return state, rows.Err()
}

// SetTheme appends an activation after the caller verifies the immutable release.
// Concurrent writers compete for the same (site, generation) primary key.
func (s *Store) SetTheme(ctx context.Context, siteID uuid.UUID, expected int64, next *ThemeReference) (ThemeState, error) {
	return s.setTheme(ctx, siteID, uuid.Nil, [32]byte{}, expected, next)
}

// SetThemeForUser rechecks authority after theme validation, which can read
// and compile a whole package. A sign-out or role change orders with the
// transaction recording the new generation and its actor.
func (s *Store) SetThemeForUser(ctx context.Context, siteID, actorID uuid.UUID, digest [32]byte, expected int64, next *ThemeReference) (ThemeState, error) {
	if actorID == uuid.Nil || digest == [32]byte{} {
		return ThemeState{}, ErrForbidden
	}
	return s.setTheme(ctx, siteID, actorID, digest, expected, next)
}

func (s *Store) setTheme(ctx context.Context, siteID, actorID uuid.UUID, digest [32]byte, expected int64, next *ThemeReference) (ThemeState, error) {
	if siteID == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return ThemeState{}, ErrInvalid
	}
	var ref ThemeReference
	if next != nil {
		ref = *next
		_, err := hex.DecodeString(ref.Digest)
		if ref.ID == "" || len(ref.ID) > 128 || ref.Version == "" || len(ref.Version) > 128 || !portableText(ref.ID) ||
			!portableText(ref.Version) || len(ref.Digest) != 64 || strings.ToLower(ref.Digest) != ref.Digest || err != nil {
			return ThemeState{}, ErrInvalid
		}
	}
	var result ThemeState
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var actor any
		if actorID != uuid.Nil {
			grant, _, err := s.lockSessionGrant(ctx, tx, siteID, actorID, digest)
			if errors.Is(err, ErrNotFound) || err == nil && !grant.Allows("site.manage_themes", "", uuid.Nil) {
				return ErrForbidden
			}
			if err != nil {
				return err
			}
			actor = s.id(actorID)
		}
		state, err := s.readThemeStatus(ctx, tx, siteID)
		if err != nil {
			return err
		}
		if state.Generation != expected {
			return ErrConflict
		}
		if next == nil && state.Active == nil || next != nil && state.Active != nil && *state.Active == ref {
			result = state
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO theme_activations
			(site_id,generation,theme_id,theme_version,release_digest,actor_id) VALUES (?,?,?,?,?,?)`),
			s.id(siteID), expected+1, ref.ID, ref.Version, ref.Digest, actor)
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err == nil {
			result = ThemeState{Generation: expected + 1, Active: next, Previous: state.Active}
			if actorID != uuid.Nil {
				result.ActorID = &actorID
			}
		}
		return err
	})
	if err != nil {
		return ThemeState{}, err
	}
	return result, nil
}

// ThemeSelection returns only the current release for public requests.
func (s *Store) ThemeSelection(ctx context.Context, siteID uuid.UUID) (*ThemeReference, error) {
	var ref ThemeReference
	const query = `SELECT theme_id,theme_version,release_digest FROM theme_activations
		WHERE site_id=? ORDER BY generation DESC LIMIT 1`
	started := time.Now()
	err := s.db.QueryRowContext(ctx, s.bind(query), s.id(siteID)).Scan(&ref.ID, &ref.Version, &ref.Digest)
	diagnostics.SQL(ctx, "active_theme", query, started)
	if errors.Is(err, sql.ErrNoRows) || err == nil && ref.ID == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ref, nil
}
