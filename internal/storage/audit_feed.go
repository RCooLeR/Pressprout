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
	page, err := s.AuditEntriesPage(ctx, siteID, action, "", limit)
	return page.Items, err
}

func (s *Store) AuditEntriesPage(ctx context.Context, siteID uuid.UUID, action, before string, limit int) (HistoryPage[AuditFeedEntry], error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	page := HistoryPage[AuditFeedEntry]{Items: []AuditFeedEntry{}}
	err := s.visitAuditEntries(ctx, siteID, action, before, limit+1, func(e AuditFeedEntry) error {
		page.Items = append(page.Items, e)
		return nil
	})
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		last := page.Items[limit-1]
		page.Next = historyCursor(last.CreatedAt, last.AuditID)
	}
	return page, err
}

// VisitAuditEntries streams one snapshot to the CSV export regardless of the desk page size.
func (s *Store) VisitAuditEntries(ctx context.Context, siteID uuid.UUID, action string, visit func(AuditFeedEntry) error) error {
	return s.visitAuditEntries(ctx, siteID, action, "", 0, visit)
}

func (s *Store) visitAuditEntries(ctx context.Context, siteID uuid.UUID, action, before string, limit int, visit func(AuditFeedEntry) error) error {
	if siteID == uuid.Nil {
		return ErrInvalid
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
	if before != "" {
		at, id, err := parseHistoryCursor(before)
		if err != nil {
			return err
		}
		query += ` AND (a.created_at<? OR (a.created_at=? AND a.audit_id<?))`
		args = append(args, at, at, s.id(id))
	}
	query += ` ORDER BY a.created_at DESC, a.audit_id DESC`
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}

	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e AuditFeedEntry
		var username sql.NullString
		if err := rows.Scan(&e.AuditID, &e.ContentID, &e.ActorID, &username, &e.Action, &e.Revision, &e.PublicationGeneration, &e.CreatedAt); err != nil {
			return err
		}
		if username.Valid {
			e.ActorUsername = username.String
		}
		if err := visit(e); err != nil {
			return err
		}
	}
	return rows.Err()
}
