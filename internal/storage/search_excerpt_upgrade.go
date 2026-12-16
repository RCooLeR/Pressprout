package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"
)

const searchKeywordsUpgradeKey = "search-keywords-v3"
const searchKeywordsCheckpointPrefix = searchKeywordsUpgradeKey + ":"

// The full keyword rebuild supersedes the excerpt-only pass. Checkpoint
// both scopes together so retries resume after the last committed batch.
func (s *Store) upgradeSearchKeywords(ctx context.Context) (err error) {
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
		WHERE upgrade_key=? OR upgrade_key LIKE ?`), searchKeywordsUpgradeKey, searchKeywordsCheckpointPrefix+"%").Scan(&checkpoint, &completed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if checkpoint == searchKeywordsUpgradeKey && completed.Valid {
		return nil
	}
	if checkpoint != "" {
		id, parseErr := uuid.Parse(strings.TrimPrefix(checkpoint, searchKeywordsCheckpointPrefix))
		if parseErr != nil || completed.Valid {
			return errors.New("invalid keyword search upgrade checkpoint")
		}
		cursor = uuid.NullUUID{UUID: id, Valid: true}
	}
	for {
		ids, err := s.searchKeywordsUpgradeIDs(ctx, conn, cursor)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		next := searchKeywordsCheckpointPrefix + ids[len(ids)-1].String()
		if err := s.searchKeywordsUpgradeBatch(ctx, conn, ids, checkpoint, next); err != nil {
			return err
		}
		if err := s.provisionPoint("search-keywords-upgrade.batch"); err != nil {
			return err
		}
		cursor = uuid.NullUUID{UUID: ids[len(ids)-1], Valid: true}
		checkpoint = next
	}
	return s.saveSearchKeywordsProgress(ctx, conn, checkpoint, searchKeywordsUpgradeKey, s.now().UTC())
}

func (s *Store) searchKeywordsUpgradeIDs(ctx context.Context, conn *sql.Conn, cursor uuid.NullUUID) ([]uuid.UUID, error) {
	query := "SELECT c.content_id FROM content_items c WHERE (c.draft_revision>0 OR NOT c.trashed)"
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

func (s *Store) searchKeywordsUpgradeBatch(ctx context.Context, conn *sql.Conn, ids []uuid.UUID, checkpoint, next string) error {
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if err := s.upgradeSearchKeywordsItem(ctx, tx, id); err != nil {
			return err
		}
	}
	if err := s.saveSearchKeywordsProgress(ctx, tx, checkpoint, next, nil); err != nil {
		return err
	}
	return tx.Commit()
}

// The existing journal stores the cursor in the pending key. Committing that
// key with each batch gives both engines a checkpoint without a second DDL.
func (s *Store) saveSearchKeywordsProgress(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, checkpoint, next string, completed any) error {
	if checkpoint == "" {
		_, err := db.ExecContext(ctx, s.bind("INSERT INTO storage_upgrades(upgrade_key,completed_at) VALUES(?,?)"), next, completed)
		return err
	}
	_, err := db.ExecContext(ctx, s.bind("UPDATE storage_upgrades SET upgrade_key=?,completed_at=? WHERE upgrade_key=?"), next, completed, checkpoint)
	return err
}

func (s *Store) upgradeSearchKeywordsItem(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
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
	if draft > 0 {
		err = s.writeSearchProjection(ctx, tx, id, searchDraftScope, draft, 0, true, true, func() (searchProjectionTerms, error) {
			var title string
			var body []byte
			if err := tx.QueryRowContext(ctx, s.bind("SELECT title,body FROM article_revisions WHERE content_id=? AND revision=?"), s.id(id), draft).Scan(&title, &body); err != nil {
				return searchProjectionTerms{}, err
			}
			return readSearchProjection(title, body), nil
		})
		if err != nil {
			return err
		}
	}
	if trashed {
		return nil
	}
	item := PublishedItem{ContentID: id}
	var body []byte
	var schema, policy int64
	err = tx.QueryRowContext(ctx, s.bind(`SELECT p.type_id,p.revision,p.publication_generation,p.title,a.body,a.schema_version,t.active_schema_version
        FROM published_items p JOIN article_revisions a ON a.content_id=p.content_id AND a.revision=p.revision
        JOIN content_types t ON t.type_id=p.type_id AND t.site_id=p.site_id
        WHERE p.content_id=? AND p.visibility='public'`), s.id(id)).Scan(&item.TypeID, &item.Revision, &item.Generation, &item.Title, &body, &schema, &policy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var placed placedFieldSearch
	if len(fieldSearchBindings(body)) > 0 {
		active, err := s.retainedSchema(ctx, tx, item.TypeID, policy)
		if err != nil {
			return err
		}
		if fieldSearchEnabled(active) {
			placed, err = s.projectPublicationFieldSearch(ctx, tx, item, policy, Snapshot{SchemaVersion: schema}, body, active, active, false)
			if err != nil {
				return err
			}
		}
	}
	return s.writePublicSearchDocument(ctx, tx, item, body, placed, true)
}
