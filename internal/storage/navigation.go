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

	"pressprout/internal/content"
)

const (
	// MaxNavigationEntries and MaxNavigationDepth apply to the whole tree
	// in both offline imports and versioned menu writes.
	MaxNavigationEntries = 100
	MaxNavigationDepth   = 4
	// MaxNavigationLabelRunes counts Unicode code points in a visible label.
	MaxNavigationLabelRunes = 160
	maxNavigationBytes      = 2 << 20
)

// NavigationEntry retains its editor-supplied label and sibling order. An
// article UUID follows the current route on each host. A term UUID follows
// its localized archive. URL is a literal link.
type NavigationEntry struct {
	Label     string            `json:"label"`
	ContentID *uuid.UUID        `json:"content_id,omitempty"`
	TermID    *uuid.UUID        `json:"term_id,omitempty"`
	URL       string            `json:"url,omitempty"`
	Group     bool              `json:"group,omitempty"`
	NewTab    bool              `json:"new_tab,omitempty"`
	Rel       string            `json:"rel,omitempty"`
	Title     string            `json:"title,omitempty"`
	Children  []NavigationEntry `json:"children,omitempty"`
}

// NavigationMenu is one locale's editable tree. Version is the optimistic
// write token and changes only when an operator saves the menu itself.
type NavigationMenu struct {
	Key     string            `json:"key"`
	Locale  string            `json:"locale"`
	Version int64             `json:"version"`
	Entries []NavigationEntry `json:"entries"`
}

// NavigationMenuSummary is sufficient to discover a saved menu without
// decoding its entry tree.
type NavigationMenuSummary struct {
	Key     string `json:"key"`
	Version int64  `json:"version"`
}

// ListNavigationMenus returns saved keys and versions in keyset order.
// The caller may request one extra summary to detect a continuation.
func (s *Store) ListNavigationMenus(ctx context.Context, site uuid.UUID, locale, after string, limit int) ([]NavigationMenuSummary, error) {
	if site == uuid.Nil || (after != "" && !content.ValidNavigationKey(after)) || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	locale, err := normalizeLocale(locale)
	if err != nil {
		return nil, err
	}
	query := "SELECT menu_key,version FROM navigation_menus WHERE site_id=? AND locale=?"
	args := []any{s.id(site), locale}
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
		if err := rows.Scan(&menu.Key, &menu.Version); err != nil {
			return nil, err
		}
		items = append(items, menu)
	}
	return items, rows.Err()
}

// NavigationMenu returns an empty version-zero menu for a valid unsaved key.
func (s *Store) NavigationMenu(ctx context.Context, site uuid.UUID, locale, key string) (NavigationMenu, error) {
	locale, err := navigationIdentity(site, locale, key)
	if err != nil {
		return NavigationMenu{}, err
	}
	return s.readNavigationMenu(ctx, s.db, site, locale, key)
}

func navigationIdentity(site uuid.UUID, locale, key string) (string, error) {
	if site == uuid.Nil || !content.ValidNavigationKey(key) {
		return "", ErrInvalid
	}
	return normalizeLocale(locale)
}

const readNavigationMenuSQL = "SELECT version,definition FROM navigation_menus WHERE site_id=? AND locale=? AND menu_key=?"

func (s *Store) readNavigationMenu(ctx context.Context, reader rowQueryer, site uuid.UUID, locale, key string) (NavigationMenu, error) {
	menu := NavigationMenu{Locale: locale, Key: key, Entries: []NavigationEntry{}}
	var raw []byte
	err := reader.QueryRowContext(ctx, s.bind(readNavigationMenuSQL), s.id(site), locale, key).Scan(&menu.Version, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return menu, nil
	}
	if err != nil {
		return NavigationMenu{}, err
	}
	if len(raw) > maxNavigationBytes || json.Unmarshal(raw, &menu.Entries) != nil || menu.Entries == nil {
		return NavigationMenu{}, fmt.Errorf("%w: stored navigation menu is invalid", ErrInvalid)
	}
	if _, err := navigationTargets(menu.Entries); err != nil {
		return NavigationMenu{}, err
	}
	return menu, nil
}

// SaveNavigationMenu atomically replaces one editorial menu, its reverse
// references and its public dependency generation. Expected zero creates.
func (s *Store) SaveNavigationMenu(ctx context.Context, site, actor uuid.UUID, locale, key string, expected int64, entries []NavigationEntry) (NavigationMenu, error) {
	locale, err := navigationIdentity(site, locale, key)
	if err != nil || actor == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return NavigationMenu{}, ErrInvalid
	}
	if entries == nil {
		entries = []NavigationEntry{}
	}
	targets, err := navigationTargets(entries)
	if err != nil {
		return NavigationMenu{}, err
	}
	raw, err := json.Marshal(entries)
	if err != nil || len(raw) > maxNavigationBytes {
		return NavigationMenu{}, ErrInvalid
	}
	result := NavigationMenu{Locale: locale, Key: key, Version: expected + 1, Entries: entries}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		// Publication holds its content lock while checking reverse links.
		// Claim incoming targets first so a concurrent first link sees either
		// the completed publication or a subsequent dependency invalidation.
		if err := s.lockNavigationTargets(ctx, tx, site, locale, targets.articles, "content_id",
			"FROM content_items WHERE site_id=? AND locale=?"); err != nil {
			return err
		}
		// Term registration takes the same logical term lock before changing
		// a localization and bumping the linked menu generations.
		if err := s.lockNavigationTargets(ctx, tx, site, locale, targets.terms, "t.term_id",
			`FROM taxonomy_terms t WHERE t.site_id=? AND EXISTS (SELECT 1 FROM taxonomy_localizations l
				WHERE l.site_id=t.site_id AND l.term_id=t.term_id AND l.locale=?)`); err != nil {
			return err
		}
		return s.replaceNavigationMenu(ctx, tx, site, actor, expected, result, raw, targets)
	})
	if err != nil {
		return NavigationMenu{}, err
	}
	return result, nil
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

