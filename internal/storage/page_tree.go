package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// The page tree places translation groups, so every language of an article
// shares one position (decision D7, like taxonomy parents in schema 220). A
// group joins the tree only when an operator places it. A position is not
// revision data: a move creates no revision, advances no publication generation
// and never changes a published path in any language.
//
// Every tree and site section change advances the coarse dependency scope
// "tree" (site, key ""). Its generation is also the tree's concurrency version,
// so the desk moves pages against the tree it last read.

// MaxPageTreeDepth is the number of levels the tree allows, so depths 0 to 7.
const MaxPageTreeDepth = 8

// MaxPageTreeNodes bounds the groups placed in one site's tree.
const MaxPageTreeNodes = 2000

// MaxPageTreeOutside bounds the pages outside the tree that one read lists.
const MaxPageTreeOutside = 500

// pageTreeScope is the dependency scope of the page tree and site sections.
const pageTreeScope = "tree"

// ErrPageTreePlacement rejects a parent outside the tree, the group itself,
// one of its descendants or a position deeper than MaxPageTreeDepth.
var ErrPageTreePlacement = fmt.Errorf("invalid page tree placement: %w", ErrInvalid)

// ErrPageTreeFull rejects a placement beyond MaxPageTreeNodes.
var ErrPageTreeFull = fmt.Errorf("the page tree is full: %w", ErrInvalid)

// ErrSiteSectionRoot refuses to remove a site section's root from the tree.
var ErrSiteSectionRoot = fmt.Errorf("the page is the root of a site section: %w", ErrConflict)

// PageTreeItem is one language of a placed translation group as the desk shows
// it: the draft title, the published path and the publication state.
type PageTreeItem struct {
	ContentID         uuid.UUID `json:"content_id"`
	Locale            string    `json:"locale"`
	Title             string    `json:"title"`
	Path              string    `json:"path,omitempty"`
	DraftRevision     int64     `json:"draft_revision"`
	PublishedRevision int64     `json:"published_revision,omitempty"`
	Scheduled         bool      `json:"scheduled,omitempty"`
	Trashed           bool      `json:"trashed,omitempty"`
}

// PageTreeNode is one translation group in the tree, or outside it.
type PageTreeNode struct {
	GroupID  uuid.UUID      `json:"translation_group_id"`
	ParentID uuid.UUID      `json:"parent_group_id,omitzero"`
	Ordinal  int            `json:"ordinal"`
	TypeID   uuid.UUID      `json:"type_id"`
	Items    []PageTreeItem `json:"items"`
}

// PageTree is the desk's view of the tree: its version, the placed groups
// with their languages (parents before children, siblings in order), pages that
// are not placed, and the site sections.
type PageTree struct {
	Version          int64          `json:"version"`
	Nodes            []PageTreeNode `json:"nodes"`
	Outside          []PageTreeNode `json:"outside"`
	OutsideTruncated bool           `json:"outside_truncated,omitempty"`
	OutsideNext      string         `json:"outside_next,omitempty"`
	Sections         []SiteSection  `json:"sections"`
}

// pageTreeRow is one stored position.
type pageTreeRow struct {
	group, parent, garden uuid.UUID
	ordinal               int
	ancestry              string
}

// pageTreeDepth is the depth of a node with this ancestry: 0 at the top level.
func pageTreeDepth(ancestry string) int { return strings.Count(ancestry, "/") - 1 }

