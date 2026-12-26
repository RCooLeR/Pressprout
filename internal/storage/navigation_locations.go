package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// MaxNavigationLocations bounds one assignment request and one locale's
// stored assignments.
const MaxNavigationLocations = 64

// NavigationLocation shows a saved menu of one locale in a theme location.
// Themes ask for menus by literal key; a location without an assignment shows
// the menu whose key equals the location.
type NavigationLocation struct {
	Location              string    `json:"location"`
	MenuKey               string    `json:"menu_key"`
	ExpectedMenuKey       *string   `json:"expected_menu_key,omitempty"`
	Inherited             bool      `json:"inherited,omitempty"`
	InheritedFromGardenID uuid.UUID `json:"inherited_from_garden_id,omitzero"`
}

// DeleteNavigationMenu removes a saved menu from the main garden.
func (s *Store) DeleteNavigationMenu(ctx context.Context, site, actor uuid.UUID, locale, key string, expected int64) error {
	return s.DeleteNavigationMenuInGarden(ctx, site, uuid.Nil, actor, locale, key, expected)
}

// DeleteNavigationMenuInGarden removes a saved menu from gardenID (uuid.Nil selects main).
func (s *Store) DeleteNavigationMenuInGarden(ctx context.Context, site, gardenID, actor uuid.UUID, locale, key string, expected int64) error {
	locale, err := navigationIdentity(site, locale, key)
	if err != nil || actor == uuid.Nil || expected < 1 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		slot, err := s.taxonomyGardenSlot(ctx, tx, site, gardenID, gardenID != uuid.Nil)
		if err != nil {
			return err
		}
		return s.deleteNavigationMenuTx(ctx, tx, site, slot, actor, locale, key, expected)
	})
}

func (s *Store) deleteNavigationMenuTx(ctx context.Context, tx *sql.Tx, site, gardenSlot, actor uuid.UUID, locale, key string, expected int64) error {
	if err := s.provisionPoint("navigation-delete:before-menu-lock"); err != nil {
		return err
	}
	identity := []any{s.id(site), s.id(gardenSlot), locale, key}
	var current int64
	err := tx.QueryRowContext(ctx, s.bind("SELECT version FROM navigation_menus WHERE site_id=? AND garden_id=? AND locale=? AND menu_key=? FOR UPDATE"),
		identity...).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if current != expected {
		return ErrConflict
	}
	if err := s.provisionPoint("navigation-delete:menu-locked"); err != nil {
		return err
	}
	// Invalidate while the assignments still name the menu; the delete cascades to them.
	if err := s.bumpNavigationMenu(ctx, tx, site, gardenSlot, locale, key); err != nil {
		return err
	}
	if err := s.auditNavigationMenu(ctx, tx, identity, current+1, actor, "null"); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind("DELETE FROM navigation_menus WHERE site_id=? AND garden_id=? AND locale=? AND menu_key=?"), identity...)
	return err
}

// NavigationLocations returns the main garden's locale assignments in location order.
func (s *Store) NavigationLocations(ctx context.Context, site uuid.UUID, locale string) ([]NavigationLocation, error) {
	return s.NavigationLocationsInGarden(ctx, site, uuid.Nil, locale)
}

// NavigationLocationsInGarden returns a garden's own location assignments in location order.
func (s *Store) NavigationLocationsInGarden(ctx context.Context, site, gardenID uuid.UUID, locale string) ([]NavigationLocation, error) {
	if site == uuid.Nil {
		return nil, ErrInvalid
	}
	locale, err := normalizeLocale(locale)
	if err != nil {
		return nil, err
	}
	slot, err := s.taxonomyGardenSlot(ctx, s.db, site, gardenID, gardenID != uuid.Nil)
	if err != nil {
		return nil, err
	}
	return s.readNavigationLocations(ctx, s.db, site, slot, locale)
}

// EffectiveNavigationLocationsInGarden returns a garden's own location assignments merged
// with any parent/main assignments it inherits for unassigned locations.
func (s *Store) EffectiveNavigationLocationsInGarden(ctx context.Context, site, gardenID uuid.UUID, locale string) ([]NavigationLocation, error) {
	if site == uuid.Nil {
		return nil, ErrInvalid
	}
	locale, err := normalizeLocale(locale)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if gardenID != uuid.Nil {
		if _, err := s.taxonomyGardenSlot(ctx, tx, site, gardenID, true); err != nil {
			return nil, err
		}
	}
	slots, realIDs, err := s.gardenFallbackSlots(ctx, tx, site, gardenID)
	if err != nil {
		return nil, err
	}
	byLoc := map[string]NavigationLocation{}
	for i, slot := range slots {
		list, err := s.readNavigationLocations(ctx, tx, site, slot, locale)
		if err != nil {
			return nil, err
		}
		for _, loc := range list {
			if _, exists := byLoc[loc.Location]; exists {
				continue
			}
			if i > 0 {
				loc.Inherited = true
				loc.InheritedFromGardenID = realIDs[i]
			}
			byLoc[loc.Location] = loc
		}
	}
	result := make([]NavigationLocation, 0, len(byLoc))
	for _, loc := range byLoc {
		result = append(result, loc)
	}
	slices.SortFunc(result, func(a, b NavigationLocation) int { return strings.Compare(a.Location, b.Location) })
	return result, tx.Commit()
}

