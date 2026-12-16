package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
)

// A site section gives a page tree subtree its own theme layout family, design
// token set and navigation, inherited by every page below its root. Each value
// is chosen separately: an empty one inherits from the nearest enclosing
// section, then the theme default. The section's title and URL in a language
// are its root page's. Articles of a member type belong to the section even
// outside the tree.

// SiteSectionsEnabled is the one check behind site sections: the section API,
// the desk's section settings and the section values public pages and
// previews resolve. It is the "sections" module; while it is off, stored
// sections stay and pages render with the ordinary theme lookup. The page
// tree itself is always on.
func (s *Store) SiteSectionsEnabled(ctx context.Context) bool {
	return s.ModuleOn(ctx, builtinmodules.Sections)
}

// MaxSiteSections bounds the sections of one site.
const MaxSiteSections = 64

// MaxSiteSectionTypes bounds the member types of one section.
const MaxSiteSectionTypes = 32

// Site section navigation modes. NavigationInherit (empty) takes the enclosing
// section's choice.
const (
	SiteSectionNavigationInherit = ""
	SiteSectionNavigationTree    = "tree"
	SiteSectionNavigationMenu    = "menu"
	SiteSectionNavigationNone    = "none"
)

// SiteSection is a stored section.
type SiteSection struct {
	Key         string      `json:"key"`
	RootGroupID uuid.UUID   `json:"root_group_id"`
	Layout      string      `json:"layout,omitempty"`
	TokenSet    string      `json:"token_set,omitempty"`
	Navigation  string      `json:"navigation,omitempty"`
	MenuKey     string      `json:"menu_key,omitempty"`
	TypeIDs     []uuid.UUID `json:"type_ids"`
	Version     int64       `json:"version"`
	UpdatedBy   uuid.UUID   `json:"updated_by"`
	UpdatedAt   time.Time   `json:"updated_at"`
}

// SiteSectionSettings are the values an operator chooses for a section.
type SiteSectionSettings struct {
	Layout     string      `json:"layout"`
	TokenSet   string      `json:"token_set"`
	Navigation string      `json:"navigation"`
	MenuKey    string      `json:"menu_key"`
	TypeIDs    []uuid.UUID `json:"type_ids"`
}

// SiteSectionTypeConflict names the section that already claims a member type.
type SiteSectionTypeConflict struct {
	TypeID  uuid.UUID
	Section string
}

func (e *SiteSectionTypeConflict) Error() string {
	return fmt.Sprintf("type %s belongs to site section %q", e.TypeID, e.Section)
}
func (e *SiteSectionTypeConflict) Unwrap() error { return ErrConflict }

var ErrSectionTreeChanged = fmt.Errorf("section inheritance may have changed: %w", ErrConflict)

// ErrSiteSectionRootTaken refuses a second section on the same root page.
var ErrSiteSectionRootTaken = fmt.Errorf("the page is already the root of a site section: %w", ErrConflict)

// ErrSiteSectionLimit refuses a section beyond MaxSiteSections.
var ErrSiteSectionLimit = fmt.Errorf("too many site sections: %w", ErrInvalid)

// ValidSiteSectionKey checks a section key: lowercase letters, digits and
// single hyphens, up to 48 bytes, like a menu key.
func ValidSiteSectionKey(key string) bool { return content.ValidNavigationKey(key) }

