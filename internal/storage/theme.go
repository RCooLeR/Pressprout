package storage

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
)

type ThemeReference struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

type ThemeState struct {
	Generation            int64           `json:"generation"`
	Active                *ThemeReference `json:"active"`
	Previous              *ThemeReference `json:"previous"`
	ActorID               *uuid.UUID      `json:"actor_id,omitempty"`
	GardenID              uuid.UUID       `json:"garden_id,omitempty"`
	Inherited             bool            `json:"inherited,omitempty"`
	InheritedFromGardenID uuid.UUID       `json:"inherited_from_garden_id,omitempty"`
	OwnActive             *ThemeReference `json:"own_active,omitempty"`
}

const (
	ThemeModeOverride = "override"
	ThemeModeInherit  = "inherit"
)

func (s *Store) ThemeStatus(ctx context.Context, siteID uuid.UUID) (ThemeState, error) {
	return s.readThemeStatus(ctx, s.db, siteID)
}

// ThemeStatusForGarden returns the theme state for a specific garden (or site/main when gardenID is nil or main).
func (s *Store) ThemeStatusForGarden(ctx context.Context, siteID, gardenID uuid.UUID) (ThemeState, error) {
	if siteID == uuid.Nil {
		return ThemeState{}, ErrInvalid
	}
	if gardenID == uuid.Nil {
		return s.readThemeStatus(ctx, s.db, siteID)
	}
	return s.readGardenThemeStatus(ctx, s.db, siteID, gardenID)
}

func (s *Store) readThemeStatus(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, siteID uuid.UUID) (ThemeState, error) {
	if siteID == uuid.Nil {
		return ThemeState{}, ErrInvalid
	}
	const query = `SELECT generation,theme_id,theme_version,release_digest,actor_id
		FROM theme_activations WHERE site_id=? ORDER BY generation DESC LIMIT 2`
	started := time.Now()
	rows, err := db.QueryContext(ctx, s.bind(query), s.id(siteID))
	diagnostics.SQL(ctx, "active_theme", query, started)
	if err != nil {
		return ThemeState{}, err
	}
	defer rows.Close()
	var state ThemeState
	for rows.Next() {
		var gen int64
		var actor uuid.NullUUID
		ref := new(ThemeReference)
		if err := rows.Scan(&gen, &ref.ID, &ref.Version, &ref.Digest, &actor); err != nil {
			return ThemeState{}, err
		}
		if ref.ID == "" {
			ref = nil
		}
		if state.Generation == 0 {
			state.Generation, state.Active = gen, ref
			if actor.Valid {
				state.ActorID = &actor.UUID
			}
		} else {
			state.Previous = ref
		}
	}
	return state, rows.Err()
}

// SetTheme appends an activation after the caller verifies the immutable release.
// Concurrent writers compete for the same (site, generation) primary key.
func (s *Store) SetTheme(ctx context.Context, siteID uuid.UUID, expected int64, next *ThemeReference) (ThemeState, error) {
	return s.setTheme(ctx, siteID, uuid.Nil, [32]byte{}, expected, next)
}

// SetThemeForUser rechecks authority after theme validation, which can read
// and compile a whole package. A sign-out or role change orders with the
// transaction recording the new generation and its actor.
func (s *Store) SetThemeForUser(ctx context.Context, siteID, actorID uuid.UUID, digest [32]byte, expected int64, next *ThemeReference) (ThemeState, error) {
	if actorID == uuid.Nil || digest == [32]byte{} {
		return ThemeState{}, ErrForbidden
	}
	return s.setTheme(ctx, siteID, actorID, digest, expected, next)
}

