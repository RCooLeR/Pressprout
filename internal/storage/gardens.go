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

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/content"
)

const (
	MaxGardensPerSite   = 64
	GardenStateOpen     = "open"
	GardenStateClosed   = "closed"
	GardenStateSeparate = "separate"
)

// GardenFormerAddress is a retired public prefix that 308-redirects to the garden's current address.
type GardenFormerAddress struct {
	FullAddress            string    `json:"full_address"`
	SegmentsBeforeLanguage int       `json:"segments_before_language"`
	CreatedAt              time.Time `json:"created_at"`
}

// Garden is a publication host within a site, with its own public address, languages,
// home page, archives, page tree, and content.
type Garden struct {
	SiteID                 uuid.UUID             `json:"site_id"`
	GardenID               uuid.UUID             `json:"garden_id"`
	Key                    string                `json:"key"`
	Name                   string                `json:"name"`
	Main                   bool                  `json:"main"`
	ParentGardenID         uuid.UUID             `json:"parent_garden_id,omitempty"`
	Address                string                `json:"address"`
	FullAddress            string                `json:"full_address"`
	Segments               []string              `json:"segments,omitempty"`
	SegmentsBeforeLanguage int                   `json:"segments_before_language"`
	State                  string                `json:"state"`
	EffectiveState         string                `json:"effective_state"`
	AllTypes               bool                  `json:"all_types"`
	TypeIDs                []uuid.UUID           `json:"type_ids,omitempty"`
	Layout                 string                `json:"layout,omitempty"`
	TokenSet               string                `json:"token_set,omitempty"`
	Navigation             string                `json:"navigation,omitempty"`
	MenuKey                string                `json:"menu_key,omitempty"`
	EffectiveLayout        string                `json:"effective_layout,omitempty"`
	EffectiveTokenSet      string                `json:"effective_token_set,omitempty"`
	EffectiveNavigation    string                `json:"effective_navigation,omitempty"`
	EffectiveMenuKey       string                `json:"effective_menu_key,omitempty"`
	FormerAddresses        []GardenFormerAddress `json:"former_addresses,omitempty"`
	ArticleCount           int64                 `json:"article_count"`
	Version                int64                 `json:"version"`
	UpdatedBy              uuid.UUID             `json:"updated_by,omitempty"`
	UpdatedAt              time.Time             `json:"updated_at"`
}

// AddressSpec returns the address.Garden routing shape for this garden.
func (g Garden) AddressSpec() address.Garden {
	if len(g.Segments) == 0 {
		return address.Garden{}
	}
	return address.Garden{
		Segments:               slices.Clone(g.Segments),
		SegmentsBeforeLanguage: g.SegmentsBeforeLanguage,
	}
}

// CreateGardenInput defines a new sub-garden inside a site.
type CreateGardenInput struct {
	SiteID                 uuid.UUID   `json:"site_id"`
	GardenID               uuid.UUID   `json:"garden_id,omitempty"`
	ParentGardenID         uuid.UUID   `json:"parent_garden_id,omitempty"`
	ActorID                uuid.UUID   `json:"actor_id"`
	Key                    string      `json:"key"`
	Name                   string      `json:"name"`
	Address                string      `json:"address"`
	SegmentsBeforeLanguage int         `json:"segments_before_language"`
	AllTypes               bool        `json:"all_types"`
	TypeIDs                []uuid.UUID `json:"type_ids,omitempty"`
	Layout                 string      `json:"layout,omitempty"`
	TokenSet               string      `json:"token_set,omitempty"`
	Navigation             string      `json:"navigation,omitempty"`
	MenuKey                string      `json:"menu_key,omitempty"`
	DefaultLocale          string      `json:"default_locale,omitempty"`
	Locales                []string    `json:"locales,omitempty"`
}

// UpdateGardenInput updates mutable properties of an existing garden.
type UpdateGardenInput struct {
	SiteID                 uuid.UUID   `json:"site_id"`
	GardenID               uuid.UUID   `json:"garden_id"`
	ActorID                uuid.UUID   `json:"actor_id"`
	ExpectedVersion        int64       `json:"expected_version"`
	Name                   *string     `json:"name,omitempty"`
	Address                *string     `json:"address,omitempty"`
	SegmentsBeforeLanguage *int        `json:"segments_before_language,omitempty"`
	State                  *string     `json:"state,omitempty"`
	AllTypes               *bool       `json:"all_types,omitempty"`
	TypeIDs                []uuid.UUID `json:"type_ids,omitempty"`
	Layout                 *string     `json:"layout,omitempty"`
	TokenSet               *string     `json:"token_set,omitempty"`
	Navigation             *string     `json:"navigation,omitempty"`
	MenuKey                *string     `json:"menu_key,omitempty"`
}

// GardenClaim describes one garden's live and former prefixes for HTTP routing.
type GardenClaim struct {
	Garden          Garden
	Layout          LanguageLayout
	TrailingSlash   bool
	FormerAddresses []GardenFormerAddress
}

// ValidGardenKey reports whether key is 1..48 lowercase ASCII letters, digits, or single interior hyphens.
func ValidGardenKey(key string) bool {
	if len(key) == 0 || len(key) > 48 || key[0] == '-' || key[len(key)-1] == '-' {
		return false
	}
	prevHyphen := false
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			prevHyphen = false
			continue
		}
		if c == '-' && !prevHyphen {
			prevHyphen = true
			continue
		}
		return false
	}
	return true
}

// ValidGardenAddress reports whether seg is a valid single address segment for a non-main garden.
func ValidGardenAddress(seg string) bool {
	return ValidGardenKey(seg) && !IsReservedFirstSegment(seg)
}

func validateGardenName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || len([]rune(trimmed)) > 120 {
		return "", fmt.Errorf("%w: garden name must be 1 to 120 characters", ErrInvalid)
	}
	return trimmed, nil
}

func validateGardenLook(layout, tokenSet, navigation, menuKey string) error {
	if layout != "" && !content.ValidLayoutKey(layout) {
		return fmt.Errorf("%w: invalid garden layout key", ErrInvalid)
	}
	if tokenSet != "" && !content.ValidLayoutKey(tokenSet) {
		return fmt.Errorf("%w: invalid garden token set", ErrInvalid)
	}
	switch navigation {
	case SiteSectionNavigationMenu:
		if !content.ValidNavigationKey(menuKey) {
			return fmt.Errorf("%w: invalid garden menu key", ErrInvalid)
		}
	case SiteSectionNavigationInherit, SiteSectionNavigationTree, SiteSectionNavigationNone:
		if menuKey != "" {
			return fmt.Errorf("%w: garden menu key requires menu navigation mode", ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: invalid garden navigation mode", ErrInvalid)
	}
	return nil
}

// ensureMainGardenTx returns the site's main garden ID, creating a main garden row if none exists yet.
// For installed sites, it reuses site_installation.host_id; for bare fixtures it uses hintHostID or
// an existing reading_settings host_id, falling back to siteID.
func (s *Store) ensureMainGardenTx(ctx context.Context, tx *sql.Tx, siteID, hintHostID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM gardens WHERE site_id=? AND main_slot=1`), s.id(siteID)).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, err
	}
	chosen := hintHostID
	if chosen == uuid.Nil {
		var installHost uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind(`SELECT host_id FROM site_installation WHERE singleton=1 AND site_id=?`), s.id(siteID)).Scan(&installHost)
		if err == nil && installHost != uuid.Nil {
			chosen = installHost
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return uuid.Nil, err
		}
	}
	if chosen == uuid.Nil {
		var readingHost uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind(`SELECT host_id FROM reading_settings WHERE site_id=? ORDER BY host_id LIMIT 1`), s.id(siteID)).Scan(&readingHost)
		if err == nil && readingHost != uuid.Nil {
			chosen = readingHost
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return uuid.Nil, err
		}
	}
	if chosen == uuid.Nil {
		chosen = siteID
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	if err := s.insertMainGardenTx(ctx, tx, siteID, chosen, uuid.Nil, now); err != nil {
		if uniqueViolation(err) {
			if err2 := tx.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM gardens WHERE site_id=? AND main_slot=1`), s.id(siteID)).Scan(&id); err2 == nil {
				return id, nil
			}
		}
		return uuid.Nil, err
	}
	return chosen, nil
}

