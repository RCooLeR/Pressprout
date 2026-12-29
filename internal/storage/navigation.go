package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const (
	// MaxNavigationEntries and MaxNavigationDepth apply to the whole tree
	// in both offline imports and versioned menu writes.
	MaxNavigationEntries = 300
	MaxNavigationDepth   = 4
	// MaxNavigationLabelRunes counts Unicode code points in a visible label,
	// a title attribute or a menu name.
	MaxNavigationLabelRunes = 160
	maxNavigationBytes      = 2 << 20
	maxNavigationQueryBytes = 512
	maxMenuItemsCeiling     = 2000
	maxMenuDepthCeiling     = 8
)

// NavigationEntry retains its editor-supplied label and sibling order. An
// article UUID follows the current route on each host. A term UUID follows
// its localized archive. URL is a literal link. Query is an optional query
// string (e.g. "?edition=2026") appended to an article or term destination.
type NavigationEntry struct {
	Label                 string     `json:"label"`
	ContentID             *uuid.UUID `json:"content_id,omitempty"`
	FallbackDefaultLocale bool       `json:"fallback_default_locale,omitempty"`
	TermID                *uuid.UUID `json:"term_id,omitempty"`
	Query                 string     `json:"query,omitempty"`
	URL                   string     `json:"url,omitempty"`
	Group                 bool       `json:"group,omitempty"`
	NewTab                bool       `json:"new_tab,omitempty"`
	Rel                   string     `json:"rel,omitempty"`
	Title                 string     `json:"title,omitempty"`
	// Class is the item's CSS class tokens, as content.ValidNavigationClass accepts.
	Class    string            `json:"class,omitempty"`
	Children []NavigationEntry `json:"children,omitempty"`
}

// NavigationMenu is one locale's editable tree. Version is the optimistic
// write token and changes only when an operator saves the menu itself. Name
// is the editor's label for the menu; the key stays its permanent identity.
// Public exposes the menu by key at /_pressprout/api/v1/navigation?menu=<key>.
type NavigationMenu struct {
	GardenID uuid.UUID         `json:"garden_id,omitzero"`
	Key      string            `json:"key"`
	Locale   string            `json:"locale"`
	Name     string            `json:"name"`
	Public   bool              `json:"public,omitempty"`
	Version  int64             `json:"version"`
	Entries  []NavigationEntry `json:"entries"`
}

// NavigationMenuSummary is sufficient to discover a saved menu without
// decoding its entry tree.
type NavigationMenuSummary struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Public  bool   `json:"public,omitempty"`
	Version int64  `json:"version"`
}

// ListNavigationMenus returns saved keys and versions in the main garden.
func (s *Store) ListNavigationMenus(ctx context.Context, site uuid.UUID, locale, after string, limit int) ([]NavigationMenuSummary, error) {
	return s.ListNavigationMenusInGarden(ctx, site, uuid.Nil, locale, after, limit)
}

