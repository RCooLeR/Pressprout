package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"pressprout/internal/content"
)

// SEOOverviewLimit bounds the drafts one overview reads. A larger scope
// reports Complete=false with the counts of the first drafts by content ID.
const SEOOverviewLimit = 5000

// SEOOverview counts the SEO state of the current drafts in one editorial
// scope: the same drafts the SEO drafts list shows, read once.
type SEOOverview struct {
	Drafts int `json:"drafts"`
	// Drafts whose SEO metadata the desk cannot edit (legacy bodies).
	Uneditable int `json:"uneditable"`
	// Drafts without their own search title or description override.
	MissingTitle       int `json:"missing_title"`
	MissingDescription int `json:"missing_description"`
	// Drafts without private focus phrases.
	MissingFocus int `json:"missing_focus"`
	NoIndex      int `json:"noindex"`
	// Drafts never published, and published ones whose draft moved ahead.
	NeverPublished int  `json:"never_published"`
	PendingChanges int  `json:"pending_changes"`
	Complete       bool `json:"complete"`
	// Open quality findings by rule in the actor's grant scope; absent when
	// the actor has no site grant for quality findings (null in JSON).
	Quality map[string]int `json:"quality"`
}

// SEOOverview applies the editorial scope before the limit, like the SEO
// drafts list, and reads only the bounded SEO projection of each draft.
func (s *Store) SEOOverview(ctx context.Context, scope EditorialScope, actor uuid.UUID) (SEOOverview, error) {
	if scope.SiteID == uuid.Nil || actor == uuid.Nil || (scope.TypeKey != "" && ValidateEditorialTypeKey(scope.TypeKey) != nil) {
		return SEOOverview{}, ErrInvalid
	}
	page := `SELECT i.content_id FROM content_items i
		WHERE i.site_id=? AND i.trashed=FALSE AND i.type_id<>?
		AND (SELECT 1 FROM content_types t WHERE t.site_id=i.site_id AND t.type_id=i.type_id AND t.provisioning_state='active'`
	args := []any{s.id(scope.SiteID), s.id(SectionTypeID(scope.SiteID))}
	if scope.TypeKey != "" {
		page += " AND t.api_key=?"
		args = append(args, scope.TypeKey)
	}
	page += `) IS NOT NULL
		AND (SELECT 1 FROM article_revisions a WHERE a.content_id=i.content_id AND a.revision=i.draft_revision) IS NOT NULL`
	if scope.TypeID != uuid.Nil {
		page += " AND i.type_id=?"
		args = append(args, s.id(scope.TypeID))
	}
	if scope.Locale != "" {
		page += " AND i.locale=?"
		args = append(args, scope.Locale)
	}
	if scope.ContentID != uuid.Nil {
		page += " AND i.content_id=?"
		args = append(args, s.id(scope.ContentID))
	}
	focus := "COALESCE(JSON_LENGTH(f.phrases),0)"
	if s.engine == PostgreSQL {
		focus = "COALESCE(jsonb_array_length(f.phrases),0)"
	}
	projection, metadataJoin := s.editorialSEOProjection()
	query := `SELECT i.draft_revision,p.revision,` + focus + `,` + projection +
		` FROM (` + page + ` ORDER BY i.content_id LIMIT ?) found
		JOIN content_items i ON i.content_id=found.content_id
		JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision
		LEFT JOIN published_items p ON p.site_id=i.site_id AND p.content_id=i.content_id
		LEFT JOIN article_seo_focus f ON f.site_id=i.site_id AND f.content_id=i.content_id` +
		metadataJoin
	rows, err := s.db.QueryContext(ctx, s.bind(query), append(args, SEOOverviewLimit+1)...)
	if err != nil {
		return SEOOverview{}, err
	}
	defer rows.Close()
	result := SEOOverview{Complete: true}
	for rows.Next() {
		if result.Drafts == SEOOverviewLimit {
			result.Complete = false
			break
		}
		var draft int64
		var published sql.NullInt64
		var phrases int64
		var format, version, seo, legacyBody []byte
		if err := rows.Scan(&draft, &published, &phrases, &format, &version, &seo, &legacyBody); err != nil {
			return SEOOverview{}, err
		}
		var metadata content.SEO
		var editable bool
		if len(legacyBody) != 0 {
			metadata, editable = content.ReadEditorialSEO(legacyBody)
		} else {
			metadata, editable = content.EditorialSEOMetadata(format, version, seo)
		}
		result.Drafts++
		if !editable {
			result.Uneditable++
		}
		if metadata.Title == "" {
			result.MissingTitle++
		}
		if metadata.Description == "" {
			result.MissingDescription++
		}
		if metadata.NoIndex {
			result.NoIndex++
		}
		if phrases == 0 {
			result.MissingFocus++
		}
		switch {
		case !published.Valid:
			result.NeverPublished++
		case published.Int64 != draft:
			result.PendingChanges++
		}
	}
	if err := rows.Err(); err != nil {
		return SEOOverview{}, err
	}
	rows.Close()
	result.Quality, err = s.seoQualityCounts(ctx, scope, actor)
	if errors.Is(err, ErrQualityForbidden) {
		return result, nil
	}
	return result, err
}

// seoQualityCounts counts open findings with the same grant scope as the
// quality queue (ContentQualityFindings).
func (s *Store) seoQualityCounts(ctx context.Context, scope EditorialScope, actor uuid.UUID) (map[string]int, error) {
	counts := map[string]int{}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.qualityGrant(ctx, tx, scope.SiteID, actor)
		if err != nil {
			return err
		}
		if !grant.Allows("content.read_draft", grant.Locale, grant.ObjectID) {
			return ErrQualityForbidden
		}
		query := "SELECT f.rule,COUNT(*)" + qualityFindingJoins + " WHERE f.site_id=? AND c.trashed=FALSE AND f.state='open'"
		args := []any{s.id(scope.SiteID)}
		if grant.ObjectID != uuid.Nil {
			query += " AND f.content_id=?"
			args = append(args, s.id(grant.ObjectID))
		}
		if grant.Locale != "" {
			query += " AND c.locale=?"
			args = append(args, grant.Locale)
		}
		if scope.ContentID != uuid.Nil {
			query += " AND f.content_id=?"
			args = append(args, s.id(scope.ContentID))
		}
		if scope.Locale != "" {
			query += " AND c.locale=?"
			args = append(args, scope.Locale)
		}
		if scope.TypeID != uuid.Nil {
			query += " AND c.type_id=?"
			args = append(args, s.id(scope.TypeID))
		}
		if scope.TypeKey != "" {
			query += " AND EXISTS (SELECT 1 FROM content_types st WHERE st.site_id=c.site_id AND st.type_id=c.type_id AND st.api_key=?)"
			args = append(args, scope.TypeKey)
		}
		rows, err := tx.QueryContext(ctx, s.bind(query+" GROUP BY f.rule"), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var rule string
			var count int
			if err := rows.Scan(&rule, &count); err != nil {
				return err
			}
			counts[rule] = count
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return counts, nil
}