func (s *Store) insertMainGardenTx(ctx context.Context, tx *sql.Tx, siteID, hostID, actorID uuid.UUID, now time.Time) error {
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO gardens
		(site_id,garden_id,garden_key,name,main_slot,parent_garden_id,address,segments_before_language,state,all_types,version,updated_by,updated_at)
		VALUES (?,?, 'main', 'Main', 1, NULL, '', 0, 'open', TRUE, 1, ?, ?)`),
		s.id(siteID), s.id(hostID), s.nullableID(actorID), now)
	return err
}

// resolveWriteGardenTx resolves and validates the target garden for creating a new translation group.
func (s *Store) resolveWriteGardenTx(ctx context.Context, tx *sql.Tx, siteID, gardenID, typeID uuid.UUID) (uuid.UUID, error) {
	if gardenID == uuid.Nil {
		var err error
		gardenID, err = s.ensureMainGardenTx(ctx, tx, siteID, uuid.Nil)
		if err != nil {
			return uuid.Nil, err
		}
	}
	var allTypes bool
	err := tx.QueryRowContext(ctx, s.bind(`SELECT all_types FROM gardens WHERE site_id=? AND garden_id=?`),
		s.id(siteID), s.id(gardenID)).Scan(&allTypes)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("%w: garden not found", ErrNotFound)
	}
	if err != nil {
		return uuid.Nil, err
	}
	if !allTypes && typeID != uuid.Nil {
		var allowed bool
		err = tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM garden_types WHERE site_id=? AND garden_id=? AND type_id=?)`),
			s.id(siteID), s.id(gardenID), s.id(typeID)).Scan(&allowed)
		if err != nil {
			return uuid.Nil, err
		}
		if !allowed {
			return uuid.Nil, fmt.Errorf("%w: content type is not enabled for this garden", ErrInvalid)
		}
	}
	return gardenID, nil
}

// gardenAddressSpec returns the address.Garden prefix and style for hostID.
// Main gardens, separate gardens, and bare fixtures without a garden row return empty Segments.
func (s *Store) gardenAddressSpec(ctx context.Context, q rowQueryer, siteID, hostID uuid.UUID) (address.Garden, error) {
	var addr string
	var segsBefore int
	var state string
	var parentID uuid.NullUUID
	err := q.QueryRowContext(ctx, s.bind(`SELECT address,segments_before_language,state,parent_garden_id FROM gardens WHERE site_id=? AND garden_id=?`),
		s.id(siteID), s.id(hostID)).Scan(&addr, &segsBefore, &state, &parentID)
	if errors.Is(err, sql.ErrNoRows) {
		return address.Garden{}, nil
	}
	if err != nil {
		return address.Garden{}, err
	}
	if addr == "" || state == GardenStateSeparate {
		return address.Garden{}, nil
	}
	if !parentID.Valid || parentID.UUID == uuid.Nil {
		return address.Garden{Segments: []string{addr}, SegmentsBeforeLanguage: segsBefore}, nil
	}
	var parentAddr string
	err = q.QueryRowContext(ctx, s.bind(`SELECT address FROM gardens WHERE site_id=? AND garden_id=?`),
		s.id(siteID), s.id(parentID.UUID)).Scan(&parentAddr)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return address.Garden{}, err
	}
	if parentAddr == "" {
		return address.Garden{Segments: []string{addr}, SegmentsBeforeLanguage: segsBefore}, nil
	}
	return address.Garden{Segments: []string{parentAddr, addr}, SegmentsBeforeLanguage: segsBefore}, nil
}

// archiveGardenSlot returns uuid.Nil for the main/default garden slot, or hostID for a sub-garden.
func (s *Store) archiveGardenSlot(ctx context.Context, q rowQueryer, siteID, hostID uuid.UUID) (uuid.UUID, error) {
	if hostID == uuid.Nil {
		return uuid.Nil, nil
	}
	var mainSlot sql.NullInt64
	err := q.QueryRowContext(ctx, s.bind(`SELECT main_slot FROM gardens WHERE site_id=? AND garden_id=?`),
		s.id(siteID), s.id(hostID)).Scan(&mainSlot)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	if mainSlot.Valid && mainSlot.Int64 == 1 {
		return uuid.Nil, nil
	}
	return hostID, nil
}

