package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/diagnostics"
)

// ListPublishedType resolves the active registry label and canonical
// publications in one snapshot. A type is public on this host and locale
// only while it has at least one eligible publication.
func (s *Store) ListPublishedType(ctx context.Context, q ArchiveQuery, namespace, key string) (string, []PublishedItem, error) {
	if q.SiteID == uuid.Nil || q.HostID == uuid.Nil || q.TypeID != uuid.Nil || q.Filter != nil ||
		len(namespace) == 0 || len(namespace) > 64 || len(key) == 0 || len(key) > 64 || !portableText(namespace+key) {
		return "", nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return "", nil, err
	}
	defer tx.Rollback()
	var registeredNamespace, registeredKey, label string
	const query = `SELECT type_id,namespace,api_key,label FROM content_types
		WHERE site_id=? AND namespace=? AND api_key=? AND provisioning_state='active'`
	started := time.Now()
	err = tx.QueryRowContext(ctx, s.bind(query),
		s.id(q.SiteID), namespace, key).Scan(&q.TypeID, &registeredNamespace, &registeredKey, &label)
	diagnostics.SQL(ctx, "public_archive_type", query, started)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, ErrNotFound
	}
	if err != nil {
		return "", nil, err
	}
	// Some registry collations ignore trailing spaces. Route identities are exact.
	if registeredNamespace != namespace || registeredKey != key {
		return "", nil, ErrNotFound
	}
	rows, err := s.listPublished(ctx, q, uuid.Nil, tx, nil)
	if err != nil {
		return "", nil, err
	}
	if len(rows) == 0 {
		if q.After == nil {
			return "", nil, ErrNotFound
		}
		// An exhausted cursor can still belong to a live archive. Probe the
		// same public projection without the cursor before exposing its label.
		q.After, q.Limit = nil, 1
		public, err := s.listPublished(ctx, q, uuid.Nil, tx, nil)
		if err != nil {
			return "", nil, err
		}
		if len(public) == 0 {
			return "", nil, ErrNotFound
		}
	}
	if err := tx.Commit(); err != nil {
		return "", nil, err
	}
	return label, rows, nil
}
