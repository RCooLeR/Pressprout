package storage

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// maxAddressConflicts bounds how many addresses a refusal lists.
const maxAddressConflicts = 100

// absorbedRoute is an old address of a page that moved into a garden before the
// garden took over that address. It becomes an address of the garden, or goes
// when the page itself or the start page of the garden answers there.
type absorbedRoute struct {
	from, to   string
	fromGarden uuid.UUID
	garden     uuid.UUID
	drop       bool
}

// AddressInUseError refuses an address for a garden and lists what the garden
// would hide there.
type AddressInUseError struct {
	Address string
	// Conflicts describes at most maxAddressConflicts of the Total addresses.
	Conflicts []string
	Total     int
}

func (e *AddressInUseError) Unwrap() error { return ErrConflict }

// Error names as many addresses as RefusalReason passes on.
func (e *AddressInUseError) Error() string {
	text := fmt.Sprintf("%s: address %s is in use. Move or remove first: ", ErrConflict, e.Address)
	named := 0
	for _, conflict := range e.Conflicts {
		if named > 0 && len(text)+len(conflict) > maxRefusalReasonBytes-40 {
			break
		}
		if named > 0 {
			text += "; "
		}
		text += conflict
		named++
	}
	if more := e.Total - named; more > 0 {
		text += fmt.Sprintf("; and %d more", more)
	}
	return text
}

func (e *AddressInUseError) add(format string, args ...any) {
	e.Total++
	if len(e.Conflicts) < maxAddressConflicts {
		e.Conflicts = append(e.Conflicts, fmt.Sprintf(format, args...))
	}
}

// gardenAddressRoutes checks the pages, redirects and redirect rules of the
// parent garden at or below segment. A redirect to a page of the garden that
// takes the address does not stand in its way: it is returned to be absorbed.
// Everything else would disappear behind the garden, so it is named instead.
func (s *Store) gardenAddressRoutes(ctx context.Context, tx *sql.Tx, site, garden, parent uuid.UUID, segment string) ([]absorbedRoute, error) {
	parentLayout, err := s.languageLayout(ctx, tx, site, parent)
	if err != nil {
		return nil, err
	}
	conflicts := &AddressInUseError{Address: "/" + segment}
	type oldRoute struct {
		path      string
		content   uuid.UUID
		canonical bool
		// host and home describe the live edition behind a redirect.
		host uuid.NullUUID
		live sql.NullString
	}
	var moved []oldRoute
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT r.normalized_path,r.content_id,r.kind,p.host_id,p.canonical_path FROM routes r
		LEFT JOIN published_items p ON p.site_id=r.site_id AND p.content_id=r.content_id
		WHERE r.site_id=? AND r.host_id=? ORDER BY r.normalized_path`), s.id(site), s.id(parent))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var route oldRoute
		var kind string
		if err := rows.Scan(&route.path, &route.content, &kind, &route.host, &route.live); err != nil {
			return nil, err
		}
		if !insidePathClaimedBySegment(route.path, segment, parentLayout) {
			continue
		}
		switch {
		case kind == "canonical":
			conflicts.add("page %s", route.path)
		case garden == uuid.Nil || !route.host.Valid || route.host.UUID != garden:
			conflicts.add("redirect %s", route.path)
		default:
			moved = append(moved, route)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	var absorbed []absorbedRoute
	if len(moved) > 0 {
		layout, err := s.languageLayout(ctx, tx, site, garden)
		if err != nil {
			return nil, err
		}
		homes, err := s.gardenHomePages(ctx, tx, site, garden)
		if err != nil {
			return nil, err
		}
		claimed := make(map[string]uuid.UUID, len(moved))
		for _, route := range moved {
			to, ok := absorbedPath(route.path, segment, parentLayout, layout)
			if !ok {
				conflicts.add("redirect %s, whose language has another address in the garden", route.path)
				continue
			}
			next := absorbedRoute{from: route.path, to: to, fromGarden: parent, garden: garden}
			if locale, rest := layout.LocaleOf(to); rest == "/" {
				// The start page of the garden answers at this address.
				if homes[locale] != route.content && route.live.String != to {
					conflicts.add("redirect %s, whose page is not the start page of the garden", route.path)
					continue
				}
				next.drop = true
				absorbed = append(absorbed, next)
				continue
			}
			if owner, taken := claimed[to]; taken && owner != route.content {
				conflicts.add("redirect %s, which would share %s with another page", route.path, to)
				continue
			}
			problem, err := s.checkTargetGardenPathConflictTx(ctx, tx, site, garden, route.content, to)
			if err != nil {
				return nil, err
			}
			if problem != "" {
				conflicts.add("redirect %s (%s)", route.path, strings.TrimSuffix(problem, "."))
				continue
			}
			_, repeated := claimed[to]
			exists := repeated
			if !exists {
				if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM routes WHERE site_id=? AND host_id=? AND normalized_path=?)`),
					s.id(site), s.id(garden), to).Scan(&exists); err != nil {
					return nil, err
				}
			}
			claimed[to], next.drop = route.content, exists
			absorbed = append(absorbed, next)
		}
	}

	for _, rules := range []struct{ query, name string }{
		{`SELECT source_prefix FROM pattern_redirects WHERE site_id=? AND host_id=? AND active=TRUE ORDER BY source_prefix`, "prefix redirect %s/*"},
		{`SELECT source_path FROM external_redirects WHERE site_id=? AND host_id=? AND active=TRUE ORDER BY source_path`, "redirect rule %s"},
	} {
		sources, err := s.readStrings(ctx, tx, rules.query, s.id(site), s.id(parent))
		if err != nil {
			return nil, err
		}
		for _, source := range sources {
			if insidePathClaimedBySegment(source, segment, parentLayout) {
				conflicts.add(rules.name, source)
			}
		}
	}
	if conflicts.Total > 0 {
		return nil, conflicts
	}
	return absorbed, nil
}

