package storage

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// PublicDiscussionFeedItem contains the reader-visible fields needed to render a recent comment.
type PublicDiscussionFeedItem struct {
	ContentID, ID                  uuid.UUID
	ArticleTitle, AuthorName, Body string
	CreatedAt                      time.Time
}

// ListPublicDiscussionFeed lists current approved comments on canonical public editions.
// An empty locale includes all locales on the requested host.
func (s *Store) ListPublicDiscussionFeed(ctx context.Context, siteID, hostID uuid.UUID, locale string, limit int) ([]PublicDiscussionFeedItem, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	args := []any{s.id(siteID), s.id(hostID)}
	localeClause := ""
	if locale != "" {
		canonical, err := normalizeLocale(locale)
		if err != nil {
			return nil, err
		}
		localeClause = " AND p.locale=?"
		args = append(args, canonical)
	}

	// Filter and limit using comment keys before fetching the potentially large text.
	// An approved comment also satisfies the discussion eligibility check for a closed edition.
	keysQuery := `SELECT d.site_id,d.content_id,d.comment_id,d.created_at
			FROM discussion_comments d
			JOIN published_items p ON p.site_id=d.site_id AND p.content_id=d.content_id
			` + publicDiscussionPublicationJoins + `
			WHERE ` + publicDiscussionPublicationScope + ` AND d.status='approved'` + localeClause + `
			ORDER BY d.created_at DESC,d.comment_id DESC,d.content_id DESC
			LIMIT ?`
	if s.engine != MariaDB {
		// A comment below the per-edition limit cannot reach the overall limit.
		// Apply the publication scope before looking up comments on busy sites.
		indexHint := ""
		orderPrefix := ""
		if s.engine == MySQL {
			// MySQL needs the full index order to stop the backward scan at the limit.
			indexHint = " FORCE INDEX (discussion_comments_status_list)"
			orderPrefix = "e.site_id DESC,e.content_id DESC,e.status DESC,"
		}
		keysQuery = `SELECT p.site_id,p.content_id,edition.comment_id,edition.created_at
			FROM published_items p ` + publicDiscussionPublicationJoins + `
			JOIN LATERAL (
				SELECT e.comment_id,e.created_at FROM discussion_comments e` + indexHint + `
				WHERE e.site_id=p.site_id AND e.content_id=p.content_id AND e.status='approved'
				ORDER BY ` + orderPrefix + `e.created_at DESC,e.comment_id DESC LIMIT ?
			) edition ON TRUE
			WHERE ` + publicDiscussionPublicationScope + localeClause + `
			ORDER BY edition.created_at DESC,edition.comment_id DESC,p.content_id DESC LIMIT ?`
		args = append([]any{limit}, args...)
	}
	query := `SELECT recent.content_id,recent.comment_id,p.title,d.author_name,d.body,recent.created_at
		FROM (` + keysQuery + `) recent
		JOIN published_items p ON p.site_id=recent.site_id AND p.content_id=recent.content_id
		JOIN discussion_comments d ON d.site_id=recent.site_id AND d.content_id=recent.content_id AND d.comment_id=recent.comment_id
		ORDER BY recent.created_at DESC,recent.comment_id DESC,recent.content_id DESC`
	rows, err := s.db.QueryContext(ctx, s.bind(query), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]PublicDiscussionFeedItem, 0, limit)
	textBytes := 0
	for rows.Next() {
		var item PublicDiscussionFeedItem
		if err := rows.Scan(&item.ContentID, &item.ID, &item.ArticleTitle, &item.AuthorName, &item.Body, &item.CreatedAt); err != nil {
			return nil, err
		}
		textBytes += len(item.ArticleTitle) + len(item.AuthorName) + len(item.Body)
		if len(items) > 0 && textBytes > maxDiscussionPageTextBytes {
			break
		}
		item.CreatedAt = item.CreatedAt.UTC()
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, rows.Close()
}
