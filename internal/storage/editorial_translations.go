package storage

import (
	"context"

	"github.com/google/uuid"
)

// EditorialTranslations lists sibling drafts visible to the caller. The
// source and target joins both carry site scope, and grants are applied
// before the cursor and limit so hidden locales never affect pagination.
func (s *Store) EditorialTranslations(ctx context.Context, scope EditorialScope, source, after uuid.UUID, limit int) ([]EditorialItem, error) {
	if scope.SiteID == uuid.Nil || source == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	reach := scope.effectiveReach()
	if reach.Empty() || scope.ContentID != uuid.Nil {
		// A key restricted to one article covers exactly one identity. Every sibling
		// is a different identity, including the other locales of this item.
		return []EditorialItem{}, nil
	}
	query := `SELECT i.content_id,i.type_id,i.garden_id,i.owner_id,i.locale,i.concurrency_version,i.draft_revision,i.publication_generation,i.trashed,
		p.revision,p.visibility,p.canonical_path,rr.normalized_path,
		CASE WHEN rr.normalized_path IS NOT NULL AND EXISTS (
			SELECT 1 FROM routes r WHERE r.site_id=rr.site_id AND r.host_id=rr.host_id AND r.normalized_path=rr.normalized_path
		) THEN 1 ELSE 0 END,
		t.api_key,a.title
		FROM content_items src
		JOIN content_items i ON i.site_id=src.site_id AND i.translation_group_id=src.translation_group_id
		JOIN content_types t ON t.type_id=i.type_id AND t.site_id=i.site_id AND t.provisioning_state='active'
		JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision
		LEFT JOIN published_items p ON p.site_id=i.site_id AND p.content_id=i.content_id
		LEFT JOIN retained_article_routes rr ON p.content_id IS NULL AND rr.content_id=i.content_id AND rr.site_id=i.site_id AND rr.kind='canonical'
		WHERE src.site_id=? AND src.content_id=? AND src.trashed=FALSE AND i.trashed=FALSE AND i.content_id<>src.content_id`
	args := []any{s.id(scope.SiteID), s.id(source)}
	if srcClause, srcArgs := s.reachWhere(reach, "src"); srcClause != "" {
		iClause, iArgs := s.reachWhere(reach, "i")
		query += " AND " + srcClause + " AND " + iClause
		args = append(args, srcArgs...)
		args = append(args, iArgs...)
	}
	if after != uuid.Nil {
		query += " AND i.content_id>?"
		args = append(args, s.id(after))
	}
	return s.readEditorialItems(ctx, scope.SiteID, query+" ORDER BY i.content_id LIMIT ?", append(args, limit), limit)
}

// TrashedTranslationLocales returns only tags reserved by recoverable siblings.
// A single-item or single-locale grant cannot cover any sibling of the source.
func (s *Store) TrashedTranslationLocales(ctx context.Context, scope EditorialScope, source uuid.UUID) ([]string, error) {
	if !scope.effectiveReach().all || scope.ContentID != uuid.Nil {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT i.locale FROM content_items src
 JOIN content_items i ON i.site_id=src.site_id AND i.translation_group_id=src.translation_group_id
 JOIN content_types t ON t.type_id=i.type_id AND t.site_id=i.site_id AND t.provisioning_state='active'
 WHERE src.site_id=? AND src.content_id=? AND src.trashed=FALSE AND i.trashed=TRUE ORDER BY i.locale`), s.id(scope.SiteID), s.id(source))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tags []string
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return nil, err
		}
		tags = append(tags, tag)
	}
	return tags, rows.Err()
}
