package storage

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// WordPress export statuses: published articles (at their published revision), drafts that
// were never published (at their latest revision), or both.
const (
	WordPressExportAll       = "all"
	WordPressExportPublished = "publish"
	WordPressExportDrafts    = "draft"
)

const wordpressExportPage = 100

// WordPressExportQuery selects the articles of a site for a WXR export.
type WordPressExportQuery struct {
	SiteID uuid.UUID
	// TypeID limits the export to a single content type when nonzero.
	TypeID uuid.UUID
	// TypeKeys optionally narrows the export by key across namespaces.
	TypeKeys []string
	// Status is one of the WordPressExport statuses; empty means all.
	Status string
}

// WordPressExportTerm is a category or tag of an exported revision, in the article's locale.
type WordPressExportTerm struct {
	Kind, Label, Slug string
}

// WordPressExportImage is an approved public rendition of a published revision.
type WordPressExportImage struct {
	VersionID     uuid.UUID
	Width, Height int
	MediaType     string
}

// WordPressExportItem is one article as a WXR item needs it.
type WordPressExportItem struct {
	ContentID, TypeID, TranslationGroupID uuid.UUID
	Namespace, TypeKey, Locale            string
	Author                                string
	Revision                              int64
	Title, Slug                           string
	Body                                  []byte
	CreatedAt                             time.Time
	// Published fields are set for an article with a publication.
	Published               bool
	Path, Visibility        string
	PublishedAt, ModifiedAt time.Time
	Sticky                  bool
	FeaturedImage           *WordPressExportImage
	InlineImages            map[uuid.UUID]WordPressExportImage
	HasPagePosition         bool
	Terms                   []WordPressExportTerm
}

// ValidWordPressExportStatus reports whether status names an export selection.
func ValidWordPressExportStatus(status string) bool {
	return status == "" || status == WordPressExportAll || status == WordPressExportPublished || status == WordPressExportDrafts
}

