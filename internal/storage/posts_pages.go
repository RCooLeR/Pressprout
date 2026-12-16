package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

const exactCorePageSQL = "t.namespace='core' AND OCTET_LENGTH(t.namespace)=4 AND t.api_key='page' AND OCTET_LENGTH(t.api_key)=4"

// PostsPage is a live Page identity and a page of current public Post summaries.
// Items can contain one extra row for keyset pagination.
type PostsPage struct {
	SiteProfile
	Page         PublishedItem
	SEO          content.SEO
	SEOSettings  content.SiteSEO
	NoIndex      bool
	PostsPerPage int
	Items        []PublishedItem
}

// ArchivePresentation reads the host's archive page size and exact locale's branding in one query.
func (s *Store) ArchivePresentation(ctx context.Context, site, host uuid.UUID, locale string) (int, SiteProfile, error) {
	if canonical, err := CanonicalLocale(locale); site == uuid.Nil || host == uuid.Nil || err != nil || canonical != locale {
		return 0, SiteProfile{}, ErrInvalid
	}
	const query = `SELECT r.posts_per_page,COALESCE(sp.site_title,''),COALESCE(sp.tagline,'')
		FROM reading_settings r LEFT JOIN reading_site_profiles sp ON sp.site_id=r.site_id AND sp.host_id=r.host_id AND sp.locale=?
		WHERE r.site_id=? AND r.host_id=?`
	defer diagnostics.SQL(ctx, "public_archive_page_size", query, time.Now())
	var n int
	var profile SiteProfile
	err := s.db.QueryRowContext(ctx, s.bind(query), locale, s.id(site), s.id(host)).Scan(&n, &profile.SiteTitle, &profile.Tagline)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultPostsPerPage, SiteProfile{}, nil
	}
	if err != nil {
		return 0, SiteProfile{}, err
	}
	if n < 1 || n > maxPostsPerPage {
		return 0, SiteProfile{}, errors.New("stored archive page size is invalid")
	}
	return n, profile, nil
}

// ArchivePageSize reads only the page size for this site and publication host.
func (s *Store) ArchivePageSize(ctx context.Context, site, host uuid.UUID) (int, error) {
	if site == uuid.Nil || host == uuid.Nil {
		return 0, ErrInvalid
	}
	const query = "SELECT posts_per_page FROM reading_settings WHERE site_id=? AND host_id=?"
	started := time.Now()
	var n int
	err := s.db.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(host)).Scan(&n)
	diagnostics.SQL(ctx, "public_archive_page_size", query, started)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultPostsPerPage, nil
	}
	if err != nil {
		return 0, err
	}
	if n < 1 || n > maxPostsPerPage {
		return 0, errors.New("stored archive page size is invalid")
	}
	return n, nil
}

