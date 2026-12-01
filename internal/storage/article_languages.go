package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// ArticleLanguages describes the site's configured reader languages and the
// discoverable editions of one currently public article on this exact host.
type ArticleLanguages struct {
	Current  string
	Locales  []string
	Editions []LanguageAlternate
}

// PublicArticleLanguages resolves explicit language requests and supplies the
// configured subset when a translation group exceeds the SEO alternate limit.
// Source eligibility, destination eligibility and host settings come from one
// snapshot. No editorial route, draft title or unselected body is read.
func (s *Store) PublicArticleLanguages(ctx context.Context, site, host uuid.UUID, escapedPath string) (ArticleLanguages, error) {
	path, err := normalizePath(escapedPath)
	if err != nil || site == uuid.Nil || host == uuid.Nil {
		return ArticleLanguages{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return ArticleLanguages{}, err
	}
	defer tx.Rollback()
	var group uuid.UUID
	var result ArticleLanguages
	err = tx.QueryRowContext(ctx, s.bind(`SELECT i.translation_group_id,p.locale FROM published_items p
		JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id`+canonicalPublicationJoins+
		` WHERE `+indexablePublication+` AND r.normalized_path=?`), s.id(site), s.id(host), path).Scan(&group, &result.Current)
	if errors.Is(err, sql.ErrNoRows) {
		return ArticleLanguages{}, ErrNotFound
	}
	if err != nil {
		return ArticleLanguages{}, err
	}
	settings, err := s.readReadingSettings(ctx, tx, site, host, false)
	if err != nil {
		return ArticleLanguages{}, err
	}
	for _, entry := range settings.Locales {
		result.Locales = append(result.Locales, entry.Locale)
	}
	if !slices.Contains(result.Locales, result.Current) {
		result.Locales = append(result.Locales, result.Current)
	}
	// The reader can choose one of at most 32 configured locales or the page
	// they opened. This index lookup stays bounded even when the translation
	// group is too large to emit a reciprocal hreflang list.
	args := []any{s.id(site), s.id(host), s.id(site), s.id(group)}
	for _, locale := range result.Locales {
		args = append(args, locale)
	}
	query := groupPublicationLocales + " AND i.locale IN (" + strings.Repeat("?,", len(result.Locales)-1) + "?)"
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return ArticleLanguages{}, err
	}
	result.Editions, err = scanLanguageAlternates(rows)
	if err != nil {
		return ArticleLanguages{}, err
	}
	if err := tx.Commit(); err != nil {
		return ArticleLanguages{}, err
	}
	return result, nil
}