// WordPressExportAuthors lists the usernames that own exported articles, in name order.
func (s *Store) WordPressExportAuthors(ctx context.Context, q WordPressExportQuery) ([]string, error) {
	where, args, err := s.wordpressExportWhere(q)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT DISTINCT u.username`+wordpressExportFrom+where+` AND u.username IS NOT NULL ORDER BY u.username`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	authors := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		authors = append(authors, name)
	}
	return authors, rows.Err()
}

const wordpressExportFrom = ` FROM content_items i
	JOIN content_types t ON t.type_id=i.type_id AND t.site_id=i.site_id AND t.provisioning_state='active'
	LEFT JOIN published_items p ON p.site_id=i.site_id AND p.content_id=i.content_id
	JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=COALESCE(p.revision,i.draft_revision)
	LEFT JOIN site_users u ON u.site_id=i.site_id AND u.user_id=i.owner_id
	LEFT JOIN public_featured_media cover ON p.content_id IS NOT NULL AND p.visibility='public' AND cover.site_id=i.site_id AND cover.version_id=a.featured_image_version_id`

func (s *Store) wordpressExportWhere(q WordPressExportQuery) (string, []any, error) {
	if q.SiteID == uuid.Nil || !ValidWordPressExportStatus(q.Status) || len(q.TypeKeys) > 100 {
		return "", nil, ErrInvalid
	}
	where := ` WHERE i.site_id=? AND i.trashed=FALSE AND i.draft_revision>0 AND i.type_id<>?`
	args := []any{s.id(q.SiteID), s.id(SectionTypeID(q.SiteID))}
	if q.TypeID != uuid.Nil {
		where += ` AND i.type_id=?`
		args = append(args, s.id(q.TypeID))
	}
	if len(q.TypeKeys) > 0 {
		for _, key := range q.TypeKeys {
			if key == "" || len(key) > 64 || !portableText(key) {
				return "", nil, ErrInvalid
			}
			args = append(args, key)
		}
		where += ` AND t.api_key IN (?` + strings.Repeat(",?", len(q.TypeKeys)-1) + `)`
	}
	switch q.Status {
	case WordPressExportPublished:
		where += ` AND p.content_id IS NOT NULL`
	case WordPressExportDrafts:
		where += ` AND p.content_id IS NULL`
	}
	return where, args, nil
}

// WordPressExport visits the selected articles in content ID order, a page at a time, so an
// export of any size streams. Each page reads its terms and approved images in one snapshot.
func (s *Store) WordPressExport(ctx context.Context, q WordPressExportQuery, visit func(WordPressExportItem) error) error {
	where, args, err := s.wordpressExportWhere(q)
	if err != nil {
		return err
	}
	after := uuid.Nil
	for {
		page, err := s.wordpressExportPage(ctx, where, args, q.SiteID, after)
		if err != nil {
			return err
		}
		for _, item := range page {
			if err := visit(item); err != nil {
				return err
			}
		}
		if len(page) < wordpressExportPage {
			return nil
		}
		after = page[len(page)-1].ContentID
	}
}

func (s *Store) wordpressExportPage(ctx context.Context, where string, args []any, site, after uuid.UUID) ([]WordPressExportItem, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	query := `SELECT i.content_id,i.type_id,i.translation_group_id,t.namespace,t.api_key,i.locale,COALESCE(u.username,''),
		a.revision,a.title,a.slug,a.body,a.created_at,
        EXISTS (SELECT 1 FROM page_tree tree WHERE tree.site_id=i.site_id AND tree.translation_group_id=i.translation_group_id AND (tree.parent_group_id IS NOT NULL OR tree.ordinal<>0)),
		p.content_id IS NOT NULL,COALESCE(p.canonical_path,''),COALESCE(p.visibility,''),COALESCE(p.published_at,a.created_at),
		COALESCE(p.updated_at,p.published_at,a.created_at),COALESCE(p.sticky,FALSE),cover.version_id,COALESCE(cover.width,0),COALESCE(cover.height,0),COALESCE(cover.media_type,'')` +
		wordpressExportFrom + where + ` AND i.content_id>? ORDER BY i.content_id LIMIT ?`
	rows, err := tx.QueryContext(ctx, s.bind(query), append(slices.Clone(args), s.id(after), wordpressExportPage)...)
	if err != nil {
		return nil, err
	}
	var items []WordPressExportItem
	for rows.Next() {
		var item WordPressExportItem
		var cover uuid.NullUUID
		var width, height int
		var mediaType string
		if err := rows.Scan(&item.ContentID, &item.TypeID, &item.TranslationGroupID, &item.Namespace, &item.TypeKey, &item.Locale, &item.Author,
			&item.Revision, &item.Title, &item.Slug, &item.Body, &item.CreatedAt, &item.HasPagePosition,
			&item.Published, &item.Path, &item.Visibility, &item.PublishedAt, &item.ModifiedAt, &item.Sticky, &cover, &width, &height, &mediaType); err != nil {
			rows.Close()
			return nil, err
		}
		if cover.Valid {
			item.FeaturedImage = &WordPressExportImage{VersionID: cover.UUID, Width: width, Height: height, MediaType: mediaType}
		}
		items = append(items, item)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return items, nil
	}
	if err := s.wordpressExportTerms(ctx, tx, site, items); err != nil {
		return nil, err
	}
	for i := range items {
		if !items[i].Published || items[i].Visibility != "public" {
			continue
		}
		renditions, err := s.loadInlineRenditions(ctx, tx, site, items[i].ContentID, items[i].Revision)
		if err != nil {
			return nil, err
		}
		items[i].InlineImages = make(map[uuid.UUID]WordPressExportImage, len(renditions))
		for version, rendition := range renditions {
			items[i].InlineImages[version] = WordPressExportImage{VersionID: version, Width: rendition.Width, Height: rendition.Height, MediaType: rendition.MediaType}
		}
	}
	return items, tx.Commit()
}

func (s *Store) wordpressExportTerms(ctx context.Context, tx *sql.Tx, site uuid.UUID, items []WordPressExportItem) error {
	args := []any{s.id(site)}
	index := make(map[uuid.UUID]int, len(items))
	for i, item := range items {
		args = append(args, s.id(item.ContentID))
		index[item.ContentID] = i
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT ta.content_id,ta.revision,l.locale,l.kind,l.label,l.normalized_slug FROM term_assignments ta
		JOIN taxonomy_localizations l ON l.site_id=ta.site_id AND l.term_id=ta.term_id
		WHERE ta.site_id=? AND ta.content_id IN (?`+strings.Repeat(",?", len(items)-1)+`) ORDER BY l.kind,l.normalized_slug`), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var revision int64
		var locale string
		var term WordPressExportTerm
		if err := rows.Scan(&id, &revision, &locale, &term.Kind, &term.Label, &term.Slug); err != nil {
			return err
		}
		if i, ok := index[id]; ok && items[i].Revision == revision && items[i].Locale == locale {
			items[i].Terms = append(items[i].Terms, term)
		}
	}
	return rows.Err()
}