func (s *Store) setTheme(ctx context.Context, siteID, actorID uuid.UUID, digest [32]byte, expected int64, next *ThemeReference) (ThemeState, error) {
	if siteID == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return ThemeState{}, ErrInvalid
	}
	var ref ThemeReference
	if next != nil {
		ref = *next
		_, err := hex.DecodeString(ref.Digest)
		if ref.ID == "" || len(ref.ID) > 128 || ref.Version == "" || len(ref.Version) > 128 || !portableText(ref.ID) ||
			!portableText(ref.Version) || len(ref.Digest) != 64 || strings.ToLower(ref.Digest) != ref.Digest || err != nil {
			return ThemeState{}, ErrInvalid
		}
	}
	var result ThemeState
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var actor any
		if actorID != uuid.Nil {
			grant, _, err := s.lockSessionGrant(ctx, tx, siteID, actorID, digest)
			if errors.Is(err, ErrNotFound) || err == nil && !grant.Access().Site(CapThemes) {
				return ErrForbidden
			}
			if err != nil {
				return err
			}
			actor = s.id(actorID)
		}
		state, err := s.readThemeStatus(ctx, tx, siteID)
		if err != nil {
			return err
		}
		if state.Generation != expected {
			return ErrConflict
		}
		if err := s.checkThemeModules(ctx, tx, next); err != nil {
			return err
		}
		if next == nil && state.Active == nil || next != nil && state.Active != nil && *state.Active == ref {
			result = state
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO theme_activations
			(site_id,generation,theme_id,theme_version,release_digest,actor_id,activated_at) VALUES (?,?,?,?,?,?,?)`),
			s.id(siteID), expected+1, ref.ID, ref.Version, ref.Digest, actor, s.now().UTC().Truncate(time.Microsecond))
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err == nil {
			result = ThemeState{Generation: expected + 1, Active: next, Previous: state.Active}
			if actorID != uuid.Nil {
				result.ActorID = &actorID
			}
		}
		return err
	})
	if err != nil {
		return ThemeState{}, err
	}
	return result, nil
}

// ThemeActivation is one recorded change of a site's or garden's theme selection. A nil
// Release restored the built-in theme (or inherited from parent when Mode=="inherit"). Actor and ActivatedAt are empty for
// command-line changes, changes recorded before schema 228 and erased accounts.
type ThemeActivation struct {
	Generation  int64           `json:"generation"`
	Release     *ThemeReference `json:"release"`
	Mode        string          `json:"mode,omitempty"`
	ActorID     *uuid.UUID      `json:"actor_id,omitempty"`
	Actor       string          `json:"actor,omitempty"`
	ActivatedAt *time.Time      `json:"activated_at,omitempty"`
}

// MaxThemeActivationPage bounds one page of the activation history.
const MaxThemeActivationPage = 100

// ThemeActivations pages through a site's activation history, newest first.
// A positive before returns only generations below it.
func (s *Store) ThemeActivations(ctx context.Context, siteID uuid.UUID, before int64, limit int) ([]ThemeActivation, error) {
	if siteID == uuid.Nil || before < 0 || limit < 1 || limit > MaxThemeActivationPage+1 {
		return nil, ErrInvalid
	}
	args := []any{s.id(siteID)}
	query := `SELECT a.generation,a.theme_id,a.theme_version,a.release_digest,a.actor_id,a.activated_at,u.username
		FROM theme_activations a LEFT JOIN site_users u ON u.site_id=a.site_id AND u.user_id=a.actor_id
		WHERE a.site_id=?`
	if before > 0 {
		query += ` AND a.generation<?`
		args = append(args, before)
	}
	query += ` ORDER BY a.generation DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var history []ThemeActivation
	for rows.Next() {
		var item ThemeActivation
		var ref ThemeReference
		var actor uuid.NullUUID
		var at sql.NullTime
		var username sql.NullString
		if err := rows.Scan(&item.Generation, &ref.ID, &ref.Version, &ref.Digest, &actor, &at, &username); err != nil {
			return nil, err
		}
		if ref.ID != "" {
			item.Release = &ref
		}
		if actor.Valid {
			item.ActorID = &actor.UUID
			item.Actor = username.String
		}
		if at.Valid {
			value := at.Time.UTC()
			item.ActivatedAt = &value
		}
		history = append(history, item)
	}
	return history, rows.Err()
}