// normalizeSiteSectionSettings validates the settings and orders the types.
func normalizeSiteSectionSettings(in SiteSectionSettings) (SiteSectionSettings, error) {
	if in.Layout != "" && !content.ValidLayoutKey(in.Layout) || in.TokenSet != "" && !content.ValidLayoutKey(in.TokenSet) {
		return SiteSectionSettings{}, ErrInvalid
	}
	switch in.Navigation {
	case SiteSectionNavigationMenu:
		if !content.ValidNavigationKey(in.MenuKey) {
			return SiteSectionSettings{}, ErrInvalid
		}
	case SiteSectionNavigationInherit, SiteSectionNavigationTree, SiteSectionNavigationNone:
		if in.MenuKey != "" {
			return SiteSectionSettings{}, ErrInvalid
		}
	default:
		return SiteSectionSettings{}, ErrInvalid
	}
	if len(in.TypeIDs) > MaxSiteSectionTypes {
		return SiteSectionSettings{}, ErrInvalid
	}
	types := slices.Clone(in.TypeIDs)
	slices.SortFunc(types, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	if slices.Contains(types, uuid.Nil) || len(slices.Compact(slices.Clone(types))) != len(types) {
		return SiteSectionSettings{}, ErrInvalid
	}
	if types == nil {
		types = []uuid.UUID{}
	}
	in.TypeIDs = types
	return in, nil
}

// SiteSections lists a site's sections in key order.
func (s *Store) SiteSections(ctx context.Context, site uuid.UUID) ([]SiteSection, error) {
	if site == uuid.Nil {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	sections, err := s.readSiteSections(ctx, tx, site)
	if err != nil {
		return nil, err
	}
	return sections, tx.Commit()
}

// SiteSection reads one section.
func (s *Store) SiteSection(ctx context.Context, site uuid.UUID, key string) (SiteSection, error) {
	if !ValidSiteSectionKey(key) {
		return SiteSection{}, ErrNotFound
	}
	sections, err := s.SiteSections(ctx, site)
	if err != nil {
		return SiteSection{}, err
	}
	for _, section := range sections {
		if section.Key == key {
			return section, nil
		}
	}
	return SiteSection{}, ErrNotFound
}

func (s *Store) readSiteSections(ctx context.Context, tx *sql.Tx, site uuid.UUID) ([]SiteSection, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT section_key,root_group_id,layout_key,token_set,navigation_mode,menu_key,version,updated_by,updated_at
		FROM site_sections WHERE site_id=? ORDER BY section_key`), s.id(site))
	if err != nil {
		return nil, err
	}
	sections := []SiteSection{}
	index := map[string]int{}
	for rows.Next() {
		var section SiteSection
		if err := rows.Scan(&section.Key, &section.RootGroupID, &section.Layout, &section.TokenSet, &section.Navigation, &section.MenuKey,
			&section.Version, &section.UpdatedBy, &section.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		section.UpdatedAt = section.UpdatedAt.UTC()
		section.TypeIDs = []uuid.UUID{}
		index[section.Key] = len(sections)
		sections = append(sections, section)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	rows, err = tx.QueryContext(ctx, s.bind(`SELECT section_key,type_id FROM site_section_types WHERE site_id=?`), s.id(site))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var typeID uuid.UUID
		if err := rows.Scan(&key, &typeID); err != nil {
			return nil, err
		}
		if i, ok := index[key]; ok {
			sections[i].TypeIDs = append(sections[i].TypeIDs, typeID)
		}
	}
	for i := range sections {
		slices.SortFunc(sections[i].TypeIDs, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	}
	return sections, rows.Err()
}

// CreateSiteSection makes a placed page the root of a new section. It returns
// the section and the page tree version afterwards.
func (s *Store) CreateSiteSection(ctx context.Context, site, actor uuid.UUID, key string, root uuid.UUID, treeVersion int64, in SiteSectionSettings) (SiteSection, int64, error) {
	if site == uuid.Nil || actor == uuid.Nil || root == uuid.Nil || treeVersion < 1 || !ValidSiteSectionKey(key) {
		return SiteSection{}, 0, ErrInvalid
	}
	in, err := normalizeSiteSectionSettings(in)
	if err != nil {
		return SiteSection{}, 0, err
	}
	var section SiteSection
	var version int64
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockPageTree(ctx, tx, site, treeVersion); err != nil {
			if errors.Is(err, ErrConflict) {
				return ErrSectionTreeChanged
			}
			return err
		}
		if _, placed, err := s.readPageTreeRow(ctx, tx, site, root); err != nil {
			return err
		} else if !placed {
			return ErrPageTreePlacement
		}
		var count, sameKey, sameRoot int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*),
			COALESCE(SUM(CASE WHEN section_key=? THEN 1 ELSE 0 END),0),COALESCE(SUM(CASE WHEN root_group_id=? THEN 1 ELSE 0 END),0)
			FROM site_sections WHERE site_id=?`), key, s.id(root), s.id(site)).Scan(&count, &sameKey, &sameRoot); err != nil {
			return err
		}
		switch {
		case sameKey > 0:
			return ErrConflict
		case sameRoot > 0:
			return ErrSiteSectionRootTaken
		case count >= MaxSiteSections:
			return ErrSiteSectionLimit
		}
		version, err = s.advancePageTree(ctx, tx, site)
		if err != nil {
			return err
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_sections(site_id,section_key,root_group_id,layout_key,token_set,navigation_mode,menu_key,version,updated_by,updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?)`), s.id(site), key, s.id(root), in.Layout, in.TokenSet, in.Navigation, in.MenuKey, version, s.id(actor), now); err != nil {
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		if err := s.writeSiteSectionTypes(ctx, tx, site, key, in.TypeIDs); err != nil {
			return err
		}
		section = SiteSection{Key: key, RootGroupID: root, Layout: in.Layout, TokenSet: in.TokenSet, Navigation: in.Navigation, MenuKey: in.MenuKey,
			TypeIDs: in.TypeIDs, Version: version, UpdatedBy: actor, UpdatedAt: now}
		return nil
	})
	return section, version, err
}

// UpdateSiteSection replaces a section's settings when its version still
// matches. It returns the section and the page tree version afterwards.
func (s *Store) UpdateSiteSection(ctx context.Context, site, actor uuid.UUID, key string, expected, treeVersion int64, in SiteSectionSettings) (SiteSection, int64, error) {
	if site == uuid.Nil || actor == uuid.Nil || !ValidSiteSectionKey(key) || expected < 1 || treeVersion < 1 {
		return SiteSection{}, 0, ErrInvalid
	}
	in, err := normalizeSiteSectionSettings(in)
	if err != nil {
		return SiteSection{}, 0, err
	}
	var section SiteSection
	var version int64
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockPageTree(ctx, tx, site, treeVersion); err != nil {
			if errors.Is(err, ErrConflict) {
				return ErrSectionTreeChanged
			}
			return err
		}
		var current int64
		var root uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind(`SELECT version,root_group_id FROM site_sections WHERE site_id=? AND section_key=? FOR UPDATE`),
			s.id(site), key).Scan(&current, &root)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current != expected {
			return ErrConflict
		}
		version, err = s.advancePageTree(ctx, tx, site)
		if err != nil {
			return err
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE site_sections SET layout_key=?,token_set=?,navigation_mode=?,menu_key=?,version=?,updated_by=?,updated_at=?
			WHERE site_id=? AND section_key=?`), in.Layout, in.TokenSet, in.Navigation, in.MenuKey, version, s.id(actor), now, s.id(site), key); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM site_section_types WHERE site_id=? AND section_key=?`), s.id(site), key); err != nil {
			return err
		}
		if err := s.writeSiteSectionTypes(ctx, tx, site, key, in.TypeIDs); err != nil {
			return err
		}
		section = SiteSection{Key: key, RootGroupID: root, Layout: in.Layout, TokenSet: in.TokenSet, Navigation: in.Navigation, MenuKey: in.MenuKey,
			TypeIDs: in.TypeIDs, Version: version, UpdatedBy: actor, UpdatedAt: now}
		return nil
	})
	return section, version, err
}

// DeleteSiteSection removes a section and its member types when its version
// still matches. The root page and its subtree stay in the tree.
func (s *Store) DeleteSiteSection(ctx context.Context, site uuid.UUID, key string, expected int64) (int64, error) {
	if site == uuid.Nil || !ValidSiteSectionKey(key) || expected < 1 {
		return 0, ErrInvalid
	}
	var version int64
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockPageTree(ctx, tx, site, -1); err != nil {
			return err
		}
		var current int64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT version FROM site_sections WHERE site_id=? AND section_key=? FOR UPDATE`),
			s.id(site), key).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current != expected {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM site_section_types WHERE site_id=? AND section_key=?`), s.id(site), key); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM site_sections WHERE site_id=? AND section_key=?`), s.id(site), key); err != nil {
			return err
		}
		version, err = s.advancePageTree(ctx, tx, site)
		return err
	})
	return version, err
}

