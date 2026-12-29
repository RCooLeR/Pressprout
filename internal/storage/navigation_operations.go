package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"

	"github.com/google/uuid"
)

type OperationNavigationResult struct {
	Menu     NavigationMenu
	Release  OperationRelease
	Conflict bool
}

// WriteOperationNavigationMenu applies the native main-garden menu transaction under the
// issuing credential lock. Targets are locked before the menu as in Desk.
func (s *Store) WriteOperationNavigationMenu(ctx context.Context, a OperationAuthority, locale, key string, expected int64, entries []NavigationEntry, name *string) (OperationNavigationResult, error) {
	return s.WriteOperationNavigationMenuInGarden(ctx, a, uuid.Nil, locale, key, expected, entries, name)
}

// WriteOperationNavigationMenuInGarden applies the native menu transaction for gardenID (uuid.Nil for main).
func (s *Store) WriteOperationNavigationMenuInGarden(ctx context.Context, a OperationAuthority, gardenID uuid.UUID, locale, key string, expected int64, entries []NavigationEntry, name *string) (OperationNavigationResult, error) {
	locale, err := navigationIdentity(a.SiteID, locale, key)
	if err != nil || expected < 0 || expected == math.MaxInt64 || entries == nil || (name != nil && !ValidNavigationMenuName(*name)) {
		return OperationNavigationResult{}, ErrInvalid
	}
	limits := s.Limits()
	targets, err := navigationTargetsWithLimits(entries, limits.MaxMenuItems, limits.MaxMenuDepth)
	if err != nil {
		return OperationNavigationResult{}, err
	}
	raw, err := json.Marshal(entries)
	maxBytes := max(maxNavigationBytes, limits.MaxMenuItems*4096)
	if err != nil || len(raw) > maxBytes {
		return OperationNavigationResult{}, ErrInvalid
	}
	var result OperationNavigationResult
	err = s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		result = OperationNavigationResult{}
		grant, expiry, keyProof, oauth, err := s.lockSiteOperation(ctx, tx, a, "saveNavigationMenu")
		if err != nil {
			return err
		}
		slot, err := s.taxonomyGardenSlot(ctx, tx, a.SiteID, gardenID, gardenID != uuid.Nil)
		if err != nil {
			return err
		}
		result.Release = OperationRelease{store: s, authority: a, operation: "saveNavigationMenu", access: grant, key: keyProof, oauth: oauth, correlation: uuid.New()}
		if err = s.lockNavigationArticleTargets(ctx, tx, a.SiteID, locale, targets.articles, targets.strictArticles); err != nil {
			return err
		}
		if err = s.lockNavigationTargets(ctx, tx, a.SiteID, locale, targets.terms, "t.term_id", `FROM taxonomy_terms t WHERE t.site_id=? AND EXISTS (SELECT 1 FROM taxonomy_localizations l WHERE l.site_id=t.site_id AND l.term_id=t.term_id AND l.locale=?)`); err != nil {
			return err
		}
		result.Menu = NavigationMenu{GardenID: slot, Locale: locale, Key: key, Entries: entries}
		actor := a.ActorID
		if a.Kind == EditorialOAuth {
			actor = oauth.grant.actor
		}
		err = s.replaceNavigationMenu(ctx, tx, a.SiteID, slot, actor, expected, name, &result.Menu, raw, targets)
		if errors.Is(err, ErrConflict) {
			result.Menu, err = s.readNavigationMenu(ctx, tx, a.SiteID, slot, locale, key)
			result.Conflict = true
		}
		if err != nil {
			return err
		}
		if !result.Conflict {
			result.Release.committed = true
			if err = s.siteOperationEvent(ctx, tx, result.Release, "operation_committed", "committed"); err != nil {
				return err
			}
		}
		if err = s.provisionPoint("navigation-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return OperationNavigationResult{}, err
	}
	return result, nil
}
