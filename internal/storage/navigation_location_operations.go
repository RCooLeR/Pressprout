package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/google/uuid"
)

type NavigationLocationsRelease struct {
	operation       OperationRelease
	themeGeneration int64
	theme           *ThemeReference
}
type OperationNavigationLocationsResult struct {
	Locale      string
	Assignments []NavigationLocation
	Theme       *ThemeReference
	Release     NavigationLocationsRelease
}

func (r NavigationLocationsRelease) Committed() bool                    { return r.operation.Committed() }
func (r NavigationLocationsRelease) OperationRelease() OperationRelease { return r.operation }

func (s *Store) navigationLocationsResult(ctx context.Context, tx *sql.Tx, a OperationAuthority, op string, release OperationRelease, locale string, assignments []NavigationLocation) (OperationNavigationLocationsResult, error) {
	state, err := s.readThemeStatus(ctx, tx, a.SiteID)
	if err != nil {
		return OperationNavigationLocationsResult{}, err
	}
	proof := NavigationLocationsRelease{operation: release, themeGeneration: state.Generation, theme: state.Active}
	return OperationNavigationLocationsResult{Locale: locale, Assignments: assignments, Theme: state.Active, Release: proof}, nil
}
func (s *Store) ReadOperationNavigationLocations(ctx context.Context, a OperationAuthority, locale string) (OperationNavigationLocationsResult, error) {
	return s.ReadOperationNavigationLocationsInGarden(ctx, a, uuid.Nil, locale)
}
func (s *Store) ReadOperationNavigationLocationsInGarden(ctx context.Context, a OperationAuthority, gardenID uuid.UUID, locale string) (OperationNavigationLocationsResult, error) {
	locale, err := CanonicalLocale(locale)
	if err != nil {
		return OperationNavigationLocationsResult{}, err
	}
	var result OperationNavigationLocationsResult
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, "getNavigationLocations")
		if err != nil {
			return err
		}
		slot, err := s.taxonomyGardenSlot(ctx, tx, a.SiteID, gardenID, gardenID != uuid.Nil)
		if err != nil {
			return err
		}
		release := OperationRelease{store: s, authority: a, operation: "getNavigationLocations", access: grant, key: key, oauth: oauth, correlation: uuid.New()}
		assignments, err := s.readNavigationLocations(ctx, tx, a.SiteID, slot, locale)
		if err != nil {
			return err
		}
		result, err = s.navigationLocationsResult(ctx, tx, a, "getNavigationLocations", release, locale, assignments)
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return OperationNavigationLocationsResult{}, err
	}
	return result, nil
}
func (s *Store) WriteOperationNavigationLocations(ctx context.Context, a OperationAuthority, locale string, changes []NavigationLocation) (OperationNavigationLocationsResult, error) {
	return s.WriteOperationNavigationLocationsInGarden(ctx, a, uuid.Nil, locale, changes)
}
func (s *Store) WriteOperationNavigationLocationsInGarden(ctx context.Context, a OperationAuthority, gardenID uuid.UUID, locale string, changes []NavigationLocation) (OperationNavigationLocationsResult, error) {
	if changes == nil {
		return OperationNavigationLocationsResult{}, ErrInvalid
	}
	locale, ordered, err := normalizeNavigationLocationChanges(a.SiteID, locale, changes)
	if err != nil {
		return OperationNavigationLocationsResult{}, err
	}
	var result OperationNavigationLocationsResult
	err = s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		result = OperationNavigationLocationsResult{}
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, "assignNavigationLocations")
		if err != nil {
			return err
		}
		slot, err := s.taxonomyGardenSlot(ctx, tx, a.SiteID, gardenID, gardenID != uuid.Nil)
		if err != nil {
			return err
		}
		release := OperationRelease{store: s, authority: a, operation: "assignNavigationLocations", access: grant, key: key, oauth: oauth, correlation: uuid.New(), committed: true}
		assignments, err := s.assignNavigationLocationsTx(ctx, tx, a.SiteID, slot, locale, ordered)
		if err != nil {
			return err
		}
		result, err = s.navigationLocationsResult(ctx, tx, a, "assignNavigationLocations", release, locale, assignments)
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, release, "operation_committed", "committed"); err != nil {
			return err
		}
		if err = s.provisionPoint("navigation-locations-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		if !errors.Is(err, ErrWriteOutcomeUnknown) && errors.Is(err, ErrInvalid) {
			if hookErr := s.provisionPoint("navigation-locations-operation:invalid-rolled-back"); hookErr != nil {
				return OperationNavigationLocationsResult{}, hookErr
			}
		}
		return OperationNavigationLocationsResult{}, err
	}
	return result, nil
}
func sameNavigationTheme(a, b *ThemeReference) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
func (s *Store) FenceNavigationLocationsRelease(ctx context.Context, r NavigationLocationsRelease) error {
	if r.operation.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		original := r.operation
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, original.authority, original.operation)
		if err != nil {
			return err
		}
		if !grant.Equal(original.access) || key != original.key || oauth != original.oauth {
			return ErrEditorialCredentials
		}
		state, err := s.readThemeStatus(ctx, tx, original.authority.SiteID)
		if err != nil {
			return err
		}
		if state.Generation != r.themeGeneration || !sameNavigationTheme(state.Active, r.theme) {
			return ErrConflict
		}
		if err = s.siteOperationEvent(ctx, tx, original, "release_authorized", "authorized"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}

