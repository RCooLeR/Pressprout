package storage

import (
	"bytes"
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

const (
	MaxLanguageAlternates = 100
	MaxSitemapShards      = 50_000
	MaxSitemapRows        = 4096
)

// LanguageAlternate identifies another indexable published route in the group.
type LanguageAlternate struct {
	Locale string
	Path   string
}

// searchableType keeps out the articles of content types the site's SEO
// settings mark noindex; site_seo_noindex_types mirrors those type keys.
const searchableType = ` AND NOT EXISTS (SELECT 1 FROM site_seo_noindex_types nx
	JOIN content_types nt ON nt.site_id=nx.site_id AND nt.api_key=nx.type_key
	WHERE nx.site_id=p.site_id AND nt.type_id=p.type_id)`

const indexablePublication = `p.site_id=? AND p.host_id=? AND p.visibility='public' AND p.noindex=FALSE` + searchableType

const canonicalRouteMembership = `r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
	AND r.normalized_path=p.canonical_path AND r.kind='canonical'`

const activePublicationJoins = `
	JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
	JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision`

const canonicalPublicationJoins = `
	JOIN routes r ON ` + canonicalRouteMembership + activePublicationJoins

// PublicCanonicalTarget follows moves while the target is still indexable on this host.
func (s *Store) PublicCanonicalTarget(ctx context.Context, site, host, id uuid.UUID) (string, error) {
	return s.canonicalTarget(ctx, s.db, site, host, id)
}

func (s *Store) canonicalTarget(ctx context.Context, q rowQueryer, site, host, id uuid.UUID) (string, error) {
	const query = `SELECT p.canonical_path FROM published_items p` + canonicalPublicationJoins + ` WHERE ` + indexablePublication + ` AND p.content_id=?`
	var path string
	err := q.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(host), s.id(id)).Scan(&path)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return path, err
}

const groupPublicationLocales = `SELECT p.locale,p.canonical_path FROM content_items i
		JOIN published_items p ON p.site_id=i.site_id AND p.content_id=i.content_id` + canonicalPublicationJoins +
	` WHERE ` + indexablePublication + ` AND i.site_id=? AND i.translation_group_id=?`

func (s *Store) languageAlternates(ctx context.Context, tx *sql.Tx, siteID, hostID, groupID uuid.UUID) ([]LanguageAlternate, error) {
	const query = groupPublicationLocales + ` ORDER BY i.locale LIMIT ?`
	started := time.Now()
	defer diagnostics.SQL(ctx, "public_language_alternates", query, started)
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(siteID), s.id(hostID), s.id(siteID), s.id(groupID), MaxLanguageAlternates+1)
	if err != nil {
		return nil, err
	}
	alternates, err := scanLanguageAlternates(rows)
	if err != nil {
		return nil, err
	}
	if len(alternates) > MaxLanguageAlternates {
		// Partial lists could produce one-way links. Omit the group on every page.
		return nil, nil
	}
	return alternates, nil
}

func scanLanguageAlternates(rows *sql.Rows) ([]LanguageAlternate, error) {
	defer rows.Close()
	alternates := make([]LanguageAlternate, 0, 4)
	for rows.Next() {
		var link LanguageAlternate
		if err := rows.Scan(&link.Locale, &link.Path); err != nil {
			return nil, err
		}
		alternates = append(alternates, link)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return alternates, nil
}

// SitemapEntry is a canonical indexable publication at the selected host.
type SitemapEntry struct {
	ContentID, TypeID      uuid.UUID
	TypeNamespace, TypeKey string
	Locale, Path           string
	Revision               int64
	PublishedAt, UpdatedAt time.Time
}

// SitemapAnchors finds the start UUID of each shard with one ordered index
// scan. It returns only shard boundaries and detects the protocol's index limit.
func (s *Store) SitemapAnchors(ctx context.Context, siteID, hostID uuid.UUID, shardSize int) ([]uuid.UUID, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || shardSize < 1 || shardSize > MaxSitemapRows {
		return nil, ErrInvalid
	}
	const query = `SELECT content_id FROM (
		SELECT p.content_id, ROW_NUMBER() OVER (ORDER BY p.content_id) AS run_position
		FROM published_items p WHERE ` + indexablePublication + `
	) AS numbered WHERE MOD(run_position-1,?)=0 ORDER BY content_id LIMIT ?`
	rows, err := s.db.QueryContext(ctx, s.bind(query), s.id(siteID), s.id(hostID), shardSize, MaxSitemapShards+1)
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

// SitemapEntries loads one keyset range, inclusive start and exclusive end.
// A nil end UUID leaves the final range open. One extra row detects overflow
// after an index was fetched and new articles were published into its range.
func (s *Store) SitemapEntries(ctx context.Context, siteID, hostID, start, end uuid.UUID) ([]SitemapEntry, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || (end != uuid.Nil && bytes.Compare(start[:], end[:]) >= 0) {
		return nil, ErrInvalid
	}
	query := `SELECT p.content_id,p.type_id,t.namespace,t.api_key,p.locale,p.canonical_path,
		p.revision,p.published_at,COALESCE(p.updated_at,p.published_at) FROM published_items p` + canonicalPublicationJoins +
		` WHERE ` + indexablePublication + ` AND p.content_id>=?`
	args := []any{s.id(siteID), s.id(hostID), s.id(start)}
	if end != uuid.Nil {
		query += " AND p.content_id<?"
		args = append(args, s.id(end))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY p.content_id LIMIT ?"), append(args, MaxSitemapRows+1)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []SitemapEntry
	for rows.Next() {
		var entry SitemapEntry
		if err := rows.Scan(&entry.ContentID, &entry.TypeID, &entry.TypeNamespace, &entry.TypeKey,
			&entry.Locale, &entry.Path, &entry.Revision, &entry.PublishedAt, &entry.UpdatedAt); err != nil {
			return nil, err
		}
		entry.PublishedAt = entry.PublishedAt.UTC()
		entry.UpdatedAt = entry.UpdatedAt.UTC()
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}
