package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// WordPressPostTarget is an existing editorial item named by an explicit import mapping.
type WordPressPostTarget struct {
	ContentID uuid.UUID
	TypeID    uuid.UUID
}

type wordpressTargetQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// VerifyWordPressPostTargets validates explicit mappings within the destination
// site. Draft and private items are eligible. An unavailable target is reported
// without distinguishing existence in other types or sites.
func (s *Store) VerifyWordPressPostTargets(ctx context.Context, site uuid.UUID, targets []WordPressPostTarget) error {
	if site == uuid.Nil {
		return ErrInvalid
	}
	ordered, err := orderedWordPressPostTargets(targets)
	if err != nil {
		return err
	}
	return s.verifyWordPressPostTargets(ctx, s.db, site, ordered, false)
}

func orderedWordPressPostTargets(targets []WordPressPostTarget) ([]WordPressPostTarget, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	byID := make(map[uuid.UUID]WordPressPostTarget, len(targets))
	for _, target := range targets {
		if target.ContentID == uuid.Nil || target.TypeID == uuid.Nil {
			return nil, ErrInvalid
		}
		if prior, exists := byID[target.ContentID]; exists && prior.TypeID != target.TypeID {
			return nil, ErrInvalid
		}
		byID[target.ContentID] = target
	}
	return sortWordPressTargets(byID), nil
}

func sortWordPressTargets(byID map[uuid.UUID]WordPressPostTarget) []WordPressPostTarget {
	return slices.SortedFunc(maps.Values(byID), func(a, b WordPressPostTarget) int {
		return bytes.Compare(a.ContentID[:], b.ContentID[:])
	})
}

func (s *Store) lockActiveDraftType(ctx context.Context, tx *sql.Tx, siteID, typeID uuid.UUID) error {
	// Publication and schema updates acquire the type registry before item rows.
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	err := tx.QueryRowContext(ctx, s.bind("SELECT 1 FROM content_types WHERE site_id=? AND type_id=? AND provisioning_state='active'"+lock),
		s.id(siteID), s.id(typeID)).Scan(new(int))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Store) lockWordPressCheckpoint(ctx context.Context, tx *sql.Tx, in WordPressImportInput) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind("SELECT content_id FROM wordpress_import_items WHERE site_id=? AND source_key=? AND external_id=? FOR UPDATE"),
		s.id(in.Draft.SiteID), in.SourceKey, in.ExternalID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, nil
	}
	return id, err
}

func (s *Store) lockWordPressPostTargets(ctx context.Context, tx *sql.Tx, in WordPressImportInput) error {
	if err := s.lockActiveDraftType(ctx, tx, in.Draft.SiteID, in.Draft.TypeID); err != nil {
		return err
	}
	targets := in.PostTargets
	sourceID, err := s.lockWordPressCheckpoint(ctx, tx, in)
	if err != nil {
		return err
	}
	if sourceID != uuid.Nil {
		// Include an existing source in the same order as all mapped items.
		// A mapped self-reference already occupies this position and is checked.
		position, exists := slices.BinarySearchFunc(targets, sourceID, func(target WordPressPostTarget, id uuid.UUID) int {
			return bytes.Compare(target.ContentID[:], id[:])
		})
		if !exists {
			targets = slices.Insert(slices.Clone(targets), position, WordPressPostTarget{ContentID: sourceID})
		}
	}
	return s.verifyWordPressPostTargets(ctx, tx, in.Draft.SiteID, targets, true)
}

func (s *Store) verifyWordPressPostTargets(ctx context.Context, q wordpressTargetQueryer, site uuid.UUID, ordered []WordPressPostTarget, lock bool) error {
	const batchSize = 200
	for batch := range slices.Chunk(ordered, batchSize) {
		query := `SELECT c.content_id,c.type_id,c.trashed,EXISTS (
			SELECT 1 FROM content_types t WHERE t.type_id=c.type_id AND t.site_id=c.site_id AND t.provisioning_state='active'
		) FROM content_items c`
		if lock && s.engine != PostgreSQL {
			// Scan the primary-key ranges in content ID order on InnoDB.
			query += " FORCE INDEX (PRIMARY)"
		}
		query += " WHERE c.site_id=? AND c.content_id IN (" + strings.Repeat("?,", len(batch)-1) + "?) ORDER BY c.content_id"
		if lock {
			query += " FOR UPDATE"
		}
		args := make([]any, 0, len(batch)+1)
		args = append(args, s.id(site))
		missing := make(map[uuid.UUID]uuid.UUID, len(batch))
		for _, target := range batch {
			args = append(args, s.id(target.ContentID))
			if target.TypeID != uuid.Nil {
				missing[target.ContentID] = target.TypeID
			}
		}
		rows, err := q.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		err = checkWordPressTargetRows(rows, missing)
		rows.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func checkWordPressTargetRows(rows *sql.Rows, missing map[uuid.UUID]uuid.UUID) error {
	for rows.Next() {
		var id, typeID uuid.UUID
		var trashed, active bool
		if err := rows.Scan(&id, &typeID, &trashed, &active); err != nil {
			return err
		}
		if expected, required := missing[id]; required && expected == typeID && !trashed && active {
			delete(missing, id)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(missing) != 0 {
		return ErrNotFound
	}
	return nil
}
