package storage

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// articleTermsScope versions the term labels and slugs article pages show, per language.
const articleTermsScope = "terms"

// articleTerms reads a revision's categories and tags in its language, each sorted by label. A
// term without a localization in that language is left out.
func (s *Store) articleTerms(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, site, contentID uuid.UUID, revision int64, locale string) (categories, tags []content.TermLink, err error) {
	started := time.Now()
	query := `SELECT l.kind,l.label,l.normalized_slug FROM term_assignments a
		JOIN taxonomy_localizations l ON l.site_id=a.site_id AND l.term_id=a.term_id AND l.locale=?
		WHERE a.content_id=? AND a.revision=? AND a.site_id=?`
	rows, err := q.QueryContext(ctx, s.bind(query), locale, s.id(contentID), revision, s.id(site))
	diagnostics.SQL(ctx, "public_article_terms", query, started)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var link content.TermLink
		if err := rows.Scan(&kind, &link.Label, &link.Slug); err != nil {
			return nil, nil, err
		}
		link.URL = content.TaxonomyArchivePath(locale, kind, link.Slug)
		switch kind {
		case "category":
			categories = append(categories, link)
		case "tag":
			tags = append(tags, link)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	byLabel := func(a, b content.TermLink) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)), strings.Compare(a.Label, b.Label), strings.Compare(a.Slug, b.Slug))
	}
	slices.SortFunc(categories, byLabel)
	slices.SortFunc(tags, byLabel)
	return categories, tags, nil
}

// ArticleTerms reads the categories and tags of one revision in a language, for a private preview.
func (s *Store) ArticleTerms(ctx context.Context, site, contentID uuid.UUID, revision int64, locale string) (categories, tags []content.TermLink, err error) {
	if site == uuid.Nil || contentID == uuid.Nil || revision < 1 {
		return nil, nil, ErrInvalid
	}
	return s.articleTerms(ctx, s.db, site, contentID, revision, locale)
}