// ListNavigationMenusInGarden returns saved keys and versions in one garden (uuid.Nil selects main).
func (s *Store) ListNavigationMenusInGarden(ctx context.Context, site, gardenID uuid.UUID, locale, after string, limit int) ([]NavigationMenuSummary, error) {
	if site == uuid.Nil || (after != "" && !content.ValidNavigationKey(after)) || limit < 1 || limit > 101 {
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
	query := "SELECT menu_key,name,public_api,version FROM navigation_menus WHERE site_id=? AND garden_id=? AND locale=?"
	args := []any{s.id(site), s.id(slot), locale}
	if after != "" {
		query += " AND menu_key>?"
		args = append(args, after)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY menu_key LIMIT ?"), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]NavigationMenuSummary, 0, limit)
	for rows.Next() {
		var menu NavigationMenuSummary
		if err := rows.Scan(&menu.Key, &menu.Name, &menu.Public, &menu.Version); err != nil {
			return nil, err
		}
		items = append(items, menu)
	}
	return items, rows.Err()
}

// NavigationMenu returns an empty version-zero menu for a valid unsaved key in the main garden.
func (s *Store) NavigationMenu(ctx context.Context, site uuid.UUID, locale, key string) (NavigationMenu, error) {
	return s.NavigationMenuInGarden(ctx, site, uuid.Nil, locale, key)
}

// NavigationMenuInGarden returns one menu in the named garden (uuid.Nil selects main).
func (s *Store) NavigationMenuInGarden(ctx context.Context, site, gardenID uuid.UUID, locale, key string) (NavigationMenu, error) {
	locale, err := navigationIdentity(site, locale, key)
	if err != nil {
		return NavigationMenu{}, err
	}
	slot, err := s.taxonomyGardenSlot(ctx, s.db, site, gardenID, gardenID != uuid.Nil)
	if err != nil {
		return NavigationMenu{}, err
	}
	return s.readNavigationMenu(ctx, s.db, site, slot, locale, key)
}

func navigationIdentity(site uuid.UUID, locale, key string) (string, error) {
	if site == uuid.Nil || !content.ValidNavigationKey(key) {
		return "", ErrInvalid
	}
	return normalizeLocale(locale)
}

const readNavigationMenuSQL = "SELECT version,name,public_api,definition FROM navigation_menus WHERE site_id=? AND garden_id=? AND locale=? AND menu_key=?"

func (s *Store) readNavigationMenu(ctx context.Context, reader rowQueryer, site, gardenSlot uuid.UUID, locale, key string) (NavigationMenu, error) {
	menu := NavigationMenu{GardenID: gardenSlot, Locale: locale, Key: key, Entries: []NavigationEntry{}}
	var raw []byte
	err := reader.QueryRowContext(ctx, s.bind(readNavigationMenuSQL), s.id(site), s.id(gardenSlot), locale, key).Scan(&menu.Version, &menu.Name, &menu.Public, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return menu, nil
	}
	if err != nil {
		return NavigationMenu{}, err
	}
	maxReadBytes := max(maxNavigationBytes, maxMenuItemsCeiling*4096)
	if len(raw) > maxReadBytes || json.Unmarshal(raw, &menu.Entries) != nil || menu.Entries == nil {
		return NavigationMenu{}, fmt.Errorf("%w: stored navigation menu is invalid", ErrInvalid)
	}
	if _, err := navigationTargetsWithLimits(menu.Entries, maxMenuItemsCeiling, maxMenuDepthCeiling); err != nil {
		return NavigationMenu{}, err
	}
	return menu, nil
}

// SaveNavigationMenu atomically replaces one editorial menu in the main garden.
func (s *Store) SaveNavigationMenu(ctx context.Context, site, actor uuid.UUID, locale, key string, expected int64, entries []NavigationEntry) (NavigationMenu, error) {
	return s.saveNavigationMenu(ctx, site, uuid.Nil, actor, locale, key, expected, entries, nil, nil)
}

// SaveNavigationMenuInGarden atomically replaces one editorial menu in gardenID (uuid.Nil selects main).
func (s *Store) SaveNavigationMenuInGarden(ctx context.Context, site, gardenID, actor uuid.UUID, locale, key string, expected int64, entries []NavigationEntry) (NavigationMenu, error) {
	return s.saveNavigationMenu(ctx, site, gardenID, actor, locale, key, expected, entries, nil, nil)
}

// SaveNamedNavigationMenu is SaveNavigationMenu that also sets the menu's name in the main garden.
func (s *Store) SaveNamedNavigationMenu(ctx context.Context, site, actor uuid.UUID, locale, key string, expected int64, name string, entries []NavigationEntry) (NavigationMenu, error) {
	return s.saveNavigationMenu(ctx, site, uuid.Nil, actor, locale, key, expected, entries, &name, nil)
}

// SaveNamedNavigationMenuInGarden saves a named navigation menu inside gardenID (uuid.Nil selects main).
func (s *Store) SaveNamedNavigationMenuInGarden(ctx context.Context, site, gardenID, actor uuid.UUID, locale, key string, expected int64, name string, entries []NavigationEntry) (NavigationMenu, error) {
	return s.saveNavigationMenu(ctx, site, gardenID, actor, locale, key, expected, entries, &name, nil)
}

// SaveNavigationMenuWithOptionsInGarden saves a menu inside gardenID with optional name and public API exposure.
func (s *Store) SaveNavigationMenuWithOptionsInGarden(ctx context.Context, site, gardenID, actor uuid.UUID, locale, key string, expected int64, name *string, publicAPI *bool, entries []NavigationEntry) (NavigationMenu, error) {
	return s.saveNavigationMenu(ctx, site, gardenID, actor, locale, key, expected, entries, name, publicAPI)
}

// ValidNavigationMenuName accepts an empty name or one plain-text line of at
// most MaxNavigationLabelRunes code points.
func ValidNavigationMenuName(name string) bool { return name == "" || validNavigationText(name) }

func (s *Store) saveNavigationMenu(ctx context.Context, site, gardenID, actor uuid.UUID, locale, key string, expected int64, entries []NavigationEntry, name *string, publicAPI *bool) (NavigationMenu, error) {
	locale, err := navigationIdentity(site, locale, key)
	if err != nil || actor == uuid.Nil || expected < 0 || expected == math.MaxInt64 || (name != nil && !ValidNavigationMenuName(*name)) {
		return NavigationMenu{}, ErrInvalid
	}
	if entries == nil {
		entries = []NavigationEntry{}
	}
	limits := s.Limits()
	targets, err := navigationTargetsWithLimits(entries, limits.MaxMenuItems, limits.MaxMenuDepth)
	if err != nil {
		return NavigationMenu{}, err
	}
	maxBytes := max(maxNavigationBytes, limits.MaxMenuItems*4096)
	raw, err := json.Marshal(entries)
	if err != nil || len(raw) > maxBytes {
		return NavigationMenu{}, ErrInvalid
	}
	var result NavigationMenu
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		slot, err := s.taxonomyGardenSlot(ctx, tx, site, gardenID, gardenID != uuid.Nil)
		if err != nil {
			return err
		}
		result = NavigationMenu{GardenID: slot, Locale: locale, Key: key, Entries: entries}
		// Publication holds its content lock while checking reverse links.
		// Claim incoming targets first so a concurrent first link sees either
		// the completed publication or a subsequent dependency invalidation.
		if err := s.lockNavigationArticleTargets(ctx, tx, site, locale, targets.articles, targets.strictArticles); err != nil {
			return err
		}
		// Term registration takes the same logical term lock before changing
		// a localization and bumping the linked menu generations.
		if err := s.lockNavigationTargets(ctx, tx, site, locale, targets.terms, "t.term_id",
			`FROM taxonomy_terms t WHERE t.site_id=? AND EXISTS (SELECT 1 FROM taxonomy_localizations l
				WHERE l.site_id=t.site_id AND l.term_id=t.term_id AND l.locale=?)`); err != nil {
			return err
		}
		return s.replaceNavigationMenuWithPublic(ctx, tx, site, slot, actor, expected, name, publicAPI, &result, raw, targets)
	})
	if err != nil {
		return NavigationMenu{}, err
	}
	return result, nil
}

