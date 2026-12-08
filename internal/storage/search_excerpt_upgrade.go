package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const searchExcerptUpgradeKey = "search-excerpt-v2"
const searchExcerptCheckpointPrefix = searchExcerptUpgradeKey + ":"

// upgradeSearchExcerpt changes only projections for current selections with
// authored excerpts. The immutable body is authoritative for both scopes.
func (s *Store) upgradeSearchExcerpt(ctx context.Context) (err error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	if err = s.lockProvision(ctx, conn); err != nil {
		discardConnection(conn)
		conn.Close()
		return err
	}
	defer s.closeUpgradeSession(conn, &err)
	var cursor uuid.NullUUID
	var completed sql.NullTime
	var checkpoint string
	err = conn.QueryRowContext(ctx, s.bind(`SELECT upgrade_key,completed_at FROM storage_upgrades
		WHERE upgrade_key=? OR upgrade_key LIKE ?`), searchExcerptUpgradeKey, searchExcerptCheckpointPrefix+"%").Scan(&checkpoint, &completed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if checkpoint == searchExcerptUpgradeKey && completed.Valid {
		return nil
	}
	if checkpoint != "" {
		id, parseErr := uuid.Parse(strings.TrimPrefix(checkpoint, searchExcerptCheckpointPrefix))
		if parseErr != nil || completed.Valid {
			return errors.New("invalid authored excerpt search upgrade checkpoint")
		}
		cursor = uuid.NullUUID{UUID: id, Valid: true}
	}
	for {
		ids, err := s.searchExcerptUpgradeIDs(ctx, conn, cursor)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		next := searchExcerptCheckpointPrefix + ids[len(ids)-1].String()
		if err := s.searchExcerptUpgradeBatch(ctx, conn, ids, checkpoint, next); err != nil {
			return err
		}
		if err := s.provisionPoint("search-excerpt-upgrade.batch"); err != nil {
			return err
		}
		cursor = uuid.NullUUID{UUID: ids[len(ids)-1], Valid: true}
		checkpoint = next
	}
	return s.saveSearchExcerptProgress(ctx, conn, checkpoint, searchExcerptUpgradeKey, s.now().UTC())
}

func (s *Store) searchExcerptUpgradeIDs(ctx context.Context, conn *sql.Conn, cursor uuid.NullUUID) ([]uuid.UUID, error) {
	// Candidate matching is byte-oriented and conservative. Legacy documents
	// can contain opaque JSON or escaped keys. Let the Go reader decide whether
	// a candidate contains a valid authored excerpt before mutating postings.
	candidate := `(strpos(a.body,'"excerpt"')>0 OR strpos(a.body,chr(92)||'u')>0)`
	if s.engine != PostgreSQL {
		candidate = `(LOCATE(BINARY '"excerpt"',a.body)>0 OR LOCATE(CONCAT(CHAR(92),'u'),BINARY a.body)>0)`
	}
	// Keep the selected revision reads as scalar point lookups. Flattening
	// them into semi-joins can scan the whole revision corpus on every page.
	query := `SELECT c.content_id FROM content_items c WHERE ((
		SELECT 1 FROM article_revisions a WHERE a.content_id=c.content_id AND a.revision=c.draft_revision AND ` + candidate + ` LIMIT 1
	)=1 OR (NOT c.trashed AND (
		SELECT 1 FROM published_items p JOIN article_revisions a ON a.content_id=p.content_id AND a.revision=p.revision
		WHERE p.content_id=c.content_id AND p.visibility='public' AND ` + candidate + ` LIMIT 1
	)=1))`
	var args []any
	if cursor.Valid {
		query += " AND c.content_id>?"
		args = append(args, s.id(cursor.UUID))
	}
	rows, err := conn.QueryContext(ctx, s.bind(query+" ORDER BY c.content_id LIMIT ?"), append(args, searchUpgradeBatch)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]uuid.UUID, 0, searchUpgradeBatch)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) searchExcerptUpgradeBatch(ctx context.Context, conn *sql.Conn, ids []uuid.UUID, checkpoint, next string) error {
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if err := s.upgradeSearchExcerptItem(ctx, tx, id); err != nil {
			return err
		}
	}
	if err := s.saveSearchExcerptProgress(ctx, tx, checkpoint, next, nil); err != nil {
		return err
	}
	return tx.Commit()
}

// The existing journal stores the cursor in the pending key. Committing that
// key with each batch gives both engines a checkpoint without a second DDL.
func (s *Store) saveSearchExcerptProgress(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, checkpoint, next string, completed any) error {
	if checkpoint == "" {
		_, err := db.ExecContext(ctx, s.bind("INSERT INTO storage_upgrades(upgrade_key,completed_at) VALUES(?,?)"), next, completed)
		return err
	}
	_, err := db.ExecContext(ctx, s.bind("UPDATE storage_upgrades SET upgrade_key=?,completed_at=? WHERE upgrade_key=?"), next, completed, checkpoint)
	return err
}

func (s *Store) upgradeSearchExcerptItem(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	var draft int64
	var trashed bool
	err := tx.QueryRowContext(ctx, s.bind("SELECT draft_revision,trashed FROM content_items WHERE content_id=? FOR UPDATE"),
		s.id(id)).Scan(&draft, &trashed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var cachedRevision int64
	var cached searchProjectionTerms
	project := func(scope string, revision, generation int64) error {
		if cachedRevision != revision {
			var title string
			var body []byte
			err := tx.QueryRowContext(ctx, s.bind("SELECT title,body FROM article_revisions WHERE content_id=? AND revision=?"),
				s.id(id), revision).Scan(&title, &body)
			if err != nil {
				return err
			}
			text, excerpt := content.SearchText(body)
			cachedRevision, cached = revision, searchProjectionTerms{excerpt: excerpt}
			if excerpt {
				cached.words = collectSearchTerms(title, text)
			}
		}
		if !cached.excerpt {
			return nil
		}
		return s.writeSearchProjection(ctx, tx, id, scope, revision, generation, true, true,
			func() (searchProjectionTerms, error) { return cached, nil })
	}
	if draft > 0 {
		if err := project(searchDraftScope, draft, 0); err != nil {
			return err
		}
	}
	if trashed {
		return nil
	}
	var revision, generation int64
	err = tx.QueryRowContext(ctx, s.bind("SELECT revision,publication_generation FROM published_items WHERE content_id=? AND visibility='public'"),
		s.id(id)).Scan(&revision, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return project(searchPublicScope, revision, generation)
}
