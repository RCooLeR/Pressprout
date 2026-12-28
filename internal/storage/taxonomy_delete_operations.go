package storage

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"time"
)

type OperationTaxonomyDeleteResult struct {
	Status   string                `json:"status"`
	Progress TaxonomyTermDeletion  `json:"progress"`
	Current  *TaxonomyTermSnapshot `json:"current,omitempty"`
	InUse    *TaxonomyTermInUse    `json:"in_use,omitempty"`
	Complete bool                  `json:"complete"`
	Unknown  bool                  `json:"unknown"`
	Release  OperationRelease      `json:"-"`
}

// lockTaxonomyDeleteStep rechecks the original authority and the exact term state in every transaction.
func (s *Store) lockTaxonomyDeleteStep(ctx context.Context, tx *sql.Tx, release OperationRelease, termID uuid.UUID, locale string, expected *TaxonomyTermSnapshot) (uuid.UUID, time.Time, *TaxonomyTermSnapshot, error) {
	a := release.authority
	grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, "deleteTaxonomyTerm")
	if err != nil {
		return uuid.Nil, time.Time{}, nil, err
	}
	if !grant.Equal(release.access) || key != release.key || oauth != release.oauth {
		return uuid.Nil, time.Time{}, nil, ErrEditorialCredentials
	}
	_, garden, err := s.lockTaxonomyTermWithGarden(ctx, tx, a.SiteID, termID)
	if err != nil {
		return uuid.Nil, time.Time{}, nil, err
	}
	if err = s.managesTerms(ctx, tx, grant, a.SiteID, garden); err != nil {
		return uuid.Nil, time.Time{}, nil, err
	}
	if err = s.checkTermMenus(ctx, tx, grant, a.SiteID, termID, locale); err != nil {
		return uuid.Nil, time.Time{}, nil, err
	}
	var current TaxonomyTermSnapshot
	var parent uuid.NullUUID
	err = tx.QueryRowContext(ctx, s.bind(`SELECT l.label,l.normalized_slug,l.description,t.parent_id FROM taxonomy_localizations l JOIN taxonomy_terms t ON t.site_id=l.site_id AND t.term_id=l.term_id WHERE l.site_id=? AND l.term_id=? AND l.locale=? FOR UPDATE`), s.id(a.SiteID), s.id(termID), locale).Scan(&current.Label, &current.Slug, &current.Description, &parent)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, time.Time{}, nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, time.Time{}, nil, err
	}
	if parent.Valid {
		current.ParentID = parent.UUID
	}
	if expected == nil || current != *expected {
		return uuid.Nil, expiry, &current, nil
	}
	actor := a.ActorID
	if a.Kind == EditorialOAuth {
		actor = oauth.grant.actor
	}
	if actor == uuid.Nil {
		return uuid.Nil, time.Time{}, nil, ErrEditorialCredentials
	}
	return actor, expiry, nil, nil
}

// PrepareTaxonomyDeletion snapshots the current localization under live site authority.
func (s *Store) PrepareTaxonomyDeletion(ctx context.Context, a OperationAuthority, termID uuid.UUID, locale string) (TaxonomyTermSnapshot, error) {
	var zero TaxonomyTermSnapshot
	if termID == uuid.Nil {
		return zero, ErrInvalid
	}
	normalized, err := normalizeLocale(locale)
	if err != nil || normalized != locale {
		return zero, ErrInvalid
	}
	release, err := s.PrepareSiteOperation(ctx, a, "deleteTaxonomyTerm")
	if err != nil {
		return zero, err
	}
	var snapshot *TaxonomyTermSnapshot
	err = s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		_, expiry, current, e := s.lockTaxonomyDeleteStep(ctx, tx, release, termID, locale, nil)
		if e != nil {
			return e
		}
		snapshot = current
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return zero, err
	}
	if snapshot == nil {
		return zero, ErrNotFound
	}
	if err = s.FenceOperationRelease(ctx, release); err != nil {
		return zero, err
	}
	return *snapshot, nil
}