func (s *Store) lockNavigationArticleTargets(ctx context.Context, tx *sql.Tx, site uuid.UUID, locale string, ids []uuid.UUID, strict map[uuid.UUID]bool) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]any, 0, len(ids)+1)
	args = append(args, s.id(site))
	for _, id := range ids {
		args = append(args, s.id(id))
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	query := "SELECT content_id,locale FROM content_items WHERE site_id=? AND content_id IN (" + placeholders + ") ORDER BY content_id FOR UPDATE"
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id uuid.UUID
		var itemLocale string
		if err := rows.Scan(&id, &itemLocale); err != nil {
			return err
		}
		if strict[id] && itemLocale != locale {
			return ErrInvalid
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != len(ids) {
		return ErrInvalid
	}
	return nil
}

func (s *Store) lockNavigationTargets(ctx context.Context, tx *sql.Tx, site uuid.UUID, locale string, ids []uuid.UUID, column, from string) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]any, 0, len(ids)+2)
	args = append(args, s.id(site), locale)
	for _, id := range ids {
		args = append(args, s.id(id))
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	query := "SELECT " + column + " " + from + " AND " + column + " IN (" + placeholders + ") ORDER BY " + column + " FOR UPDATE"
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != len(ids) {
		return ErrInvalid
	}
	return nil
}

func (s *Store) replaceNavigationMenu(ctx context.Context, tx *sql.Tx, site, gardenSlot, actor uuid.UUID, expected int64, name *string, menu *NavigationMenu, definition []byte, targets navigationTargetIDs) error {
	return s.replaceNavigationMenuWithPublic(ctx, tx, site, gardenSlot, actor, expected, name, nil, menu, definition, targets)
}

