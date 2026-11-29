package storage

import (
	"bytes"
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

const (
	newsSitemapShardSize = 500
	// MaxNewsSitemapRows is the News article limit for one sitemap.
	MaxNewsSitemapRows = 1000
	newsSitemapWindow  = 48 * time.Hour
	exactCorePostSQL   = "t.namespace='core' AND OCTET_LENGTH(t.namespace)=4 AND t.api_key='post' AND OCTET_LENGTH(t.api_key)=4"
)

// NewsSitemapEntry is a currently indexable Post with an attested first public date.
type NewsSitemapEntry struct {
	Path, Title, Locale string
	PublishedAt         time.Time
}

const newsPublications = ` FROM news_publication_dates n
	JOIN published_items p ON p.content_id=n.content_id AND p.site_id=n.site_id
	JOIN content_items i ON i.content_id=p.content_id AND i.site_id=p.site_id AND i.type_id=p.type_id AND i.locale=p.locale
		AND i.publication_generation=p.publication_generation AND i.trashed=FALSE` + canonicalPublicationJoins + `
	WHERE n.site_id=? AND p.host_id=? AND n.first_public_at>=? AND n.first_public_at<=?
		AND p.visibility='public' AND p.noindex=FALSE` + searchableType + ` AND ` + exactCorePostSQL

func (s *Store) newsSitemapArgs(site, host uuid.UUID) []any {
	now := s.now().UTC().Truncate(time.Microsecond)
	return []any{s.id(site), s.id(host), now.Add(-newsSitemapWindow), now}
}

// NewsSitemapAnchors returns one start UUID per 500 eligible Posts and one
// extra boundary if the sitemap-index limit would be exceeded.
func (s *Store) NewsSitemapAnchors(ctx context.Context, siteID, hostID uuid.UUID) ([]uuid.UUID, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil {
		return nil, ErrInvalid
	}
	const query = `SELECT content_id FROM (
		SELECT content_id,ROW_NUMBER() OVER (ORDER BY content_id) AS run_position FROM (
			SELECT n.content_id` + newsPublications + ` ORDER BY n.content_id LIMIT ?
		) AS eligible
	) AS numbered WHERE MOD(run_position-1,?)=0 ORDER BY content_id LIMIT ?`
	args := s.newsSitemapArgs(siteID, hostID)
	rows, err := s.db.QueryContext(ctx, s.bind(query), append(args,
		MaxSitemapShards*newsSitemapShardSize+1, newsSitemapShardSize, MaxSitemapShards+1)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var anchors []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		anchors = append(anchors, id)
	}
	return anchors, rows.Err()
}

// NewsSitemapEntries loads one range in ascending UUID order. The lower
// boundary is inclusive, the upper boundary is exclusive, and a nil upper
// boundary leaves the range open. An extra row signals an overflowing range.
func (s *Store) NewsSitemapEntries(ctx context.Context, siteID, hostID, start, end uuid.UUID) ([]NewsSitemapEntry, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || end != uuid.Nil && bytes.Compare(start[:], end[:]) >= 0 {
		return nil, ErrInvalid
	}
	query := `SELECT p.canonical_path,p.title,p.locale,n.first_public_at` + newsPublications + ` AND n.content_id>=?`
	args := append(s.newsSitemapArgs(siteID, hostID), s.id(start))
	if end != uuid.Nil {
		query += " AND n.content_id<?"
		args = append(args, s.id(end))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY n.content_id LIMIT ?"), append(args, MaxNewsSitemapRows+1)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []NewsSitemapEntry
	for rows.Next() {
		var entry NewsSitemapEntry
		if err := rows.Scan(&entry.Path, &entry.Title, &entry.Locale, &entry.PublishedAt); err != nil {
			return nil, err
		}
		entry.PublishedAt = entry.PublishedAt.UTC()
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func (t transition) isCorePost() bool {
	return t.typeNamespace == "core" && t.typeKey == "post"
}

func (s *Store) recordNewsPublication(ctx context.Context, tx *sql.Tx, t transition, visibility string, native bool, source sql.NullTime, when time.Time) error {
	if visibility != "public" {
		return s.retainNewsDate(ctx, tx, t, sql.NullTime{}, t.generation == 1)
	}
	if source.Valid {
		if t.generation > 1 {
			// Before the ledger, a later import could select a corrected WXR
			// date. Never renew a known older original date on that basis.
			var earlier sql.NullTime
			err := tx.QueryRowContext(ctx, s.bind(`SELECT MIN(w.source_published_at) FROM wordpress_revision_attribution w
				WHERE w.content_id=? AND w.source_published_at<?
				AND NOT EXISTS (SELECT 1 FROM news_publication_dates n WHERE n.site_id=? AND n.content_id=w.content_id
					AND n.first_public_at IS NOT NULL)`), s.id(t.ContentID), source.Time.UTC(), s.id(t.SiteID)).Scan(&earlier)
			if err != nil {
				return err
			}
			if earlier.Valid {
				source = earlier
			}
		}
		return s.retainNewsDate(ctx, tx, t, source, true)
	}
	if !native {
		// The import operation time does not attest that a WordPress
		// article without a source date was first published here.
		return nil
	}
	return s.retainNewsDate(ctx, tx, t, sql.NullTime{Time: when, Valid: true}, t.generation == 1)
}

// A null date records that this edition's observable history started with a
// private publication or a trash transition, while it was never public.
func (s *Store) retainNewsDate(ctx context.Context, tx *sql.Tx, t transition, date sql.NullTime, canStart bool) error {
	if !canStart {
		if !date.Valid {
			return nil
		}
		_, err := tx.ExecContext(ctx, s.bind(`UPDATE news_publication_dates SET first_public_at=?
			WHERE site_id=? AND content_id=? AND first_public_at IS NULL`), date, s.id(t.SiteID), s.id(t.ContentID))
		return err
	}
	query := "INSERT INTO news_publication_dates (site_id,content_id,first_public_at) VALUES (?,?,?)"
	if s.engine == PostgreSQL {
		query += " ON CONFLICT (site_id,content_id) DO UPDATE SET first_public_at=COALESCE(news_publication_dates.first_public_at,excluded.first_public_at)"
	} else {
		// Referencing the incoming value as an argument works on both MySQL
		// and MariaDB, without relying on either engine's upsert alias syntax.
		query += " ON DUPLICATE KEY UPDATE first_public_at=COALESCE(first_public_at,?)"
	}
	args := []any{s.id(t.SiteID), s.id(t.ContentID), date}
	if s.engine != PostgreSQL {
		args = append(args, date)
	}
	_, err := tx.ExecContext(ctx, s.bind(query), args...)
	return err
}
