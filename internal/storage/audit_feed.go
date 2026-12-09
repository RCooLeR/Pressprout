package storage

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/google/uuid"
)

// AuditFeedEntry represents one immutable audit_entries record enriched with actor username.
type AuditFeedEntry struct {
	AuditID               uuid.UUID `json:"audit_id"`
	ContentID             uuid.UUID `json:"content_id"`
	ActorID               uuid.UUID `json:"actor_id"`
	ActorUsername         string    `json:"actor_username,omitempty"`
	Action                string    `json:"action"`
	Revision              int64     `json:"revision"`
	PublicationGeneration int64     `json:"publication_generation"`
	CreatedAt             time.Time `json:"created_at"`
}

// ListAuditEntries returns newest-first site audit records with optional action filtering.
func (s *Store) ListAuditEntries(ctx context.Context, siteID uuid.UUID, action string, limit int) ([]AuditFeedEntry, error) {
	if siteID == uuid.Nil {
		return nil, ErrInvalid
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	action = strings.TrimSpace(action)
	query := `SELECT a.audit_id,a.content_id,a.actor_id,COALESCE(u.username,''),a.action,a.revision,a.publication_generation,a.created_at
		FROM audit_entries a
		LEFT JOIN site_users u ON u.site_id=a.site_id AND u.user_id=a.actor_id
		WHERE a.site_id=?`
	args := []any{s.id(siteID)}
	if action != "" && action != "all" {
		query += ` AND a.action=?`
		args = append(args, action)
	}
	query += ` ORDER BY a.created_at DESC, a.audit_id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditFeedEntry{}
	for rows.Next() {
		var e AuditFeedEntry
		var username sql.NullString
		if err := rows.Scan(&e.AuditID, &e.ContentID, &e.ActorID, &username, &e.Action, &e.Revision, &e.PublicationGeneration, &e.CreatedAt); err != nil {
			return nil, err
		}
		if username.Valid {
			e.ActorUsername = username.String
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
