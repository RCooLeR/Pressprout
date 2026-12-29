package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// GardenManagedUser is one existing account as seen by a garden administrator:
// only grants that lie completely within the managed garden (and within the
// administrator's own rights) are exposed; everything else is summarized as
// HasOtherAccess without disclosing outside scopes.
type GardenManagedUser struct {
	UserID                 uuid.UUID `json:"user_id"`
	Username               string    `json:"username"`
	DisplayName            string    `json:"display_name,omitempty"`
	Version                int64     `json:"version"`
	Grants                 []Grant   `json:"grants"`
	HasOtherAccess         bool      `json:"has_other_access"`
	ActiveSessions         *int      `json:"active_sessions,omitempty"`
	ActivePersonalKeys     *int      `json:"active_personal_keys,omitempty"`
	ActiveAgentConnections *int      `json:"active_agent_connections,omitempty"`
	CredentialsRevoked     *bool     `json:"credentials_revoked,omitempty"`
}

// GardenUserQuery filters accounts listed for garden user management.
type GardenUserQuery struct {
	After, Prefix, Search string
	HasAccessOnly         bool
}

// GardenAssignableRoles lists built-in and custom roles an actor may assign
// within a specific garden without escalating privileges.
type GardenAssignableRoles struct {
	BuiltIn []string         `json:"built_in"`
	Custom  []RoleDefinition `json:"custom"`
}

