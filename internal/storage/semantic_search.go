package storage

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

const placedSearchDocumentJoin = ` LEFT JOIN content_search_documents d ON d.content_id=p.content_id AND d.scope='public'
	AND d.revision=p.revision AND d.publication_generation=p.publication_generation`

// Zero is a body-only vector. A negative projection stamp is ineligible for
// indexing and cannot match any older or newer activated vector.
const semanticPolicySQL = `CASE WHEN COALESCE(d.field_policy_version,0)=0 THEN 0
	WHEN ` + currentPlacedSearchPolicy + ` THEN d.field_policy_version ELSE -d.field_policy_version END`

const semanticArticleProjectionSQL = archiveColumnsSQL + "," + semanticPolicySQL +
	" FROM published_items p" + placedSearchDocumentJoin +
	" WHERE p.site_id=? AND p.locale=? AND p.visibility='public'" + archiveActiveTypeSQL

// PublicSearchIndexPage walks immutable IDs so a concurrent publication date
// change cannot move an item onto a second page of the same index build.
func (s *Store) PublicSearchIndexPage(ctx context.Context, site, host uuid.UUID, locale string, after uuid.UUID, limit int) ([]PublishedItem, error) {
	if site == uuid.Nil || host == uuid.Nil || limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	canonical, err := CanonicalLocale(locale)
	if err != nil || canonical != locale {
		return nil, ErrInvalid
	}
	query := semanticArticleProjectionSQL + archiveHostSQL
	args := []any{s.id(site), locale, s.id(host)}
	if after != uuid.Nil {
		query += " AND p.content_id>?"
		args = append(args, s.id(after))
	}
	query += " ORDER BY p.content_id LIMIT ?"
	defer diagnostics.SQL(ctx, "public_search_index_page", query, time.Now())
	rows, err := s.db.QueryContext(ctx, s.bind(query), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	return scanSearchIndexItems(rows, limit, false)
}

// CurrentSearchItems resolves untrusted candidate IDs in one read snapshot.
// It returns only canonical public editions on the requested host and locale.
// Callers compare the returned revision and generation to each ranked hit.
func (s *Store) CurrentSearchItems(ctx context.Context, site, host uuid.UUID, locale string, ids []uuid.UUID) ([]PublishedItem, error) {
	if site == uuid.Nil || host == uuid.Nil || len(ids) > 201 {
		return nil, ErrInvalid
	}
	canonical, err := CanonicalLocale(locale)
	if err != nil || canonical != locale {
		return nil, ErrInvalid
	}
	if len(ids) == 0 {
		return nil, nil
	}
	args := []any{s.id(site), locale, s.id(host)}
	for _, id := range ids {
		args = append(args, s.id(id))
	}
	query := semanticArticleProjectionSQL + archiveHostSQL + " AND p.content_id IN (" + strings.Repeat("?,", len(ids)-1) + "?)"
	defer diagnostics.SQL(ctx, "public_search_current_editions", query, time.Now())
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	return scanSearchIndexItems(rows, len(ids), false)
}

func scanSearchIndexItems(rows *sql.Rows, limit int, stickyFirst bool) ([]PublishedItem, error) {
	defer rows.Close()
	items := make([]PublishedItem, 0, limit)
	for rows.Next() {
		var item PublishedItem
		var extra []any
		if stickyFirst {
			extra = append(extra, &item.Sticky)
		}
		if err := scanPublishedItem(rows, &item, append(extra, &item.FieldPolicyVersion)...); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