func (s *Store) replaceNavigationMenuWithPublic(ctx context.Context, tx *sql.Tx, site, gardenSlot, actor uuid.UUID, expected int64, name *string, publicAPI *bool, menu *NavigationMenu, definition []byte, targets navigationTargetIDs) error {
	key := []any{s.id(site), s.id(gardenSlot), menu.Locale, menu.Key}
	var current int64
	err := tx.QueryRowContext(ctx, s.bind("SELECT version,name,public_api FROM navigation_menus WHERE site_id=? AND garden_id=? AND locale=? AND menu_key=? FOR UPDATE"), key...).Scan(&current, &menu.Name, &menu.Public)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if current != expected {
		return ErrConflict
	}
	if name != nil {
		menu.Name = *name
	}
	if publicAPI != nil {
		menu.Public = *publicAPI
	}
	if current == 0 {
		// A deleted menu's key keeps its audit history: continue its versions so a
		// new menu under the same key never reuses an audited version.
		var audited int64
		if err := tx.QueryRowContext(ctx, s.bind("SELECT COALESCE(MAX(version),0) FROM navigation_menu_audit WHERE site_id=? AND garden_id=? AND locale=? AND menu_key=?"),
			key...).Scan(&audited); err != nil {
			return err
		}
		if audited == math.MaxInt64 {
			return ErrInvalid
		}
		if err := s.provisionPoint("navigation:before-first-insert"); err != nil {
			return err
		}
		menu.Version = audited + 1
		query := "INSERT INTO navigation_menus(site_id,garden_id,locale,menu_key,version,definition,name,public_api) VALUES (?,?,?,?,?,?,?,?)"
		if s.engine == PostgreSQL {
			query += " ON CONFLICT(site_id,garden_id,locale,menu_key) DO NOTHING"
		}
		var inserted sql.Result
		inserted, err = tx.ExecContext(ctx, s.bind(query), append(key, menu.Version, string(definition), menu.Name, menu.Public)...)
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err == nil {
			count, countErr := inserted.RowsAffected()
			if countErr != nil {
				return countErr
			}
			if count == 0 {
				return ErrConflict
			}
		}
	} else {
		menu.Version = current + 1
		_, err = tx.ExecContext(ctx, s.bind("UPDATE navigation_menus SET version=?,definition=?,name=?,public_api=? WHERE site_id=? AND garden_id=? AND locale=? AND menu_key=?"),
			append([]any{menu.Version, string(definition), menu.Name, menu.Public}, key...)...)
	}
	if err != nil {
		return err
	}
	if err := s.replaceNavigationTargets(ctx, tx, key, targets.articles, "navigation_menu_targets", "content_id"); err != nil {
		return err
	}
	if err := s.replaceNavigationTargets(ctx, tx, key, targets.terms, "navigation_menu_term_targets", "term_id"); err != nil {
		return err
	}
	if err := s.auditNavigationMenu(ctx, tx, key, menu.Version, actor, string(definition)); err != nil {
		return err
	}
	return s.bumpNavigationMenu(ctx, tx, site, gardenSlot, menu.Locale, menu.Key)
}