// ArticleAccessAction is one action evaluated by CheckUserArticleAccess.
type ArticleAccessAction struct {
	Action        string `json:"action"`
	Allowed       bool   `json:"allowed"`
	GrantOrdinals []int  `json:"grant_ordinals,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// ArticleAccessCheck is the "Check access" diagnostic result for one account
// and one article.
type ArticleAccessCheck struct {
	UserID       uuid.UUID             `json:"user_id"`
	Username     string                `json:"username"`
	ContentID    uuid.UUID             `json:"content_id"`
	Title        string                `json:"title"`
	GardenID     uuid.UUID             `json:"garden_id"`
	Locale       string                `json:"locale"`
	TypeID       uuid.UUID             `json:"type_id"`
	OwnerID      uuid.UUID             `json:"owner_id"`
	Published    bool                  `json:"published"`
	Trashed      bool                  `json:"trashed"`
	GroupLocales []string              `json:"group_locales"`
	Actions      []ArticleAccessAction `json:"actions"`
}

// grantCoversGrant reports whether an active CapUsers grant `giver` covers
// every capability, garden, language, content type, and end-date bound of `given`.
// Both grants must already have custom-role Capabilities and EffectiveGardens populated.
func grantCoversGrant(giver, given Grant, now time.Time) bool {
	if !giver.nonEmpty() || !given.nonEmpty() {
		return false
	}
	if giver.EndsAt != nil && !now.Before(*giver.EndsAt) {
		return false
	}
	giverEff := effectiveCapabilities(giver.Held())
	if giverEff&capUsers == 0 {
		return false
	}
	if !giver.isUnrestrictedAdmin() {
		if given.Role == "admin" {
			return false
		}
		givenEff := effectiveCapabilities(given.Held())
		if givenEff&^giverEff != 0 {
			return false
		}
	}
	if !giver.AllGardens {
		if given.AllGardens {
			return false
		}
		giverGardens := giver.EffectiveGardens()
		givenGardens := given.EffectiveGardens()
		if len(givenGardens) == 0 {
			return false
		}
		for _, gid := range givenGardens {
			if !slices.Contains(giverGardens, gid) {
				return false
			}
		}
	}
	if !giver.AllLocales {
		if given.AllLocales || len(given.Locales) == 0 {
			return false
		}
		for _, loc := range given.Locales {
			if !slices.Contains(giver.Locales, loc) {
				return false
			}
		}
	}
	if !giver.AllTypes {
		if given.AllTypes || len(given.Types) == 0 {
			return false
		}
		for _, tid := range given.Types {
			if !slices.Contains(giver.Types, tid) {
				return false
			}
		}
	}
	if giver.EndsAt != nil {
		if given.EndsAt == nil || given.EndsAt.After(*giver.EndsAt) {
			return false
		}
	}
	return true
}

func actorCoversGrant(actorGrants []Grant, given Grant, now time.Time) bool {
	for _, giver := range actorGrants {
		if grantCoversGrant(giver, given, now) {
			return true
		}
	}
	return false
}

func actorManagesGarden(actorGrants []Grant, gardenID uuid.UUID, now time.Time) bool {
	if gardenID == uuid.Nil {
		return false
	}
	for _, g := range actorGrants {
		if !g.nonEmpty() {
			continue
		}
		if g.EndsAt != nil && !now.Before(*g.EndsAt) {
			continue
		}
		if effectiveCapabilities(g.Held())&capUsers == 0 {
			continue
		}
		if g.coversGarden(gardenID) {
			return true
		}
	}
	return false
}

func grantInsideSubtree(g Grant, subtree []uuid.UUID) bool {
	if g.AllGardens || len(g.Gardens) == 0 {
		return false
	}
	eff := g.EffectiveGardens()
	if len(eff) == 0 {
		return false
	}
	for _, gid := range eff {
		if !slices.Contains(subtree, gid) {
			return false
		}
	}
	return true
}

func (s *Store) gardenSubtreeIDsTx(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, siteID, gardenID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := q.QueryContext(ctx, s.bind(`SELECT garden_id FROM gardens
		WHERE site_id=? AND (garden_id=? OR parent_garden_id=?)`),
		s.id(siteID), s.id(gardenID), s.id(gardenID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	foundRoot := false
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if id == gardenID {
			foundRoot = true
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !foundRoot {
		return nil, ErrNotFound
	}
	return dedupSortedUUIDs(ids), nil
}

// hydrateCandidateGrantsTx validates and populates custom-role Capabilities and
// EffectiveGardens (expanding direct child gardens) for proposed grants.
func (s *Store) hydrateCandidateGrantsTx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, grants []Grant) ([]Grant, error) {
	out := cloneGrants(grants)
	for i := range out {
		g := &out[i]
		if IsCustomRole(g.Role) {
			var bits RoleCapabilities
			err := tx.QueryRowContext(ctx, s.bind(`SELECT capabilities FROM site_roles WHERE site_id=? AND role_id=?`),
				s.id(siteID), g.Role).Scan(&bits)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrInvalid
			}
			if err != nil {
				return nil, err
			}
			g.Capabilities = bits
		}
		if !g.AllGardens {
			var eff []uuid.UUID
			for _, gid := range g.Gardens {
				sub, err := s.gardenSubtreeIDsTx(ctx, tx, siteID, gid)
				if errors.Is(err, ErrNotFound) {
					return nil, ErrInvalid
				}
				if err != nil {
					return nil, err
				}
				eff = append(eff, sub...)
			}
			g.effectiveGardens = dedupSortedUUIDs(eff)
		}
		if !g.AllTypes {
			for _, tid := range g.Types {
				var exists bool
				if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM content_types WHERE site_id=? AND type_id=?)`),
					s.id(siteID), s.id(tid)).Scan(&exists); err != nil {
					return nil, err
				}
				if !exists {
					return nil, ErrInvalid
				}
			}
		}
	}
	return out, nil
}

func partitionGardenGrants(actorGrants, userGrants []Grant, subtree []uuid.UUID, now time.Time) (managed, preserved []Grant) {
	for _, g := range userGrants {
		if grantInsideSubtree(g, subtree) && actorCoversGrant(actorGrants, g, now) {
			managed = append(managed, g)
		} else {
			preserved = append(preserved, g)
		}
	}
	if managed == nil {
		managed = []Grant{}
	}
	return managed, preserved
}

