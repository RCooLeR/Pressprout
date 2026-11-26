package storage

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Existing news dates are attested only while their selected publication is
// current. A native first generation has no earlier public transition; a
// retained WordPress date must agree with the public projection and cannot
// supersede any earlier date retained for the same article.
const newsBackfillCandidates = `SELECT p.site_id,p.content_id,p.published_at FROM published_items p` +
	canonicalPublicationJoins + `
	JOIN content_items i ON i.content_id=p.content_id AND i.site_id=p.site_id AND i.type_id=p.type_id AND i.locale=p.locale
		AND i.publication_generation=p.publication_generation AND i.trashed=FALSE
	LEFT JOIN wordpress_revision_attribution w ON w.content_id=p.content_id AND w.revision=p.revision
	WHERE p.content_id>? AND p.visibility='public' AND p.published_at>=? AND p.published_at<=?
		AND ` + exactCorePostSQL + `
		AND NOT EXISTS (SELECT 1 FROM news_publication_dates n WHERE n.site_id=p.site_id AND n.content_id=p.content_id)
		AND ((w.source_published_at IS NULL AND p.publication_generation=1
			AND NOT EXISTS (SELECT 1 FROM wordpress_import_items m WHERE m.content_id=p.content_id))
			OR (p.published_at=w.source_published_at AND NOT EXISTS (
				SELECT 1 FROM wordpress_revision_attribution older WHERE older.content_id=p.content_id
					AND older.source_published_at<w.source_published_at)))
	ORDER BY p.content_id LIMIT ?`

func (s *Store) backfillNewsPublicationDates(ctx context.Context) error {
	const batchSize = 500
	var after uuid.UUID
	now := s.now().UTC().Truncate(time.Microsecond)
	for {
		rows, err := s.db.QueryContext(ctx, s.bind(newsBackfillCandidates), s.id(after), now.Add(-newsSitemapWindow), now, batchSize)
		if err != nil {
			return err
		}
		args := make([]any, 0, 3*batchSize)
		for rows.Next() {
			var site, content uuid.UUID
			var published time.Time
			if err := rows.Scan(&site, &content, &published); err != nil {
				rows.Close()
				return err
			}
			after = content
			args = append(args, s.id(site), s.id(content), published.UTC())
		}
		err = rows.Err()
		rows.Close()
		if err != nil || len(args) == 0 {
			return err
		}
		insert := "INSERT INTO news_publication_dates (site_id,content_id,first_public_at) VALUES " +
			strings.Repeat("(?,?,?),", len(args)/3-1) + "(?,?,?)"
		if s.engine == PostgreSQL {
			insert += " ON CONFLICT (site_id,content_id) DO NOTHING"
		} else {
			insert += " ON DUPLICATE KEY UPDATE first_public_at=first_public_at"
		}
		if _, err := s.db.ExecContext(ctx, s.bind(insert), args...); err != nil {
			return err
		}
	}
}