func (s *Store) auditNavigationMenu(ctx context.Context, tx *sql.Tx, key []any, version int64, actor uuid.UUID, definition string) error {
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO navigation_menu_audit(site_id,garden_id,locale,menu_key,version,actor_id,definition,created_at)
		VALUES (?,?,?,?,?,?,?,?)`), append(key, version, s.id(actor), definition, s.now().UTC().Truncate(time.Microsecond))...)
	return err
}

// NavigationMenuHistoryEntry is one saved snapshot recorded in navigation_menu_audit.
type NavigationMenuHistoryEntry struct {
	Version   int64             `json:"version"`
	ActorID   uuid.UUID         `json:"actor_id"`
	CreatedAt time.Time         `json:"created_at"`
	Entries   []NavigationEntry `json:"entries"`
}

// ListNavigationMenuHistoryInGarden returns saved versions of a menu in reverse
// chronological order from navigation_menu_audit.
func (s *Store) ListNavigationMenuHistoryInGarden(ctx context.Context, site, gardenID uuid.UUID, locale, key string, limit int) ([]NavigationMenuHistoryEntry, error) {
	locale, err := navigationIdentity(site, locale, key)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	gardenSlot, err := s.taxonomyGardenSlot(ctx, s.db, site, gardenID, gardenID != uuid.Nil)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT version,actor_id,definition,created_at
		FROM navigation_menu_audit
		WHERE site_id=? AND garden_id=? AND locale=? AND menu_key=?
		ORDER BY version DESC LIMIT ?`), s.id(site), s.id(gardenSlot), locale, key, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NavigationMenuHistoryEntry{}
	for rows.Next() {
		var entry NavigationMenuHistoryEntry
		var raw []byte
		if err := rows.Scan(&entry.Version, &entry.ActorID, &raw, &entry.CreatedAt); err != nil {
			return nil, err
		}
		entry.CreatedAt = entry.CreatedAt.UTC()
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &entry.Entries); err != nil {
				return nil, err
			}
		}
		if entry.Entries == nil {
			entry.Entries = []NavigationEntry{}
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

// RestoreNavigationMenuVersionInGarden loads a historical snapshot from
// navigation_menu_audit and saves it as a new menu version (preserving append-only history).
func (s *Store) RestoreNavigationMenuVersionInGarden(ctx context.Context, site, gardenID, actor uuid.UUID, locale, key string, expectedVersion, targetVersion int64) (NavigationMenu, error) {
	locale, err := navigationIdentity(site, locale, key)
	if err != nil || actor == uuid.Nil || expectedVersion < 0 || targetVersion < 1 {
		return NavigationMenu{}, ErrInvalid
	}
	gardenSlot, err := s.taxonomyGardenSlot(ctx, s.db, site, gardenID, gardenID != uuid.Nil)
	if err != nil {
		return NavigationMenu{}, err
	}
	var raw []byte
	err = s.db.QueryRowContext(ctx, s.bind(`SELECT definition FROM navigation_menu_audit
		WHERE site_id=? AND garden_id=? AND locale=? AND menu_key=? AND version=?`),
		s.id(site), s.id(gardenSlot), locale, key, targetVersion).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return NavigationMenu{}, ErrNotFound
	}
	if err != nil {
		return NavigationMenu{}, err
	}
	var entries []NavigationEntry
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &entries); err != nil {
			return NavigationMenu{}, err
		}
	}
	if entries == nil {
		entries = []NavigationEntry{}
	}
	return s.SaveNavigationMenuWithOptionsInGarden(ctx, site, gardenID, actor, locale, key, expectedVersion, nil, nil, entries)
}

func (s *Store) replaceNavigationTargets(ctx context.Context, tx *sql.Tx, key []any, targets []uuid.UUID, table, column string) error {
	if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM "+table+" WHERE site_id=? AND garden_id=? AND locale=? AND menu_key=?"), key...); err != nil {
		return err
	}
	if len(targets) == 0 {
		return nil
	}
	values := make([]any, 0, 5*len(targets))
	for _, id := range targets {
		values = append(values, key[0], s.id(id), key[1], key[2], key[3])
	}
	rows := strings.TrimSuffix(strings.Repeat("(?,?,?,?,?),", len(targets)), ",")
	_, err := tx.ExecContext(ctx, s.bind("INSERT INTO "+table+"(site_id,"+column+",garden_id,locale,menu_key) VALUES "+rows), values...)
	return err
}

// ValidateNavigationEntries checks the portable tree and URL constraints.
// SaveNavigationMenu additionally locks and verifies local targets.
func ValidateNavigationEntries(entries []NavigationEntry) error {
	_, err := navigationTargets(entries)
	return err
}

// ValidateNavigationEntriesWithLimits checks portable navigation tree constraints
// using caller-specified item and depth limits.
func ValidateNavigationEntriesWithLimits(entries []NavigationEntry, maxEntries, maxDepth int) error {
	_, err := navigationTargetsWithLimits(entries, maxEntries, maxDepth)
	return err
}

type navigationTargetIDs struct {
	articles       []uuid.UUID
	strictArticles map[uuid.UUID]bool
	terms          []uuid.UUID
}

func navigationTargets(entries []NavigationEntry) (navigationTargetIDs, error) {
	return navigationTargetsWithLimits(entries, MaxNavigationEntries, MaxNavigationDepth)
}