func (s *Store) readNavigationLocations(ctx context.Context, reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, site, gardenSlot uuid.UUID, locale string) ([]NavigationLocation, error) {
	rows, err := reader.QueryContext(ctx, s.bind("SELECT location,menu_key FROM navigation_locations WHERE site_id=? AND garden_id=? AND locale=? ORDER BY location"),
		s.id(site), s.id(gardenSlot), locale)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	locations := []NavigationLocation{}
	for rows.Next() {
		var location NavigationLocation
		if err := rows.Scan(&location.Location, &location.MenuKey); err != nil {
			return nil, err
		}
		locations = append(locations, location)
	}
	return locations, rows.Err()
}

// AssignNavigationLocations sets or clears (an empty menu key) the named
// locations of one locale in the main garden.
func normalizeNavigationLocationChanges(site uuid.UUID, locale string, changes []NavigationLocation) (string, []NavigationLocation, error) {
	if site == uuid.Nil || len(changes) > MaxNavigationLocations {
		return "", nil, ErrInvalid
	}
	locale, err := normalizeLocale(locale)
	if err != nil {
		return "", nil, err
	}
	seen := make(map[string]bool, len(changes))
	for _, change := range changes {
		if !content.ValidNavigationKey(change.Location) || (change.MenuKey != "" && !content.ValidNavigationKey(change.MenuKey)) || seen[change.Location] {
			return "", nil, ErrInvalid
		}
		if prior := change.ExpectedMenuKey; prior != nil && *prior != "" && !content.ValidNavigationKey(*prior) {
			return "", nil, ErrInvalid
		}
		seen[change.Location] = true
	}
	// Lock in location order so two writers of overlapping sets cannot deadlock.
	ordered := slices.SortedFunc(slices.Values(changes), func(a, b NavigationLocation) int { return strings.Compare(a.Location, b.Location) })
	return locale, ordered, nil
}

func (s *Store) AssignNavigationLocations(ctx context.Context, site uuid.UUID, locale string, changes []NavigationLocation) ([]NavigationLocation, error) {
	return s.AssignNavigationLocationsInGarden(ctx, site, uuid.Nil, locale, changes)
}

func (s *Store) AssignNavigationLocationsInGarden(ctx context.Context, site, gardenID uuid.UUID, locale string, changes []NavigationLocation) ([]NavigationLocation, error) {
	locale, ordered, err := normalizeNavigationLocationChanges(site, locale, changes)
	if err != nil {
		return nil, err
	}
	var result []NavigationLocation
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		slot, err := s.taxonomyGardenSlot(ctx, tx, site, gardenID, gardenID != uuid.Nil)
		if err != nil {
			return err
		}
		result, err = s.assignNavigationLocationsTx(ctx, tx, site, slot, locale, ordered)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) assignNavigationLocationsTx(ctx context.Context, tx *sql.Tx, site, gardenSlot uuid.UUID, locale string, ordered []NavigationLocation) ([]NavigationLocation, error) {
	share := " FOR SHARE"
	if s.engine != PostgreSQL {
		share = " LOCK IN SHARE MODE"
	}
	var changed []string
	for _, change := range ordered {
		var current string
		err := tx.QueryRowContext(ctx, s.bind("SELECT menu_key FROM navigation_locations WHERE site_id=? AND garden_id=? AND locale=? AND location=? FOR UPDATE"),
			s.id(site), s.id(gardenSlot), locale, change.Location).Scan(&current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		present := err == nil
		if present && current == change.MenuKey || !present && change.MenuKey == "" {
			continue
		}
		if change.ExpectedMenuKey != nil && current != *change.ExpectedMenuKey {
			return nil, ErrConflict
		}
		switch {
		case change.MenuKey == "":
			_, err = tx.ExecContext(ctx, s.bind("DELETE FROM navigation_locations WHERE site_id=? AND garden_id=? AND locale=? AND location=?"),
				s.id(site), s.id(gardenSlot), locale, change.Location)
		default:
			// Hold the menu until commit so a concurrent delete waits for the assignment.
			var version int64
			err = tx.QueryRowContext(ctx, s.bind("SELECT version FROM navigation_menus WHERE site_id=? AND garden_id=? AND locale=? AND menu_key=?"+share),
				s.id(site), s.id(gardenSlot), locale, change.MenuKey).Scan(&version)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrInvalid
			}
			if err != nil {
				return nil, err
			}
			if err = s.provisionPoint("navigation-locations:menu-locked"); err != nil {
				return nil, err
			}
			if present {
				_, err = tx.ExecContext(ctx, s.bind("UPDATE navigation_locations SET menu_key=? WHERE site_id=? AND garden_id=? AND locale=? AND location=?"),
					change.MenuKey, s.id(site), s.id(gardenSlot), locale, change.Location)
			} else {
				if err = s.provisionPoint("navigation-locations:before-first-insert"); err != nil {
					return nil, err
				}
				_, err = tx.ExecContext(ctx, s.bind("INSERT INTO navigation_locations(site_id,garden_id,locale,location,menu_key) VALUES (?,?,?,?,?)"),
					s.id(site), s.id(gardenSlot), locale, change.Location, change.MenuKey)
				if uniqueViolation(err) {
					return nil, ErrConflict
				}
			}
		}
		if err != nil {
			return nil, err
		}
		changed = append(changed, change.Location)
	}
	var count int
	if err := tx.QueryRowContext(ctx, s.bind("SELECT COUNT(*) FROM navigation_locations WHERE site_id=? AND garden_id=? AND locale=?"), s.id(site), s.id(gardenSlot), locale).Scan(&count); err != nil {
		return nil, err
	}
	if count > MaxNavigationLocations {
		return nil, ErrInvalid
	}
	if err := s.bumpNavigationScopes(ctx, tx, site, gardenSlot, locale, changed); err != nil {
		return nil, err
	}
	return s.readNavigationLocations(ctx, tx, site, gardenSlot, locale)
}

