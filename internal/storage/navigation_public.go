package storage

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

func navigationScopeKey(locale, key string) string { return locale + "/" + key }

// PublicNavigation loads one menu and its eligible links in a single
// snapshot. Cached article hydration uses the same code inside its render gate.
func (s *Store) PublicNavigation(ctx context.Context, site, host uuid.UUID, locale, key string) ([]content.NavigationLink, error) {
	locale, err := navigationIdentity(site, locale, key)
	if err != nil || host == uuid.Nil {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	links, err := s.navigationLinks(ctx, tx, site, host, locale, key)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return links, nil
}

func (s *Store) navigationGeneration(ctx context.Context, tx *sql.Tx, site uuid.UUID, locale, key string) (int64, error) {
	var generation int64
	err := tx.QueryRowContext(ctx, s.bind("SELECT generation FROM dependency_generations WHERE site_id=? AND scope='navigation' AND scope_key=?"),
		s.id(site), navigationScopeKey(locale, key)).Scan(&generation)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return generation, err
}

// navigationLinks prepares the menu a theme location shows: the menu assigned
// to the location in the locale, otherwise the menu whose key is the location.
func (s *Store) navigationLinks(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, locale, location string) ([]content.NavigationLink, error) {
	started := time.Now()
	key, err := s.navigationMenuForLocation(ctx, tx, site, locale, location)
	diagnostics.SQL(ctx, "public_navigation_location", navigationLocationSQL, started)
	if err != nil {
		return nil, err
	}
	return s.navigationMenuLinks(ctx, tx, site, host, locale, key)
}

// navigationMenuLinks loads a saved menu by its own key, without a location.
func (s *Store) navigationMenuLinks(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, locale, key string) ([]content.NavigationLink, error) {
	started := time.Now()
	menu, err := s.readNavigationMenu(ctx, tx, site, locale, key)
	diagnostics.SQL(ctx, "public_navigation_definition", readNavigationMenuSQL, started)
	if err != nil || len(menu.Entries) == 0 {
		return nil, err
	}
	articlePaths, termPaths := make(map[uuid.UUID]string), make(map[uuid.UUID]string)
	const query = `SELECT p.content_id,p.canonical_path,'' FROM navigation_menu_targets n
		JOIN published_items p ON p.site_id=n.site_id AND p.content_id=n.content_id
			AND p.locale=n.locale AND p.host_id=? AND p.visibility='public'
		JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
			AND r.normalized_path=p.canonical_path AND r.kind='canonical'
		JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id AND i.trashed=FALSE
		JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
		JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision
		WHERE n.site_id=? AND n.locale=? AND n.menu_key=?
		UNION ALL
		SELECT l.term_id,l.normalized_slug,l.kind FROM navigation_menu_term_targets n
		JOIN taxonomy_localizations l ON l.site_id=n.site_id AND l.locale=n.locale AND l.term_id=n.term_id
		WHERE n.site_id=? AND n.locale=? AND n.menu_key=?`
	defer diagnostics.SQL(ctx, "public_navigation_targets", query, time.Now())
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(host), s.id(site), locale, key, s.id(site), locale, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var path, kind string
		if err := rows.Scan(&id, &path, &kind); err != nil {
			return nil, err
		}
		if kind == "" {
			articlePaths[id] = (&url.URL{Path: path}).EscapedPath()
		} else {
			termPaths[id] = (&url.URL{Path: content.TaxonomyArchivePath(locale, kind, path)}).EscapedPath()
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return publicNavigationEntries(menu.Entries, articlePaths, termPaths), nil
}

func publicNavigationEntries(entries []NavigationEntry, articlePaths, termPaths map[uuid.UUID]string) []content.NavigationLink {
	var links []content.NavigationLink
	for _, entry := range entries {
		link := entry.URL
		switch {
		case entry.ContentID != nil:
			link = articlePaths[*entry.ContentID]
		case entry.TermID != nil:
			link = termPaths[*entry.TermID]
		}
		if link == "" && !entry.Group {
			// Children inherit the visibility of their selected parent.
			continue
		}
		children := publicNavigationEntries(entry.Children, articlePaths, termPaths)
		if entry.Group && len(children) == 0 {
			continue
		}
		links = append(links, content.NavigationLink{Label: entry.Label, URL: link, Group: entry.Group,
			NewTab: entry.NewTab, Rel: entry.Rel, Title: entry.Title, Class: entry.Class, Children: children})
	}
	return links
}

// The reverse index starts with (site_id,content_id,locale), so publishing
// touches only generations for menus actually linked to this item.
func (s *Store) bumpLinkedNavigation(ctx context.Context, tx *sql.Tx, t transition) error {
	return s.bumpNavigationTarget(ctx, tx, t.SiteID, t.ContentID, t.locale, "navigation_menu_targets", "content_id")
}

func (s *Store) bumpNavigationTarget(ctx context.Context, tx *sql.Tx, site, id uuid.UUID, locale, table, column string) error {
	query := `UPDATE dependency_generations g SET generation=g.generation+1
		FROM ` + table + ` n
		WHERE n.site_id=? AND n.` + column + `=? AND n.locale=?
			AND g.site_id=n.site_id AND g.scope='navigation' AND g.scope_key=CONCAT(n.locale,'/',n.menu_key)`
	if s.engine != PostgreSQL {
		query = `UPDATE ` + table + ` n STRAIGHT_JOIN dependency_generations g
			ON g.site_id=n.site_id AND g.scope='navigation' AND g.scope_key=CAST(CONCAT(n.locale,'/',n.menu_key) AS BINARY)
			SET g.generation=g.generation+1 WHERE n.site_id=? AND n.` + column + `=? AND n.locale=?`
	}
	if _, err := tx.ExecContext(ctx, s.bind(query), s.id(site), s.id(id), locale); err != nil {
		return err
	}
	// Theme locations that show a linked menu count as their pages' menus too. Their counters
	// exist from the assignment on, so one update covers them without another read.
	locations := `UPDATE dependency_generations g SET generation=g.generation+1
		FROM (SELECT DISTINCT a.site_id,CONCAT(a.locale,'/',a.location) AS scope_key FROM ` + table + ` n
			JOIN navigation_locations a ON a.site_id=n.site_id AND a.locale=n.locale AND a.menu_key=n.menu_key
			WHERE n.site_id=? AND n.` + column + `=? AND n.locale=?) l
		WHERE g.site_id=l.site_id AND g.scope='navigation' AND g.scope_key=l.scope_key`
	if s.engine != PostgreSQL {
		locations = `UPDATE (SELECT DISTINCT a.site_id,CAST(CONCAT(a.locale,'/',a.location) AS BINARY) AS scope_key FROM ` + table + ` n
			JOIN navigation_locations a ON a.site_id=n.site_id AND a.locale=n.locale AND a.menu_key=n.menu_key
			WHERE n.site_id=? AND n.` + column + `=? AND n.locale=?) l
			STRAIGHT_JOIN dependency_generations g ON g.site_id=l.site_id AND g.scope='navigation' AND g.scope_key=l.scope_key
			SET g.generation=g.generation+1`
	}
	_, err := tx.ExecContext(ctx, s.bind(locations), s.id(site), s.id(id), locale)
	return err
}