// taxonomyGardenSlot maps a garden UUID to its storage slot (uuid.Nil for main garden,
// or the sub-garden UUID for non-main gardens). When requireExisting is true and gardenID
// is non-nil, returns ErrNotFound if no such garden exists on the site.
func (s *Store) taxonomyGardenSlot(ctx context.Context, q rowQueryer, siteID, gardenID uuid.UUID, requireExisting bool) (uuid.UUID, error) {
	if gardenID == uuid.Nil {
		return uuid.Nil, nil
	}
	var mainSlot sql.NullInt64
	err := q.QueryRowContext(ctx, s.bind(`SELECT main_slot FROM gardens WHERE site_id=? AND garden_id=?`),
		s.id(siteID), s.id(gardenID)).Scan(&mainSlot)
	if errors.Is(err, sql.ErrNoRows) {
		if requireExisting {
			return uuid.Nil, ErrNotFound
		}
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	if mainSlot.Valid && mainSlot.Int64 == 1 {
		return uuid.Nil, nil
	}
	return gardenID, nil
}

// gardenFallbackSlots returns the ordered storage slots (own -> parent -> main uuid.Nil)
// and their real garden UUIDs for inheritance lookups of menus, look, and option editions.
func (s *Store) gardenFallbackSlots(ctx context.Context, q rowQueryer, siteID, gardenID uuid.UUID) (slots []uuid.UUID, realIDs []uuid.UUID, err error) {
	var mainID uuid.UUID
	err = q.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM gardens WHERE site_id=? AND main_slot=1`), s.id(siteID)).Scan(&mainID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, err
	}
	if gardenID == uuid.Nil || gardenID == mainID {
		return []uuid.UUID{uuid.Nil}, []uuid.UUID{mainID}, nil
	}
	var mainSlot sql.NullInt64
	var parentID uuid.NullUUID
	err = q.QueryRowContext(ctx, s.bind(`SELECT main_slot,parent_garden_id FROM gardens WHERE site_id=? AND garden_id=?`),
		s.id(siteID), s.id(gardenID)).Scan(&mainSlot, &parentID)
	if errors.Is(err, sql.ErrNoRows) {
		return []uuid.UUID{uuid.Nil}, []uuid.UUID{mainID}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if mainSlot.Valid && mainSlot.Int64 == 1 {
		return []uuid.UUID{uuid.Nil}, []uuid.UUID{gardenID}, nil
	}
	slots = []uuid.UUID{gardenID}
	realIDs = []uuid.UUID{gardenID}
	if parentID.Valid && parentID.UUID != uuid.Nil && parentID.UUID != mainID {
		slots = append(slots, parentID.UUID)
		realIDs = append(realIDs, parentID.UUID)
	}
	slots = append(slots, uuid.Nil)
	realIDs = append(realIDs, mainID)
	return slots, realIDs, nil
}

// GardenEffectiveLook resolves the effective look (layout, token set, navigation, menu key)
// for a garden host, inheriting empty fields from its parent garden and then the main garden.
func (s *Store) GardenEffectiveLook(ctx context.Context, siteID, hostID uuid.UUID) (layout, tokenSet, navigation, menuKey string, err error) {
	if siteID == uuid.Nil {
		return "", "", "", "", ErrInvalid
	}
	return s.gardenEffectiveLook(ctx, s.db, siteID, hostID)
}

func (s *Store) gardenEffectiveLook(ctx context.Context, q rowQueryer, siteID, hostID uuid.UUID) (layout, tokenSet, navigation, menuKey string, err error) {
	apply := func(l, ts, nav, mk string) {
		if layout == "" {
			layout = l
		}
		if tokenSet == "" {
			tokenSet = ts
		}
		if navigation == "" && nav != "" {
			navigation = nav
			menuKey = mk
		}
	}
	var parentID uuid.NullUUID
	var mainSlot sql.NullInt64
	if hostID != uuid.Nil {
		var l, ts, nav, mk string
		err = q.QueryRowContext(ctx, s.bind(`SELECT main_slot,parent_garden_id,layout_key,token_set,navigation_mode,menu_key
			FROM gardens WHERE site_id=? AND garden_id=?`), s.id(siteID), s.id(hostID)).
			Scan(&mainSlot, &parentID, &l, &ts, &nav, &mk)
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", "", "", nil
		}
		if err != nil {
			return "", "", "", "", err
		}
		apply(l, ts, nav, mk)
		if mainSlot.Valid && mainSlot.Int64 == 1 {
			return layout, tokenSet, navigation, menuKey, nil
		}
		if layout != "" && tokenSet != "" && navigation != "" {
			return layout, tokenSet, navigation, menuKey, nil
		}
		if parentID.Valid && parentID.UUID != uuid.Nil {
			var pMain sql.NullInt64
			var pl, pts, pnav, pmk string
			err = q.QueryRowContext(ctx, s.bind(`SELECT main_slot,layout_key,token_set,navigation_mode,menu_key
				FROM gardens WHERE site_id=? AND garden_id=?`), s.id(siteID), s.id(parentID.UUID)).
				Scan(&pMain, &pl, &pts, &pnav, &pmk)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return "", "", "", "", err
			}
			if err == nil {
				apply(pl, pts, pnav, pmk)
				if pMain.Valid && pMain.Int64 == 1 {
					return layout, tokenSet, navigation, menuKey, nil
				}
			}
		}
		if layout != "" && tokenSet != "" && navigation != "" {
			return layout, tokenSet, navigation, menuKey, nil
		}
	}
	var ml, mts, mnav, mmk string
	err = q.QueryRowContext(ctx, s.bind(`SELECT layout_key,token_set,navigation_mode,menu_key
		FROM gardens WHERE site_id=? AND main_slot=1`), s.id(siteID)).
		Scan(&ml, &mts, &mnav, &mmk)
	if errors.Is(err, sql.ErrNoRows) {
		return layout, tokenSet, navigation, menuKey, nil
	}
	if err != nil {
		return "", "", "", "", err
	}
	apply(ml, mts, mnav, mmk)
	return layout, tokenSet, navigation, menuKey, nil
}

// isGardenOpenTx reports whether gardenID is an open garden (and its parent, if nested, is also open).
func (s *Store) isGardenOpenTx(ctx context.Context, q rowQueryer, siteID, gardenID uuid.UUID) (bool, error) {
	if gardenID == uuid.Nil {
		return true, nil
	}
	var open bool
	err := q.QueryRowContext(ctx, s.bind(`SELECT EXISTS (
		SELECT 1 FROM gardens g
		LEFT JOIN gardens gp ON gp.site_id=g.site_id AND gp.garden_id=g.parent_garden_id
		WHERE g.site_id=? AND g.garden_id=?
			AND g.state='open' AND (gp.garden_id IS NULL OR gp.state='open')
	)`), s.id(siteID), s.id(gardenID)).Scan(&open)
	return open, err
}

// MainGarden returns the site's main garden, or ErrNotFound if not yet initialized.
func (s *Store) MainGarden(ctx context.Context, siteID uuid.UUID) (Garden, error) {
	if siteID == uuid.Nil {
		return Garden{}, ErrInvalid
	}
	list, err := s.ListGardens(ctx, siteID)
	if err != nil {
		return Garden{}, err
	}
	for _, g := range list {
		if g.Main {
			return g, nil
		}
	}
	return Garden{}, ErrNotFound
}

// Garden reads a single garden by ID.
func (s *Store) Garden(ctx context.Context, siteID, gardenID uuid.UUID) (Garden, error) {
	if siteID == uuid.Nil || gardenID == uuid.Nil {
		return Garden{}, ErrInvalid
	}
	list, err := s.ListGardens(ctx, siteID)
	if err != nil {
		return Garden{}, err
	}
	for _, g := range list {
		if g.GardenID == gardenID {
			return g, nil
		}
	}
	return Garden{}, ErrNotFound
}

// GardenByKey reads a single garden by its URL-safe key.
func (s *Store) GardenByKey(ctx context.Context, siteID uuid.UUID, key string) (Garden, error) {
	if siteID == uuid.Nil || !ValidGardenKey(key) {
		return Garden{}, ErrInvalid
	}
	list, err := s.ListGardens(ctx, siteID)
	if err != nil {
		return Garden{}, err
	}
	for _, g := range list {
		if g.Key == key {
			return g, nil
		}
	}
	return Garden{}, ErrNotFound
}

// ListGardens reads all gardens for a site, ordered main first, then top-level by key, then children.
func (s *Store) ListGardens(ctx context.Context, siteID uuid.UUID) ([]Garden, error) {
	if siteID == uuid.Nil {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	list, err := s.listGardensTx(ctx, tx, siteID, false)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return list, nil
}

func (s *Store) listGardensTx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, lock bool) ([]Garden, error) {
	q := `SELECT garden_id,garden_key,name,main_slot,parent_garden_id,address,segments_before_language,state,all_types,layout_key,token_set,navigation_mode,menu_key,version,updated_by,updated_at
		FROM gardens WHERE site_id=? ORDER BY COALESCE(main_slot, 2), garden_key`
	if lock {
		q += " FOR UPDATE"
	}
	rows, err := tx.QueryContext(ctx, s.bind(q), s.id(siteID))
	if err != nil {
		return nil, err
	}
	var list []Garden
	byID := make(map[uuid.UUID]int)
	mainIdx := -1
	for rows.Next() {
		var g Garden
		g.SiteID = siteID
		var mainSlot sql.NullInt64
		var parentID, updatedBy uuid.NullUUID
		if err := rows.Scan(&g.GardenID, &g.Key, &g.Name, &mainSlot, &parentID, &g.Address, &g.SegmentsBeforeLanguage, &g.State, &g.AllTypes, &g.Layout, &g.TokenSet, &g.Navigation, &g.MenuKey, &g.Version, &updatedBy, &g.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		g.Main = mainSlot.Valid && mainSlot.Int64 == 1
		g.ParentGardenID = parentID.UUID
		g.UpdatedBy = updatedBy.UUID
		g.UpdatedAt = g.UpdatedAt.UTC()
		if g.Main {
			mainIdx = len(list)
		}
		byID[g.GardenID] = len(list)
		list = append(list, g)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return list, nil
	}
	// Populate FullAddress, Segments, EffectiveState, and Effective look (own -> parent -> main).
	for i := range list {
		g := &list[i]
		g.EffectiveState = g.State
		g.EffectiveLayout = g.Layout
		g.EffectiveTokenSet = g.TokenSet
		g.EffectiveNavigation = g.Navigation
		g.EffectiveMenuKey = g.MenuKey
		applyLook := func(src Garden) {
			if g.EffectiveLayout == "" {
				g.EffectiveLayout = src.Layout
			}
			if g.EffectiveTokenSet == "" {
				g.EffectiveTokenSet = src.TokenSet
			}
			if g.EffectiveNavigation == "" && src.Navigation != "" {
				g.EffectiveNavigation = src.Navigation
				g.EffectiveMenuKey = src.MenuKey
			}
		}
		if !g.Main && g.ParentGardenID != uuid.Nil {
			if pi, ok := byID[g.ParentGardenID]; ok {
				applyLook(list[pi])
			}
		}
		if !g.Main && mainIdx >= 0 {
			applyLook(list[mainIdx])
		}
		if g.Main || g.State == GardenStateSeparate || g.Address == "" {
			if g.Main {
				g.FullAddress = "/"
			}
			continue
		}
		if g.ParentGardenID != uuid.Nil {
			if pi, ok := byID[g.ParentGardenID]; ok {
				parent := list[pi]
				if parent.State == GardenStateClosed {
					g.EffectiveState = GardenStateClosed
				}
				if parent.Address != "" {
					g.Segments = []string{parent.Address, g.Address}
					g.FullAddress = "/" + parent.Address + "/" + g.Address
					continue
				}
			}
		}
		g.Segments = []string{g.Address}
		g.FullAddress = "/" + g.Address
	}

	// Load type restrictions.
	tRows, err := tx.QueryContext(ctx, s.bind(`SELECT garden_id,type_id FROM garden_types WHERE site_id=? ORDER BY type_id`), s.id(siteID))
	if err != nil {
		return nil, err
	}
	for tRows.Next() {
		var gid, tid uuid.UUID
		if err := tRows.Scan(&gid, &tid); err != nil {
			tRows.Close()
			return nil, err
		}
		if idx, ok := byID[gid]; ok {
			list[idx].TypeIDs = append(list[idx].TypeIDs, tid)
		}
	}
	err = tRows.Err()
	tRows.Close()
	if err != nil {
		return nil, err
	}

	// Load former addresses.
	fRows, err := tx.QueryContext(ctx, s.bind(`SELECT garden_id,full_address,segments_before_language,created_at FROM garden_former_addresses WHERE site_id=? ORDER BY full_address`), s.id(siteID))
	if err != nil {
		return nil, err
	}
	for fRows.Next() {
		var gid uuid.UUID
		var fa GardenFormerAddress
		if err := fRows.Scan(&gid, &fa.FullAddress, &fa.SegmentsBeforeLanguage, &fa.CreatedAt); err != nil {
			fRows.Close()
			return nil, err
		}
		fa.CreatedAt = fa.CreatedAt.UTC()
		if idx, ok := byID[gid]; ok {
			list[idx].FormerAddresses = append(list[idx].FormerAddresses, fa)
		}
	}
	err = fRows.Err()
	fRows.Close()
	if err != nil {
		return nil, err
	}

	// Load article counts per garden (non-trashed).
	cRows, err := tx.QueryContext(ctx, s.bind(`SELECT garden_id,COUNT(*) FROM content_items WHERE site_id=? AND trashed=FALSE GROUP BY garden_id`), s.id(siteID))
	if err != nil {
		return nil, err
	}
	for cRows.Next() {
		var gid uuid.UUID
		var count int64
		if err := cRows.Scan(&gid, &count); err != nil {
			cRows.Close()
			return nil, err
		}
		if idx, ok := byID[gid]; ok {
			list[idx].ArticleCount = count
		}
	}
	err = cRows.Err()
	cRows.Close()
	if err != nil {
		return nil, err
	}

	// Stable order: main first, then top-level by key with children grouped directly beneath their parent.
	ordered := make([]Garden, 0, len(list))
	childrenOf := make(map[uuid.UUID][]Garden)
	var roots []Garden
	for _, g := range list {
		if g.ParentGardenID != uuid.Nil {
			childrenOf[g.ParentGardenID] = append(childrenOf[g.ParentGardenID], g)
		} else {
			roots = append(roots, g)
		}
	}
	for _, r := range roots {
		ordered = append(ordered, r)
		ordered = append(ordered, childrenOf[r.GardenID]...)
	}
	return ordered, nil
}

// CreateGarden creates a new sub-garden inside a site after verifying all address and conflict rules.
func (s *Store) CreateGarden(ctx context.Context, in CreateGardenInput) (Garden, error) {
	if in.SiteID == uuid.Nil || !ValidGardenKey(in.Key) || !ValidGardenAddress(in.Address) {
		return Garden{}, fmt.Errorf("%w: invalid garden key or address", ErrInvalid)
	}
	name, err := validateGardenName(in.Name)
	if err != nil {
		return Garden{}, err
	}
	if in.SegmentsBeforeLanguage < 0 || in.SegmentsBeforeLanguage > 2 {
		return Garden{}, fmt.Errorf("%w: segments_before_language out of range", ErrInvalid)
	}
	if err := validateGardenLook(in.Layout, in.TokenSet, in.Navigation, in.MenuKey); err != nil {
		return Garden{}, err
	}
	var created Garden
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.ensureMainGardenTx(ctx, tx, in.SiteID, uuid.Nil); err != nil {
			return err
		}
		existing, err := s.listGardensTx(ctx, tx, in.SiteID, true)
		if err != nil {
			return err
		}
		if len(existing) >= MaxGardensPerSite {
			return fmt.Errorf("%w: a site can have at most %d gardens", ErrInvalid, MaxGardensPerSite)
		}
		var mainGarden Garden
		var parentGarden *Garden
		for i := range existing {
			g := existing[i]
			if g.Main {
				mainGarden = g
			}
			if g.Key == in.Key {
				return fmt.Errorf("%w: garden key %q is already in use", ErrConflict, in.Key)
			}
			if in.ParentGardenID != uuid.Nil && g.GardenID == in.ParentGardenID {
				parentGarden = &existing[i]
			}
		}
		parentHostID := mainGarden.GardenID
		fullAddr := "/" + in.Address
		maxSegs := 1
		if in.ParentGardenID != uuid.Nil {
			if parentGarden == nil {
				return fmt.Errorf("%w: parent garden not found", ErrNotFound)
			}
			if parentGarden.State == GardenStateSeparate {
				return fmt.Errorf("%w: cannot nest a garden under a separate host", ErrInvalid)
			}
			if parentGarden.ParentGardenID != uuid.Nil {
				return fmt.Errorf("%w: gardens support at most one level of nesting", ErrInvalid)
			}
			parentHostID = parentGarden.GardenID
			if !parentGarden.Main && parentGarden.Address != "" {
				fullAddr = "/" + parentGarden.Address + "/" + in.Address
				maxSegs = 2
			}
		}
		if in.SegmentsBeforeLanguage > maxSegs {
			return fmt.Errorf("%w: segments_before_language exceeds address depth", ErrInvalid)
		}
		if err := s.checkGardenAddressConflictsTx(ctx, tx, in.SiteID, uuid.Nil, parentHostID, in.Address, fullAddr, existing); err != nil {
			return err
		}

		gardenID := in.GardenID
		if gardenID == uuid.Nil {
			gardenID, err = s.newID()
			if err != nil {
				return err
			}
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		var parentCol uuid.UUID
		if parentGarden != nil && !parentGarden.Main {
			parentCol = parentGarden.GardenID
		} else if parentGarden != nil && parentGarden.Main {
			parentCol = parentGarden.GardenID
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO gardens
			(site_id,garden_id,garden_key,name,main_slot,parent_garden_id,address,segments_before_language,state,all_types,layout_key,token_set,navigation_mode,menu_key,version,updated_by,updated_at)
			VALUES (?,?,?,?,NULL,?,?,?,'open',?,?,?,?,?,1,?,?)`),
			s.id(in.SiteID), s.id(gardenID), in.Key, name, s.nullableID(parentCol), in.Address, in.SegmentsBeforeLanguage, in.AllTypes, in.Layout, in.TokenSet, in.Navigation, in.MenuKey, s.nullableID(in.ActorID), now)
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if !in.AllTypes {
			if err := s.replaceGardenTypesTx(ctx, tx, in.SiteID, gardenID, in.TypeIDs); err != nil {
				return err
			}
		}
		if len(in.Locales) > 0 || in.DefaultLocale != "" {
			if err := s.initGardenReadingSettingsTx(ctx, tx, in.SiteID, gardenID, in.DefaultLocale, in.Locales); err != nil {
				return err
			}
		}
		if err := s.advanceSettingsGeneration(ctx, tx, in.SiteID); err != nil {
			return err
		}
		list, err := s.listGardensTx(ctx, tx, in.SiteID, false)
		if err != nil {
			return err
		}
		for _, g := range list {
			if g.GardenID == gardenID {
				created = g
				return nil
			}
		}
		return ErrNotFound
	})
	if err != nil {
		return Garden{}, err
	}
	return created, nil
}

