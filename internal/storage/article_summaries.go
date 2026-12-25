package storage

import (
	"context"
	"strings"

	"github.com/google/uuid"
)

// MaxEditorialSummaryIDs bounds the requested identifiers before deduplication.
const MaxEditorialSummaryIDs = 100

// ArticleSummary contains the editor-visible label and identity of a draft.
type ArticleSummary struct {
	ContentID uuid.UUID `json:"content_id"`
	Title     string    `json:"title"`
	Locale    string    `json:"locale"`
	TypeID    uuid.UUID `json:"type_id"`
}

// EditorialArticleSummaries returns labels for requested active drafts within
// the caller's grant. Missing and unauthorized IDs both produce no result.
func (s *Store) EditorialArticleSummaries(ctx context.Context, scope EditorialScope, ids []uuid.UUID) ([]ArticleSummary, error) {
	if scope.SiteID == uuid.Nil || len(ids) == 0 || len(ids) > MaxEditorialSummaryIDs {
		return nil, ErrInvalid
	}
	reach := scope.effectiveReach()
	if reach.Empty() {
		return []ArticleSummary{}, nil
	}
	args := make([]any, 0, len(ids)+3)
	args = append(args, s.id(scope.SiteID))
	seen := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return nil, ErrInvalid
		}
		if !seen[id] {
			seen[id] = true
			args = append(args, s.id(id))
		}
	}
	query := `SELECT i.content_id,a.title,i.locale,i.type_id FROM content_items i
		JOIN content_types t ON t.type_id=i.type_id AND t.site_id=i.site_id AND t.provisioning_state='active'
		JOIN article_revisions a ON a.content_id=i.content_id AND a.type_id=i.type_id AND a.revision=i.draft_revision
		WHERE i.site_id=? AND i.trashed=FALSE AND i.content_id IN (` + strings.Repeat("?,", len(seen)-1) + "?)"
	if clause, reachArgs := s.reachWhere(reach, "i"); clause != "" {
		query += " AND " + clause
		args = append(args, reachArgs...)
	}
	if scope.ContentID != uuid.Nil {
		query += " AND i.content_id=?"
		args = append(args, s.id(scope.ContentID))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY i.content_id"), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ArticleSummary, 0, len(seen))
	for rows.Next() {
		var item ArticleSummary
		if err := rows.Scan(&item.ContentID, &item.Title, &item.Locale, &item.TypeID); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