// DeleteOperationTaxonomyTerm retains native partial rewrite semantics while fencing each commit.
func (s *Store) DeleteOperationTaxonomyTerm(ctx context.Context, a OperationAuthority, termID uuid.UUID, locale string, expected TaxonomyTermSnapshot) (OperationTaxonomyDeleteResult, error) {
	var result OperationTaxonomyDeleteResult
	if termID == uuid.Nil {
		return result, ErrInvalid
	}
	normalized, err := normalizeLocale(locale)
	if err != nil || normalized != locale {
		return result, ErrInvalid
	}
	release, err := s.PrepareSiteOperation(ctx, a, "deleteTaxonomyTerm")
	if err != nil {
		return result, err
	}
	result.Release = release
	failed := map[uuid.UUID]bool{}
	for pass := 0; pass < 2; pass++ {
		ids, err := s.termArticles(ctx, a.SiteID, termID, locale)
		if err != nil {
			return result, err
		}
		changed := false
		for _, id := range ids {
			if failed[id] {
				continue
			}
			if err = s.provisionPoint("taxonomy-delete:article-enumerated"); err != nil {
				return result, err
			}
			var removal termRemoval
			var current *TaxonomyTermSnapshot
			err = s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
				var actor uuid.UUID
				var expiry time.Time
				var err error
				actor, expiry, current, err = s.lockTaxonomyDeleteStep(ctx, tx, release, termID, locale, &expected)
				if err != nil {
					return err
				}
				if current != nil {
					return nil
				}
				if err = s.rewriteArticleTermTx(ctx, tx, a.SiteID, actor, id, termID, uuid.Nil, &removal); err != nil {
					return err
				}
				if removal.changed {
					if err = s.provisionPoint("taxonomy-delete:article-before-commit"); err != nil {
						return err
					}
					if err = s.siteOperationEvent(ctx, tx, release, "operation_committed", "committed"); err != nil {
						return err
					}
				}
				if !s.now().Before(expiry) {
					return ErrEditorialCredentials
				}
				return nil
			})
			if errors.Is(err, ErrWriteOutcomeUnknown) {
				result.Unknown = true
				return result, err
			}
			if current != nil {
				result.Current = current
				return result, nil
			}
			switch {
			case err == nil:
				if !removal.changed {
					continue
				}
				result.Progress.Articles++
				if removal.published {
					result.Progress.Published++
				}
				if removal.scheduled {
					result.Progress.Schedules++
				}
				result.Release.committed = true
				changed = true
				if err = s.provisionPoint("taxonomy-delete:article-committed"); err != nil {
					return result, err
				}
			case errors.Is(err, ErrNotFound):
			case ctx.Err() != nil:
				return result, ctx.Err()
			case errors.Is(err, ErrInvalid), errors.Is(err, ErrConflict), errors.Is(err, ErrReviewRequired):
				failed[id] = true
			default:
				return result, err
			}
		}
		if !changed {
			break
		}
	}
	var current *TaxonomyTermSnapshot
	err = s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		var actor uuid.UUID
		var expiry time.Time
		var err error
		actor, expiry, current, err = s.lockTaxonomyDeleteStep(ctx, tx, release, termID, locale, &expected)
		if err != nil {
			return err
		}
		if current != nil {
			return nil
		}
		if err = s.deleteTaxonomyLocalizationTx(ctx, tx, a.SiteID, actor, termID, locale, &result.Progress); err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, release, "operation_committed", "committed"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if errors.Is(err, ErrWriteOutcomeUnknown) {
		result.Progress.MenuItems = 0
		result.Progress.Menus = 0
		result.Unknown = true
		return result, err
	}
	if err != nil {
		result.Progress.MenuItems = 0
		result.Progress.Menus = 0
		var inUse *TaxonomyTermInUse
		if errors.As(err, &inUse) {
			result.InUse = inUse
			return result, nil
		}
		return result, err
	}
	if current != nil {
		result.Current = current
		return result, nil
	}
	result.Release.committed = true
	result.Complete = true
	if err = s.provisionPoint("taxonomy-delete:before-release"); err != nil {
		return result, err
	}
	return result, nil
}