// ThemeSelection returns only the current release for public requests.
func (s *Store) ThemeSelection(ctx context.Context, siteID uuid.UUID) (*ThemeReference, error) {
	var ref ThemeReference
	const query = `SELECT theme_id,theme_version,release_digest FROM theme_activations
		WHERE site_id=? ORDER BY generation DESC LIMIT 1`
	started := time.Now()
	err := s.db.QueryRowContext(ctx, s.bind(query), s.id(siteID)).Scan(&ref.ID, &ref.Version, &ref.Digest)
	diagnostics.SQL(ctx, "active_theme", query, started)
	if errors.Is(err, sql.ErrNoRows) || err == nil && ref.ID == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ref, nil
}

// ThemeSelectionForHost returns the effective theme release for one host/garden
// (resolving own override -> parent garden override -> main site theme).
func (s *Store) ThemeSelectionForHost(ctx context.Context, siteID, hostID uuid.UUID) (*ThemeReference, error) {
	if siteID == uuid.Nil {
		return nil, ErrInvalid
	}
	if hostID == uuid.Nil {
		return s.ThemeSelection(ctx, siteID)
	}
	_, ref, _, err := s.effectiveHostTheme(ctx, s.db, siteID, hostID)
	return ref, err
}

type themeQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// gardenThemeChain loads a garden's main flag, parent garden ID, and main host ID.
func (s *Store) lookupGardenHierarchy(ctx context.Context, db themeQuerier, siteID, gardenID uuid.UUID) (isMain bool, parentID uuid.UUID, exists bool, err error) {
	var mainSlot sql.NullInt64
	var parent uuid.NullUUID
	err = db.QueryRowContext(ctx, s.bind(`SELECT main_slot,parent_garden_id FROM gardens WHERE site_id=? AND garden_id=?`),
		s.id(siteID), s.id(gardenID)).Scan(&mainSlot, &parent)
	if errors.Is(err, sql.ErrNoRows) {
		return false, uuid.Nil, false, nil
	}
	if err != nil {
		return false, uuid.Nil, false, err
	}
	return mainSlot.Valid && mainSlot.Int64 == 1, parent.UUID, true, nil
}

