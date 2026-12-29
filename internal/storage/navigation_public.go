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

func gardenNavigationScopeKey(gardenSlot uuid.UUID, locale, key string) string {
	if gardenSlot == uuid.Nil {
		return locale + "/" + key
	}
	return gardenSlot.String() + "/" + locale + "/" + key
}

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

// navigationLinks prepares the menu a theme location shows for host, checking
// own garden -> parent garden -> main garden.
func (s *Store) navigationLinks(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, locale, location string) ([]content.NavigationLink, error) {
	slots, _, err := s.gardenFallbackSlots(ctx, tx, site, host)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	slot, key, err := s.navigationMenuForLocationInChain(ctx, tx, site, slots, locale, location)
	diagnostics.SQL(ctx, "public_navigation_location", navigationLocationSQL, started)
	if err != nil {
		return nil, err
	}
	return s.navigationMenuLinksInSlot(ctx, tx, site, host, slot, locale, key)
}

// navigationMenuLinks loads a saved menu by its own key for host, walking
// own garden -> parent garden -> main garden until a saved menu is found.
func (s *Store) navigationMenuLinks(ctx context.Context, tx *sql.Tx, site, host uuid.UUID, locale, key string) ([]content.NavigationLink, error) {
	slots, _, err := s.gardenFallbackSlots(ctx, tx, site, host)
	if err != nil {
		return nil, err
	}
	for _, slot := range slots {
		links, found, err := s.tryNavigationMenuLinksInSlot(ctx, tx, site, host, slot, locale, key)
		if err != nil {
			return nil, err
		}
		if found {
			return links, nil
		}
	}
	return nil, nil
}

func (s *Store) navigationMenuLinksInSlot(ctx context.Context, tx *sql.Tx, site, host, menuSlot uuid.UUID, locale, key string) ([]content.NavigationLink, error) {
	links, _, err := s.tryNavigationMenuLinksInSlot(ctx, tx, site, host, menuSlot, locale, key)
	return links, err
}