// absorbedPath turns an address of the parent garden at or below segment into
// the path that a request for it has inside the garden at that segment.
func absorbedPath(path, segment string, parent, garden LanguageLayout) (string, bool) {
	first, rest, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if first == segment {
		// The parent's default language has no code in the address. Inside the
		// garden the rest must not read as another language.
		next, _, _ := strings.Cut(rest, "/")
		if next != garden.Default && slices.Contains(garden.Locales, next) {
			return "", false
		}
		return "/" + rest, true
	}
	locale := first
	second, rest, _ := strings.Cut(rest, "/")
	if second != segment || !slices.Contains(garden.Locales, locale) {
		return "", false
	}
	code := func(layout LanguageLayout) string {
		if short := layout.Codes[locale]; short != "" {
			return short
		}
		return locale
	}
	if old := code(parent); old != locale && old != code(garden) && !slices.Contains(garden.FormerCodes[locale], old) {
		return "", false
	}
	if locale != garden.Default {
		return "/" + strings.TrimSuffix(locale+"/"+rest, "/"), true
	}
	return "/" + rest, true
}

// gardenHomePages lists the page that each language of a garden starts with.
func (s *Store) gardenHomePages(ctx context.Context, tx *sql.Tx, site, garden uuid.UUID) (map[string]uuid.UUID, error) {
	settings, err := s.readReadingSettings(ctx, tx, site, garden, false)
	if err != nil {
		return nil, err
	}
	homes := make(map[string]uuid.UUID)
	for _, locale := range settings.Locales {
		if locale.ContentID != nil {
			homes[locale.Locale] = *locale.ContentID
		}
	}
	return homes, nil
}

func (s *Store) readStrings(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

// absorbRoutes hands the old addresses of moved pages to their garden, in the
// transaction in which the garden takes over the address.
func (s *Store) absorbRoutes(ctx context.Context, tx *sql.Tx, site uuid.UUID, routes []absorbedRoute) error {
	for _, route := range routes {
		from := []any{s.id(site), s.id(route.fromGarden), route.from}
		var result sql.Result
		var err error
		if route.drop {
			result, err = tx.ExecContext(ctx, s.bind(`DELETE FROM routes WHERE site_id=? AND host_id=? AND normalized_path=? AND kind='redirect'`), from...)
		} else {
			result, err = tx.ExecContext(ctx, s.bind(`UPDATE routes SET host_id=?,normalized_path=? WHERE site_id=? AND host_id=? AND normalized_path=? AND kind='redirect'`),
				append([]any{s.id(route.garden), route.to}, from...)...)
		}
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if changed, err := result.RowsAffected(); err != nil {
			return err
		} else if changed != 1 {
			return ErrConflict
		}
	}
	return nil
}