func (s *Store) mainGardenID(ctx context.Context, db themeQuerier, siteID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := db.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM gardens WHERE site_id=? AND main_slot=1`), s.id(siteID)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, nil
	}
	return id, err
}

func (s *Store) readGardenLatestThemeRow(ctx context.Context, db themeQuerier, siteID, gardenID uuid.UUID) (gen int64, mode string, ref *ThemeReference, err error) {
	var r ThemeReference
	err = db.QueryRowContext(ctx, s.bind(`SELECT generation,mode,theme_id,theme_version,release_digest
		FROM garden_theme_activations WHERE site_id=? AND garden_id=? ORDER BY generation DESC LIMIT 1`),
		s.id(siteID), s.id(gardenID)).Scan(&gen, &mode, &r.ID, &r.Version, &r.Digest)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ThemeModeInherit, nil, nil
	}
	if err != nil {
		return 0, "", nil, err
	}
	if mode == ThemeModeOverride && r.ID != "" {
		ref = &r
	}
	return gen, mode, ref, nil
}

// effectiveHostTheme resolves the effective theme and combined cache generation
// for (siteID, hostID) in a single transaction/snapshot:
// host override -> parent garden override -> main site theme.
// For main (or un-gardened) hosts, effectiveGen equals the main site generation.
func (s *Store) effectiveHostTheme(ctx context.Context, db themeQuerier, siteID, hostID uuid.UUID) (effectiveGen int64, active *ThemeReference, sourceGardenID uuid.UUID, err error) {
	mainState, err := s.readThemeStatus(ctx, db, siteID)
	if err != nil {
		return 0, nil, uuid.Nil, err
	}
	mainGen := mainState.Generation
	if hostID == uuid.Nil {
		return mainGen, mainState.Active, uuid.Nil, nil
	}
	isMain, parentID, exists, err := s.lookupGardenHierarchy(ctx, db, siteID, hostID)
	if err != nil {
		return 0, nil, uuid.Nil, err
	}
	if !exists || isMain {
		return mainGen, mainState.Active, hostID, nil
	}

	return s.effectiveGardenTheme(ctx, db, siteID, hostID, parentID, mainState)
}

// effectiveGardenTheme reuses the main theme and garden hierarchy pinned by
// the caller's snapshot. Public gates already read these in their route query.
func (s *Store) effectiveGardenTheme(ctx context.Context, db themeQuerier, siteID, hostID, parentID uuid.UUID, mainState ThemeState) (effectiveGen int64, active *ThemeReference, sourceGardenID uuid.UUID, err error) {
	ownGen, ownMode, ownRef, err := s.readGardenLatestThemeRow(ctx, db, siteID, hostID)
	if err != nil {
		return 0, nil, uuid.Nil, err
	}
	var parentGen int64
	var parentMode string
	var parentRef *ThemeReference
	if parentID != uuid.Nil {
		pMain, _, pExists, pErr := s.lookupGardenHierarchy(ctx, db, siteID, parentID)
		if pErr != nil {
			return 0, nil, uuid.Nil, pErr
		}
		if pExists && !pMain {
			parentGen, parentMode, parentRef, err = s.readGardenLatestThemeRow(ctx, db, siteID, parentID)
			if err != nil {
				return 0, nil, uuid.Nil, err
			}
		}
	}

	effectiveGen = mainState.Generation + parentGen*1_000_003 + ownGen*1_000_000_007
	if ownMode == ThemeModeOverride {
		return effectiveGen, ownRef, hostID, nil
	}
	if parentMode == ThemeModeOverride {
		return effectiveGen, parentRef, parentID, nil
	}
	mainID, err := s.mainGardenID(ctx, db, siteID)
	if err != nil {
		return 0, nil, uuid.Nil, err
	}
	return effectiveGen, mainState.Active, mainID, nil
}

func (s *Store) readGardenThemeStatus(ctx context.Context, db themeQuerier, siteID, gardenID uuid.UUID) (ThemeState, error) {
	isMain, _, exists, err := s.lookupGardenHierarchy(ctx, db, siteID, gardenID)
	if err != nil {
		return ThemeState{}, err
	}
	if !exists {
		return ThemeState{}, ErrNotFound
	}
	if isMain {
		state, err := s.readThemeStatus(ctx, db, siteID)
		if err != nil {
			return ThemeState{}, err
		}
		state.GardenID = gardenID
		state.OwnActive = state.Active
		return state, nil
	}

	rows, err := db.QueryContext(ctx, s.bind(`SELECT generation,mode,theme_id,theme_version,release_digest,actor_id
		FROM garden_theme_activations WHERE site_id=? AND garden_id=? ORDER BY generation DESC LIMIT 2`),
		s.id(siteID), s.id(gardenID))
	if err != nil {
		return ThemeState{}, err
	}
	defer rows.Close()

	state := ThemeState{GardenID: gardenID}
	latestMode := ThemeModeInherit
	for rows.Next() {
		var gen int64
		var mode string
		var actor uuid.NullUUID
		ref := new(ThemeReference)
		if err := rows.Scan(&gen, &mode, &ref.ID, &ref.Version, &ref.Digest, &actor); err != nil {
			return ThemeState{}, err
		}
		if ref.ID == "" || mode == ThemeModeInherit {
			ref = nil
		}
		if state.Generation == 0 {
			state.Generation = gen
			latestMode = mode
			if mode == ThemeModeOverride {
				state.Active = ref
				state.OwnActive = ref
			}
			if actor.Valid {
				state.ActorID = &actor.UUID
			}
		} else {
			state.Previous = ref
		}
	}
	if err := rows.Err(); err != nil {
		return ThemeState{}, err
	}
	if latestMode == ThemeModeInherit {
		_, effActive, sourceID, err := s.effectiveHostTheme(ctx, db, siteID, gardenID)
		if err != nil {
			return ThemeState{}, err
		}
		state.Active = effActive
		state.Inherited = true
		state.InheritedFromGardenID = sourceID
	}
	return state, nil
}

// SetThemeForGarden activates or inherits a theme for one garden (CLI / tests).
func (s *Store) SetThemeForGarden(ctx context.Context, siteID, gardenID uuid.UUID, expected int64, next *ThemeReference, inherit bool) (ThemeState, error) {
	return s.setGardenTheme(ctx, siteID, gardenID, uuid.Nil, [32]byte{}, expected, next, inherit)
}

// SetThemeForGardenUser activates or inherits a theme for one garden with session authority recheck.
func (s *Store) SetThemeForGardenUser(ctx context.Context, siteID, gardenID, actorID uuid.UUID, digest [32]byte, expected int64, next *ThemeReference, inherit bool) (ThemeState, error) {
	if actorID == uuid.Nil || digest == [32]byte{} {
		return ThemeState{}, ErrForbidden
	}
	return s.setGardenTheme(ctx, siteID, gardenID, actorID, digest, expected, next, inherit)
}

func (s *Store) setGardenTheme(ctx context.Context, siteID, gardenID, actorID uuid.UUID, digest [32]byte, expected int64, next *ThemeReference, inherit bool) (ThemeState, error) {
	if siteID == uuid.Nil || expected < 0 || expected == math.MaxInt64 {
		return ThemeState{}, ErrInvalid
	}
	if gardenID == uuid.Nil {
		if inherit {
			return ThemeState{}, ErrInvalid
		}
		return s.setTheme(ctx, siteID, actorID, digest, expected, next)
	}
	isMain, _, exists, err := s.lookupGardenHierarchy(ctx, s.db, siteID, gardenID)
	if err != nil {
		return ThemeState{}, err
	}
	if !exists {
		return ThemeState{}, ErrNotFound
	}
	if isMain {
		if inherit {
			return ThemeState{}, ErrInvalid
		}
		state, err := s.setTheme(ctx, siteID, actorID, digest, expected, next)
		if err != nil {
			return ThemeState{}, err
		}
		state.GardenID = gardenID
		state.OwnActive = state.Active
		return state, nil
	}
	if inherit && next != nil {
		return ThemeState{}, ErrInvalid
	}
	var ref ThemeReference
	mode := ThemeModeOverride
	if inherit {
		mode = ThemeModeInherit
	} else if next != nil {
		ref = *next
		_, err := hex.DecodeString(ref.Digest)
		if ref.ID == "" || len(ref.ID) > 128 || ref.Version == "" || len(ref.Version) > 128 || !portableText(ref.ID) ||
			!portableText(ref.Version) || len(ref.Digest) != 64 || strings.ToLower(ref.Digest) != ref.Digest || err != nil {
			return ThemeState{}, ErrInvalid
		}
	}
	var result ThemeState
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		var actor any
		if actorID != uuid.Nil {
			grant, _, err := s.lockSessionGrant(ctx, tx, siteID, actorID, digest)
			if errors.Is(err, ErrNotFound) || err == nil && !grant.Access().Place(CapThemes, PlaceIn(gardenID)) {
				return ErrForbidden
			}
			if err != nil {
				return err
			}
			actor = s.id(actorID)
		}
		state, err := s.readGardenThemeStatus(ctx, tx, siteID, gardenID)
		if err != nil {
			return err
		}
		if state.Generation != expected {
			return ErrConflict
		}
		if !inherit {
			if err := s.checkThemeModules(ctx, tx, next); err != nil {
				return err
			}
		}
		// Idempotent no-op checks.
		if inherit && state.Inherited {
			result = state
			return nil
		}
		if !inherit && !state.Inherited && ((next == nil && state.OwnActive == nil) || (next != nil && state.OwnActive != nil && *state.OwnActive == ref)) {
			result = state
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO garden_theme_activations
			(site_id,garden_id,generation,theme_id,theme_version,release_digest,mode,actor_id,activated_at) VALUES (?,?,?,?,?,?,?,?,?)`),
			s.id(siteID), s.id(gardenID), expected+1, ref.ID, ref.Version, ref.Digest, mode, actor, s.now().UTC().Truncate(time.Microsecond))
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		result, err = s.readGardenThemeStatus(ctx, tx, siteID, gardenID)
		return err
	})
	if err != nil {
		return ThemeState{}, err
	}
	return result, nil
}