// pageTreeAncestors lists the group IDs of an ancestry, top first.
func pageTreeAncestors(ancestry string) []uuid.UUID {
	var ids []uuid.UUID
	for part := range strings.SplitSeq(strings.Trim(ancestry, "/"), "/") {
		if id, err := uuid.Parse(part); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// childAncestry is the ancestry of a node's children.
func childAncestry(row pageTreeRow) string { return row.ancestry + row.group.String() + "/" }

// PageTreeVersion is the tree's current version. The generation row starts at 1,
// so a site without one reads 1 as well.
func (s *Store) PageTreeVersion(ctx context.Context, site uuid.UUID) (int64, error) {
	if site == uuid.Nil {
		return 0, ErrInvalid
	}
	return s.readPageTreeVersion(ctx, s.db, site)
}

func (s *Store) readPageTreeVersion(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, site uuid.UUID) (int64, error) {
	var version int64
	err := q.QueryRowContext(ctx, s.bind(`SELECT generation FROM dependency_generations WHERE site_id=? AND scope=? AND scope_key=''`),
		s.id(site), pageTreeScope).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 1, nil
	}
	return version, err
}

// lockPageTree serializes tree and section writers of a site on the tree's
// generation row and compares it with the version the operator read. A
// negative expectation skips the comparison (content purge).
func (s *Store) lockPageTree(ctx context.Context, tx *sql.Tx, site uuid.UUID, expected int64) error {
	seed := "INSERT INTO dependency_generations(site_id,scope,scope_key,generation) VALUES (?,?,'',1)"
	if s.engine == PostgreSQL {
		seed += " ON CONFLICT(site_id,scope,scope_key) DO NOTHING"
	} else {
		seed = strings.Replace(seed, "INSERT", "INSERT IGNORE", 1)
	}
	if _, err := tx.ExecContext(ctx, s.bind(seed), s.id(site), pageTreeScope); err != nil {
		return err
	}
	var current int64
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT generation FROM dependency_generations WHERE site_id=? AND scope=? AND scope_key='' FOR UPDATE`),
		s.id(site), pageTreeScope).Scan(&current); err != nil {
		return err
	}
	if expected >= 0 && current != expected {
		return ErrConflict
	}
	return nil
}

// advancePageTree moves the tree's generation after a change and returns it.
func (s *Store) advancePageTree(ctx context.Context, tx *sql.Tx, site uuid.UUID) (int64, error) {
	if err := s.advanceDependency(ctx, tx, site, pageTreeScope, ""); err != nil {
		return 0, err
	}
	return s.readPageTreeVersion(ctx, tx, site)
}

func (s *Store) readPageTreeRow(ctx context.Context, tx *sql.Tx, site, group uuid.UUID) (pageTreeRow, bool, error) {
	row := pageTreeRow{group: group}
	var parent uuid.NullUUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT parent_group_id,garden_id,ordinal,ancestry FROM page_tree WHERE site_id=? AND translation_group_id=?`),
		s.id(site), s.id(group)).Scan(&parent, &row.garden, &row.ordinal, &row.ancestry)
	if errors.Is(err, sql.ErrNoRows) {
		return pageTreeRow{}, false, nil
	}
	row.parent = parent.UUID
	return row, err == nil, err
}

// parentClause matches the siblings under parent, the top level for uuid.Nil.
func (s *Store) parentClause(parent uuid.UUID) (string, []any) {
	if parent == uuid.Nil {
		return "parent_group_id IS NULL", nil
	}
	return "parent_group_id=?", []any{s.id(parent)}
}

// shiftSiblings adds delta to the ordinals of parent's children in garden at or after
// from, leaving the group except out.
func (s *Store) shiftSiblings(ctx context.Context, tx *sql.Tx, site, garden, parent, except uuid.UUID, from, delta int) error {
	clause, args := s.parentClause(parent)
	args = append([]any{delta, s.id(site), s.id(garden)}, args...)
	args = append(args, from, s.id(except))
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE page_tree SET ordinal=ordinal+? WHERE site_id=? AND garden_id=? AND `+clause+` AND ordinal>=? AND translation_group_id<>?`), args...)
	return err
}

// rewriteDescendants replaces the ancestry prefix of every node below a moved
// node, so ancestors stay materialized without recursive queries.
func (s *Store) rewriteDescendants(ctx context.Context, tx *sql.Tx, site uuid.UUID, oldPrefix, newPrefix string) error {
	if oldPrefix == newPrefix {
		return nil
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT translation_group_id,ancestry FROM page_tree WHERE site_id=? AND ancestry LIKE ?`),
		s.id(site), oldPrefix+"%")
	if err != nil {
		return err
	}
	type change struct {
		group    uuid.UUID
		ancestry string
	}
	var changes []change
	for rows.Next() {
		var c change
		if err := rows.Scan(&c.group, &c.ancestry); err != nil {
			rows.Close()
			return err
		}
		c.ancestry = newPrefix + strings.TrimPrefix(c.ancestry, oldPrefix)
		if len(c.ancestry) > 768 || pageTreeDepth(c.ancestry) >= s.Limits().MaxPageTreeDepth {
			rows.Close()
			return ErrPageTreePlacement
		}
		changes = append(changes, c)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, c := range changes {
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE page_tree SET ancestry=? WHERE site_id=? AND translation_group_id=?`),
			c.ancestry, s.id(site), s.id(c.group)); err != nil {
			return err
		}
	}
	return nil
}

// subtreeHeight is the number of levels below a node: 0 for a leaf.
func (s *Store) subtreeHeight(ctx context.Context, tx *sql.Tx, site uuid.UUID, row pageTreeRow) (int, error) {
	prefix := childAncestry(row)
	var deepest sql.NullInt64
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT MAX(LENGTH(ancestry)) FROM page_tree WHERE site_id=? AND ancestry LIKE ?`),
		s.id(site), prefix+"%").Scan(&deepest); err != nil {
		return 0, err
	}
	if !deepest.Valid {
		return 0, nil
	}
	// Every level adds one canonical UUID and a slash.
	return int(deepest.Int64-int64(len(prefix)))/37 + 1, nil
}