func (s *Store) tryNavigationMenuLinksInSlot(ctx context.Context, tx *sql.Tx, site, host, menuSlot uuid.UUID, locale, key string) ([]content.NavigationLink, bool, error) {
	started := time.Now()
	menu, err := s.readNavigationMenu(ctx, tx, site, menuSlot, locale, key)
	diagnostics.SQL(ctx, "public_navigation_definition", readNavigationMenuSQL, started)
	if err != nil {
		return nil, false, err
	}
	if menu.Version == 0 {
		return nil, false, nil
	}
	if len(menu.Entries) == 0 {
		return nil, true, nil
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
		WHERE n.site_id=? AND n.garden_id=? AND n.locale=? AND n.menu_key=?
		UNION ALL
		SELECT l.term_id,l.garden_id,l.normalized_slug,l.kind FROM navigation_menu_term_targets n
		JOIN taxonomy_localizations l ON l.site_id=n.site_id AND l.locale=n.locale AND l.term_id=n.term_id
		WHERE n.site_id=? AND n.garden_id=? AND n.locale=? AND n.menu_key=?`
	policy, err := s.addressPolicy(ctx, tx, site, host)
	if err != nil {
		return nil, false, err
	}
	bases, err := s.readPermalinkBases(ctx, tx, site)
	if err != nil {
		return nil, false, err
	}
	defer diagnostics.SQL(ctx, "public_navigation_targets", query, time.Now())
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(host), s.id(site), s.id(menuSlot), locale, key, s.id(site), s.id(menuSlot), locale, key)
	if err != nil {
		return nil, false, err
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
			return nil, false, err
		}
		fetched = append(fetched, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, false, err
	}
	if err := rows.Close(); err != nil {
		return nil, false, err
	}
	var mainGardenID uuid.UUID
	_ = tx.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM gardens WHERE site_id=? AND main_slot=1`), s.id(site)).Scan(&mainGardenID)
	policies := map[uuid.UUID]address.Policy{host: policy}
	for _, r := range fetched {
		if r.kind == "" {
			targetPolicy, err := s.cachedHostAddressPolicy(ctx, tx, site, r.hostID, policies)
			if err != nil {
				return nil, false, err
			}
			if href, ok := targetPolicy.PublicHref(r.path); ok {
				articlePaths[r.id] = href
			}
		} else {
			termHostID := r.hostID
			if termHostID == uuid.Nil {
				termHostID = mainGardenID
			}
			termPolicy := policy
			if termHostID != uuid.Nil && termHostID != host {
				if open, oErr := s.isGardenOpenTx(ctx, tx, site, termHostID); oErr != nil {
					return nil, false, oErr
				} else if !open {
					continue
				}
				termPolicy, err = s.cachedHostAddressPolicy(ctx, tx, site, termHostID, policies)
				if err != nil {
					return nil, false, err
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
			return nil, false, err
		}
	}
	return publicNavigationEntriesWithFallback(menu.Entries, articlePaths, fallbackArticles, termPaths), true, nil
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
			if link != "" && entry.Query != "" {
				link += entry.Query
			}
		case entry.TermID != nil:
			link = termPaths[*entry.TermID]
			if link != "" && entry.Query != "" {
				link += entry.Query
			}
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

// The reverse index starts with (site_id,content_id), so publishing touches only
// generations for menus actually linked to this item or its translation siblings
// across all gardens.
func (s *Store) bumpLinkedNavigation(ctx context.Context, tx *sql.Tx, t transition) error {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT DISTINCT n.garden_id,n.locale,n.menu_key
		FROM content_items src
		JOIN content_items sib ON sib.site_id=src.site_id AND sib.translation_group_id=src.translation_group_id
		JOIN navigation_menu_targets n ON n.site_id=sib.site_id AND n.content_id=sib.content_id
		WHERE src.site_id=? AND src.content_id=?
		UNION
		SELECT DISTINCT a.garden_id,a.locale,a.location
		FROM content_items src
		JOIN content_items sib ON sib.site_id=src.site_id AND sib.translation_group_id=src.translation_group_id
		JOIN navigation_menu_targets n ON n.site_id=sib.site_id AND n.content_id=sib.content_id
		JOIN navigation_locations a ON a.site_id=n.site_id AND a.garden_id=n.garden_id AND a.locale=n.locale AND a.menu_key=n.menu_key
		WHERE src.site_id=? AND src.content_id=?`), s.id(t.SiteID), s.id(t.ContentID), s.id(t.SiteID), s.id(t.ContentID))
	if err != nil {
		return err
	}
	var scopeKeys []string
	for rows.Next() {
		var gardenSlot uuid.UUID
		var loc, key string
		if err := rows.Scan(&gardenSlot, &loc, &key); err != nil {
			rows.Close()
			return err
		}
		scopeKeys = append(scopeKeys, gardenNavigationScopeKey(gardenSlot, loc, key))
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return s.incrementExistingNavigationScopes(ctx, tx, t.SiteID, scopeKeys)
}

func (s *Store) bumpNavigationTarget(ctx context.Context, tx *sql.Tx, site, id uuid.UUID, locale, table, column string) error {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT DISTINCT n.garden_id,n.locale,n.menu_key
		FROM `+table+` n WHERE n.site_id=? AND n.`+column+`=? AND n.locale=?
		UNION
		SELECT DISTINCT a.garden_id,a.locale,a.location
		FROM `+table+` n
		JOIN navigation_locations a ON a.site_id=n.site_id AND a.garden_id=n.garden_id AND a.locale=n.locale AND a.menu_key=n.menu_key
		WHERE n.site_id=? AND n.`+column+`=? AND n.locale=?`), s.id(site), s.id(id), locale, s.id(site), s.id(id), locale)
	if err != nil {
		return err
	}
	var scopeKeys []string
	for rows.Next() {
		var gardenSlot uuid.UUID
		var loc, key string
		if err := rows.Scan(&gardenSlot, &loc, &key); err != nil {
			rows.Close()
			return err
		}
		scopeKeys = append(scopeKeys, gardenNavigationScopeKey(gardenSlot, loc, key))
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return s.incrementExistingNavigationScopes(ctx, tx, site, scopeKeys)
}

func (s *Store) incrementExistingNavigationScopes(ctx context.Context, tx *sql.Tx, site uuid.UUID, scopeKeys []string) error {
	if len(scopeKeys) == 0 {
		return nil
	}
	unique := slices.Compact(slices.Sorted(slices.Values(scopeKeys)))
	for batch := range slices.Chunk(unique, 100) {
		placeholders := strings.Repeat("?,", len(batch)-1) + "?"
		args := make([]any, 0, len(batch)+1)
		args = append(args, s.id(site))
		for _, k := range batch {
			args = append(args, k)
		}
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE dependency_generations SET generation=generation+1 WHERE site_id=? AND scope='navigation' AND scope_key IN (`+placeholders+`)`), args...); err != nil {
			return err
		}
	}
	return nil
}