// UpdateGarden updates a garden's name, address, style, open/closed state, or allowed content types.
// Renaming a garden's address records the previous full address (and any children's former full addresses)
// in garden_former_addresses so old links permanently 308-redirect.
func (s *Store) UpdateGarden(ctx context.Context, in UpdateGardenInput) (Garden, error) {
	if in.SiteID == uuid.Nil || in.GardenID == uuid.Nil || in.ExpectedVersion < 1 {
		return Garden{}, ErrInvalid
	}
	var updated Garden
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		existing, err := s.listGardensTx(ctx, tx, in.SiteID, true)
		if err != nil {
			return err
		}
		var current *Garden
		var mainGarden Garden
		for i := range existing {
			if existing[i].Main {
				mainGarden = existing[i]
			}
			if existing[i].GardenID == in.GardenID {
				current = &existing[i]
			}
		}
		if current == nil {
			return ErrNotFound
		}
		if current.Version != in.ExpectedVersion {
			return ErrConflict
		}
		name := current.Name
		if in.Name != nil {
			name, err = validateGardenName(*in.Name)
			if err != nil {
				return err
			}
		}
		addr := current.Address
		segsBefore := current.SegmentsBeforeLanguage
		state := current.State
		allTypes := current.AllTypes
		layout := current.Layout
		tokenSet := current.TokenSet
		navigation := current.Navigation
		menuKey := current.MenuKey
		if in.Layout != nil {
			layout = *in.Layout
		}
		if in.TokenSet != nil {
			tokenSet = *in.TokenSet
		}
		if in.Navigation != nil {
			navigation = *in.Navigation
			if navigation != SiteSectionNavigationMenu && in.MenuKey == nil {
				menuKey = ""
			}
		}
		if in.MenuKey != nil {
			menuKey = *in.MenuKey
		}
		if err := validateGardenLook(layout, tokenSet, navigation, menuKey); err != nil {
			return err
		}

		if in.State != nil {
			if current.Main && *in.State != GardenStateOpen {
				return fmt.Errorf("%w: the main garden cannot be closed", ErrInvalid)
			}
			if current.State == GardenStateSeparate && *in.State != GardenStateSeparate {
				return fmt.Errorf("%w: separate host garden state cannot change here", ErrInvalid)
			}
			if *in.State != GardenStateOpen && *in.State != GardenStateClosed {
				return fmt.Errorf("%w: garden state must be open or closed", ErrInvalid)
			}
			state = *in.State
		}
		if in.Address != nil && *in.Address != current.Address {
			if current.Main || current.State == GardenStateSeparate {
				return fmt.Errorf("%w: this garden cannot have a path address", ErrInvalid)
			}
			if !ValidGardenAddress(*in.Address) {
				return fmt.Errorf("%w: invalid garden address", ErrInvalid)
			}
			addr = *in.Address
		}
		if in.SegmentsBeforeLanguage != nil {
			if current.Main || current.State == GardenStateSeparate {
				if *in.SegmentsBeforeLanguage != 0 {
					return fmt.Errorf("%w: this garden has no path segments", ErrInvalid)
				}
			} else {
				maxSegs := len(current.Segments)
				if maxSegs < 1 {
					maxSegs = 1
				}
				if *in.SegmentsBeforeLanguage < 0 || *in.SegmentsBeforeLanguage > maxSegs {
					return fmt.Errorf("%w: segments_before_language out of range", ErrInvalid)
				}
				segsBefore = *in.SegmentsBeforeLanguage
			}
		}
		if in.AllTypes != nil {
			allTypes = *in.AllTypes
		}

		// Compute new full address and check conflicts when address changes.
		addressChanged := addr != current.Address
		var newFullAddr string
		if !current.Main && current.State != GardenStateSeparate {
			parentHostID := mainGarden.GardenID
			parentAddr := ""
			if current.ParentGardenID != uuid.Nil {
				parentHostID = current.ParentGardenID
				for _, g := range existing {
					if g.GardenID == current.ParentGardenID && !g.Main {
						parentAddr = g.Address
						break
					}
				}
			}
			if parentAddr != "" {
				newFullAddr = "/" + parentAddr + "/" + addr
			} else {
				newFullAddr = "/" + addr
			}
			if addressChanged {
				if err := s.checkGardenAddressConflictsTx(ctx, tx, in.SiteID, current.GardenID, parentHostID, addr, newFullAddr, existing); err != nil {
					return err
				}
				// Also verify every child's moved full address does not conflict.
				for _, child := range existing {
					if child.ParentGardenID == current.GardenID && child.Address != "" {
						childNewFull := "/" + addr + "/" + child.Address
						if err := s.checkGardenAddressConflictsTx(ctx, tx, in.SiteID, child.GardenID, current.GardenID, child.Address, childNewFull, existing); err != nil {
							return err
						}
					}
				}
			}
		}

		now := s.now().UTC().Truncate(time.Microsecond)
		if addressChanged {
			// Reclaiming one of this garden's own former addresses removes it from former addresses.
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM garden_former_addresses WHERE site_id=? AND garden_id=? AND full_address=?`),
				s.id(in.SiteID), s.id(current.GardenID), newFullAddr); err != nil {
				return err
			}
			// Record the old full address so old links 308-redirect.
			if current.FullAddress != "" && current.FullAddress != "/" {
				if err := s.recordGardenFormerAddressTx(ctx, tx, in.SiteID, current.GardenID, current.FullAddress, current.SegmentsBeforeLanguage, now); err != nil {
					return err
				}
			}
			// Record every child's old full address as well!
			for _, child := range existing {
				if child.ParentGardenID == current.GardenID && child.FullAddress != "" {
					if err := s.recordGardenFormerAddressTx(ctx, tx, in.SiteID, child.GardenID, child.FullAddress, child.SegmentsBeforeLanguage, now); err != nil {
						return err
					}
					childNewFull := "/" + addr + "/" + child.Address
					if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM garden_former_addresses WHERE site_id=? AND garden_id=? AND full_address=?`),
						s.id(in.SiteID), s.id(child.GardenID), childNewFull); err != nil {
						return err
					}
				}
			}
		}

		_, err = tx.ExecContext(ctx, s.bind(`UPDATE gardens
			SET name=?,address=?,segments_before_language=?,state=?,all_types=?,layout_key=?,token_set=?,navigation_mode=?,menu_key=?,version=version+1,updated_by=?,updated_at=?
			WHERE site_id=? AND garden_id=?`),
			name, addr, segsBefore, state, allTypes, layout, tokenSet, navigation, menuKey, s.nullableID(in.ActorID), now, s.id(in.SiteID), s.id(in.GardenID))
		if err != nil {
			return err
		}
		if in.AllTypes != nil || (!allTypes && in.TypeIDs != nil) {
			if allTypes {
				if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM garden_types WHERE site_id=? AND garden_id=?`),
					s.id(in.SiteID), s.id(in.GardenID)); err != nil {
					return err
				}
			} else if in.TypeIDs != nil {
				if err := s.replaceGardenTypesTx(ctx, tx, in.SiteID, in.GardenID, in.TypeIDs); err != nil {
					return err
				}
			}
		}
		if err := s.advanceSettingsGeneration(ctx, tx, in.SiteID); err != nil {
			return err
		}
		list, err := s.listGardensTx(ctx, tx, in.SiteID, false)
		if err != nil {
			return err
		}
		for _, g := range list {
			if g.GardenID == in.GardenID {
				updated = g
				return nil
			}
		}
		return ErrNotFound
	})
	if err != nil {
		return Garden{}, err
	}
	return updated, nil
}

// DeleteGarden deletes an empty non-main garden. Refuses if any articles (including trashed),
// page tree entries, or child gardens still exist.
func (s *Store) DeleteGarden(ctx context.Context, siteID, gardenID uuid.UUID, expectedVersion int64) error {
	if siteID == uuid.Nil || gardenID == uuid.Nil || expectedVersion < 1 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		existing, err := s.listGardensTx(ctx, tx, siteID, true)
		if err != nil {
			return err
		}
		var current *Garden
		for i := range existing {
			if existing[i].GardenID == gardenID {
				current = &existing[i]
			}
			if existing[i].ParentGardenID == gardenID {
				return fmt.Errorf("%w: delete child gardens first", ErrConflict)
			}
		}
		if current == nil {
			return ErrNotFound
		}
		if current.Main {
			return fmt.Errorf("%w: the main garden cannot be deleted", ErrInvalid)
		}
		if current.Version != expectedVersion {
			return ErrConflict
		}
		var hasItems bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM content_items WHERE site_id=? AND garden_id=?)`),
			s.id(siteID), s.id(gardenID)).Scan(&hasItems); err != nil {
			return err
		}
		if hasItems {
			return fmt.Errorf("%w: garden still contains articles (including Trash)", ErrConflict)
		}
		var hasGroups bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM translation_groups WHERE site_id=? AND garden_id=?)`),
			s.id(siteID), s.id(gardenID)).Scan(&hasGroups); err != nil {
			return err
		}
		if hasGroups {
			return fmt.Errorf("%w: garden still contains translation groups", ErrConflict)
		}
		var hasTerms bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM taxonomy_terms WHERE site_id=? AND garden_id=?)`),
			s.id(siteID), s.id(gardenID)).Scan(&hasTerms); err != nil {
			return err
		}
		if hasTerms {
			return fmt.Errorf("%w: garden still contains categories or tags", ErrConflict)
		}
		var hasGrants bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM site_user_grant_gardens WHERE site_id=? AND garden_id=?)`),
			s.id(siteID), s.id(gardenID)).Scan(&hasGrants); err != nil {
			return err
		}
		if hasGrants {
			return fmt.Errorf("%w: garden is referenced by user access grants", ErrConflict)
		}
		var hasMedia bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM private_file_versions WHERE site_id=? AND garden_id=?)`),
			s.id(siteID), s.id(gardenID)).Scan(&hasMedia); err != nil {
			return err
		}
		if hasMedia {
			return fmt.Errorf("%w: garden still contains media files", ErrConflict)
		}
		var hasForms bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM public_forms WHERE site_id=? AND garden_id=?)`),
			s.id(siteID), s.id(gardenID)).Scan(&hasForms); err != nil {
			return err
		}
		if hasForms {
			return fmt.Errorf("%w: garden still contains forms", ErrConflict)
		}
		var hasSectionApprovals bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM section_public_approvals WHERE site_id=? AND garden_id=?)`),
			s.id(siteID), s.id(gardenID)).Scan(&hasSectionApprovals); err != nil {
			return err
		}
		if hasSectionApprovals {
			return fmt.Errorf("%w: garden still contains approved reusable sections", ErrConflict)
		}
		// Clean up garden-scoped settings, menus, sections, option overrides, and empty structures (statistics are retained as history).
		for _, stmt := range []string{
			`DELETE FROM navigation_menus WHERE site_id=? AND garden_id=?`,
			`DELETE FROM navigation_menu_audit WHERE site_id=? AND garden_id=?`,
			`DELETE FROM site_sections WHERE site_id=? AND garden_id=?`,
			`DELETE FROM site_option_editions WHERE site_id=? AND garden_id=?`,
			`DELETE FROM reading_posts_pages WHERE site_id=? AND host_id=?`,
			`DELETE FROM reading_site_profiles WHERE site_id=? AND host_id=?`,
			`DELETE FROM reading_settings WHERE site_id=? AND host_id=?`,
			`DELETE FROM content_type_archives WHERE site_id=? AND garden_id=?`,
			`DELETE FROM content_type_archive_redirects WHERE site_id=? AND garden_id=?`,
			`DELETE FROM feed_changes WHERE site_id=? AND garden_id=?`,
			`DELETE FROM garden_former_addresses WHERE site_id=? AND garden_id=?`,
			`DELETE FROM garden_types WHERE site_id=? AND garden_id=?`,
			`DELETE FROM gardens WHERE site_id=? AND garden_id=?`,
		} {
			if _, err := tx.ExecContext(ctx, s.bind(stmt), s.id(siteID), s.id(gardenID)); err != nil {
				return err
			}
		}
		return s.advanceSettingsGeneration(ctx, tx, siteID)
	})
}