// writeSiteSectionTypes claims member types for a section. Each must be an
// active type of the site other than pages (which join through the tree) and
// reusable sections, and no other section may claim it.
func (s *Store) writeSiteSectionTypes(ctx context.Context, tx *sql.Tx, site uuid.UUID, key string, types []uuid.UUID) error {
	for _, typeID := range types {
		var namespace, apiKey string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT namespace,api_key FROM content_types WHERE site_id=? AND type_id=? AND provisioning_state='active'`),
			s.id(site), s.id(typeID)).Scan(&namespace, &apiKey)
		if errors.Is(err, sql.ErrNoRows) || err == nil && namespace == "core" && (apiKey == "page" || apiKey == sectionTypeKey) {
			return ErrInvalid
		}
		if err != nil {
			return err
		}
		var owner string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT section_key FROM site_section_types WHERE site_id=? AND type_id=?`), s.id(site), s.id(typeID)).Scan(&owner)
		if err == nil {
			return &SiteSectionTypeConflict{TypeID: typeID, Section: owner}
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_section_types(site_id,type_id,section_key) VALUES (?,?,?)`),
			s.id(site), s.id(typeID), key); err != nil {
			return err
		}
	}
	return nil
}

// SiteSectionPlacement is where a public article sits in the page tree and
// the site section values it inherits, resolved nearest first. It is
// comparable, so it can be part of the render gate.
type SiteSectionPlacement struct {
	// PageTree reports that the article's translation group is placed;
	// Ancestry is then its stored ancestry and GroupID the group.
	PageTree bool
	Ancestry string
	GroupID  uuid.UUID
	// Key is the nearest section ("" outside any section) and RootGroupID its root.
	Key         string
	RootGroupID uuid.UUID
	// RootAncestry is the root's own ancestry, for the section's pages.
	RootAncestry string
	// Layout, TokenSet, Navigation and MenuKey are the first values set along
	// the section chain. An empty value means the theme default.
	Layout, TokenSet, Navigation, MenuKey string
	// TreeGeneration and ContentGeneration version the tree and the locale's
	// published titles and paths that tree navigation shows.
	TreeGeneration, ContentGeneration int64
	// MenuGeneration versions the section's menu when Navigation is "menu".
	MenuGeneration int64
}

// InSiteSection reports whether the article belongs to a section.
func (p SiteSectionPlacement) InSiteSection() bool { return p.Key != "" }

// Reads reports whether the article reads the page tree at all.
func (p SiteSectionPlacement) Reads() bool { return p.PageTree || p.Key != "" }

// sectionChainRow is one section with its root's ancestry.
type sectionChainRow struct {
	key, layout, tokenSet, navigation, menuKey string
	root                                       uuid.UUID
	rootAncestry                               string
}

// resolveSiteSection fills the section values of a placement from the site's
// sections. claimed is the section that claims the article's type, used when
// no section encloses its tree position.
func resolveSiteSection(placement *SiteSectionPlacement, sections []sectionChainRow, claimed string) {
	byRoot := make(map[uuid.UUID]sectionChainRow, len(sections))
	byKey := make(map[string]sectionChainRow, len(sections))
	for _, section := range sections {
		byRoot[section.root] = section
		byKey[section.key] = section
	}
	// The chain of groups to search, nearest first: the article's own group and
	// its ancestors, or the claiming section's root and its ancestors.
	var groups []uuid.UUID
	if placement.PageTree {
		groups = append([]uuid.UUID{placement.GroupID}, reversed(pageTreeAncestors(placement.Ancestry))...)
	}
	found := false
	for _, group := range groups {
		if _, ok := byRoot[group]; ok {
			found = true
			break
		}
	}
	if !found {
		section, ok := byKey[claimed]
		if !ok {
			return
		}
		groups = append([]uuid.UUID{section.root}, reversed(pageTreeAncestors(section.rootAncestry))...)
	}
	for _, group := range groups {
		section, ok := byRoot[group]
		if !ok {
			continue
		}
		if placement.Key == "" {
			placement.Key, placement.RootGroupID, placement.RootAncestry = section.key, section.root, section.rootAncestry
		}
		if placement.Layout == "" {
			placement.Layout = section.layout
		}
		if placement.TokenSet == "" {
			placement.TokenSet = section.tokenSet
		}
		if placement.Navigation == "" {
			placement.Navigation, placement.MenuKey = section.navigation, section.menuKey
		}
	}
}

func reversed[T any](values []T) []T {
	slices.Reverse(values)
	return values
}

// readSectionChain loads every section of a site with its root's ancestry.
func (s *Store) readSectionChain(ctx context.Context, tx *sql.Tx, site uuid.UUID) ([]sectionChainRow, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT s.section_key,s.root_group_id,t.ancestry,s.layout_key,s.token_set,s.navigation_mode,s.menu_key
		FROM site_sections s JOIN page_tree t ON t.site_id=s.site_id AND t.translation_group_id=s.root_group_id WHERE s.site_id=?`), s.id(site))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sections []sectionChainRow
	for rows.Next() {
		var row sectionChainRow
		if err := rows.Scan(&row.key, &row.root, &row.rootAncestry, &row.layout, &row.tokenSet, &row.navigation, &row.menuKey); err != nil {
			return nil, err
		}
		sections = append(sections, row)
	}
	return sections, rows.Err()
}
