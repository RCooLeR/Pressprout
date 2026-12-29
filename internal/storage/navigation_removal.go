package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"

	"github.com/google/uuid"
)

// withoutNavigationEntries removes every entry that matches and moves its
// children up into its place, as WordPress does when a menu item's target is
// deleted. A group left without children goes too, because a group exists
// only to hold links. It reports how many matching entries it removed.
func withoutNavigationEntries(entries []NavigationEntry, match func(NavigationEntry) bool) ([]NavigationEntry, int) {
	kept := make([]NavigationEntry, 0, len(entries))
	removed := 0
	for _, entry := range entries {
		children, n := withoutNavigationEntries(entry.Children, match)
		removed += n
		if match(entry) {
			removed++
			kept = append(kept, children...)
			continue
		}
		entry.Children = children
		if len(entry.Children) == 0 {
			entry.Children = nil
			if entry.Group {
				continue
			}
		}
		kept = append(kept, entry)
	}
	return kept, removed
}

// countNavigationEntries counts the entries that match, at any depth.
func countNavigationEntries(entries []NavigationEntry, match func(NavigationEntry) bool) int {
	count := 0
	for _, entry := range entries {
		if match(entry) {
			count++
		}
		count += countNavigationEntries(entry.Children, match)
	}
	return count
}

// navigationMenuRef names one saved menu by its garden slot, locale, and key.
type navigationMenuRef struct {
	gardenID uuid.UUID
	locale   string
	key      string
}

// linkedNavigationMenus lists the menus across all gardens whose reverse-reference
// table names the target, optionally only in one locale.
func (s *Store) linkedNavigationMenus(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, site uuid.UUID, table, column string, target uuid.UUID, locale string) ([]navigationMenuRef, error) {
	query := "SELECT garden_id,locale,menu_key FROM " + table + " WHERE site_id=? AND " + column + "=?"
	args := []any{s.id(site), s.id(target)}
	if locale != "" {
		query += " AND locale=?"
		args = append(args, locale)
	}
	rows, err := q.QueryContext(ctx, s.bind(query+" ORDER BY garden_id,locale,menu_key"), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var menus []navigationMenuRef
	for rows.Next() {
		var menu navigationMenuRef
		if err := rows.Scan(&menu.gardenID, &menu.locale, &menu.key); err != nil {
			return nil, err
		}
		menus = append(menus, menu)
	}
	return menus, rows.Err()
}

// removeNavigationTargets writes a new version of every linked menu without
// the entries that match. Each new version goes through the normal menu write:
// the menu audit records the actor and the definition, and the menu's public
// navigation generation advances. The caller holds the target's lock, so no
// new link to it can commit meanwhile. It reports the entries removed.
func (s *Store) removeNavigationTargets(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID, menus []navigationMenuRef, match func(NavigationEntry) bool) (int, error) {
	return s.rewriteNavigationTargets(ctx, tx, site, actor, menus, func(entries []NavigationEntry) ([]NavigationEntry, int) {
		return withoutNavigationEntries(entries, match)
	})
}

func (s *Store) rewriteNavigationTargets(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID, menus []navigationMenuRef, rewrite func([]NavigationEntry) ([]NavigationEntry, int)) (int, error) {
	removed := 0
	for _, ref := range menus {
		var version int64
		var raw []byte
		err := tx.QueryRowContext(ctx, s.bind(readNavigationMenuSQL+" FOR UPDATE"), s.id(site), s.id(ref.gardenID), ref.locale, ref.key).Scan(&version, new(string), new(bool), &raw)
		if err != nil {
			return removed, err
		}
		var entries []NavigationEntry
		maxReadBytes := max(maxNavigationBytes, maxMenuItemsCeiling*4096)
		if len(raw) > maxReadBytes || json.Unmarshal(raw, &entries) != nil {
			return removed, fmt.Errorf("%w: stored navigation menu is invalid", ErrInvalid)
		}
		kept, n := rewrite(entries)
		if n == 0 {
			continue
		}
		if version == math.MaxInt64 {
			return removed, ErrInvalid
		}
		targets, err := navigationTargetsWithLimits(kept, maxMenuItemsCeiling, maxMenuDepthCeiling)
		if err != nil {
			return removed, err
		}
		definition, err := json.Marshal(kept)
		if err != nil {
			return removed, err
		}
		menu := NavigationMenu{GardenID: ref.gardenID, Locale: ref.locale, Key: ref.key, Entries: kept}
		if err := s.replaceNavigationMenu(ctx, tx, site, ref.gardenID, actor, version, nil, &menu, definition, targets); err != nil {
			return removed, err
		}
		removed += n
	}
	return removed, nil
}
