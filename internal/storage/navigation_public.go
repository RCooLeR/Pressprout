package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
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
	const query = `SELECT p.content_id,p.host_id,p.canonical_path,'' FROM navigation_menu_targets n
		JOIN published_items p ON p.site_id=n.site_id AND p.content_id=n.content_id
			AND p.locale=n.locale AND ` + openCrossGardenHostSQL + ` AND p.visibility='public'
		JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
			AND r.normalized_path=p.canonical_path AND r.kind='canonical'
		JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id AND i.trashed=FALSE
		JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
		JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision
		WHERE n.site_id=? AND n.locale=? AND n.menu_key=?
		UNION ALL
		SELECT l.term_id,l.garden_id,l.normalized_slug,l.kind FROM navigation_menu_term_targets n
		JOIN taxonomy_localizations l ON l.site_id=n.site_id AND l.locale=n.locale AND l.term_id=n.term_id
		WHERE n.site_id=? AND n.locale=? AND n.menu_key=?`
	policy, err := s.addressPolicy(ctx, tx, site, host)
	if err != nil {
		return nil, err
	}
	bases, err := s.readPermalinkBases(ctx, tx, site)
	if err != nil {
		return nil, err
	}
	defer diagnostics.SQL(ctx, "public_navigation_targets", query, time.Now())
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(host), s.id(site), locale, key, s.id(site), locale, key)
	if err != nil {
		return nil, err
	}
	type navTargetRow struct {
		id     uuid.UUID
		hostID uuid.UUID
		path   string
		kind   string
	}
	var fetched []navTargetRow
	for rows.Next() {
		var r navTargetRow
		if err := rows.Scan(&r.id, &r.hostID, &r.path, &r.kind); err != nil {
			rows.Close()
			return nil, err
		}
		fetched = append(fetched, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	policies := map[uuid.UUID]address.Policy{host: policy}
	for _, r := range fetched {
		if r.kind == "" {
			targetPolicy, err := s.cachedHostAddressPolicy(ctx, tx, site, r.hostID, policies)
			if err != nil {
				return nil, err
			}
			if href, ok := targetPolicy.PublicHref(r.path); ok {
				articlePaths[r.id] = href
			}
		} else {
			termPolicy := policy
			if r.hostID != uuid.Nil && r.hostID != host {
				if open, oErr := s.isGardenOpenTx(ctx, tx, site, r.hostID); oErr != nil {
					return nil, oErr
				} else if !open {
					continue
				}
				termPolicy, err = s.cachedHostAddressPolicy(ctx, tx, site, r.hostID, policies)
				if err != nil {
					return nil, err
				}
			}
			if href, ok := termPublicHref(termPolicy, bases, locale, r.kind, r.path); ok {
				termPaths[r.id] = href
			}
		}
	}
	var fallbackArticles map[uuid.UUID]resolvedNavArticle
	if missing := missingNavigationFallbackIDs(menu.Entries, articlePaths); len(missing) > 0 {
		fallbackArticles, err = s.resolveNavigationFallbackArticles(ctx, tx, site, host, locale, policy, missing)
		if err != nil {
			return nil, err
		}
	}
	return publicNavigationEntriesWithFallback(menu.Entries, articlePaths, fallbackArticles, termPaths), nil
}

func termPublicHref(policy address.Policy, bases PermalinkBases, locale, kind, slug string) (string, bool) {
	base := ""
	switch kind {
	case "category":
		base = bases.CategoryBase
	case "tag":
		base = bases.TagBase
	}
	if base != "" {
		inside := policy.InsideLanguagePath(locale, "/"+base+"/"+slug)
		return policy.PublicHref(inside)
	}
	return policy.PublicHref(content.TaxonomyArchivePath(locale, kind, slug))
}

type resolvedNavArticle struct {
	url    string
	locale string
}

func missingNavigationFallbackIDs(entries []NavigationEntry, strict map[uuid.UUID]string) []uuid.UUID {
	var missing []uuid.UUID
	seen := map[uuid.UUID]bool{}
	var walk func([]NavigationEntry)
	walk = func(list []NavigationEntry) {
		for _, entry := range list {
			if entry.ContentID != nil && entry.FallbackDefaultLocale && strict[*entry.ContentID] == "" && !seen[*entry.ContentID] {
				seen[*entry.ContentID] = true
				missing = append(missing, *entry.ContentID)
			}
			if len(entry.Children) > 0 {
				walk(entry.Children)
			}
		}
	}
	walk(entries)
	return missing
}

func (s *Store) resolveNavigationFallbackArticles(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, locale string, policy address.Policy, missing []uuid.UUID) (map[uuid.UUID]resolvedNavArticle, error) {
	defaultLocale := policy.DefaultLocale
	resolved := make(map[uuid.UUID]resolvedNavArticle, len(missing))
	policies := map[uuid.UUID]address.Policy{host: policy}
	for batch := range slices.Chunk(missing, 200) {
		query := `SELECT src.content_id,p.host_id,p.locale,p.canonical_path
			FROM content_items src
			JOIN content_items sibling ON sibling.site_id=src.site_id
				AND sibling.translation_group_id=src.translation_group_id
				AND sibling.trashed=FALSE
			JOIN published_items p ON p.site_id=sibling.site_id
				AND p.content_id=sibling.content_id
				AND ` + openCrossGardenHostSQL + ` AND p.visibility='public' AND p.locale IN (?,?)
			JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
				AND r.normalized_path=p.canonical_path AND r.kind='canonical'
			JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
			JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision
			WHERE src.site_id=? AND src.trashed=FALSE AND src.content_id IN (` + strings.Repeat("?,", len(batch)-1) + "?)"
		args := []any{s.id(host), locale, defaultLocale, s.id(site)}
		for _, id := range batch {
			args = append(args, s.id(id))
		}
		started := time.Now()
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		diagnostics.SQL(ctx, "public_navigation_fallback_targets", query, started)
		if err != nil {
			return nil, err
		}
		type fbRow struct {
			srcID        uuid.UUID
			hostID       uuid.UUID
			targetLocale string
			path         string
		}
		var fetched []fbRow
		for rows.Next() {
			var r fbRow
			if err := rows.Scan(&r.srcID, &r.hostID, &r.targetLocale, &r.path); err != nil {
				rows.Close()
				return nil, err
			}
			fetched = append(fetched, r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		for _, r := range fetched {
			targetPolicy, err := s.cachedHostAddressPolicy(ctx, tx, site, r.hostID, policies)
			if err != nil {
				return nil, err
			}
			href, ok := targetPolicy.PublicHref(r.path)
			if !ok {
				continue
			}
			item := resolvedNavArticle{url: href}
			if r.targetLocale != locale {
				item.locale = r.targetLocale
			}
			if r.targetLocale == locale || resolved[r.srcID].url == "" {
				resolved[r.srcID] = item
			}
		}
	}
	return resolved, nil
}

func publicNavigationEntries(entries []NavigationEntry, articlePaths, termPaths map[uuid.UUID]string) []content.NavigationLink {
	return publicNavigationEntriesWithFallback(entries, articlePaths, nil, termPaths)
}

func publicNavigationEntriesWithFallback(entries []NavigationEntry, articlePaths map[uuid.UUID]string, fallbackArticles map[uuid.UUID]resolvedNavArticle, termPaths map[uuid.UUID]string) []content.NavigationLink {
	var links []content.NavigationLink
	for _, entry := range entries {
		link := entry.URL
		linkLocale := ""
		switch {
		case entry.ContentID != nil:
			link = articlePaths[*entry.ContentID]
			if link == "" && entry.FallbackDefaultLocale {
				fb := fallbackArticles[*entry.ContentID]
				link, linkLocale = fb.url, fb.locale
			}
		case entry.TermID != nil:
			link = termPaths[*entry.TermID]
		}
		if link == "" && !entry.Group {
			// Children inherit the visibility of their selected parent.
			continue
		}
		children := publicNavigationEntriesWithFallback(entry.Children, articlePaths, fallbackArticles, termPaths)
		if entry.Group && len(children) == 0 {
			continue
		}
		links = append(links, content.NavigationLink{Label: entry.Label, URL: link, Locale: linkLocale, Group: entry.Group,
			NewTab: entry.NewTab, Rel: entry.Rel, Title: entry.Title, Class: entry.Class, Children: children})
	}
	return links
}

// The reverse index starts with (site_id,content_id,locale), so publishing
// touches only generations for menus actually linked to this item or its
// translation siblings (supporting cross-language menu fallbacks).
func (s *Store) bumpLinkedNavigation(ctx context.Context, tx *sql.Tx, t transition) error {
	menus := `UPDATE dependency_generations g SET generation=g.generation+1
		FROM (SELECT DISTINCT n.site_id,CONCAT(n.locale,'/',n.menu_key) AS scope_key
			FROM content_items src
			JOIN content_items sib ON sib.site_id=src.site_id AND sib.translation_group_id=src.translation_group_id
			JOIN navigation_menu_targets n ON n.site_id=sib.site_id AND n.content_id=sib.content_id
			WHERE src.site_id=? AND src.content_id=?) l
		WHERE g.site_id=l.site_id AND g.scope='navigation' AND g.scope_key=l.scope_key`
	if s.engine != PostgreSQL {
		menus = `UPDATE (SELECT DISTINCT n.site_id,CAST(CONCAT(n.locale,'/',n.menu_key) AS BINARY) AS scope_key
			FROM content_items src
			JOIN content_items sib ON sib.site_id=src.site_id AND sib.translation_group_id=src.translation_group_id
			JOIN navigation_menu_targets n ON n.site_id=sib.site_id AND n.content_id=sib.content_id
			WHERE src.site_id=? AND src.content_id=?) l
			STRAIGHT_JOIN dependency_generations g ON g.site_id=l.site_id AND g.scope='navigation' AND g.scope_key=l.scope_key
			SET g.generation=g.generation+1`
	}
	if _, err := tx.ExecContext(ctx, s.bind(menus), s.id(t.SiteID), s.id(t.ContentID)); err != nil {
		return err
	}
	locations := `UPDATE dependency_generations g SET generation=g.generation+1
		FROM (SELECT DISTINCT a.site_id,CONCAT(a.locale,'/',a.location) AS scope_key
			FROM content_items src
			JOIN content_items sib ON sib.site_id=src.site_id AND sib.translation_group_id=src.translation_group_id
			JOIN navigation_menu_targets n ON n.site_id=sib.site_id AND n.content_id=sib.content_id
			JOIN navigation_locations a ON a.site_id=n.site_id AND a.locale=n.locale AND a.menu_key=n.menu_key
			WHERE src.site_id=? AND src.content_id=?) l
		WHERE g.site_id=l.site_id AND g.scope='navigation' AND g.scope_key=l.scope_key`
	if s.engine != PostgreSQL {
		locations = `UPDATE (SELECT DISTINCT a.site_id,CAST(CONCAT(a.locale,'/',a.location) AS BINARY) AS scope_key
			FROM content_items src
			JOIN content_items sib ON sib.site_id=src.site_id AND sib.translation_group_id=src.translation_group_id
			JOIN navigation_menu_targets n ON n.site_id=sib.site_id AND n.content_id=sib.content_id
			JOIN navigation_locations a ON a.site_id=n.site_id AND a.locale=n.locale AND a.menu_key=n.menu_key
			WHERE src.site_id=? AND src.content_id=?) l
			STRAIGHT_JOIN dependency_generations g ON g.site_id=l.site_id AND g.scope='navigation' AND g.scope_key=l.scope_key
			SET g.generation=g.generation+1`
	}
	_, err := tx.ExecContext(ctx, s.bind(locations), s.id(t.SiteID), s.id(t.ContentID))
	return err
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