type OperationNavigationDeleteResult struct {
	Version           int64
	Missing, Conflict bool
	Release           OperationRelease
}

func (s *Store) DeleteOperationNavigationMenu(ctx context.Context, a OperationAuthority, locale, key string, expected int64) (OperationNavigationDeleteResult, error) {
	return s.DeleteOperationNavigationMenuInGarden(ctx, a, uuid.Nil, locale, key, expected)
}
func (s *Store) DeleteOperationNavigationMenuInGarden(ctx context.Context, a OperationAuthority, gardenID uuid.UUID, locale, key string, expected int64) (OperationNavigationDeleteResult, error) {
	locale, err := navigationIdentity(a.SiteID, locale, key)
	if err != nil || expected < 1 || expected == math.MaxInt64 {
		return OperationNavigationDeleteResult{}, ErrInvalid
	}
	var result OperationNavigationDeleteResult
	err = s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		result = OperationNavigationDeleteResult{}
		grant, expiry, keyProof, oauth, err := s.lockSiteOperation(ctx, tx, a, "deleteNavigationMenu")
		if err != nil {
			return err
		}
		slot, err := s.taxonomyGardenSlot(ctx, tx, a.SiteID, gardenID, gardenID != uuid.Nil)
		if err != nil {
			return err
		}
		release := OperationRelease{store: s, authority: a, operation: "deleteNavigationMenu", access: grant, key: keyProof, oauth: oauth, correlation: uuid.New()}
		actor := a.ActorID
		if a.Kind == EditorialOAuth {
			actor = oauth.grant.actor
		}
		err = s.deleteNavigationMenuTx(ctx, tx, a.SiteID, slot, actor, locale, key, expected)
		switch {
		case errors.Is(err, ErrNotFound):
			result.Missing = true
		case errors.Is(err, ErrConflict):
			menu, readErr := s.readNavigationMenu(ctx, tx, a.SiteID, slot, locale, key)
			if readErr != nil {
				return readErr
			}
			result.Version = menu.Version
			result.Conflict = true
			result.Missing = menu.Version == 0
		case err != nil:
			return err
		default:
			release.committed = true
			if err = s.siteOperationEvent(ctx, tx, release, "operation_committed", "committed"); err != nil {
				return err
			}
		}
		result.Release = release
		if err = s.provisionPoint("navigation-delete-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return OperationNavigationDeleteResult{}, err
	}
	return result, nil
}