// ReadPostsPage resolves the current canonical page and its live article
// list in one snapshot. A selected page can serve an empty archive.
func (s *Store) ReadPostsPage(ctx context.Context, site, host uuid.UUID, escapedPath string, after *ArchiveCursor) (PostsPage, error) {
	if site == uuid.Nil || host == uuid.Nil || after != nil && !after.Valid() {
		return PostsPage{}, ErrInvalid
	}
	path, err := normalizePath(escapedPath)
	if err != nil {
		return PostsPage{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PostsPage{}, err
	}
	defer tx.Rollback()
	projection, metadataJoin := s.editorialSEOProjection()
	selection := `SELECT p.content_id,p.type_id,p.site_id,p.host_id,p.locale,p.title,p.canonical_path,
		p.revision,p.publication_generation,p.published_at,COALESCE(p.updated_at,p.published_at),p.noindex,rs.posts_per_page,
		COALESCE(sp.site_title,''),COALESCE(sp.tagline,''),seo.definition,` + projection + `
		FROM routes r JOIN published_items p ON p.site_id=r.site_id AND p.host_id=r.host_id
			AND p.content_id=r.content_id AND p.canonical_path=r.normalized_path
		JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id
			AND i.publication_generation=p.publication_generation AND i.trashed=FALSE
		JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
		JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision
		JOIN reading_posts_pages pp ON pp.site_id=p.site_id AND pp.host_id=p.host_id
			AND pp.locale=p.locale AND pp.content_id=p.content_id
		JOIN reading_settings rs ON rs.site_id=pp.site_id AND rs.host_id=pp.host_id
		LEFT JOIN site_seo_settings seo ON seo.site_id=p.site_id
		LEFT JOIN reading_site_profiles sp ON sp.site_id=p.site_id AND sp.host_id=p.host_id AND sp.locale=p.locale` + metadataJoin + `
		WHERE r.site_id=? AND r.host_id=? AND r.normalized_path=? AND r.kind='canonical' AND p.visibility='public' AND ` + exactCorePageSQL
	var result PostsPage
	var format, version, metadata, legacyBody, defaults []byte
	p := &result.Page
	started := time.Now()
	err = tx.QueryRowContext(ctx, s.bind(selection), s.id(site), s.id(host), path).
		Scan(&p.ContentID, &p.TypeID, &p.SiteID, &p.HostID, &p.Locale, &p.Title, &p.Path, &p.Revision,
			&p.Generation, &p.PublishedAt, &p.UpdatedAt, &result.NoIndex, &result.PostsPerPage, &result.SiteTitle, &result.Tagline, &defaults,
			&format, &version, &metadata, &legacyBody)
	diagnostics.SQL(ctx, "public_posts_page_selection", selection, started)
	if errors.Is(err, sql.ErrNoRows) {
		return PostsPage{}, ErrNotFound
	}
	if err != nil {
		return PostsPage{}, err
	}
	if p.Path != path || result.PostsPerPage < 1 || result.PostsPerPage > maxPostsPerPage {
		return PostsPage{}, ErrNotFound
	}
	result.SEOSettings, err = decodeSiteSEO(defaults)
	if err != nil {
		return PostsPage{}, err
	}
	if len(legacyBody) != 0 {
		result.SEO = content.ReadSEO(legacyBody)
	} else if overrides, valid := content.EditorialSEOMetadata(format, version, metadata); valid {
		result.SEO = overrides
	}
	p.PublishedAt, p.UpdatedAt = p.PublishedAt.UTC(), p.UpdatedAt.UTC()
	result.Items = []PublishedItem{}
	q := ArchiveQuery{SiteID: site, HostID: host, Locale: p.Locale, Limit: result.PostsPerPage + 1, After: after, StickyFirst: true}
	const postType = `SELECT type_id,namespace,api_key FROM content_types
		WHERE site_id=? AND namespace='core' AND api_key='post' AND provisioning_state='active'`
	var namespace, key string
	started = time.Now()
	err = tx.QueryRowContext(ctx, s.bind(postType), s.id(site)).Scan(&q.TypeID, &namespace, &key)
	diagnostics.SQL(ctx, "public_posts_page_type", postType, started)
	if err == nil && namespace == "core" && key == "post" {
		result.Items, err = s.listPublished(ctx, q, uuid.Nil, tx, nil)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return PostsPage{}, err
	}
	// Reuse the public card's rendition selection on the exact Post rows
	// returned in this snapshot. The Posts Page only needs the covers.
	if err := s.loadArchiveCards(ctx, tx, q, result.Items, 0, nil); err != nil {
		return PostsPage{}, err
	}
	if err := tx.Commit(); err != nil {
		return PostsPage{}, err
	}
	return result, nil
}

func (entry HomepageLocale) postsTarget() uuid.UUID {
	if entry.PostsPageID == nil {
		return uuid.Nil
	}
	return *entry.PostsPageID
}

func (settings ReadingSettings) assignments() map[string]uuid.UUID {
	result := make(map[string]uuid.UUID)
	for _, entry := range settings.Locales {
		if id := entry.postsTarget(); id != uuid.Nil {
			result[entry.Locale] = id
		}
	}
	return result
}

func (settings *ReadingSettings) attachPostsPage(locale string, id uuid.UUID) error {
	for n := range settings.Locales {
		entry := &settings.Locales[n]
		if entry.Locale == locale && id != uuid.Nil && id != entry.target() && entry.PostsPageID == nil {
			entry.PostsPageID = &id
			return nil
		}
	}
	return errors.New("stored posts page assignment is invalid")
}

func (s *Store) readPostsPageAssignments(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, settings *ReadingSettings) error {
	if settings.Version == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, s.bind("SELECT locale,content_id FROM reading_posts_pages WHERE site_id=? AND host_id=?"),
		s.id(site), s.id(host))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var locale string
		var id uuid.UUID
		if err := rows.Scan(&locale, &id); err != nil {
			return err
		}
		if err := settings.attachPostsPage(locale, id); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) validatePostsPageSelections(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, current, input ReadingSettings) error {
	prior := current.assignments()
	var selected []HomepageLocale
	for _, entry := range input.Locales {
		if id := entry.postsTarget(); id != uuid.Nil && id != prior[entry.Locale] {
			selected = append(selected, HomepageLocale{Locale: entry.Locale, ContentID: entry.PostsPageID})
		}
	}
	paths, err := s.homepagePaths(ctx, tx, site, host, selected, true)
	if err != nil {
		return err
	}
	for _, entry := range selected {
		if paths[entry.Locale] == "" {
			return fmt.Errorf("%w: each new posts page must be a current public Page on this host and locale", ErrInvalid)
		}
	}
	return nil
}

func (s *Store) writePostsPageAssignments(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, current, input ReadingSettings) error {
	desired := input.assignments()
	if maps.Equal(current.assignments(), desired) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM reading_posts_pages WHERE site_id=? AND host_id=?"), s.id(site), s.id(host)); err != nil {
		return err
	}
	if len(desired) == 0 {
		return nil
	}
	args := make([]any, 0, 4*len(desired))
	for _, entry := range input.Locales {
		if id, ok := desired[entry.Locale]; ok {
			args = append(args, s.id(site), s.id(host), entry.Locale, s.id(id))
		}
	}
	query := "INSERT INTO reading_posts_pages (site_id,host_id,locale,content_id) VALUES " + strings.Repeat("(?,?,?,?),", len(desired)-1) + "(?,?,?,?)"
	_, err := tx.ExecContext(ctx, s.bind(query), args...)
	return err
}