func navigationTargetsWithLimits(entries []NavigationEntry, maxEntries, maxDepth int) (navigationTargetIDs, error) {
	if maxEntries <= 0 {
		maxEntries = MaxNavigationEntries
	}
	if maxDepth <= 0 {
		maxDepth = MaxNavigationDepth
	}
	articles := map[uuid.UUID]struct{}{}
	strictArticles := map[uuid.UUID]bool{}
	terms := map[uuid.UUID]struct{}{}
	count := 0
	var walk func([]NavigationEntry, int) error
	walk = func(entries []NavigationEntry, depth int) error {
		if len(entries) == 0 {
			return nil
		}
		if depth > maxDepth || len(entries) > maxEntries-count {
			return ErrInvalid
		}
		count += len(entries)
		for _, entry := range entries {
			if !validNavigationText(entry.Label) || (entry.Title != "" && !validNavigationText(entry.Title)) ||
				!content.ValidNavigationRel(entry.Rel, entry.NewTab) || !content.ValidNavigationClass(entry.Class) {
				return ErrInvalid
			}
			if entry.FallbackDefaultLocale && entry.ContentID == nil {
				return ErrInvalid
			}
			if entry.Query != "" && !validNavigationQuery(entry.Query) {
				return ErrInvalid
			}
			switch {
			case entry.Group:
				if entry.ContentID != nil || entry.TermID != nil || entry.URL != "" || entry.Query != "" || entry.NewTab || entry.Rel != "" || entry.Title != "" ||
					len(entry.Children) == 0 {
					return ErrInvalid
				}
			case entry.ContentID == nil && entry.TermID == nil:
				if entry.Query != "" || !navigationURL(entry.URL) {
					return ErrInvalid
				}
			case entry.ContentID != nil:
				if *entry.ContentID == uuid.Nil || entry.TermID != nil || entry.URL != "" {
					return ErrInvalid
				}
				articles[*entry.ContentID] = struct{}{}
				if !entry.FallbackDefaultLocale {
					strictArticles[*entry.ContentID] = true
				}
			default:
				if *entry.TermID == uuid.Nil || entry.URL != "" {
					return ErrInvalid
				}
				terms[*entry.TermID] = struct{}{}
			}
			if err := walk(entry.Children, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(entries, 1); err != nil {
		return navigationTargetIDs{}, err
	}
	return navigationTargetIDs{articles: sortedNavigationIDs(articles), strictArticles: strictArticles, terms: sortedNavigationIDs(terms)}, nil
}

func sortedNavigationIDs(targets map[uuid.UUID]struct{}) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(targets))
	for id := range targets {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return ids
}

func validNavigationText(value string) bool {
	return strings.TrimSpace(value) != "" && utf8.RuneCountInString(value) <= MaxNavigationLabelRunes &&
		utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}

// validNavigationQuery accepts an optional "?key=value&..." query suffix for
// article or term links without fragments, whitespace, or control characters.
func validNavigationQuery(raw string) bool {
	if raw == "" {
		return true
	}
	if len(raw) > maxNavigationQueryBytes || !strings.HasPrefix(raw, "?") || len(raw) == 1 ||
		!utf8.ValidString(raw) || strings.ContainsAny(raw, "# \t\r\n\\") || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return false
	}
	decoded, err := url.QueryUnescape(raw[1:])
	return err == nil && utf8.ValidString(decoded) && strings.IndexFunc(decoded, unicode.IsControl) < 0
}

func navigationURL(raw string) bool {
	if !content.AllowedRichTextLink(raw) || !utf8.ValidString(raw) {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || strings.ContainsAny(parsed.Host, "%\\") ||
		strings.HasSuffix(parsed.Host, ":") || strings.ContainsRune(parsed.Path, '\\') ||
		strings.IndexFunc(parsed.Path+parsed.Fragment, unicode.IsControl) >= 0 {
		return false
	}
	query, err := url.QueryUnescape(parsed.RawQuery)
	if err != nil || strings.IndexFunc(query, unicode.IsControl) >= 0 {
		return false
	}
	// Section links refer to the document where the menu is rendered. A
	// root-relative custom URL may also point to a filtered or paged archive.
	if strings.HasPrefix(raw, "#") {
		return raw == "#" || parsed.Fragment != ""
	}
	if strings.HasPrefix(raw, "/") {
		path := raw
		if suffix := strings.IndexAny(raw, "?#"); suffix >= 0 {
			path = raw[:suffix]
		}
		decoded, err := normalizePath(path)
		return err == nil && (&url.URL{Path: decoded}).EscapedPath() == path
	}
	if parsed.Scheme != "https" {
		return false
	}
	if port := parsed.Port(); port != "" {
		value, err := strconv.ParseUint(port, 10, 16)
		return err == nil && value != 0
	}
	return true
}
