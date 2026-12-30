package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

// Garden look navigation modes. Empty inherits from the parent or main garden.
const (
	SiteSectionNavigationInherit = ""
	SiteSectionNavigationTree    = "tree"
	SiteSectionNavigationMenu    = "menu"
	SiteSectionNavigationNone    = "none"
)

// SiteSectionPlacement is where a public article sits in the page tree and
// the garden look values it inherits. It is comparable so it can be part of
// the render gate.
type SiteSectionPlacement struct {
	// PageTree reports that the article's translation group is placed;
	// Ancestry is then its stored ancestry and GroupID the group.
	PageTree bool
	Ancestry string
	GroupID  uuid.UUID
	// Layout, TokenSet, Navigation and MenuKey come from the garden's effective look.
	Layout, TokenSet, Navigation, MenuKey string
	// TreeGeneration and ContentGeneration version the tree and the locale's
	// published titles and paths that tree navigation shows.
	TreeGeneration, ContentGeneration int64
	// MenuGeneration versions the garden's menu when Navigation is "menu".
	MenuGeneration int64
}

// HasLook reports whether the article carries a layout, token set, or navigation choice
// from its garden's effective look.
func (p SiteSectionPlacement) HasLook() bool {
	return p.Layout != "" || p.TokenSet != "" || p.Navigation != ""
}

// Reads reports whether the article reads the page tree at all.
func (p SiteSectionPlacement) Reads() bool { return p.PageTree }

// publicTreeRow is a placed group published in the page's language.
type publicTreeRow struct {
	group, parent uuid.UUID
	ordinal       int
	ancestry      string
	title, url    string
}

// resolveGateSection resolves the effective look values from the article's
// garden (and its parent/main garden).
func (s *Store) resolveGateSection(ctx context.Context, tx *sql.Tx, gate *PublicRenderGate) error {
	gLayout, gTokenSet, gNav, gMenuKey, err := s.gardenEffectiveLook(ctx, tx, gate.Item.SiteID, gate.Item.HostID)
	if err != nil {
		return err
	}
	gate.Section.Layout = gLayout
	gate.Section.TokenSet = gTokenSet
	if gNav != "" {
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
	if placement.HasLook() {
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

// PageTreeContext resolves an article's page tree place and garden look for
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
	err = tx.QueryRowContext(ctx, s.bind(`SELECT i.translation_group_id,i.type_id,i.locale,COALESCE(pt.ancestry,'') FROM content_items i
		LEFT JOIN page_tree pt ON pt.site_id=i.site_id AND pt.translation_group_id=i.translation_group_id
		WHERE i.site_id=? AND i.content_id=?`), s.id(site), s.id(contentID)).
		Scan(&gate.TranslationGroupID, &gate.Item.TypeID, &gate.Item.Locale, &gate.Section.Ancestry)
	if errors.Is(err, sql.ErrNoRows) {
		return SiteSectionPlacement{}, nil, nil, ErrNotFound
	}
	if err != nil {
		return SiteSectionPlacement{}, nil, nil, err
	}
	if gate.Section.PageTree = gate.Section.Ancestry != ""; gate.Section.PageTree {
		gate.Section.GroupID = gate.TranslationGroupID
	}
	if err := s.resolveGateSection(ctx, tx, &gate); err != nil {
		return SiteSectionPlacement{}, nil, nil, err
	}
	view, section, err := s.loadPublicPageTree(ctx, tx, gate)
	if err != nil {
		return SiteSectionPlacement{}, nil, nil, err
	}
	return gate.Section, view, section, tx.Commit()
}