// TranslationGroupGarden returns the owning garden ID of a translation group on site.
func (s *Store) TranslationGroupGarden(ctx context.Context, site, group uuid.UUID) (uuid.UUID, error) {
	if site == uuid.Nil || group == uuid.Nil {
		return uuid.Nil, ErrInvalid
	}
	var gardenID uuid.UUID
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM translation_groups WHERE site_id=? AND translation_group_id=?`),
		s.id(site), s.id(group)).Scan(&gardenID)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return gardenID, err
}

// PlacePageTreeNode puts a translation group under parent (uuid.Nil for the top
// level) at position among its new siblings, clamped to the end. The group
// keeps its descendants. expected is the tree version the operator read; the
// result is the version after the move.
func (s *Store) PlacePageTreeNode(ctx context.Context, site, group, parent uuid.UUID, position int, expected int64) (int64, error) {
	if site == uuid.Nil || group == uuid.Nil || group == parent || position < 0 || expected < 0 {
		return 0, ErrInvalid
	}
	var version int64
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockPageTree(ctx, tx, site, expected); err != nil {
			return err
		}
		var groupSite, groupGarden uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind(`SELECT site_id,garden_id FROM translation_groups WHERE translation_group_id=?`), s.id(group)).Scan(&groupSite, &groupGarden)
		if errors.Is(err, sql.ErrNoRows) || err == nil && groupSite != site {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		current, placed, err := s.readPageTreeRow(ctx, tx, site, group)
		if err != nil {
			return err
		}
		ancestry := "/"
		if parent != uuid.Nil {
			above, ok, err := s.readPageTreeRow(ctx, tx, site, parent)
			if err != nil {
				return err
			}
			if !ok || above.garden != groupGarden || strings.Contains(above.ancestry, group.String()) {
				return ErrPageTreePlacement
			}
			ancestry = childAncestry(above)
		}
		limits := s.Limits()
		height := 0
		if placed {
			if height, err = s.subtreeHeight(ctx, tx, site, current); err != nil {
				return err
			}
		} else {
			var count int
			if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM page_tree WHERE site_id=? AND garden_id=?`), s.id(site), s.id(groupGarden)).Scan(&count); err != nil {
				return err
			}
			if count >= limits.MaxPageTreeNodes {
				return ErrPageTreeFull
			}
		}
		if pageTreeDepth(ancestry)+height >= limits.MaxPageTreeDepth {
			return ErrPageTreePlacement
		}
		if placed {
			// Close the gap the group leaves among its old siblings.
			if err := s.shiftSiblings(ctx, tx, site, current.garden, current.parent, group, current.ordinal+1, -1); err != nil {
				return err
			}
		}
		clause, args := s.parentClause(parent)
		var siblings int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM page_tree WHERE site_id=? AND garden_id=? AND `+clause+` AND translation_group_id<>?`),
			append(append([]any{s.id(site), s.id(groupGarden)}, args...), s.id(group))...).Scan(&siblings); err != nil {
			return err
		}
		position = min(position, siblings)
		if err := s.shiftSiblings(ctx, tx, site, groupGarden, parent, group, position, 1); err != nil {
			return err
		}
		if placed {
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE page_tree SET parent_group_id=?,ordinal=?,ancestry=? WHERE site_id=? AND translation_group_id=?`),
				s.nullableID(parent), position, ancestry, s.id(site), s.id(group)); err != nil {
				return err
			}
			moved := pageTreeRow{group: group, parent: parent, garden: groupGarden, ordinal: position, ancestry: ancestry}
			if err := s.rewriteDescendants(ctx, tx, site, childAncestry(current), childAncestry(moved)); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO page_tree(site_id,translation_group_id,parent_group_id,ordinal,ancestry,garden_id) VALUES (?,?,?,?,?,?)`),
			s.id(site), s.id(group), s.nullableID(parent), position, ancestry, s.id(groupGarden)); err != nil {
			return err
		}
		version, err = s.advancePageTree(ctx, tx, site)
		return err
	})
	return version, err
}

// RemovePageTreeNode takes a group out of the tree. Its children move up into
// its place, in order. A site section's root stays until the section is
// deleted.
func (s *Store) RemovePageTreeNode(ctx context.Context, site, group uuid.UUID, expected int64) (int64, error) {
	if site == uuid.Nil || group == uuid.Nil || expected < 0 {
		return 0, ErrInvalid
	}
	var version int64
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockPageTree(ctx, tx, site, expected); err != nil {
			return err
		}
		var root bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM site_sections WHERE site_id=? AND root_group_id=?)`),
			s.id(site), s.id(group)).Scan(&root); err != nil {
			return err
		}
		if root {
			return ErrSiteSectionRoot
		}
		removed, err := s.detachPageTreeNode(ctx, tx, site, group)
		if err != nil {
			return err
		}
		if !removed {
			return ErrNotFound
		}
		version, err = s.advancePageTree(ctx, tx, site)
		return err
	})
	return version, err
}

