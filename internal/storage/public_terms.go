package storage

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
)

// PublicTerm contains only an eligible localized term and its public members.
type PublicTerm struct {
	ID                        uuid.UUID
	Kind, Locale, Label, Slug string
	PublishedCount            int64
}

// ListPublicTerms returns direct assignments to current public revisions. The
// term-assignment index begins with site and term; one grouped query counts all
// members instead of fetching a separate page per term. The result limit bounds
// output, while the context deadline bounds work over larger libraries.
func (s *Store) ListPublicTerms(ctx context.Context, q PublicContentQuery, kind string, after uuid.UUID) ([]PublicTerm, error) {
	if !taxonomyKind(kind) || q.Namespace != "" || q.TypeKey != "" || q.After != nil || q.SoftwareRelease != "" || q.TopicID != "" {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = s.publicContentLayout(ctx, tx, q); err != nil {
		return nil, err
	}
	slot, err := s.archiveGardenSlot(ctx, tx, q.SiteID, q.HostID)
	if err != nil {
		return nil, err
	}
	query := `SELECT l.term_id,l.label,l.normalized_slug,COUNT(DISTINCT p.content_id)
      FROM taxonomy_localizations l
      JOIN taxonomy_terms t ON t.site_id=l.site_id AND t.term_id=l.term_id
      JOIN term_assignments ta ON ta.site_id=l.site_id AND ta.term_id=l.term_id
      JOIN published_items p ON p.site_id=ta.site_id AND p.content_id=ta.content_id AND p.revision=ta.revision
      JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id AND i.type_id=p.type_id
        AND i.trashed=FALSE AND i.publication_generation=p.publication_generation
      WHERE l.site_id=? AND t.garden_id=? AND l.locale=? AND t.kind=? AND l.term_id>? AND p.locale=? AND p.visibility='public'` + archiveActiveTypeSQL + archiveHostSQL + `
      GROUP BY l.term_id,l.label,l.normalized_slug ORDER BY l.term_id LIMIT ?`
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(q.SiteID), s.id(slot), q.Locale, kind, s.id(after), q.Locale, s.id(q.HostID), q.Limit)
	if err != nil {
		return nil, err
	}
	items := make([]PublicTerm, 0, q.Limit)
	for rows.Next() {
		var item PublicTerm
		item.Kind, item.Locale = kind, q.Locale
		if err = rows.Scan(&item.ID, &item.Label, &item.Slug, &item.PublishedCount); err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return items, nil
}