// ThemeActivationsForGarden pages through a garden's activation history, newest first.
func (s *Store) ThemeActivationsForGarden(ctx context.Context, siteID, gardenID uuid.UUID, before int64, limit int) ([]ThemeActivation, error) {
	if siteID == uuid.Nil || before < 0 || limit < 1 || limit > MaxThemeActivationPage+1 {
		return nil, ErrInvalid
	}
	if gardenID == uuid.Nil {
		return s.ThemeActivations(ctx, siteID, before, limit)
	}
	isMain, _, exists, err := s.lookupGardenHierarchy(ctx, s.db, siteID, gardenID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	if isMain {
		return s.ThemeActivations(ctx, siteID, before, limit)
	}
	args := []any{s.id(siteID), s.id(gardenID)}
	query := `SELECT a.generation,a.mode,a.theme_id,a.theme_version,a.release_digest,a.actor_id,a.activated_at,u.username
		FROM garden_theme_activations a LEFT JOIN site_users u ON u.site_id=a.site_id AND u.user_id=a.actor_id
		WHERE a.site_id=? AND a.garden_id=?`
	if before > 0 {
		query += ` AND a.generation<?`
		args = append(args, before)
	}
	query += ` ORDER BY a.generation DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var history []ThemeActivation
	for rows.Next() {
		var item ThemeActivation
		var ref ThemeReference
		var actor uuid.NullUUID
		var at sql.NullTime
		var username sql.NullString
		if err := rows.Scan(&item.Generation, &item.Mode, &ref.ID, &ref.Version, &ref.Digest, &actor, &at, &username); err != nil {
			return nil, err
		}
		if item.Mode == ThemeModeOverride && ref.ID != "" {
			item.Release = &ref
		}
		if actor.Valid {
			item.ActorID = &actor.UUID
			item.Actor = username.String
		}
		if at.Valid {
			value := at.Time.UTC()
			item.ActivatedAt = &value
		}
		history = append(history, item)
	}
	return history, rows.Err()
}

// ActiveGardenThemeReferences returns distinct active or previous releases referenced by any garden of siteID.
func (s *Store) ActiveGardenThemeReferences(ctx context.Context, siteID uuid.UUID) ([]ThemeReference, error) {
	if siteID == uuid.Nil {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT DISTINCT a.theme_id,a.theme_version,a.release_digest
		FROM garden_theme_activations a
		WHERE a.site_id=? AND a.mode='override' AND a.theme_id<>''
		AND a.generation >= COALESCE((SELECT MAX(b.generation) FROM garden_theme_activations b WHERE b.site_id=a.site_id AND b.garden_id=a.garden_id), 0) - 1`),
		s.id(siteID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []ThemeReference
	for rows.Next() {
		var ref ThemeReference
		if err := rows.Scan(&ref.ID, &ref.Version, &ref.Digest); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}