// detachPageTreeNode removes a locked tree's node and lifts its children into
// its place. It reports whether the group was in the tree.
func (s *Store) detachPageTreeNode(ctx context.Context, tx *sql.Tx, site, group uuid.UUID) (bool, error) {
	row, ok, err := s.readPageTreeRow(ctx, tx, site, group)
	if err != nil || !ok {
		return false, err
	}
	children, err := s.pageTreeChildren(ctx, tx, site, group)
	if err != nil {
		return false, err
	}
	// The siblings after the node make room for its children.
	if err := s.shiftSiblings(ctx, tx, site, row.garden, row.parent, group, row.ordinal+1, len(children)-1); err != nil {
		return false, err
	}
	for index, child := range children {
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE page_tree SET parent_group_id=?,ordinal=?,ancestry=? WHERE site_id=? AND translation_group_id=?`),
			s.nullableID(row.parent), row.ordinal+index, row.ancestry, s.id(site), s.id(child)); err != nil {
			return false, err
		}
	}
	if err := s.rewriteDescendants(ctx, tx, site, childAncestry(row), row.ancestry); err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, s.bind(`DELETE FROM page_tree WHERE site_id=? AND translation_group_id=?`), s.id(site), s.id(group))
	return true, err
}

func (s *Store) pageTreeChildren(ctx context.Context, tx *sql.Tx, site, parent uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT translation_group_id FROM page_tree WHERE site_id=? AND parent_group_id=? ORDER BY ordinal,translation_group_id`),
		s.id(site), s.id(parent))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// purgePageTreeGroup runs when content purge deletes a translation group's last
// language: the group leaves the tree like a removal, and a site section rooted
// there is deleted with its member types.
func (s *Store) purgePageTreeGroup(ctx context.Context, tx *sql.Tx, site, group uuid.UUID) error {
	var placed bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM page_tree WHERE site_id=? AND translation_group_id=?)`),
		s.id(site), s.id(group)).Scan(&placed); err != nil || !placed {
		return err
	}
	if err := s.lockPageTree(ctx, tx, site, -1); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM site_sections WHERE site_id=? AND root_group_id=?`), s.id(site), s.id(group)); err != nil {
		return err
	}
	if _, err := s.detachPageTreeNode(ctx, tx, site, group); err != nil {
		return err
	}
	_, err := s.advancePageTree(ctx, tx, site)
	return err
}

