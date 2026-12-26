package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// TagMerge is the destination and usage seen at confirmation. The two tags
// must have localizations in the same language.
type TagMerge struct {
	Destination   uuid.UUID            `json:"term_id"`
	Expected      TaxonomyTermSnapshot `json:"expected_state"`
	UsageRevision string               `json:"usage_revision"`
}

// The revision distinguishes a changed set of articles even if counts agree.
func (s *Store) tagUse(ctx context.Context, q interface {
	rowQueryer
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, site, term uuid.UUID, locale string) ([]uuid.UUID, []navigationMenuRef, string, int64, error) {
	rows, err := q.QueryContext(ctx, s.bind(`SELECT DISTINCT c.content_id,c.concurrency_version,COALESCE(s.generation,0)`+termArticlesFrom+` ORDER BY c.content_id`), s.id(site), s.id(term), locale)
	if err != nil {
		return nil, nil, "", 0, err
	}
	defer rows.Close()
	hash := sha256.New()
	var articles []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		var version, schedule int64
		if err := rows.Scan(&id, &version, &schedule); err != nil {
			return nil, nil, "", 0, err
		}
		articles = append(articles, id)
		fmt.Fprintln(hash, id, version, schedule)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, "", 0, err
	}
	menus, err := s.linkedNavigationMenus(ctx, q, site, "navigation_menu_term_targets", "term_id", term, locale)
	if err != nil {
		return nil, nil, "", 0, err
	}
	var items int64
	for _, ref := range menus {
		menu, err := s.readNavigationMenu(ctx, q, site, ref.gardenID, ref.locale, ref.key)
		if err != nil {
			return nil, nil, "", 0, err
		}
		fmt.Fprintln(hash, ref.gardenID, ref.locale, ref.key, menu.Version)
		items += int64(countNavigationEntries(menu.Entries, termEntry(term)))
	}
	return articles, menus, fmt.Sprintf("%x", hash.Sum(nil)), items, nil
}

func retargetTag(entries []NavigationEntry, source, destination uuid.UUID) int {
	changed := 0
	for i := range entries {
		e := &entries[i]
		if e.TermID != nil && *e.TermID == source {
			e.TermID = &destination
			changed++
		}
		changed += retargetTag(e.Children, source, destination)
	}
	return changed
}

// MergeTags rewrites the live, draft and scheduled copies independently in
// one transaction. An interrupted merge leaves no partial replacement.
func (s *Store) MergeTags(ctx context.Context, a OperationAuthority, source uuid.UUID, locale string, expected TaxonomyTermSnapshot, target TagMerge) (OperationTaxonomyDeleteResult, error) {
	var result OperationTaxonomyDeleteResult
	if normalized, err := normalizeLocale(locale); err != nil || normalized != locale || source == uuid.Nil || target.Destination == uuid.Nil || source == target.Destination || target.UsageRevision == "" {
		return result, ErrInvalid
	}
	release, err := s.PrepareSiteOperation(ctx, a, "deleteTaxonomyTerm")
	if err != nil {
		return result, err
	}
	result.Release = release
	err = s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		actor, expiry, current, err := s.lockTaxonomyDeleteStep(ctx, tx, release, source, locale, &expected)
		if err != nil {
			return err
		}
		if current != nil {
			result.Current = current
			return nil
		}
		_, _, changed, err := s.lockTaxonomyDeleteStep(ctx, tx, release, target.Destination, locale, &target.Expected)
		if err != nil {
			return err
		}
		if changed != nil {
			return ErrConflict
		}
		var tags int
		var distinctGardens int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*), COUNT(DISTINCT garden_id) FROM taxonomy_terms WHERE site_id=? AND term_id IN (?,?) AND kind='tag'`),
			s.id(a.SiteID), s.id(source), s.id(target.Destination)).Scan(&tags, &distinctGardens); err != nil {
			return err
		}
		if tags != 2 || distinctGardens != 1 {
			return ErrInvalid
		}
		articles, menus, revision, _, err := s.tagUse(ctx, tx, a.SiteID, source, locale)
		if err != nil {
			return err
		}
		if revision != target.UsageRevision {
			return ErrConflict
		}
		var progress TaxonomyTermDeletion
		for _, id := range articles {
			var removal termRemoval
			if err := s.rewriteArticleTermTx(ctx, tx, a.SiteID, actor, id, source, target.Destination, &removal); err != nil {
				return err
			}
			if !removal.changed {
				return ErrConflict
			}
			progress.Articles++
			if removal.published {
				progress.Published++
			}
			if removal.scheduled {
				progress.Schedules++
			}
		}
		n, err := s.rewriteNavigationTargets(ctx, tx, a.SiteID, actor, menus, func(entries []NavigationEntry) ([]NavigationEntry, int) {
			return entries, retargetTag(entries, source, target.Destination)
		})
		if err != nil {
			return err
		}
		if err := s.deleteTaxonomyLocalizationTx(ctx, tx, a.SiteID, actor, source, locale, &progress); err != nil {
			return err
		}
		progress.MenuItems, progress.Menus = int64(n), int64(len(menus))
		if err := s.siteOperationEvent(ctx, tx, release, "operation_committed", "committed"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		result.Progress = progress
		return s.provisionPoint("taxonomy-merge:before-commit")
	})
	if err != nil {
		result.Progress = TaxonomyTermDeletion{}
		result.Unknown = errors.Is(err, ErrWriteOutcomeUnknown)
		return result, err
	}
	if result.Current == nil {
		result.Release.committed = true
		result.Complete = true
	}
	return result, nil
}
