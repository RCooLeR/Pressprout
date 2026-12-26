package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// publicTreeRow is a placed group published in the page's language.
type publicTreeRow struct {
	group, parent uuid.UUID
	ordinal       int
	ancestry      string
	title, url    string
}

// resolveGateSection reads the site sections for an article that is placed in
// the page tree or whose type a section claims, resolves its values, and fills
// any remaining empty look values from the article's garden (and its parent/main).
func (s *Store) resolveGateSection(ctx context.Context, tx *sql.Tx, gate *PublicRenderGate, claimed string) error {
	if gate.Modules.On(builtinmodules.Sections) && (gate.Section.PageTree || claimed != "") {
		slot, err := s.taxonomyGardenSlot(ctx, tx, gate.Item.SiteID, gate.Item.HostID, false)
		if err != nil {
			return err
		}
		started := time.Now()
		sections, err := s.readSectionChain(ctx, tx, gate.Item.SiteID, slot)
		diagnostics.SQL(ctx, "public_site_sections", "site_sections", started)
		if err != nil {
			return err
		}
		resolveSiteSection(&gate.Section, sections, claimed)
	}
	gLayout, gTokenSet, gNav, gMenuKey, err := s.gardenEffectiveLook(ctx, tx, gate.Item.SiteID, gate.Item.HostID)
	if err != nil {
		return err
	}
	if gate.Section.Layout == "" {
		gate.Section.Layout = gLayout
	}
	if gate.Section.TokenSet == "" {
		gate.Section.TokenSet = gTokenSet
	}
	if gate.Section.Navigation == "" && gNav != "" {
		gate.Section.Navigation = gNav
		gate.Section.MenuKey = gMenuKey
	}
	return nil
}