// DeleteGardenFormerAddress removes a retired garden address so another garden or page can reuse it.
func (s *Store) DeleteGardenFormerAddress(ctx context.Context, siteID, gardenID uuid.UUID, fullAddress string) error {
	if siteID == uuid.Nil || gardenID == uuid.Nil || !strings.HasPrefix(fullAddress, "/") {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.bind(`DELETE FROM garden_former_addresses WHERE site_id=? AND garden_id=? AND full_address=?`),
			s.id(siteID), s.id(gardenID), fullAddress)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return s.advanceSettingsGeneration(ctx, tx, siteID)
	})
}

// ListGardenClaims reads the routing claim table for a site: every garden's address,
// effective open/closed state, language layout, former addresses, and site trailing-slash flag.
func (s *Store) ListGardenClaims(ctx context.Context, siteID uuid.UUID) ([]GardenClaim, error) {
	if siteID == uuid.Nil {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	gardens, err := s.listGardensTx(ctx, tx, siteID, false)
	if err != nil {
		return nil, err
	}
	bases, err := s.readPermalinkBases(ctx, tx, siteID)
	if err != nil {
		return nil, err
	}
	trailing := bases.UseTrailingSlash()
	claims := make([]GardenClaim, 0, len(gardens))
	for _, g := range gardens {
		layout, err := s.languageLayout(ctx, tx, siteID, g.GardenID)
		if err != nil {
			return nil, err
		}
		claims = append(claims, GardenClaim{
			Garden:          g,
			Layout:          layout,
			TrailingSlash:   trailing,
			FormerAddresses: g.FormerAddresses,
		})
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return claims, nil
}

func (s *Store) recordGardenFormerAddressTx(ctx context.Context, tx *sql.Tx, siteID, gardenID uuid.UUID, fullAddress string, segsBefore int, now time.Time) error {
	if s.engine == PostgreSQL {
		_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO garden_former_addresses (site_id,full_address,garden_id,segments_before_language,created_at)
			VALUES (?,?,?,?,?) ON CONFLICT (site_id,full_address) DO UPDATE SET garden_id=EXCLUDED.garden_id, segments_before_language=EXCLUDED.segments_before_language, created_at=EXCLUDED.created_at`),
			s.id(siteID), fullAddress, s.id(gardenID), segsBefore, now)
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO garden_former_addresses (site_id,full_address,garden_id,segments_before_language,created_at)
		VALUES (?,?,?,?,?) ON DUPLICATE KEY UPDATE garden_id=VALUES(garden_id), segments_before_language=VALUES(segments_before_language), created_at=VALUES(created_at)`),
		s.id(siteID), fullAddress, s.id(gardenID), segsBefore, now)
	return err
}

func (s *Store) replaceGardenTypesTx(ctx context.Context, tx *sql.Tx, siteID, gardenID uuid.UUID, typeIDs []uuid.UUID) error {
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM garden_types WHERE site_id=? AND garden_id=?`),
		s.id(siteID), s.id(gardenID)); err != nil {
		return err
	}
	seen := make(map[uuid.UUID]bool, len(typeIDs))
	for _, tid := range typeIDs {
		if tid == uuid.Nil || seen[tid] {
			continue
		}
		seen[tid] = true
		var exists bool
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM content_types WHERE site_id=? AND type_id=? AND provisioning_state='active')`),
			s.id(siteID), s.id(tid)).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("%w: unknown content type %s", ErrInvalid, tid)
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO garden_types (site_id,garden_id,type_id) VALUES (?,?,?)`),
			s.id(siteID), s.id(gardenID), s.id(tid)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) initGardenReadingSettingsTx(ctx context.Context, tx *sql.Tx, siteID, gardenID uuid.UUID, defaultLocale string, locales []string) error {
	if len(locales) == 0 && defaultLocale != "" {
		locales = []string{defaultLocale}
	}
	if defaultLocale == "" && len(locales) > 0 {
		defaultLocale = locales[0]
	}
	entries := make([]HomepageLocale, 0, len(locales))
	seen := make(map[string]bool, len(locales))
	for _, raw := range locales {
		canon, err := CanonicalLocale(raw)
		if err != nil {
			return err
		}
		if seen[canon] {
			continue
		}
		seen[canon] = true
		entries = append(entries, HomepageLocale{Locale: canon})
	}
	defCanon, err := CanonicalLocale(defaultLocale)
	if err != nil {
		return err
	}
	if !seen[defCanon] {
		entries = append([]HomepageLocale{{Locale: defCanon}}, entries...)
	}
	rs := ReadingSettings{
		DefaultLocale: defCanon,
		PostsPerPage:  defaultPostsPerPage,
		FeedItems:     defaultFeedItems,
		FeedContent:   FeedContentLinks,
		Locales:       entries,
	}
	_, err = s.setReadingSettingsTx(ctx, tx, siteID, gardenID, 0, defaultReadingSettings(), rs)
	return err
}

// checkGardenAddressConflictsTx enforces every reservation conflict rule in gardens-design.md.
func (s *Store) checkGardenAddressConflictsTx(ctx context.Context, tx *sql.Tx, siteID, selfGardenID, parentHostID uuid.UUID, ownSegment, fullAddr string, existing []Garden) error {
	if !ValidGardenAddress(ownSegment) {
		return fmt.Errorf("%w: address %q is reserved or invalid", ErrReservedPath, ownSegment)
	}
	// 1. Conflict with another garden (open, closed, or former address).
	for _, g := range existing {
		if g.GardenID == selfGardenID {
			continue
		}
		if g.FullAddress == fullAddr {
			return fmt.Errorf("%w: address %s is already used by garden %q", ErrConflict, fullAddr, g.Name)
		}
		for _, fa := range g.FormerAddresses {
			if fa.FullAddress == fullAddr {
				return fmt.Errorf("%w: address %s is a former address of garden %q", ErrConflict, fullAddr, g.Name)
			}
		}
	}

	// 2. Conflict with any configured language tag, address code, or former code on any garden of the site.
	rsRows, err := tx.QueryContext(ctx, s.bind(`SELECT version,default_locale,locales,posts_per_page,feed_items,feed_content FROM reading_settings WHERE site_id=?`), s.id(siteID))
	if err != nil {
		return err
	}
	var allSettings []ReadingSettings
	for rsRows.Next() {
		var rs ReadingSettings
		var raw []byte
		if err := rsRows.Scan(&rs.Version, &rs.DefaultLocale, &raw, &rs.PostsPerPage, &rs.FeedItems, &rs.FeedContent); err != nil {
			rsRows.Close()
			return err
		}
		if decoded, err := decodeReadingSettings(rs, raw); err == nil {
			allSettings = append(allSettings, decoded)
		}
	}
	err = rsRows.Err()
	rsRows.Close()
	if err != nil {
		return err
	}
	for _, rs := range allSettings {
		for _, loc := range rs.Locales {
			if strings.EqualFold(loc.Locale, ownSegment) || strings.EqualFold(loc.AddressCode, ownSegment) {
				return fmt.Errorf("%w: address %q collides with language %q", ErrConflict, ownSegment, loc.Locale)
			}
			for _, fc := range loc.FormerAddressCodes {
				if strings.EqualFold(fc, ownSegment) {
					return fmt.Errorf("%w: address %q collides with former language code %q", ErrConflict, ownSegment, fc)
				}
			}
		}
	}

	// 3. Conflict with parent's archive slug or site permalink bases (category/tag/search/feed).
	bases, err := s.readPermalinkBases(ctx, tx, siteID)
	if err != nil {
		return err
	}
	for _, base := range []struct{ label, val string }{
		{"category_base", bases.CategoryBase},
		{"tag_base", bases.TagBase},
		{"search_base", bases.SearchBase},
		{"feed_base", bases.FeedBase},
	} {
		first, _, _ := strings.Cut(base.val, "/")
		if first != "" && strings.EqualFold(first, ownSegment) {
			return fmt.Errorf("%w: address %q collides with permalink setting %s", ErrConflict, ownSegment, base.label)
		}
	}
	parentSlot, err := s.archiveGardenSlot(ctx, tx, siteID, parentHostID)
	if err != nil {
		return err
	}
	var archiveClash bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM content_type_archives WHERE site_id=? AND garden_id=? AND enabled=TRUE AND (slug=? OR slug LIKE ?))`),
		s.id(siteID), s.id(parentSlot), ownSegment, ownSegment+"/%").Scan(&archiveClash); err != nil {
		return err
	}
	if archiveClash {
		return fmt.Errorf("%w: address %q collides with a content type archive", ErrConflict, ownSegment)
	}

	// 4. Conflict with any route (canonical or redirect) on parentHostID at or below ownSegment (in any language).
	parentLayout, err := s.languageLayout(ctx, tx, siteID, parentHostID)
	if err != nil {
		return err
	}
	routeRows, err := tx.QueryContext(ctx, s.bind(`SELECT normalized_path FROM routes WHERE site_id=? AND host_id=?`),
		s.id(siteID), s.id(parentHostID))
	if err != nil {
		return err
	}
	var conflictingRoute string
	for routeRows.Next() {
		var p string
		if err := routeRows.Scan(&p); err != nil {
			routeRows.Close()
			return err
		}
		if insidePathClaimedBySegment(p, ownSegment, parentLayout) {
			conflictingRoute = p
			break
		}
	}
	err = routeRows.Err()
	routeRows.Close()
	if err != nil {
		return err
	}
	if conflictingRoute != "" {
		return fmt.Errorf("%w: address /%s conflicts with existing route %s", ErrConflict, ownSegment, conflictingRoute)
	}

	// 5. Conflict with pattern redirects starting at or below ownSegment on parentHostID.
	prRows, err := tx.QueryContext(ctx, s.bind(`SELECT source_prefix FROM pattern_redirects WHERE site_id=? AND host_id=?`),
		s.id(siteID), s.id(parentHostID))
	if err != nil {
		return err
	}
	var conflictingPrefix string
	for prRows.Next() {
		var prefix string
		if err := prRows.Scan(&prefix); err != nil {
			prRows.Close()
			return err
		}
		if insidePathClaimedBySegment(prefix, ownSegment, parentLayout) {
			conflictingPrefix = prefix
			break
		}
	}
	err = prRows.Err()
	prRows.Close()
	if err != nil {
		return err
	}
	if conflictingPrefix != "" {
		return fmt.Errorf("%w: address /%s conflicts with prefix redirect %s", ErrConflict, ownSegment, conflictingPrefix)
	}
	return nil
}