func (s *Store) replaceNavigationMenu(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID, expected int64, menu NavigationMenu, definition []byte, targets navigationTargetIDs) error {
	key := []any{s.id(site), menu.Locale, menu.Key}
	var current int64
	err := tx.QueryRowContext(ctx, s.bind("SELECT version FROM navigation_menus WHERE site_id=? AND locale=? AND menu_key=? FOR UPDATE"), key...).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if current != expected {
		return ErrConflict
	}
	if current == 0 {
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO navigation_menus(site_id,locale,menu_key,version,definition) VALUES (?,?,?,?,?)"),
			append(key, menu.Version, string(definition))...)
		if uniqueViolation(err) {
			return ErrConflict
		}
	} else {
		_, err = tx.ExecContext(ctx, s.bind("UPDATE navigation_menus SET version=?,definition=? WHERE site_id=? AND locale=? AND menu_key=?"),
			append([]any{menu.Version, string(definition)}, key...)...)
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
	if _, err = tx.ExecContext(ctx, s.bind(`INSERT INTO navigation_menu_audit(site_id,locale,menu_key,version,actor_id,definition,created_at)
		VALUES (?,?,?,?,?,?,?)`), append(key, menu.Version, s.id(actor), string(definition), s.now().UTC().Truncate(time.Microsecond))...); err != nil {
		return err
	}
	bump := "INSERT INTO dependency_generations(site_id,scope,scope_key,generation) VALUES (?,'navigation',?,1)"
	if s.engine == PostgreSQL {
		bump += " ON CONFLICT(site_id,scope,scope_key) DO UPDATE SET generation=dependency_generations.generation+1"
	} else {
		bump += " ON DUPLICATE KEY UPDATE generation=generation+1"
	}
	_, err = tx.ExecContext(ctx, s.bind(bump), s.id(site), navigationScopeKey(menu.Locale, menu.Key))
	return err
}

func (s *Store) replaceNavigationTargets(ctx context.Context, tx *sql.Tx, key []any, targets []uuid.UUID, table, column string) error {
	if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM "+table+" WHERE site_id=? AND locale=? AND menu_key=?"), key...); err != nil {
		return err
	}
	if len(targets) == 0 {
		return nil
	}
	values := make([]any, 0, 4*len(targets))
	for _, id := range targets {
		values = append(values, key[0], s.id(id), key[1], key[2])
	}
	rows := strings.TrimSuffix(strings.Repeat("(?,?,?,?),", len(targets)), ",")
	_, err := tx.ExecContext(ctx, s.bind("INSERT INTO "+table+"(site_id,"+column+",locale,menu_key) VALUES "+rows), values...)
	return err
}

// ValidateNavigationEntries checks the portable tree and URL constraints.
// SaveNavigationMenu additionally locks and verifies local targets.
func ValidateNavigationEntries(entries []NavigationEntry) error {
	_, err := navigationTargets(entries)
	return err
}

type navigationTargetIDs struct {
	articles []uuid.UUID
	terms    []uuid.UUID
}

func navigationTargets(entries []NavigationEntry) (navigationTargetIDs, error) {
	articles := map[uuid.UUID]struct{}{}
	terms := map[uuid.UUID]struct{}{}
	count := 0
	var walk func([]NavigationEntry, int) error
	walk = func(entries []NavigationEntry, depth int) error {
		if len(entries) == 0 {
			return nil
		}
		if depth > MaxNavigationDepth || len(entries) > MaxNavigationEntries-count {
			return ErrInvalid
		}
		count += len(entries)
		for _, entry := range entries {
			if !validNavigationText(entry.Label) || (entry.Title != "" && !validNavigationText(entry.Title)) ||
				!content.ValidNavigationRel(entry.Rel, entry.NewTab) {
				return ErrInvalid
			}
			switch {
			case entry.Group:
				if entry.ContentID != nil || entry.TermID != nil || entry.URL != "" || entry.NewTab || entry.Rel != "" || entry.Title != "" ||
					len(entry.Children) == 0 {
					return ErrInvalid
				}
			case entry.ContentID == nil && entry.TermID == nil:
				if !navigationURL(entry.URL) {
					return ErrInvalid
				}
			case entry.ContentID != nil:
				if *entry.ContentID == uuid.Nil || entry.TermID != nil || entry.URL != "" {
					return ErrInvalid
				}
				articles[*entry.ContentID] = struct{}{}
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
	return navigationTargetIDs{articles: sortedNavigationIDs(articles), terms: sortedNavigationIDs(terms)}, nil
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