// loadPublicPageTree reads the published tree pages an article shows in its
// language: its ancestors, siblings and children, and its section's pages.
func (s *Store) loadPublicPageTree(ctx context.Context, tx *sql.Tx, gate PublicRenderGate) (*content.PageTreeView, *content.SiteSectionView, error) {
	placement := gate.Section
	p := gate.Item
	if !placement.Reads() {
		if !placement.HasLook() {
			return nil, nil, nil
		}
		section := &content.SiteSectionView{Layout: placement.Layout, TokenSet: placement.TokenSet}
		if placement.Navigation == SiteSectionNavigationMenu {
			var err error
			if section.Menu, err = s.navigationMenuLinks(ctx, tx, p.SiteID, p.HostID, p.Locale, placement.MenuKey); err != nil {
				return nil, nil, err
			}
		}
		return nil, section, nil
	}
	var groups, parents []any
	topLevel := false
	if placement.PageTree {
		groups = append(groups, s.id(placement.GroupID))
		for _, ancestor := range pageTreeAncestors(placement.Ancestry) {
			groups = append(groups, s.id(ancestor))
		}
		parents = append(parents, s.id(placement.GroupID))
		if ancestors := pageTreeAncestors(placement.Ancestry); len(ancestors) > 0 {
			parents = append(parents, s.id(ancestors[len(ancestors)-1]))
		} else {
			topLevel = true
		}
	}
	var where []string
	args := []any{p.Locale, s.id(p.HostID), s.id(p.SiteID)}
	if placement.InSiteSection() {
		groups = append(groups, s.id(placement.RootGroupID))
		where = append(where, "t.ancestry LIKE ?")
		args = append(args, placement.RootAncestry+placement.RootGroupID.String()+"/%")
	}
	if len(groups) > 0 {
		where = append(where, "t.translation_group_id IN (?"+strings.Repeat(",?", len(groups)-1)+")")
		args = append(args, groups...)
	}
	if len(parents) > 0 {
		where = append(where, "t.parent_group_id IN (?"+strings.Repeat(",?", len(parents)-1)+")")
		args = append(args, parents...)
	}
	if topLevel {
		where = append(where, "t.parent_group_id IS NULL")
	}
	query := `SELECT t.translation_group_id,t.parent_group_id,t.ordinal,t.ancestry,p.title,p.canonical_path FROM page_tree t
		JOIN content_items i ON i.site_id=t.site_id AND i.translation_group_id=t.translation_group_id AND i.locale=? AND i.trashed=FALSE
		JOIN published_items p ON p.site_id=i.site_id AND p.content_id=i.content_id AND p.host_id=? AND p.visibility='public'
		JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
			AND r.normalized_path=p.canonical_path AND r.kind='canonical'
		JOIN content_types ct ON ct.site_id=p.site_id AND ct.type_id=p.type_id AND ct.provisioning_state='active'
		WHERE t.site_id=? AND (` + strings.Join(where, " OR ") + `)`
	policy, err := s.addressPolicy(ctx, tx, p.SiteID, p.HostID)
	if err != nil {
		return nil, nil, err
	}
	started := time.Now()
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	defer diagnostics.SQL(ctx, "public_page_tree", query, started)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	byGroup := map[uuid.UUID]publicTreeRow{}
	for rows.Next() {
		var row publicTreeRow
		var parent uuid.NullUUID
		var path string
		if err := rows.Scan(&row.group, &parent, &row.ordinal, &row.ancestry, &row.title, &path); err != nil {
			return nil, nil, err
		}
		row.parent = parent.UUID
		// Keep decoded UTF-8 public path (never percent-escaped) so breadcrumbs,
		// AbsoluteURL, and templates handle non-Latin paths cleanly (W4).
		if pub, ok := policy.PublicPath(path); ok {
			row.url = pub
		} else {
			row.url = path
		}
		byGroup[row.group] = row
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	active := map[uuid.UUID]bool{}
	if placement.PageTree {
		active[placement.GroupID] = true
		for _, ancestor := range pageTreeAncestors(placement.Ancestry) {
			active[ancestor] = true
		}
	}
	link := func(row publicTreeRow) content.PageTreeLink {
		return content.PageTreeLink{Title: row.title, URL: row.url, Current: placement.PageTree && row.group == placement.GroupID, Active: active[row.group]}
	}
	var view *content.PageTreeView
	if placement.PageTree {
		view = &content.PageTreeView{}
		for _, ancestor := range pageTreeAncestors(placement.Ancestry) {
			if row, ok := byGroup[ancestor]; ok {
				view.Ancestors = append(view.Ancestors, link(row))
			}
		}
		for _, row := range sortedTreeRows(byGroup, func(row publicTreeRow) bool {
			return row.parent == byParentOf(placement) && row.ancestry == placement.Ancestry
		}) {
			view.Siblings = append(view.Siblings, link(row))
		}
		for _, row := range sortedTreeRows(byGroup, func(row publicTreeRow) bool { return row.parent == placement.GroupID }) {
			view.Children = append(view.Children, link(row))
		}
	}
	var section *content.SiteSectionView
	if placement.InSiteSection() {
		section = &content.SiteSectionView{Key: placement.Key, Layout: placement.Layout, TokenSet: placement.TokenSet}
		if root, ok := byGroup[placement.RootGroupID]; ok {
			section.Title, section.URL = root.title, root.url
		}
		section.Pages = sectionPages(byGroup, placement, link)
		switch placement.Navigation {
		case SiteSectionNavigationMenu:
			if section.Menu, err = s.navigationMenuLinks(ctx, tx, p.SiteID, p.HostID, p.Locale, placement.MenuKey); err != nil {
				return nil, nil, err
			}
		case SiteSectionNavigationNone:
		default:
			section.Menu = treeNavigation(section.Pages)
		}
	} else if placement.HasLook() {
		section = &content.SiteSectionView{Layout: placement.Layout, TokenSet: placement.TokenSet}
		if placement.Navigation == SiteSectionNavigationMenu {
			if section.Menu, err = s.navigationMenuLinks(ctx, tx, p.SiteID, p.HostID, p.Locale, placement.MenuKey); err != nil {
				return nil, nil, err
			}
		}
	}
	return view, section, nil
}

// byParentOf is the stored parent of the shown page: the last group of its
// ancestry, or uuid.Nil at the top level.
func byParentOf(placement SiteSectionPlacement) uuid.UUID {
	ancestors := pageTreeAncestors(placement.Ancestry)
	if len(ancestors) == 0 {
		return uuid.Nil
	}
	return ancestors[len(ancestors)-1]
}

func sortedTreeRows(rows map[uuid.UUID]publicTreeRow, keep func(publicTreeRow) bool) []publicTreeRow {
	var kept []publicTreeRow
	for _, row := range rows {
		if keep(row) {
			kept = append(kept, row)
		}
	}
	slices.SortFunc(kept, func(a, b publicTreeRow) int {
		if a.ordinal != b.ordinal {
			return a.ordinal - b.ordinal
		}
		return strings.Compare(a.group.String(), b.group.String())
	})
	return kept
}

// sectionPages nests the published pages below a section's root in linear time
// relative to the loaded rows. A page whose parent is not published in the
// language hangs from its nearest published ancestor instead.
func sectionPages(rows map[uuid.UUID]publicTreeRow, placement SiteSectionPlacement, link func(publicTreeRow) content.PageTreeLink) []content.PageTreeLink {
	prefix := placement.RootAncestry + placement.RootGroupID.String() + "/"
	children := make(map[uuid.UUID][]publicTreeRow)
	for _, row := range rows {
		if !strings.HasPrefix(row.ancestry, prefix) {
			continue
		}
		parent := placement.RootGroupID
		ancestors := pageTreeAncestors(row.ancestry)
		for i := len(ancestors) - 1; i >= 0; i-- {
			if ancestors[i] == placement.RootGroupID {
				break
			}
			if _, ok := rows[ancestors[i]]; ok {
				parent = ancestors[i]
				break
			}
		}
		children[parent] = append(children[parent], row)
	}
	for parent, level := range children {
		slices.SortFunc(level, func(a, b publicTreeRow) int {
			if a.ordinal != b.ordinal {
				return a.ordinal - b.ordinal
			}
			return strings.Compare(a.group.String(), b.group.String())
		})
		children[parent] = level
	}
	var build func(parent uuid.UUID) []content.PageTreeLink
	build = func(parent uuid.UUID) []content.PageTreeLink {
		level := children[parent]
		if len(level) == 0 {
			return nil
		}
		links := make([]content.PageTreeLink, 0, len(level))
		for _, row := range level {
			item := link(row)
			item.Children = build(row.group)
			links = append(links, item)
		}
		return links
	}
	return build(placement.RootGroupID)
}

// treeNavigation turns a section's pages into navigation links.
func treeNavigation(pages []content.PageTreeLink) []content.NavigationLink {
	var links []content.NavigationLink
	for _, page := range pages {
		links = append(links, content.NavigationLink{Label: page.Title, URL: page.URL, Children: treeNavigation(page.Children)})
	}
	return links
}

// PageTreeContext resolves an article's page tree place and site section for
// a private preview, with the pages its language publishes on the host.
func (s *Store) PageTreeContext(ctx context.Context, site, host, contentID uuid.UUID) (SiteSectionPlacement, *content.PageTreeView, *content.SiteSectionView, error) {
	if site == uuid.Nil || host == uuid.Nil || contentID == uuid.Nil {
		return SiteSectionPlacement{}, nil, nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return SiteSectionPlacement{}, nil, nil, err
	}
	defer tx.Rollback()
	gate := PublicRenderGate{Item: PublishedItem{ContentID: contentID, SiteID: site, HostID: host}, Modules: s.Modules(ctx)}
	slot, err := s.taxonomyGardenSlot(ctx, tx, site, host, false)
	if err != nil {
		return SiteSectionPlacement{}, nil, nil, err
	}
	var claimed string
	err = tx.QueryRowContext(ctx, s.bind(`SELECT i.translation_group_id,i.type_id,i.locale,COALESCE(pt.ancestry,''),COALESCE(sst.section_key,'') FROM content_items i
		LEFT JOIN page_tree pt ON pt.site_id=i.site_id AND pt.translation_group_id=i.translation_group_id
		LEFT JOIN site_section_types sst ON sst.site_id=i.site_id AND sst.garden_id=? AND sst.type_id=i.type_id
		WHERE i.site_id=? AND i.content_id=?`), s.id(slot), s.id(site), s.id(contentID)).
		Scan(&gate.TranslationGroupID, &gate.Item.TypeID, &gate.Item.Locale, &gate.Section.Ancestry, &claimed)
	if errors.Is(err, sql.ErrNoRows) {
		return SiteSectionPlacement{}, nil, nil, ErrNotFound
	}
	if err != nil {
		return SiteSectionPlacement{}, nil, nil, err
	}
	if gate.Section.PageTree = gate.Section.Ancestry != ""; gate.Section.PageTree {
		gate.Section.GroupID = gate.TranslationGroupID
	}
	if err := s.resolveGateSection(ctx, tx, &gate, claimed); err != nil {
		return SiteSectionPlacement{}, nil, nil, err
	}
	view, section, err := s.loadPublicPageTree(ctx, tx, gate)
	if err != nil {
		return SiteSectionPlacement{}, nil, nil, err
	}
	return gate.Section, view, section, tx.Commit()
}
