package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const imagePolicyBatchSize = 64

// A NULL policy is its own durable checkpoint. A restart uses the pending
// index and reads only revisions whose publication still needs a decision.
// Using the native parser here preserves its historical JSON semantics on
// all three engines, including duplicate header keys and invalid SEO text.
func (s *Store) backfillImageIndexPolicy(ctx context.Context) error {
	for {
		var count int
		err := s.runWrite(ctx, func(tx *sql.Tx) error {
			var err error
			count, err = s.backfillImageIndexBatch(ctx, tx)
			return err
		})
		if err != nil || count == 0 {
			return err
		}
		if err := s.provisionPoint("image-index-policy.batch"); err != nil {
			return err
		}
	}
}

func (s *Store) backfillImageIndexBatch(ctx context.Context, tx *sql.Tx) (int, error) {
	// A concurrent republish or withdrawal serializes with this locked
	// selection. Read bodies one at a time and retain only their IDs.
	const query = `SELECT p.content_id,a.body FROM published_items p
		JOIN article_revisions a ON a.content_id=p.content_id AND a.revision=p.revision AND a.type_id=p.type_id
		WHERE p.noimageindex IS NULL ORDER BY p.content_id LIMIT ? FOR UPDATE`
	rows, err := tx.QueryContext(ctx, s.bind(query), imagePolicyBatchSize)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var allowed, excluded []any
	for rows.Next() {
		var id uuid.UUID
		var body sql.RawBytes
		if err := rows.Scan(&id, &body); err != nil {
			return 0, err
		}
		if content.ReadSEO([]byte(body)).NoImageIndex {
			excluded = append(excluded, s.id(id))
		} else {
			allowed = append(allowed, s.id(id))
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for _, group := range []struct {
		policy bool
		ids    []any
	}{{false, allowed}, {true, excluded}} {
		if len(group.ids) == 0 {
			continue
		}
		params := append([]any{group.policy}, group.ids...)
		update := "UPDATE published_items SET noimageindex=? WHERE noimageindex IS NULL AND content_id IN (" + strings.Repeat("?,", len(group.ids)-1) + "?)"
		res, err := tx.ExecContext(ctx, s.bind(update), params...)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		if n != int64(len(group.ids)) {
			return 0, fmt.Errorf("%w: image indexing policy changed during upgrade", ErrConflict)
		}
	}
	return len(allowed) + len(excluded), nil
}

// A foreign key proves which revision was published, but not whether its
// reader-visible metadata was copied correctly. Stream each body only once.
func (s *Store) verifySelectedRevisionMetadata(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT p.noimageindex,p.visibility,p.excerpt,p.sticky,t.namespace,t.api_key,a.body FROM published_items p
		JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id
		JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var projected sql.NullBool
		var visibility string
		var excerpt sql.NullString
		var sticky bool
		var namespace, key string
		var body sql.RawBytes
		if err := rows.Scan(&projected, &visibility, &excerpt, &sticky, &namespace, &key, &body); err != nil {
			return err
		}
		if !projected.Valid || projected.Bool != content.ReadSEO([]byte(body)).NoImageIndex {
			return errors.New("published image indexing policy differs from the selected revision")
		}
		var expected string
		if visibility == "public" {
			expected = content.ReadExcerpt([]byte(body))
		}
		if excerpt.Valid != (expected != "") || excerpt.String != expected {
			return errors.New("published article excerpt differs from the selected revision")
		}
		selected, err := content.ArticleSticky([]byte(body))
		if err != nil || selected && (namespace != "core" || key != "post") || sticky != (selected && visibility == "public") {
			return errors.New("published sticky setting differs from the selected Post revision")
		}
	}
	return rows.Err()
}
