package storage

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/google/uuid"
)

// PublicNavigationProjection is the bounded anonymous representation of a theme location.
type PublicNavigationProjection struct {
	Links      []content.NavigationLink
	Theme      *ThemeReference
	Epoch      uuid.UUID
	MenuKey    string
	ThemeScope string
}

// ReadPublicNavigation resolves theme and publication eligibility within one snapshot.
// allowed resolves the immutable active theme release; it is called before menu lookup.
func (s *Store) ReadPublicNavigation(ctx context.Context, site, host uuid.UUID, locale, location, origin string, allowed func(context.Context, *ThemeReference, string) (bool, string, error)) (PublicNavigationProjection, error) {
	return s.readPublicNavigation(ctx, site, host, locale, location, "", origin, allowed)
}

// ReadPublicNavigationByKey resolves a saved menu marked public (public_api=TRUE)
// directly by its menu key without requiring a theme location declaration.
func (s *Store) ReadPublicNavigationByKey(ctx context.Context, site, host uuid.UUID, locale, menuKey, origin string) (PublicNavigationProjection, error) {
	return s.readPublicNavigation(ctx, site, host, locale, "", menuKey, origin, nil)
}

func (s *Store) readPublicNavigation(ctx context.Context, site, host uuid.UUID, locale, location, directMenuKey, origin string, allowed func(context.Context, *ThemeReference, string) (bool, string, error)) (PublicNavigationProjection, error) {
	var result PublicNavigationProjection
	canonical, err := CanonicalLocale(locale)
	byKey := directMenuKey != ""
	if err != nil || canonical != locale || site == uuid.Nil || host == uuid.Nil {
		return result, ErrInvalid
	}
	if byKey {
		if !content.ValidNavigationKey(directMenuKey) {
			return result, ErrInvalid
		}
	} else if !content.ValidNavigationKey(location) || allowed == nil {
		return result, ErrInvalid
	}
	originURL, err := url.Parse(origin)
	if err != nil || originURL.Hostname() == "" {
		return result, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	settings, err := s.readReadingSettings(ctx, tx, site, host, false)
	if err != nil {
		return result, err
	}
	if !settings.layout().Includes(locale) {
		return result, ErrNotFound
	}
	var phase string
	var restoreSite uuid.UUID
	err = tx.QueryRowContext(ctx, "SELECT site_id,cache_epoch,phase FROM "+s.restoreTable()+" WHERE singleton=1").Scan(&restoreSite, &result.Epoch, &phase)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if err == nil && (phase != "ready" || restoreSite == uuid.Nil || result.Epoch == uuid.Nil) {
		return result, ErrRestoreMaintenance
	}
	slots, _, err := s.gardenFallbackSlots(ctx, tx, site, host)
	if err != nil {
		return result, err
	}
	var menuSlot uuid.UUID
	var key string
	var menu NavigationMenu
	if byKey {
		key = directMenuKey
		found := false
		for _, slot := range slots {
			candidate, rErr := s.readNavigationMenu(ctx, tx, site, slot, locale, key)
			if rErr != nil {
				return result, rErr
			}
			if candidate.Version > 0 {
				if !candidate.Public {
					return result, ErrNotFound
				}
				menuSlot = slot
				menu = candidate
				found = true
				break
			}
		}
		if !found {
			return result, ErrNotFound
		}
		result.MenuKey = key
	} else {
		var ref ThemeReference
		err = tx.QueryRowContext(ctx, s.bind("SELECT theme_id,theme_version,release_digest FROM theme_activations WHERE site_id=? ORDER BY generation DESC LIMIT 1"), s.id(site)).Scan(&ref.ID, &ref.Version, &ref.Digest)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
		if err == nil && ref.ID != "" {
			result.Theme = &ref
		}
		ok, scope, err := allowed(ctx, result.Theme, location)
		if err != nil {
			return result, err
		}
		if !ok {
			return result, ErrNotFound
		}
		result.ThemeScope = scope
		menuSlot, key, err = s.navigationMenuForLocationInChain(ctx, tx, site, slots, locale, location)
		if err != nil {
			return result, err
		}
		result.MenuKey = key
		menu, err = s.readNavigationMenu(ctx, tx, site, menuSlot, locale, key)
		if err != nil {
			return result, err
		}
	}
	const query = `SELECT p.content_id,p.host_id,p.canonical_path,'' FROM navigation_menu_targets n
 JOIN published_items p ON p.site_id=n.site_id AND p.content_id=n.content_id AND p.locale=n.locale AND ` + openCrossGardenHostSQL + ` AND p.visibility='public'
 JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id AND r.normalized_path=p.canonical_path AND r.kind='canonical'
 JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id AND i.trashed=FALSE
 JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'
 JOIN article_revisions a ON a.content_id=p.content_id AND a.type_id=p.type_id AND a.revision=p.revision
 WHERE n.site_id=? AND n.garden_id=? AND n.locale=? AND n.menu_key=?
 UNION ALL
 SELECT l.term_id,l.garden_id,l.normalized_slug,l.kind FROM navigation_menu_term_targets n
 JOIN taxonomy_localizations l ON l.site_id=n.site_id AND l.locale=n.locale AND l.term_id=n.term_id
 WHERE n.site_id=? AND n.garden_id=? AND n.locale=? AND n.menu_key=? AND EXISTS (
 SELECT 1 FROM term_assignments ta
 JOIN published_items p ON p.site_id=ta.site_id AND p.content_id=ta.content_id AND p.revision=ta.revision
 JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id AND i.type_id=p.type_id
 AND i.trashed=FALSE AND i.publication_generation=p.publication_generation
 WHERE ta.site_id=l.site_id AND ta.term_id=l.term_id AND p.locale=l.locale AND p.visibility='public'` + archiveActiveTypeSQL + ` AND ` + openCrossGardenHostSQL + `)`
	bases, err := s.readPermalinkBases(ctx, tx, site)
	if err != nil {
		return result, err
	}
	gardenSpec, err := s.gardenAddressSpec(ctx, tx, site, host)
	if err != nil {
		return result, err
	}
	policy := settings.layout().AddressPolicy(bases.UseTrailingSlash())
	policy.Garden = gardenSpec
	rows, err := tx.QueryContext(ctx, s.bind(query), s.id(host), s.id(site), s.id(menuSlot), locale, key, s.id(site), s.id(menuSlot), locale, key, s.id(host))
	if err != nil {
		return result, err
	}
	type navRow struct {
		id     uuid.UUID
		hostID uuid.UUID
		path   string
		kind   string
	}
	var fetched []navRow
	for rows.Next() {
		var r navRow
		if err = rows.Scan(&r.id, &r.hostID, &r.path, &r.kind); err != nil {
			rows.Close()
			return result, err
		}
		fetched = append(fetched, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	terms := map[uuid.UUID]string{}
	paths := map[uuid.UUID]string{}
	var mainGardenID uuid.UUID
	_ = tx.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM gardens WHERE site_id=? AND main_slot=1`), s.id(site)).Scan(&mainGardenID)
	policies := map[uuid.UUID]address.Policy{host: policy}
	for _, r := range fetched {
		if r.kind != "" {
			termHostID := r.hostID
			if termHostID == uuid.Nil {
				termHostID = mainGardenID
			}
			termPolicy := policy
			if termHostID != uuid.Nil && termHostID != host {
				if open, oErr := s.isGardenOpenTx(ctx, tx, site, termHostID); oErr != nil {
					return result, oErr
				} else if !open {
					continue
				}
				termPolicy, err = s.cachedHostAddressPolicy(ctx, tx, site, termHostID, policies)
				if err != nil {
					return result, err
				}
			}
			if href, ok := termPublicHref(termPolicy, bases, locale, r.kind, r.path); ok {
				terms[r.id] = href
			}
			continue
		}
		targetPolicy, err := s.cachedHostAddressPolicy(ctx, tx, site, r.hostID, policies)
		if err != nil {
			return result, err
		}
		if href, ok := targetPolicy.PublicHref(r.path); ok {
			paths[r.id] = href
		}
	}
	var fallbackArticles map[uuid.UUID]resolvedNavArticle
	if missing := missingNavigationFallbackIDs(menu.Entries, paths); len(missing) > 0 {
		fallbackArticles, err = s.resolveNavigationFallbackArticles(ctx, tx, site, host, locale, policy, missing)
		if err != nil {
			return result, err
		}
	}
	result.Links = publicHeadlessNavigation(menu.Entries, paths, fallbackArticles, terms, originURL.Hostname())
	if result.Links == nil {
		result.Links = []content.NavigationLink{}
	}
	return result, tx.Commit()
}

func publicHeadlessNavigation(entries []NavigationEntry, paths map[uuid.UUID]string, fallbackArticles map[uuid.UUID]resolvedNavArticle, terms map[uuid.UUID]string, originHost string) []content.NavigationLink {
	var links []content.NavigationLink
	for _, entry := range entries {
		link := ""
		linkLocale := ""
		switch {
		case entry.ContentID != nil:
			link = paths[*entry.ContentID]
			if link == "" && entry.FallbackDefaultLocale {
				fb := fallbackArticles[*entry.ContentID]
				link, linkLocale = fb.url, fb.locale
			}
			if link != "" && entry.Query != "" {
				link += entry.Query
			}
		case entry.TermID != nil:
			link = terms[*entry.TermID]
			if link != "" && entry.Query != "" {
				link += entry.Query
			}
		case entry.URL != "":
			u, err := url.Parse(entry.URL)
			if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && !strings.EqualFold(strings.TrimRight(u.Hostname(), "."), strings.TrimRight(originHost, ".")) {
				link = entry.URL
			}
		}
		if link == "" && !entry.Group {
			continue
		}
		children := publicHeadlessNavigation(entry.Children, paths, fallbackArticles, terms, originHost)
		if entry.Group && len(children) == 0 {
			continue
		}
		projected := content.NavigationLink{Label: entry.Label, URL: link, Locale: linkLocale, Group: entry.Group, NewTab: entry.NewTab, Rel: entry.Rel, Title: entry.Title, Class: entry.Class, Children: children}
		if entry.TermID != nil {
			projected.TermID = entry.TermID.String()
		}
		projected.Rel = projected.LinkRel()
		links = append(links, projected)
	}
	return links
}