// ListGardenUsers lists existing site accounts as seen by a garden admin for
// gardenID. Each account shows only grants inside gardenID that the actor may
// manage; all outside or higher-privilege grants are collapsed into HasOtherAccess.
func (s *Store) ListGardenUsers(ctx context.Context, siteID, actorID, gardenID uuid.UUID, filter GardenUserQuery, limit int) ([]GardenManagedUser, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || gardenID == uuid.Nil ||
		!validUserListKey(filter.After) || !validUserListKey(filter.Prefix) || !ValidStaffName(filter.Search) ||
		limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	var users []GardenManagedUser
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now := s.now().UTC()
		actor, err := s.lockSiteUserGrant(ctx, tx, siteID, actorID)
		if errors.Is(err, ErrNotFound) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		subtree, err := s.gardenSubtreeIDsTx(ctx, tx, siteID, gardenID)
		if err != nil {
			return err
		}
		if !actorManagesGarden(actor.Grants, gardenID, now) {
			return ErrForbidden
		}
		query := `SELECT u.user_id,u.username,u.credential_version,
			(SELECT p.preferences FROM site_user_preferences p WHERE p.site_id=u.site_id AND p.user_id=u.user_id AND p.preference_key='` + staffNameKey + `')
			FROM site_users u WHERE u.site_id=? AND u.username>? AND u.erased_at IS NULL`
		args := []any{s.id(siteID), filter.After}
		if filter.Prefix != "" {
			prefix := strings.ToLower(filter.Prefix)
			last := len(prefix) - 1
			upper := prefix[:last] + string(rune(prefix[last]+1))
			query += ` AND u.username>=? AND u.username<?`
			args = append(args, prefix, upper)
		}
		if filter.Search != "" {
			needle := foldStaffName(filter.Search)
			usernameExpr, nameExpr := "LOCATE(?,u.username)>0", "LOCATE(?,JSON_UNQUOTE(JSON_EXTRACT(p.preferences,'$.search')))>0"
			if s.engine == PostgreSQL {
				usernameExpr, nameExpr = "strpos(u.username,?)>0", "strpos(p.preferences->>'search',?)>0"
			}
			query += ` AND (` + usernameExpr + ` OR EXISTS (SELECT 1 FROM site_user_preferences p
				WHERE p.site_id=u.site_id AND p.user_id=u.user_id AND p.preference_key=? AND ` + nameExpr + `))`
			args = append(args, needle, staffNameKey, needle)
		}
		if filter.HasAccessOnly {
			inPlaceholders := strings.TrimSuffix(strings.Repeat("?,", len(subtree)), ",")
			query += ` AND EXISTS (SELECT 1 FROM site_user_grant_gardens gg
				WHERE gg.site_id=u.site_id AND gg.user_id=u.user_id AND gg.garden_id IN (` + inPlaceholders + `))`
			for _, gid := range subtree {
				args = append(args, s.id(gid))
			}
		}
		query += ` ORDER BY u.username LIMIT ?`
		args = append(args, limit)
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		users = make([]GardenManagedUser, 0, limit)
		for rows.Next() {
			var u GardenManagedUser
			var raw []byte
			if err := rows.Scan(&u.UserID, &u.Username, &u.Version, &raw); err != nil {
				rows.Close()
				return err
			}
			if raw != nil {
				var stored staffName
				if err := json.Unmarshal(raw, &stored); err != nil {
					rows.Close()
					return err
				}
				u.DisplayName = stored.Name
			}
			users = append(users, u)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for i := range users {
			allGrants, _, err := s.loadUserGrants(ctx, tx, siteID, users[i].UserID, false, now)
			if err != nil {
				return err
			}
			managed, preserved := partitionGardenGrants(actor.Grants, allGrants, subtree, now)
			users[i].Grants = managed
			users[i].HasOtherAccess = len(preserved) > 0
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return users, nil
}

// GetGardenUser returns one existing account's garden-scoped view for a garden admin.
func (s *Store) GetGardenUser(ctx context.Context, siteID, actorID, gardenID, userID uuid.UUID) (GardenManagedUser, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || gardenID == uuid.Nil || userID == uuid.Nil {
		return GardenManagedUser{}, ErrInvalid
	}
	var user GardenManagedUser
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now := s.now().UTC()
		actor, err := s.lockSiteUserGrant(ctx, tx, siteID, actorID)
		if errors.Is(err, ErrNotFound) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		subtree, err := s.gardenSubtreeIDsTx(ctx, tx, siteID, gardenID)
		if err != nil {
			return err
		}
		if !actorManagesGarden(actor.Grants, gardenID, now) {
			return ErrForbidden
		}
		var raw []byte
		err = tx.QueryRowContext(ctx, s.bind(`SELECT u.user_id,u.username,u.credential_version,
			(SELECT p.preferences FROM site_user_preferences p WHERE p.site_id=u.site_id AND p.user_id=u.user_id AND p.preference_key='`+staffNameKey+`')
			FROM site_users u WHERE u.site_id=? AND u.user_id=? AND u.username IS NOT NULL AND u.erased_at IS NULL`),
			s.id(siteID), s.id(userID)).Scan(&user.UserID, &user.Username, &user.Version, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if raw != nil {
			var stored staffName
			if err := json.Unmarshal(raw, &stored); err != nil {
				return err
			}
			user.DisplayName = stored.Name
		}
		allGrants, _, err := s.loadUserGrants(ctx, tx, siteID, userID, false, now)
		if err != nil {
			return err
		}
		managed, preserved := partitionGardenGrants(actor.Grants, allGrants, subtree, now)
		user.Grants = managed
		user.HasOtherAccess = len(preserved) > 0
		counts, err := s.countActiveCredentialsTx(ctx, tx, siteID, userID, user.Version, now)
		if err != nil {
			return err
		}
		user.ActiveSessions = &counts.ActiveSessions
		user.ActivePersonalKeys = &counts.ActivePersonalKeys
		user.ActiveAgentConnections = &counts.ActiveAgentConnections
		return nil
	})
	if err != nil {
		return GardenManagedUser{}, err
	}
	return user, nil
}

// ListGardenAssignableRoles lists the built-in and custom roles an actor may
// assign inside gardenID without escalating privileges.
func (s *Store) ListGardenAssignableRoles(ctx context.Context, siteID, actorID, gardenID uuid.UUID) (GardenAssignableRoles, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || gardenID == uuid.Nil {
		return GardenAssignableRoles{}, ErrInvalid
	}
	result := GardenAssignableRoles{BuiltIn: []string{}, Custom: []RoleDefinition{}}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now := s.now().UTC()
		actor, err := s.lockSiteUserGrant(ctx, tx, siteID, actorID)
		if errors.Is(err, ErrNotFound) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		if _, err := s.gardenSubtreeIDsTx(ctx, tx, siteID, gardenID); err != nil {
			return err
		}
		if !actorManagesGarden(actor.Grants, gardenID, now) {
			return ErrForbidden
		}
		var eligibleBits RoleCapabilities
		isAdmin := false
		for _, g := range actor.Grants {
			if !g.nonEmpty() || (g.EndsAt != nil && !now.Before(*g.EndsAt)) {
				continue
			}
			if effectiveCapabilities(g.Held())&capUsers == 0 || !g.coversGarden(gardenID) {
				continue
			}
			if g.isUnrestrictedAdmin() {
				isAdmin = true
			}
			eligibleBits |= effectiveCapabilities(g.Held())
		}
		for _, role := range builtInRoleOrder {
			if role == "admin" {
				// Admin grants are always site-wide (all_gardens = true) and never garden-scoped.
				continue
			}
			if isAdmin || effectiveCapabilities(builtInRoles[role])&^eligibleBits == 0 {
				result.BuiltIn = append(result.BuiltIn, role)
			}
		}
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT role_id,label,capabilities,version FROM site_roles
			WHERE site_id=? ORDER BY role_id`), s.id(siteID))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var def RoleDefinition
			var bits RoleCapabilities
			if err := rows.Scan(&def.ID, &def.Label, &bits, &def.Version); err != nil {
				return err
			}
			if isAdmin || effectiveCapabilities(bits)&^eligibleBits == 0 {
				def.Capabilities = capabilityNames(bits)
				result.Custom = append(result.Custom, def)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return GardenAssignableRoles{}, err
	}
	return result, nil
}

// SetGardenUserGrants replaces an existing account's grants within gardenID
// (preserving all other grants untouched) while enforcing all 7 garden-admin
// anti-escalation rules inside the transaction against locked actor grants.
func (s *Store) SetGardenUserGrants(ctx context.Context, siteID, actorID, gardenID, userID uuid.UUID, expected int64, grants []Grant) (GardenManagedUser, error) {
	return s.setGardenUserGrants(ctx, siteID, actorID, gardenID, userID, expected, grants, false, func(apply func(*sql.Tx, UserGrant) error) error {
		return s.runWrite(ctx, func(tx *sql.Tx) error {
			if err := s.lockManagedAccessGeneration(ctx, tx, siteID); err != nil {
				return err
			}
			actor, err := s.lockSiteUserGrant(ctx, tx, siteID, actorID)
			if errors.Is(err, ErrNotFound) {
				return ErrForbidden
			}
			if err != nil {
				return err
			}
			return apply(tx, actor)
		})
	})
}

// SetDeskGardenUserGrants is the live desk-session variant of SetGardenUserGrants.
func (s *Store) SetDeskGardenUserGrants(ctx context.Context, a EditorialAuthority, gardenID, userID uuid.UUID, expected int64, grants []Grant) (GardenManagedUser, error) {
	return s.SetDeskGardenUserGrantsWithOptions(ctx, a, gardenID, userID, expected, grants, false)
}

// SetDeskGardenUserGrantsWithOptions is the live desk-session variant with an optional force-revoke flag.
func (s *Store) SetDeskGardenUserGrantsWithOptions(ctx context.Context, a EditorialAuthority, gardenID, userID uuid.UUID, expected int64, grants []Grant, forceRevoke bool) (GardenManagedUser, error) {
	return s.setGardenUserGrants(ctx, a.SiteID, a.ActorID, gardenID, userID, expected, grants, forceRevoke, func(apply func(*sql.Tx, UserGrant) error) error {
		return s.runWrite(ctx, func(tx *sql.Tx) error {
			if err := s.lockManagedAccessGeneration(ctx, tx, a.SiteID); err != nil {
				return err
			}
			actor, expiry, err := s.lockDeskSession(ctx, tx, a)
			if err != nil {
				return err
			}
			if err := apply(tx, actor); err != nil {
				return err
			}
			if !s.now().Before(expiry) {
				return ErrEditorialCredentials
			}
			return nil
		})
	})
}

func (s *Store) setGardenUserGrants(ctx context.Context, siteID, actorID, gardenID, userID uuid.UUID, expected int64, grants []Grant, forceRevoke bool,
	run func(func(*sql.Tx, UserGrant) error) error) (GardenManagedUser, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || gardenID == uuid.Nil || userID == uuid.Nil ||
		expected < 1 || expected == math.MaxInt64 {
		return GardenManagedUser{}, ErrInvalid
	}
	// Rule 3: a garden admin cannot change its own account.
	if actorID == userID {
		return GardenManagedUser{}, ErrForbidden
	}
	clean, err := normalizeUserGrants(grants)
	if err != nil {
		return GardenManagedUser{}, err
	}
	var result GardenManagedUser
	err = run(func(tx *sql.Tx, actor UserGrant) error {
		now := s.now().UTC()
		subtree, err := s.gardenSubtreeIDsTx(ctx, tx, siteID, gardenID)
		if err != nil {
			return err
		}
		if !actorManagesGarden(actor.Grants, gardenID, now) {
			return ErrForbidden
		}
		hydrated, err := s.hydrateCandidateGrantsTx(ctx, tx, siteID, clean)
		if err != nil {
			return err
		}
		// Rules 1 & 2: every proposed grant must stay strictly inside this garden
		// subtree and be completely covered by an active CapUsers grant of actor.
		for _, ng := range hydrated {
			if !grantInsideSubtree(ng, subtree) {
				return ErrForbidden
			}
			if !actorCoversGrant(actor.Grants, ng, now) {
				return ErrForbidden
			}
		}
		site, user := s.id(siteID), s.id(userID)
		var username string
		var version int64
		err = tx.QueryRowContext(ctx, s.bind(`SELECT username,credential_version FROM site_users
			WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL FOR UPDATE`), site, user).
			Scan(&username, &version)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if version != expected {
			return ErrConflict
		}
		currentGrants, _, err := s.loadUserGrants(ctx, tx, siteID, userID, false, now)
		if err != nil {
			return err
		}
		// Prevent a garden admin from mutating (and thereby invalidating
		// sessions, keys, and agent connections of) an unrestricted site admin.
		if userHoldsUnrestrictedAdmin(currentGrants) && !actor.Access().isUnrestrictedAdmin() {
			return ErrForbidden
		}
		// Rule 4: replace only grants lying completely in managed subtree and
		// covered by actor; preserve all other grants untouched.
		managed, preserved := partitionGardenGrants(actor.Grants, currentGrants, subtree, now)
		// Also prevent a garden-scoped admin from toggling grants on a site-wide
		// operator who has no existing access in this garden (cross-user DoS).
		if len(managed) == 0 && len(preserved) > 0 && !actor.Access().Site(CapUsers) {
			for _, pg := range preserved {
				if pg.AllGardens {
					return ErrForbidden
				}
			}
		}
		finalGrants := make([]Grant, 0, len(preserved)+len(clean))
		finalGrants = append(finalGrants, preserved...)
		finalGrants = append(finalGrants, clean...)
		if len(finalGrants) > MaxUserGrants {
			return fmt.Errorf("%w: an account may hold at most %d grants", ErrInvalid, MaxUserGrants)
		}
		if storedGrantsEqual(managed, clean) {
			revoked := false
			result = GardenManagedUser{
				UserID:             userID,
				Username:           username,
				Version:            version,
				Grants:             managed,
				HasOtherAccess:     len(preserved) > 0,
				CredentialsRevoked: &revoked,
			}
			return nil
		}
		if userHoldsUnrestrictedAdmin(currentGrants) && !userHoldsUnrestrictedAdmin(finalGrants) {
			if err := s.requireOtherAdministrator(ctx, tx, site, user); err != nil {
				return err
			}
		}
		if err := s.advanceAccess(ctx, tx, siteID, false); err != nil {
			return err
		}
		if err := s.proveIssuer(ctx, tx); err != nil {
			return err
		}
		if err := s.replaceUserGrantsTx(ctx, tx, siteID, userID, finalGrants); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE site_users SET credential_version=credential_version+1
			WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		// Compare against the garden admin's managed slice only so hidden outside
		// grants cannot leak through revocation behavior.
		revokeNow := forceRevoke || !grantsDominate(hydrated, managed, now)
		if revokeNow {
			if err := s.clearAccountPasswordReset(ctx, tx, siteID, userID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id=?`), site, user); err != nil {
				return err
			}
			if err := s.disarmPersonalKeysTx(ctx, tx, siteID, userID, "owner_changed", false); err != nil {
				return err
			}
			if err := s.revokeUserAgentConnections(ctx, tx, siteID, userID); err != nil {
				return err
			}
		} else {
			if err := s.carryForwardCredentialsTx(ctx, tx, siteID, userID, version, version+1); err != nil {
				return err
			}
		}
		beforeRole, beforeLocale, _ := summarizeGrants(currentGrants)
		afterRole, afterLocale, _ := summarizeGrants(finalGrants)
		if beforeRole == "" {
			beforeRole = "none"
		}
		if afterRole == "" {
			afterRole = "none"
		}
		beforeJSON, err := encodeGrantsSnapshot(currentGrants)
		if err != nil {
			return err
		}
		afterJSON, err := encodeGrantsSnapshot(finalGrants)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_grant_changes
			(site_id,user_id,version,actor_id,changed_at,before_role,before_locale,after_role,after_locale,before_grants,after_grants)
			VALUES (?,?,?,?,?,?,?,?,?,?,?)`),
			site, user, version+1, s.id(actorID), now.Truncate(time.Microsecond),
			beforeRole, beforeLocale, afterRole, afterLocale, beforeJSON, afterJSON); err != nil {
			return err
		}
		reloaded, _, err := s.loadUserGrants(ctx, tx, siteID, userID, false, now)
		if err != nil {
			return err
		}
		nextManaged, nextPreserved := partitionGardenGrants(actor.Grants, reloaded, subtree, now)
		revoked := revokeNow
		result = GardenManagedUser{
			UserID:             userID,
			Username:           username,
			Version:            version + 1,
			Grants:             nextManaged,
			HasOtherAccess:     len(nextPreserved) > 0,
			CredentialsRevoked: &revoked,
		}
		return s.notifyRoleChangedTx(ctx, tx, siteID, actorID, userID, username, beforeRole, afterRole, result.Version)
	})
	if err != nil {
		return GardenManagedUser{}, err
	}
	return result, nil
}

// CheckUserArticleAccess evaluates every editorial action a target account can
// perform on one article and reports which grant ordinal(s) allow each action.
// Site user administrators can check any article; garden administrators can
// check articles inside their managed gardens without seeing outside grant ordinals.
func (s *Store) CheckUserArticleAccess(ctx context.Context, siteID, actorID, userID, contentID uuid.UUID) (ArticleAccessCheck, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || userID == uuid.Nil || contentID == uuid.Nil {
		return ArticleAccessCheck{}, ErrInvalid
	}
	var out ArticleAccessCheck
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now := s.now().UTC()
		actor, err := s.lockSiteUserGrant(ctx, tx, siteID, actorID)
		if errors.Is(err, ErrNotFound) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		var groupID uuid.UUID
		var pubRev sql.NullInt64
		err = tx.QueryRowContext(ctx, s.bind(`SELECT c.garden_id,c.locale,c.type_id,c.owner_id,c.translation_group_id,c.trashed,
			a.title,p.revision
			FROM content_items c
			JOIN article_revisions a ON a.content_id=c.content_id AND a.revision=c.draft_revision
			LEFT JOIN published_items p ON p.site_id=c.site_id AND p.content_id=c.content_id
			WHERE c.site_id=? AND c.content_id=?`), s.id(siteID), s.id(contentID)).
			Scan(&out.GardenID, &out.Locale, &out.TypeID, &out.OwnerID, &groupID, &out.Trashed, &out.Title, &pubRev)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		out.Published = pubRev.Valid && pubRev.Int64 > 0
		isSiteAdmin := actor.Access().Site(CapUsers)
		if !isSiteAdmin && !actorManagesGarden(actor.Grants, out.GardenID, now) {
			return ErrForbidden
		}
		var username string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT username FROM site_users
			WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL`),
			s.id(siteID), s.id(userID)).Scan(&username)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		out.UserID = userID
		out.Username = username
		out.ContentID = contentID

		// Load all non-trashed languages in this translation group for shared-field evaluation.
		type groupMember struct {
			locale  string
			ownerID uuid.UUID
		}
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT locale,owner_id FROM content_items
			WHERE site_id=? AND translation_group_id=? AND trashed=FALSE ORDER BY locale`),
			s.id(siteID), s.id(groupID))
		if err != nil {
			return err
		}
		var members []groupMember
		for rows.Next() {
			var m groupMember
			if err := rows.Scan(&m.locale, &m.ownerID); err != nil {
				rows.Close()
				return err
			}
			members = append(members, m)
			if !slices.Contains(out.GroupLocales, m.locale) {
				out.GroupLocales = append(out.GroupLocales, m.locale)
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if out.GroupLocales == nil {
			out.GroupLocales = []string{}
		}

		// Load ALL stored grants to preserve exact stored ordinals, and filter active ones.
		allGrants, _, err := s.loadUserGrants(ctx, tx, siteID, userID, false, now)
		if err != nil {
			return err
		}
		type activeEntry struct {
			ordinal int
			grant   Grant
			visible bool
			acc     Access
		}
		var active []activeEntry
		var activeGrants []Grant
		for ord, g := range allGrants {
			if g.EndsAt != nil && !now.Before(*g.EndsAt) {
				continue
			}
			visible := isSiteAdmin || (!g.AllGardens && actorCoversGrant(actor.Grants, g, now))
			active = append(active, activeEntry{
				ordinal: ord,
				grant:   g,
				visible: visible,
				acc:     AccessFromGrants([]Grant{g}).WithUser(userID),
			})
			activeGrants = append(activeGrants, g)
		}
		fullAcc := AccessFromGrants(activeGrants).WithUser(userID)
		target := TargetFor(out.GardenID, out.Locale, out.TypeID, out.OwnerID)

		evalSingle := func(action string, capNeed Capability) ArticleAccessAction {
			res := ArticleAccessAction{Action: action}
			allowed := fullAcc.Item(capNeed, target)
			res.Allowed = allowed
			if allowed {
				hasHidden := false
				for _, e := range active {
					if e.acc.Item(capNeed, target) {
						if e.visible {
							res.GrantOrdinals = append(res.GrantOrdinals, e.ordinal)
						} else {
							hasHidden = true
						}
					}
				}
				if len(res.GrantOrdinals) == 0 && hasHidden {
					res.Reason = "allowed_by_other_grant"
				}
				return res
			}
			// Explain own-content mismatch clearly when the user holds Author/own_content.
			if (capNeed == CapReadDraft || capNeed == CapPreview || capNeed == CapContent) && out.OwnerID != userID {
				for _, e := range active {
					if !e.visible {
						continue
					}
					if effectiveCapabilities(e.grant.Held())&capOwnContent != 0 &&
						e.grant.coversGarden(out.GardenID) && e.grant.coversLocale(out.Locale) && e.grant.coversType(out.TypeID) {
						res.Reason = "not_owner"
						return res
					}
				}
			}
			res.Reason = "no_grant"
			return res
		}

		readDraft := evalSingle("read_draft", CapReadDraft)
		preview := evalSingle("preview", CapPreview)
		edit := evalSingle("edit", CapContent)

		// Shared fields require CapContent on every active language in the translation group.
		editShared := ArticleAccessAction{Action: "edit_shared_fields"}
		if len(members) == 0 {
			editShared.Allowed = false
			editShared.Reason = "trashed"
		} else {
			allCovered := true
			hasHidden := false
			for _, m := range members {
				mt := TargetFor(out.GardenID, m.locale, out.TypeID, m.ownerID)
				if !fullAcc.Item(CapContent, mt) {
					allCovered = false
					break
				}
			}
			editShared.Allowed = allCovered
			if allCovered {
				for _, e := range active {
					for _, m := range members {
						mt := TargetFor(out.GardenID, m.locale, out.TypeID, m.ownerID)
						if e.acc.Item(CapContent, mt) {
							if e.visible {
								if !slices.Contains(editShared.GrantOrdinals, e.ordinal) {
									editShared.GrantOrdinals = append(editShared.GrantOrdinals, e.ordinal)
								}
							} else {
								hasHidden = true
							}
							break
						}
					}
				}
				if len(editShared.GrantOrdinals) == 0 && hasHidden {
					editShared.Reason = "allowed_by_other_grant"
				}
			} else if edit.Allowed {
				editShared.Reason = "missing_languages"
			} else {
				editShared.Reason = edit.Reason
			}
		}

		editSEO := evalSingle("edit_seo", CapSEO)

		// Review requires CapReview AND the user must not be the article owner.
		reviewAct := evalSingle("review", CapReview)
		if reviewAct.Allowed && out.OwnerID == userID {
			reviewAct.Allowed = false
			reviewAct.GrantOrdinals = nil
			reviewAct.Reason = "article_owner"
		}

		publishAct := evalSingle("publish", CapPublish)

		// Trash requires CapPublish when published, CapTrash when unpublished.
		var trashAct ArticleAccessAction
		if out.Published {
			trashAct = evalSingle("trash", CapPublish)
			if !trashAct.Allowed && fullAcc.Item(CapTrash, target) {
				trashAct.Reason = "published_requires_publish"
			}
		} else {
			trashAct = evalSingle("trash", CapTrash)
		}

		restoreTrash := evalSingle("restore_trash", CapTrash)

		out.Actions = []ArticleAccessAction{
			readDraft, preview, edit, editShared, editSEO, reviewAct, publishAct, trashAct, restoreTrash,
		}
		return nil
	})
	if err != nil {
		return ArticleAccessCheck{}, err
	}
	return out, nil
}