// insidePathClaimedBySegment reports whether an inside path (like "/patents", "/patents/a",
// "/ja/patents", "/ja/patents/a") sits at or below segment on a host with layout.
func insidePathClaimedBySegment(insidePath, segment string, layout LanguageLayout) bool {
	trimmed := strings.TrimPrefix(insidePath, "/")
	if trimmed == "" {
		return false
	}
	first, rest, hasRest := strings.Cut(trimmed, "/")
	if first == segment {
		return true
	}
	if hasRest && first != layout.Default && slices.Contains(layout.Locales, first) {
		second, _, _ := strings.Cut(rest, "/")
		if second == segment {
			return true
		}
	}
	return false
}

// checkGardenAddressClaimTx refuses publishing in a parent/main garden at or below any child
// garden's active, closed, or former address segment.
func (s *Store) checkGardenAddressClaimTx(ctx context.Context, tx *sql.Tx, siteID, hostID uuid.UUID, insidePath string) error {
	// Determine whether hostID is main or a top-level garden.
	var isMain bool
	var mainSlot sql.NullInt64
	var hostAddr string
	err := tx.QueryRowContext(ctx, s.bind(`SELECT main_slot,address FROM gardens WHERE site_id=? AND garden_id=?`),
		s.id(siteID), s.id(hostID)).Scan(&mainSlot, &hostAddr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	isMain = mainSlot.Valid && mainSlot.Int64 == 1

	layout, err := s.languageLayout(ctx, tx, siteID, hostID)
	if err != nil {
		return err
	}

	// Collect child segments owned by direct children of hostID.
	var childSegs []string
	var rows *sql.Rows
	if isMain {
		rows, err = tx.QueryContext(ctx, s.bind(`SELECT address FROM gardens WHERE site_id=? AND main_slot IS NULL AND (parent_garden_id IS NULL OR parent_garden_id=?) AND address<>''`),
			s.id(siteID), s.id(hostID))
	} else {
		rows, err = tx.QueryContext(ctx, s.bind(`SELECT address FROM gardens WHERE site_id=? AND parent_garden_id=? AND address<>''`),
			s.id(siteID), s.id(hostID))
	}
	if err != nil {
		return err
	}
	for rows.Next() {
		var seg string
		if err := rows.Scan(&seg); err != nil {
			rows.Close()
			return err
		}
		childSegs = append(childSegs, seg)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	// Also check former addresses whose immediate parent matches hostID.
	fRows, err := tx.QueryContext(ctx, s.bind(`SELECT full_address FROM garden_former_addresses WHERE site_id=?`), s.id(siteID))
	if err != nil {
		return err
	}
	for fRows.Next() {
		var fa string
		if err := fRows.Scan(&fa); err != nil {
			fRows.Close()
			return err
		}
		trimmed := strings.TrimPrefix(fa, "/")
		if isMain {
			first, _, _ := strings.Cut(trimmed, "/")
			if first != "" {
				childSegs = append(childSegs, first)
			}
		} else if hostAddr != "" {
			if rest, ok := strings.CutPrefix(trimmed, hostAddr+"/"); ok && rest != "" {
				first, _, _ := strings.Cut(rest, "/")
				if first != "" {
					childSegs = append(childSegs, first)
				}
			}
		}
	}
	err = fRows.Err()
	fRows.Close()
	if err != nil {
		return err
	}

	for _, seg := range childSegs {
		if insidePathClaimedBySegment(insidePath, seg, layout) {
			return &PathError{fmt.Sprintf("path %s belongs to garden /%s", insidePath, seg), ErrConflict}
		}
	}
	return nil
}

// checkLanguageCollidesWithGardensTx refuses adding a language tag or address code
// that collides with any garden's address segment on the site.
func (s *Store) checkLanguageCollidesWithGardensTx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, settings ReadingSettings) error {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT address FROM gardens WHERE site_id=? AND address<>''`), s.id(siteID))
	if err != nil {
		return err
	}
	var segs []string
	for rows.Next() {
		var seg string
		if err := rows.Scan(&seg); err != nil {
			rows.Close()
			return err
		}
		segs = append(segs, seg)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(segs) == 0 {
		return nil
	}
	for _, entry := range settings.Locales {
		for _, seg := range segs {
			if strings.EqualFold(entry.Locale, seg) {
				return fmt.Errorf("%w: language %q collides with garden address %q", ErrInvalid, entry.Locale, seg)
			}
			if entry.AddressCode != "" && strings.EqualFold(entry.AddressCode, seg) {
				return fmt.Errorf("%w: address code %q collides with garden address %q", ErrInvalid, entry.AddressCode, seg)
			}
		}
	}
	return nil
}
