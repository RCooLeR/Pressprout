package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Summaries for the desk's overview. They read the same scope and joins as the
// numbered article list (content_library.go), so a count on the overview
// matches the list it links to, and a grant hides the same items from both.

// ContentTypeCount holds the status view counts of one content type.
type ContentTypeCount struct {
	TypeID uuid.UUID            `json:"type_id"`
	Key    string               `json:"key"`
	Counts ContentLibraryCounts `json:"counts"`
}

// TranslationGap counts the articles in scope that have no edition in Locale.
type TranslationGap struct {
	Locale  string `json:"locale"`
	Missing int64  `json:"missing"`
}

// ContentCounts summarizes the active content in a reader's scope.
type ContentCounts struct {
	// Types lists the types with at least one active or trashed item, by key.
	Types []ContentTypeCount `json:"types"`
	// Locales are the locales of the active items in scope.
	Locales []string `json:"locales"`
	// MissingTranslations is set for site-wide scopes with two or more locales
	// in use: per locale, the articles whose translation group lacks it.
	MissingTranslations []TranslationGap `json:"missing_translations,omitempty"`
}

const contentCountsFromSQL = ` FROM content_items i
	JOIN content_types t ON t.type_id=i.type_id AND t.site_id=i.site_id AND t.provisioning_state='active'`

// ContentCounts counts the status views of every type and the translations
// missing per locale. Trash is counted only when the caller may open it.
func (s *Store) ContentCounts(ctx context.Context, scope EditorialScope, actor uuid.UUID, countTrash bool) (ContentCounts, error) {
	result := ContentCounts{Types: []ContentTypeCount{}, Locales: []string{}}
	if scope.SiteID == uuid.Nil || actor == uuid.Nil || scope.TypeKey != "" {
		return result, ErrInvalid
	}
	where, args := s.libraryScope(scope, false)
	counts := `SELECT t.type_id,t.api_key,COUNT(*),
		COALESCE(SUM(CASE WHEN i.owner_id=? THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN p.visibility='public' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN p.content_id IS NULL AND sc.content_id IS NULL THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN sc.content_id IS NOT NULL THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN p.visibility='private' THEN 1 ELSE 0 END),0)` + libraryFromSQL + where +
		` GROUP BY t.type_id,t.api_key`
	rows, err := s.db.QueryContext(ctx, s.bind(counts), append([]any{s.id(actor)}, args...)...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var item ContentTypeCount
		c := &item.Counts
		if err = rows.Scan(&item.TypeID, &item.Key, &c.All, &c.Mine, &c.Published, &c.Drafts, &c.Scheduled, &c.Private); err != nil {
			rows.Close()
			return result, err
		}
		result.Types = append(result.Types, item)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return result, err
	}
	if countTrash {
		if result.Types, err = s.countTrashByType(ctx, scope, result.Types); err != nil {
			return result, err
		}
	}
	sortTypeCounts(result.Types)
	return result, s.countTranslations(ctx, scope, where, args, &result)
}

func (s *Store) countTrashByType(ctx context.Context, scope EditorialScope, types []ContentTypeCount) ([]ContentTypeCount, error) {
	for i := range types {
		types[i].Counts.Trash = new(int64)
	}
	where, args := s.libraryScope(scope, true)
	rows, err := s.db.QueryContext(ctx, s.bind("SELECT t.type_id,t.api_key,COUNT(*)"+contentCountsFromSQL+where+" GROUP BY t.type_id,t.api_key"), args...)
	if err != nil {
		return types, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var key string
		var trash int64
		if err = rows.Scan(&id, &key, &trash); err != nil {
			return types, err
		}
		found := false
		for i := range types {
			if types[i].TypeID == id {
				*types[i].Counts.Trash, found = trash, true
			}
		}
		if !found {
			types = append(types, ContentTypeCount{TypeID: id, Key: key, Counts: ContentLibraryCounts{Trash: &trash}})
		}
	}
	return types, rows.Err()
}