// navigationMenuForLocationInChain resolves which garden slot and menu key a theme
// location shows for a host's inheritance chain (own -> parent -> main).
func (s *Store) navigationMenuForLocationInChain(ctx context.Context, tx *sql.Tx, site uuid.UUID, slots []uuid.UUID, locale, location string) (uuid.UUID, string, error) {
	for _, slot := range slots {
		var key string
		err := tx.QueryRowContext(ctx, s.bind(navigationLocationSQL), s.id(site), s.id(slot), locale, location).Scan(&key)
		if err == nil {
			return slot, key, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return uuid.Nil, "", err
		}
		var exists bool
		err = tx.QueryRowContext(ctx, s.bind("SELECT EXISTS (SELECT 1 FROM navigation_menus WHERE site_id=? AND garden_id=? AND locale=? AND menu_key=?)"),
			s.id(site), s.id(slot), locale, location).Scan(&exists)
		if err != nil {
			return uuid.Nil, "", err
		}
		if exists {
			return slot, location, nil
		}
	}
	if len(slots) > 0 {
		return slots[0], location, nil
	}
	return uuid.Nil, location, nil
}

const navigationLocationSQL = "SELECT menu_key FROM navigation_locations WHERE site_id=? AND garden_id=? AND locale=? AND location=?"

// bumpNavigationMenu invalidates pages that show the menu, under its own key
// and under every theme location that shows it in that garden and locale.
func (s *Store) bumpNavigationMenu(ctx context.Context, tx *sql.Tx, site, gardenSlot uuid.UUID, locale, key string) error {
	locations, err := s.queryNavigationKeys(ctx, tx, "SELECT location FROM navigation_locations WHERE site_id=? AND garden_id=? AND locale=? AND menu_key=?",
		s.id(site), s.id(gardenSlot), locale, key)
	if err != nil {
		return err
	}
	return s.bumpNavigationScopes(ctx, tx, site, gardenSlot, locale, append(locations, key))
}

// bumpNavigationScopes increments, or starts at one, each navigation counter
// of the garden and locale, once and in key order.
func (s *Store) bumpNavigationScopes(ctx context.Context, tx *sql.Tx, site, gardenSlot uuid.UUID, locale string, keys []string) error {
	scopeKeys := make([]string, 0, len(keys))
	for _, key := range keys {
		scopeKeys = append(scopeKeys, gardenNavigationScopeKey(gardenSlot, locale, key))
	}
	return s.bumpNavigationScopeKeys(ctx, tx, site, scopeKeys)
}

func (s *Store) bumpNavigationScopeKeys(ctx context.Context, tx *sql.Tx, site uuid.UUID, scopeKeys []string) error {
	if len(scopeKeys) == 0 {
		return nil
	}
	bump := "INSERT INTO dependency_generations(site_id,scope,scope_key,generation) VALUES (?,'navigation',?,1)"
	if s.engine == PostgreSQL {
		bump += " ON CONFLICT(site_id,scope,scope_key) DO UPDATE SET generation=dependency_generations.generation+1"
	} else {
		bump += " ON DUPLICATE KEY UPDATE generation=generation+1"
	}
	for _, scopeKey := range slices.Compact(slices.Sorted(slices.Values(scopeKeys))) {
		if _, err := tx.ExecContext(ctx, s.bind(bump), s.id(site), scopeKey); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) queryNavigationKeys(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}