// PageTree reads the tree for the desk. Each group lists its languages with the
// draft title, published path and state; pages outside the tree follow, up to
// MaxPageTreeOutside groups.
func (s *Store) PageTree(ctx context.Context, site uuid.UUID) (PageTree, error) {
	return s.PageTreeAfter(ctx, site, uuid.Nil, uuid.Nil, "")
}

// PageTreeAfter keeps the hierarchy intact and pages through unplaced groups.
// An omitted outsideType selects core/page. Filter by type and language before
// applying the limit so a grant never gets a hidden group's cursor.
func (s *Store) PageTreeAfter(ctx context.Context, site, after, outsideType uuid.UUID, locale string) (PageTree, error) {
	return s.readPageTreeForGarden(ctx, site, uuid.Nil, after, outsideType, locale, MaxPageTreeOutside)
}

// PageTreeForGarden reads the page tree scoped to one garden (uuid.Nil reads across the whole site).
func (s *Store) PageTreeForGarden(ctx context.Context, site, gardenID, after, outsideType uuid.UUID, locale string) (PageTree, error) {
	return s.readPageTreeForGarden(ctx, site, gardenID, after, outsideType, locale, MaxPageTreeOutside)
}

// PageTreeForScope reads the page tree restricted to the caller's editorial
// reach (garden, locale, type, and own-content limits). A named scope.GardenID
// outside reach returns ErrNotFound.
func (s *Store) PageTreeForScope(ctx context.Context, scope EditorialScope, after, outsideType uuid.UUID) (PageTree, error) {
	return s.readPageTreeForScope(ctx, scope, after, outsideType, MaxPageTreeOutside)
}

func (s *Store) readPageTree(ctx context.Context, site, after, outsideType uuid.UUID, locale string, limit int) (PageTree, error) {
	return s.readPageTreeForGarden(ctx, site, uuid.Nil, after, outsideType, locale, limit)
}

func (s *Store) readPageTreeForGarden(ctx context.Context, site, gardenID, after, outsideType uuid.UUID, locale string, limit int) (PageTree, error) {
	reach := EverythingReach()
	if locale != "" {
		reach = LocaleReach(locale)
	}
	return s.readPageTreeForScope(ctx, EditorialScope{SiteID: site, GardenID: gardenID, Reach: reach}, after, outsideType, limit)
}

