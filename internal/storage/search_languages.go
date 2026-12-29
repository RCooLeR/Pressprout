package storage

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// SearchEdition adds authoritative translation identity without changing the
// shared archive projection. Only actual group membership can collapse results.
type SearchEdition struct {
	PublishedItem
	TranslationGroupID uuid.UUID
}

const MaxSearchLanguageCandidates = 3200

// SearchLanguageCandidateLimit allows for every configured translation of a
// matching topic before selecting distinct groups, with a fixed overall bound.
func SearchLanguageCandidateLimit(limit, locales int) int {
	return min(MaxSearchLanguageCandidates, max(25, limit*2)*max(1, locales))
}

func validLanguageSearch(q ArchiveQuery, maxLimit int) bool {
	locale, err := CanonicalLocale(q.Locale)
	if maxLimit < 1 || maxLimit > 250 {
		maxLimit = 250
	}
	return err == nil && locale == q.Locale && q.SiteID != uuid.Nil && q.HostID != uuid.Nil && q.Limit >= 1 && q.Limit <= maxLimit &&
		q.After == nil && q.Filter == nil && q.TypeID == uuid.Nil && !q.StickyFirst
}

func (s *Store) searchLocales(ctx context.Context, reader rowQueryer, q ArchiveQuery) ([]string, error) {
	if !validLanguageSearch(q, s.Limits().MaxPublicAPIPageSize) {
		return nil, ErrInvalid
	}
	layout, err := s.languageLayout(ctx, reader, q.SiteID, q.HostID)
	if err != nil {
		return nil, err
	}
	if !layout.Includes(q.Locale) {
		return nil, ErrNotFound
	}
	return layout.Locales, nil
}

// SearchLanguageLocales is the host's bounded reader-language scope, not a
// client-provided list of locales. Final hydration reads it again in its snapshot.
func (s *Store) SearchLanguageLocales(ctx context.Context, q ArchiveQuery) ([]string, error) {
	return s.searchLocales(ctx, s.db, q)
}

const languageSearchProjection = archiveColumnsSQL + "," + semanticPolicySQL + `,i.translation_group_id
	FROM published_items p ` + placedSearchDocumentJoin + `
	JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id
	WHERE p.site_id=? AND p.visibility='public'` + archiveActiveTypeSQL + archiveHostSQL

func languageSearchFilter(locales []string) string {
	return " AND p.locale IN (" + strings.Repeat("?,", len(locales)-1) + "?)"
}

func (s *Store) languageSearchWords(ctx context.Context, tx *sql.Tx, q ArchiveQuery, locales, words []string, limit int) ([]SearchEdition, error) {
	query := languageSearchProjection + languageSearchFilter(locales)
	args := []any{s.id(q.SiteID), s.id(q.HostID)}
	for _, locale := range locales {
		args = append(args, locale)
	}
	predicates, terms := publicSearchPredicates(words)
	query += predicates + " ORDER BY p.published_at DESC,p.content_id DESC LIMIT ?"
	args = append(args, terms...)
	rows, err := tx.QueryContext(ctx, s.bind(query), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	return scanSearchEditions(rows, limit)
}

// SearchLanguageKeywords returns bounded matching editions from a single
// primary snapshot. Literal mode supplies full-query candidates for rank fusion.
func (s *Store) SearchLanguageKeywords(ctx context.Context, q ArchiveQuery, text string, literal bool) ([]SearchEdition, error) {
	words, err := querySearchTerms(text)
	if err != nil || len(words) == 0 || !validLanguageSearch(q, s.Limits().MaxPublicAPIPageSize) {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	locales, err := s.searchLocales(ctx, tx, q)
	if err != nil {
		return nil, err
	}
	limit := SearchLanguageCandidateLimit(q.Limit, len(locales))
	items, err := s.languageSearchWords(ctx, tx, q, locales, words, limit)
	if err == nil && len(items) == 0 && !literal {
		if subject := definitionSearchSubject(text); len(subject) > 0 {
			items, err = s.languageSearchWords(ctx, tx, q, locales, subject, limit)
		}
	}
	if err != nil {
		return nil, err
	}
	return items, tx.Commit()
}

// SearchPublishedLanguages is the same-scope keyword fallback and the optional
// service's independent keyword mode. It has no cross-language archive cursor.
func (s *Store) SearchPublishedLanguages(ctx context.Context, q ArchiveQuery, text string) ([]SearchEdition, error) {
	items, err := s.SearchLanguageKeywords(ctx, q, text, false)
	if err != nil {
		return nil, err
	}
	return SelectSearchEditions(items, q.Locale, q.Limit), nil
}

// CurrentSearchEditions treats candidate IDs as untrusted and rechecks the live
// language set, publication and translation groups together in the primary store.
func (s *Store) CurrentSearchEditions(ctx context.Context, q ArchiveQuery, ids []uuid.UUID) ([]SearchEdition, error) {
	if !validLanguageSearch(q, s.Limits().MaxPublicAPIPageSize) || len(ids) > 2*MaxSearchLanguageCandidates+1 {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	locales, err := s.searchLocales(ctx, tx, q)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []SearchEdition{}, tx.Commit()
	}
	args := []any{s.id(q.SiteID), s.id(q.HostID)}
	for _, locale := range locales {
		args = append(args, locale)
	}
	for _, id := range ids {
		args = append(args, s.id(id))
	}
	query := languageSearchProjection + languageSearchFilter(locales) + " AND p.content_id IN (" + strings.Repeat("?,", len(ids)-1) + "?)"
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	items, err := scanSearchEditions(rows, len(ids))
	if err != nil {
		return nil, err
	}
	return items, tx.Commit()
}

func scanSearchEditions(rows *sql.Rows, capacity int) ([]SearchEdition, error) {
	defer rows.Close()
	items := make([]SearchEdition, 0, capacity)
	for rows.Next() {
		var item SearchEdition
		if err := scanPublishedItem(rows, &item.PublishedItem, &item.FieldPolicyVersion, &item.TranslationGroupID); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// SelectSearchEditions retains the best-ranked position of each group, then
// prefers a matching reader-language edition without summing translation scores.
func SelectSearchEditions(items []SearchEdition, locale string, limit int) []SearchEdition {
	if limit < 1 {
		return nil
	}
	type groupKey struct{ site, kind, group uuid.UUID }
	positions := make(map[groupKey]int, len(items))
	selected := make([]SearchEdition, 0, min(limit, len(items)))
	for _, item := range items {
		group := item.TranslationGroupID
		if group == uuid.Nil {
			group = item.ContentID
		}
		key := groupKey{item.SiteID, item.TypeID, group}
		if position, ok := positions[key]; ok {
			if selected[position].Locale != locale && item.Locale == locale {
				selected[position] = item
			}
			continue
		}
		positions[key] = len(selected)
		selected = append(selected, item)
	}
	return slices.Clip(selected[:min(limit, len(selected))])
}