// sortTypeCounts orders by key in Go, as the engines' collations differ.
func sortTypeCounts(types []ContentTypeCount) {
	slices.SortFunc(types, func(a, b ContentTypeCount) int { return strings.Compare(a.Key, b.Key) })
}

// countTranslations lists the locales in use and, for a site-wide scope with
// two or more of them, how many translation groups lack each locale: the
// groups in scope minus the groups with an active edition in that locale.
func (s *Store) countTranslations(ctx context.Context, scope EditorialScope, where string, args []any, result *ContentCounts) error {
	rows, err := s.db.QueryContext(ctx, s.bind("SELECT i.locale,COUNT(DISTINCT i.translation_group_id)"+contentCountsFromSQL+where+
		" GROUP BY i.locale ORDER BY i.locale"), args...)
	if err != nil {
		return err
	}
	var present []int64
	for rows.Next() {
		var locale string
		var groups int64
		if err = rows.Scan(&locale, &groups); err != nil {
			rows.Close()
			return err
		}
		result.Locales = append(result.Locales, locale)
		present = append(present, groups)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if len(result.Locales) < 2 || !scope.effectiveReach().all || scope.ContentID != uuid.Nil {
		return nil
	}
	var groups int64
	if err = s.db.QueryRowContext(ctx, s.bind("SELECT COUNT(DISTINCT i.translation_group_id)"+contentCountsFromSQL+where), args...).Scan(&groups); err != nil {
		return err
	}
	result.MissingTranslations = make([]TranslationGap, 0, len(result.Locales))
	for i, locale := range result.Locales {
		result.MissingTranslations = append(result.MissingTranslations, TranslationGap{Locale: locale, Missing: max(0, groups-present[i])})
	}
	return nil
}

// MaxRecentEdits bounds one list of recent edits.
const MaxRecentEdits = 20

// RecentEdit is an active article and when its current draft was saved.
type RecentEdit struct {
	EditorialItem
	ModifiedAt time.Time `json:"modified_at"`
	// Editor is who saved the current draft; empty when the account no longer exists.
	Editor string `json:"editor"`
	// ScheduledAt is the due instant of a pending schedule.
	ScheduledAt *time.Time `json:"scheduled_at,omitempty"`
}

// RecentEdits lists the active items in scope by draft save time, newest
// first. The numbered list sorts by the publication instant instead, so it
// cannot show what changed last.
func (s *Store) RecentEdits(ctx context.Context, scope EditorialScope, limit int) ([]RecentEdit, error) {
	items := []RecentEdit{}
	if scope.SiteID == uuid.Nil || scope.TypeKey != "" || limit < 1 || limit > MaxRecentEdits {
		return items, ErrInvalid
	}
	where, args := s.libraryScope(scope, false)
	query := `SELECT i.content_id,i.type_id,i.locale,i.concurrency_version,i.draft_revision,i.publication_generation,i.trashed,
		p.revision,p.visibility,p.canonical_path,t.api_key,a.title,a.created_at,COALESCE(u.username,''),sc.due_at` + libraryFromSQL +
		` LEFT JOIN site_users u ON u.site_id=i.site_id AND u.user_id=a.editor_id` + where +
		` ORDER BY a.created_at DESC,i.content_id DESC LIMIT ?`
	rows, err := s.db.QueryContext(ctx, s.bind(query), append(args, limit)...)
	if err != nil {
		return items, err
	}
	defer rows.Close()
	for rows.Next() {
		var item RecentEdit
		var due sql.NullTime
		if err = rows.Scan(&item.ContentID, &item.TypeID, &item.Locale, &item.Version, &item.DraftRevision, &item.Generation, &item.Trashed,
			&item.PublishedRevision, &item.Visibility, &item.Path, &item.TypeKey, &item.Title, &item.ModifiedAt, &item.Editor, &due); err != nil {
			return items, err
		}
		item.ModifiedAt = item.ModifiedAt.UTC()
		if due.Valid {
			at := due.Time.UTC()
			item.ScheduledAt = &at
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