func (s *Store) readPageTreeForScope(ctx context.Context, scope EditorialScope, after, outsideType uuid.UUID, limit int) (PageTree, error) {
	site := scope.SiteID
	if site == uuid.Nil || limit < 1 || limit > MaxPageTreeOutside {
		return PageTree{}, ErrInvalid
	}
	reach := scope.effectiveReach()
	if scope.GardenID != uuid.Nil && (reach.Empty() || !reach.coversGarden(scope.GardenID)) {
		return PageTree{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PageTree{}, err
	}
	defer tx.Rollback()
	tree := PageTree{Nodes: []PageTreeNode{}, Outside: []PageTreeNode{}, Sections: []SiteSection{}}
	if tree.Version, err = s.readPageTreeVersion(ctx, tx, site); err != nil {
		return PageTree{}, err
	}
	if reach.Empty() {
		return tree, tx.Commit()
	}
	var allGardens bool
	var allowedGardens []uuid.UUID
	if scope.GardenID != uuid.Nil {
		allowedGardens = []uuid.UUID{scope.GardenID}
	} else {
		allGardens, allowedGardens = reach.gardenFilter()
		if !allGardens && len(allowedGardens) == 0 {
			return tree, tx.Commit()
		}
	}
	treeQuery := `SELECT t.translation_group_id,t.parent_group_id,t.ordinal,g.type_id FROM page_tree t
		JOIN translation_groups g ON g.translation_group_id=t.translation_group_id WHERE t.site_id=?`
	treeArgs := []any{s.id(site)}
	if !allGardens {
		if len(allowedGardens) == 1 {
			treeQuery += ` AND t.garden_id=?`
			treeArgs = append(treeArgs, s.id(allowedGardens[0]))
		} else {
			treeQuery += ` AND t.garden_id IN (` + placeholders(len(allowedGardens)) + `)`
			for _, gid := range allowedGardens {
				treeArgs = append(treeArgs, s.id(gid))
			}
		}
	}
	rows, err := tx.QueryContext(ctx, s.bind(treeQuery), treeArgs...)
	if err != nil {
		return PageTree{}, err
	}
	var placed []PageTreeNode
	for rows.Next() {
		var node PageTreeNode
		var parent uuid.NullUUID
		if err := rows.Scan(&node.GroupID, &parent, &node.Ordinal, &node.TypeID); err != nil {
			rows.Close()
			return PageTree{}, err
		}
		node.ParentID = parent.UUID
		placed = append(placed, node)
	}
	if err := rows.Close(); err != nil {
		return PageTree{}, err
	}
	tree.Nodes = orderPageTree(placed)
	args := []any{s.id(site)}
	query := `SELECT g.translation_group_id,g.type_id FROM translation_groups g
		JOIN content_types ct ON ct.type_id=g.type_id AND ct.site_id=g.site_id
		WHERE g.site_id=?`
	if !allGardens {
		if len(allowedGardens) == 1 {
			query += ` AND g.garden_id=?`
			args = append(args, s.id(allowedGardens[0]))
		} else {
			query += ` AND g.garden_id IN (` + placeholders(len(allowedGardens)) + `)`
			for _, gid := range allowedGardens {
				args = append(args, s.id(gid))
			}
		}
	}
	query += ` AND NOT EXISTS (SELECT 1 FROM page_tree t WHERE t.site_id=g.site_id AND t.translation_group_id=g.translation_group_id)
			AND EXISTS (SELECT 1 FROM content_items i WHERE i.site_id=g.site_id AND i.translation_group_id=g.translation_group_id AND i.trashed=FALSE`
	if clause, rArgs := s.reachWhere(reach, "i"); clause != "" {
		query += " AND " + clause
		args = append(args, rArgs...)
	}
	query += ")"
	if outsideType == uuid.Nil {
		query += " AND ct.namespace='core' AND ct.api_key='page'"
	} else {
		query += " AND g.type_id=?"
		args = append(args, s.id(outsideType))
	}
	if after != uuid.Nil {
		query += " AND g.translation_group_id>?"
		args = append(args, s.id(after))
	}
	rows, err = tx.QueryContext(ctx, s.bind(query+" ORDER BY g.translation_group_id LIMIT ?"), append(args, limit+1)...)
	if err != nil {
		return PageTree{}, err
	}
	for rows.Next() {
		var node PageTreeNode
		if err := rows.Scan(&node.GroupID, &node.TypeID); err != nil {
			rows.Close()
			return PageTree{}, err
		}
		tree.Outside = append(tree.Outside, node)
	}
	if err := rows.Close(); err != nil {
		return PageTree{}, err
	}
	if len(tree.Outside) > limit {
		tree.Outside, tree.OutsideTruncated = tree.Outside[:limit], true
		tree.OutsideNext = tree.Outside[limit-1].GroupID.String()
	}
	if err := s.loadPageTreeItemsForReach(ctx, tx, site, tree.Nodes, false, reach); err != nil {
		return PageTree{}, err
	}
	if err := s.loadPageTreeItemsForReach(ctx, tx, site, tree.Outside, true, reach); err != nil {
		return PageTree{}, err
	}
	if allGardens {
		if tree.Sections, err = s.readSiteSections(ctx, tx, site); err != nil {
			return PageTree{}, err
		}
	} else {
		slots, sErr := s.gardenSlotsForIDs(ctx, tx, site, allowedGardens)
		if sErr != nil {
			return PageTree{}, sErr
		}
		if tree.Sections, err = s.readSiteSectionsInGardens(ctx, tx, site, slots); err != nil {
			return PageTree{}, err
		}
	}
	return tree, tx.Commit()
}

// orderPageTree puts parents before their children and siblings in order.
func orderPageTree(nodes []PageTreeNode) []PageTreeNode {
	children := map[uuid.UUID][]PageTreeNode{}
	for _, node := range nodes {
		children[node.ParentID] = append(children[node.ParentID], node)
	}
	ordered := make([]PageTreeNode, 0, len(nodes))
	var walk func(parent uuid.UUID)
	walk = func(parent uuid.UUID) {
		level := children[parent]
		slices.SortFunc(level, func(a, b PageTreeNode) int {
			if a.Ordinal != b.Ordinal {
				return a.Ordinal - b.Ordinal
			}
			return strings.Compare(a.GroupID.String(), b.GroupID.String())
		})
		for _, node := range level {
			ordered = append(ordered, node)
			walk(node.GroupID)
		}
	}
	walk(uuid.Nil)
	return ordered
}

// loadPageTreeItemsForReach fills each node's visible languages in batches of groups.
func (s *Store) loadPageTreeItemsForReach(ctx context.Context, tx *sql.Tx, site uuid.UUID, nodes []PageTreeNode, skipTrashed bool, reach Reach) error {
	index := make(map[uuid.UUID]int, len(nodes))
	for i := range nodes {
		index[nodes[i].GroupID] = i
		nodes[i].Items = []PageTreeItem{}
	}
	if reach.Empty() {
		return nil
	}
	reachClause, reachArgs := s.reachWhere(reach, "i")
	const batch = 200
	for start := 0; start < len(nodes); start += batch {
		end := min(start+batch, len(nodes))
		args := []any{s.id(site)}
		for _, node := range nodes[start:end] {
			args = append(args, s.id(node.GroupID))
		}
		query := `SELECT i.translation_group_id,i.content_id,i.locale,COALESCE(a.title,''),i.draft_revision,COALESCE(p.revision,0),COALESCE(p.canonical_path,''),i.trashed,
			EXISTS (SELECT 1 FROM publication_schedules ps WHERE ps.content_id=i.content_id AND ps.state='pending')
			FROM content_items i
			LEFT JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision
			LEFT JOIN published_items p ON p.content_id=i.content_id
			WHERE i.site_id=? AND i.translation_group_id IN (?` + strings.Repeat(",?", end-start-1) + `)`
		if skipTrashed {
			query += " AND i.trashed=FALSE"
		}
		if reachClause != "" {
			query += " AND " + reachClause
			args = append(args, reachArgs...)
		}
		rows, err := tx.QueryContext(ctx, s.bind(query+" ORDER BY i.locale"), args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var group uuid.UUID
			var item PageTreeItem
			if err := rows.Scan(&group, &item.ContentID, &item.Locale, &item.Title, &item.DraftRevision, &item.PublishedRevision, &item.Path,
				&item.Trashed, &item.Scheduled); err != nil {
				rows.Close()
				return err
			}
			if i, ok := index[group]; ok {
				nodes[i].Items = append(nodes[i].Items, item)
			}
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}

// FilterPageTreeByLocale returns a copy of tree whose item metadata is restricted
// to allowedLocale while preserving the shared hierarchy and section layout.
// When allowedLocale is empty (site-wide editorial grant), tree is returned unchanged.
func FilterPageTreeByLocale(tree PageTree, allowedLocale string) PageTree {
	if allowedLocale == "" {
		return tree
	}
	filterItems := func(items []PageTreeItem) []PageTreeItem {
		out := make([]PageTreeItem, 0, len(items))
		for _, item := range items {
			if item.Locale == allowedLocale {
				out = append(out, item)
			}
		}
		return out
	}
	filtered := tree
	filtered.Nodes = make([]PageTreeNode, len(tree.Nodes))
	for i, node := range tree.Nodes {
		node.Items = filterItems(node.Items)
		filtered.Nodes[i] = node
	}
	filtered.Outside = make([]PageTreeNode, 0, len(tree.Outside))
	for _, node := range tree.Outside {
		items := filterItems(node.Items)
		if len(items) == 0 {
			continue
		}
		node.Items = items
		filtered.Outside = append(filtered.Outside, node)
	}
	return filtered
}
