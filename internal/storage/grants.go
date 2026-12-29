package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// MaxUserGrants bounds the number of grants one site account may hold.
	MaxUserGrants = 20
	// MaxGrantLimitValues bounds the number of values in any single grant limit
	// (gardens, locales, or content types).
	MaxGrantLimitValues = 50
)

// Grant is one access rule held by a site account.
// Explicit All* booleans ensure an empty limit slice never silently grants everything.
type Grant struct {
	Role         string           `json:"role"`
	Capabilities RoleCapabilities `json:"-"`
	AllGardens   bool             `json:"all_gardens"`
	Gardens      []uuid.UUID      `json:"gardens,omitempty"`
	AllLocales   bool             `json:"all_locales"`
	Locales      []string         `json:"locales,omitempty"`
	AllTypes     bool             `json:"all_types"`
	Types        []uuid.UUID      `json:"types,omitempty"`
	EndsAt       *time.Time       `json:"ends_at,omitempty"`

	// effectiveGardens expands Gardens with their direct child gardens when loaded
	// from storage. For in-memory Grants constructed without child expansion, it
	// falls back to Gardens.
	effectiveGardens []uuid.UUID
}

// Held returns the capability bitmask granted by g's role.
func (g Grant) Held() RoleCapabilities {
	if IsCustomRole(g.Role) {
		return g.Capabilities
	}
	return builtInRoles[g.Role]
}

// EffectiveGardens returns the exact gardens covered by g (named gardens plus
// any direct child gardens expanded at load time).
func (g Grant) EffectiveGardens() []uuid.UUID {
	if g.effectiveGardens != nil {
		return g.effectiveGardens
	}
	return g.Gardens
}

// nonEmpty reports whether g can actually match at least one item in every dimension.
func (g Grant) nonEmpty() bool {
	if !g.AllGardens && len(g.EffectiveGardens()) == 0 {
		return false
	}
	if !g.AllLocales && len(g.Locales) == 0 {
		return false
	}
	if !g.AllTypes && len(g.Types) == 0 {
		return false
	}
	return true
}

func (g Grant) coversGarden(gardenID uuid.UUID) bool {
	if g.AllGardens {
		return true
	}
	return gardenID != uuid.Nil && slices.Contains(g.EffectiveGardens(), gardenID)
}

func (g Grant) coversLocale(locale string) bool {
	if g.AllLocales {
		return true
	}
	return locale != "" && slices.Contains(g.Locales, locale)
}

func (g Grant) coversType(typeID uuid.UUID) bool {
	if g.AllTypes {
		return true
	}
	return typeID != uuid.Nil && slices.Contains(g.Types, typeID)
}

func (g Grant) isUnrestrictedAdmin() bool {
	return g.Role == "admin" && g.AllGardens && g.AllLocales && g.AllTypes && g.EndsAt == nil
}

func (g Grant) equal(other Grant) bool {
	if g.Role != other.Role || g.Capabilities != other.Capabilities ||
		g.AllGardens != other.AllGardens || g.AllLocales != other.AllLocales || g.AllTypes != other.AllTypes {
		return false
	}
	if (g.EndsAt == nil) != (other.EndsAt == nil) {
		return false
	}
	if g.EndsAt != nil && !g.EndsAt.Equal(*other.EndsAt) {
		return false
	}
	return slices.Equal(g.Gardens, other.Gardens) &&
		slices.Equal(g.EffectiveGardens(), other.EffectiveGardens()) &&
		slices.Equal(g.Locales, other.Locales) &&
		slices.Equal(g.Types, other.Types)
}

// LegacyGrant builds a single Grant matching the pre-Step-5 single-(role,locale) model.
func LegacyGrant(role, locale string, caps RoleCapabilities) Grant {
	g := Grant{
		Role:         role,
		Capabilities: caps,
		AllGardens:   true,
		AllLocales:   locale == "",
		AllTypes:     true,
	}
	if locale != "" {
		g.Locales = []string{locale}
	}
	return g
}

// summarizeGrants derives legacy Role, Locale, and Capabilities summary fields
// for backwards-compatible single-grant views from a full grant slice.
func summarizeGrants(grants []Grant) (role, locale string, caps RoleCapabilities) {
	if len(grants) == 0 {
		return "", "", 0
	}
	// Prefer an unrestricted admin grant if present; otherwise ordinal 0.
	primary := grants[0]
	for _, g := range grants {
		if g.isUnrestrictedAdmin() {
			primary = g
			break
		}
	}
	role = primary.Role
	caps = primary.Capabilities
	if !primary.AllLocales && len(primary.Locales) == 1 {
		locale = primary.Locales[0]
	}
	return role, locale, caps
}

// normalizeUserGrants validates and canonicalizes a user's complete grant list.
func normalizeUserGrants(grants []Grant) ([]Grant, error) {
	return normalizeUserGrantsWithPolicy(grants, true)
}

func normalizeUserGrantsWithPolicy(grants []Grant, strictAdmin bool) ([]Grant, error) {
	if len(grants) > MaxUserGrants {
		return nil, fmt.Errorf("%w: an account may hold at most %d grants", ErrInvalid, MaxUserGrants)
	}
	out := make([]Grant, 0, len(grants))
	for _, g := range grants {
		if _, _, err := persistedRole(g.Role); err != nil {
			return nil, err
		}
		if strictAdmin && g.Role == "admin" {
			if !g.AllGardens || !g.AllLocales || !g.AllTypes || g.EndsAt != nil {
				return nil, fmt.Errorf("%w: administrator grants must cover all gardens, languages and types with no end date", ErrInvalid)
			}
		}
		if g.Role == "translator" && g.AllLocales {
			return nil, fmt.Errorf("%w: translator grants require at least one language", ErrInvalid)
		}
		if g.Role == "garden_admin" && g.AllGardens {
			return nil, fmt.Errorf("%w: garden administrator grants must be limited to specific gardens", ErrInvalid)
		}
		clean := Grant{
			Role:         g.Role,
			Capabilities: g.Capabilities,
			AllGardens:   g.AllGardens,
			AllLocales:   g.AllLocales,
			AllTypes:     g.AllTypes,
		}
		if g.EndsAt != nil {
			t := g.EndsAt.UTC().Truncate(time.Microsecond)
			clean.EndsAt = &t
		}
		if !clean.AllGardens {
			if len(g.Gardens) == 0 || len(g.Gardens) > MaxGrantLimitValues {
				return nil, fmt.Errorf("%w: select between 1 and %d gardens", ErrInvalid, MaxGrantLimitValues)
			}
			gardens := dedupSortedUUIDs(g.Gardens)
			if len(gardens) != len(g.Gardens) || slices.Contains(gardens, uuid.Nil) {
				return nil, ErrInvalid
			}
			clean.Gardens = gardens
		}
		if !clean.AllLocales {
			if len(g.Locales) == 0 || len(g.Locales) > MaxGrantLimitValues {
				return nil, fmt.Errorf("%w: select between 1 and %d languages", ErrInvalid, MaxGrantLimitValues)
			}
			seen := make(map[string]bool, len(g.Locales))
			locales := make([]string, 0, len(g.Locales))
			for _, raw := range g.Locales {
				loc, err := CanonicalLocale(raw)
				if err != nil || loc == "" || loc == "und" || seen[loc] {
					return nil, ErrInvalid
				}
				seen[loc] = true
				locales = append(locales, loc)
			}
			slices.Sort(locales)
			clean.Locales = locales
		}
		if !clean.AllTypes {
			if len(g.Types) == 0 || len(g.Types) > MaxGrantLimitValues {
				return nil, fmt.Errorf("%w: select between 1 and %d content types", ErrInvalid, MaxGrantLimitValues)
			}
			types := dedupSortedUUIDs(g.Types)
			if len(types) != len(g.Types) || slices.Contains(types, uuid.Nil) {
				return nil, ErrInvalid
			}
			clean.Types = types
		}
		out = append(out, clean)
	}
	return out, nil
}

func dedupSortedUUIDs(ids []uuid.UUID) []uuid.UUID {
	cp := slices.Clone(ids)
	slices.SortFunc(cp, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return slices.Compact(cp)
}

func encodeGrantsSnapshot(grants []Grant) (string, error) {
	if len(grants) == 0 {
		return "[]", nil
	}
	raw, err := json.Marshal(grants)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func decodeGrantsSnapshot(raw sql.NullString) []Grant {
	if !raw.Valid || raw.String == "" {
		return nil
	}
	var out []Grant
	if err := json.Unmarshal([]byte(raw.String), &out); err != nil {
		return nil
	}
	return out
}

// loadUserGrants reads all grants for a user (filtering out expired grants when activeOnly is true)
// and expands parent gardens to include their direct children.
func (s *Store) loadUserGrants(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, siteID, userID uuid.UUID, activeOnly bool, now time.Time) ([]Grant, *time.Time, error) {
	rows, err := q.QueryContext(ctx, s.bind(`SELECT g.ordinal,g.role,g.custom_role,COALESCE(cr.capabilities,0),
		g.all_gardens,g.all_locales,g.all_types,g.ends_at
		FROM site_user_grants g
		LEFT JOIN site_roles cr ON cr.site_id=g.site_id AND cr.role_id=g.custom_role
		WHERE g.site_id=? AND g.user_id=?
		ORDER BY g.ordinal`), s.id(siteID), s.id(userID))
	if err != nil {
		return nil, nil, err
	}
	type rawGrant struct {
		ordinal int
		grant   Grant
	}
	var list []rawGrant
	byOrdinal := map[int]int{}
	var nextExpiry *time.Time
	hasGardenLimits := false
	hasLocaleLimits := false
	hasTypeLimits := false
	for rows.Next() {
		var ord int
		var builtIn, custom sql.NullString
		var caps RoleCapabilities
		var allG, allL, allT bool
		var endsAt sql.NullTime
		if err := rows.Scan(&ord, &builtIn, &custom, &caps, &allG, &allL, &allT, &endsAt); err != nil {
			rows.Close()
			return nil, nil, err
		}
		var endPtr *time.Time
		if endsAt.Valid {
			t := endsAt.Time.UTC()
			if activeOnly && !now.Before(t) {
				continue
			}
			endPtr = &t
			if nextExpiry == nil || t.Before(*nextExpiry) {
				cp := t
				nextExpiry = &cp
			}
		}
		role := builtIn.String
		if custom.Valid {
			role = custom.String
		}
		byOrdinal[ord] = len(list)
		list = append(list, rawGrant{
			ordinal: ord,
			grant: Grant{
				Role:         role,
				Capabilities: caps,
				AllGardens:   allG,
				AllLocales:   allL,
				AllTypes:     allT,
				EndsAt:       endPtr,
			},
		})
		if !allG {
			hasGardenLimits = true
		}
		if !allL {
			hasLocaleLimits = true
		}
		if !allT {
			hasTypeLimits = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, nil, err
	}
	if len(list) == 0 {
		return []Grant{}, nextExpiry, nil
	}

	if hasGardenLimits {
		gRows, err := q.QueryContext(ctx, s.bind(`SELECT gg.ordinal,gg.garden_id,cg.garden_id
			FROM site_user_grant_gardens gg
			LEFT JOIN gardens cg ON cg.site_id=gg.site_id AND cg.parent_garden_id=gg.garden_id
			WHERE gg.site_id=? AND gg.user_id=?
			ORDER BY gg.ordinal,gg.garden_id`), s.id(siteID), s.id(userID))
		if err != nil {
			return nil, nil, err
		}
		for gRows.Next() {
			var ord int
			var gid uuid.UUID
			var childID uuid.NullUUID
			if err := gRows.Scan(&ord, &gid, &childID); err != nil {
				gRows.Close()
				return nil, nil, err
			}
			idx, ok := byOrdinal[ord]
			if !ok {
				continue
			}
			gr := &list[idx].grant
			if !slices.Contains(gr.Gardens, gid) {
				gr.Gardens = append(gr.Gardens, gid)
			}
			if !slices.Contains(gr.effectiveGardens, gid) {
				gr.effectiveGardens = append(gr.effectiveGardens, gid)
			}
			if childID.Valid && !slices.Contains(gr.effectiveGardens, childID.UUID) {
				gr.effectiveGardens = append(gr.effectiveGardens, childID.UUID)
			}
		}
		if err := gRows.Err(); err != nil {
			gRows.Close()
			return nil, nil, err
		}
		if err := gRows.Close(); err != nil {
			return nil, nil, err
		}
	}

	if hasLocaleLimits {
		lRows, err := q.QueryContext(ctx, s.bind(`SELECT ordinal,locale FROM site_user_grant_locales
			WHERE site_id=? AND user_id=? ORDER BY ordinal,locale`), s.id(siteID), s.id(userID))
		if err != nil {
			return nil, nil, err
		}
		for lRows.Next() {
			var ord int
			var loc string
			if err := lRows.Scan(&ord, &loc); err != nil {
				lRows.Close()
				return nil, nil, err
			}
			if idx, ok := byOrdinal[ord]; ok {
				list[idx].grant.Locales = append(list[idx].grant.Locales, loc)
			}
		}
		if err := lRows.Err(); err != nil {
			lRows.Close()
			return nil, nil, err
		}
		if err := lRows.Close(); err != nil {
			return nil, nil, err
		}
	}

	if hasTypeLimits {
		tRows, err := q.QueryContext(ctx, s.bind(`SELECT ordinal,type_id FROM site_user_grant_types
			WHERE site_id=? AND user_id=? ORDER BY ordinal,type_id`), s.id(siteID), s.id(userID))
		if err != nil {
			return nil, nil, err
		}
		for tRows.Next() {
			var ord int
			var tid uuid.UUID
			if err := tRows.Scan(&ord, &tid); err != nil {
				tRows.Close()
				return nil, nil, err
			}
			if idx, ok := byOrdinal[ord]; ok {
				list[idx].grant.Types = append(list[idx].grant.Types, tid)
			}
		}
		if err := tRows.Err(); err != nil {
			tRows.Close()
			return nil, nil, err
		}
		if err := tRows.Close(); err != nil {
			return nil, nil, err
		}
	}

	out := make([]Grant, len(list))
	for i := range list {
		gr := list[i].grant
		if len(gr.Gardens) > 0 {
			gr.Gardens = dedupSortedUUIDs(gr.Gardens)
		}
		if len(gr.effectiveGardens) > 0 {
			gr.effectiveGardens = dedupSortedUUIDs(gr.effectiveGardens)
		} else if !gr.AllGardens {
			gr.effectiveGardens = []uuid.UUID{}
		}
		if len(gr.Locales) > 0 {
			slices.Sort(gr.Locales)
		}
		if len(gr.Types) > 0 {
			gr.Types = dedupSortedUUIDs(gr.Types)
		}
		out[i] = gr
	}
	return out, nextExpiry, nil
}

// buildUserGrant builds a UserGrant from loaded grants + nextExpiry, bound to userID.
func buildUserGrant(userID uuid.UUID, grants []Grant, nextExpiry *time.Time) UserGrant {
	role, locale, caps := summarizeGrants(grants)
	if grants == nil {
		grants = []Grant{}
	}
	return UserGrant{
		UserID:       userID,
		Role:         role,
		Locale:       locale,
		Capabilities: caps,
		Grants:       grants,
		NextExpiry:   nextExpiry,
	}
}

// replaceUserGrantsTx writes the complete grant list for userID inside an open transaction.
// Caller must already have normalized grants, validated target roles/gardens/types, and locked the user.
func (s *Store) replaceUserGrantsTx(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID, grants []Grant) error {
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_grants WHERE site_id=? AND user_id=?`),
		s.id(siteID), s.id(userID)); err != nil {
		return err
	}
	for ord, g := range grants {
		builtIn, custom, err := persistedRole(g.Role)
		if err != nil {
			return err
		}
		var endsAt any
		if g.EndsAt != nil {
			endsAt = g.EndsAt.UTC().Truncate(time.Microsecond)
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_grants
			(site_id,user_id,ordinal,role,custom_role,all_gardens,all_locales,all_types,ends_at)
			VALUES (?,?,?,?,?,?,?,?,?)`),
			s.id(siteID), s.id(userID), ord, builtIn, custom, g.AllGardens, g.AllLocales, g.AllTypes, endsAt); err != nil {
			return err
		}
		if !g.AllGardens {
			for _, gid := range g.Gardens {
				if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_grant_gardens
					(site_id,user_id,ordinal,garden_id) VALUES (?,?,?,?)`),
					s.id(siteID), s.id(userID), ord, s.id(gid)); err != nil {
					return err
				}
			}
		}
		if !g.AllLocales {
			for _, loc := range g.Locales {
				if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_grant_locales
					(site_id,user_id,ordinal,locale) VALUES (?,?,?,?)`),
					s.id(siteID), s.id(userID), ord, loc); err != nil {
					return err
				}
			}
		}
		if !g.AllTypes {
			for _, tid := range g.Types {
				if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_grant_types
					(site_id,user_id,ordinal,type_id) VALUES (?,?,?,?)`),
					s.id(siteID), s.id(userID), ord, s.id(tid)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// requireGrantTargetsTx verifies that every custom role, garden, and content type
// referenced by grants exists on siteID.
func (s *Store) requireGrantTargetsTx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, grants []Grant) error {
	for _, g := range grants {
		_, custom, err := persistedRole(g.Role)
		if err != nil {
			return err
		}
		if err := s.requireManagedGrantTargets(ctx, tx, siteID, custom); err != nil {
			return err
		}
		if !g.AllGardens {
			for _, gid := range g.Gardens {
				var exists bool
				if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM gardens WHERE site_id=? AND garden_id=?)`),
					s.id(siteID), s.id(gid)).Scan(&exists); err != nil {
					return err
				}
				if !exists {
					return ErrInvalid
				}
			}
		}
		if !g.AllTypes {
			for _, tid := range g.Types {
				var exists bool
				if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM content_types WHERE site_id=? AND type_id=?)`),
					s.id(siteID), s.id(tid)).Scan(&exists); err != nil {
					return err
				}
				if !exists {
					return ErrInvalid
				}
			}
		}
	}
	return nil
}

// loadUserGrantsMap batch-loads grants for multiple users in one query set (for user lists).
func (s *Store) loadUserGrantsMap(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, siteID uuid.UUID, userIDs []uuid.UUID) (map[uuid.UUID][]Grant, error) {
	result := make(map[uuid.UUID][]Grant, len(userIDs))
	for _, uid := range userIDs {
		grants, _, err := s.loadUserGrants(ctx, q, siteID, uid, false, s.now().UTC())
		if err != nil {
			return nil, err
		}
		result[uid] = grants
	}
	return result, nil
}

// === Third Form of the Access Rule: SQL User-Finder ===

// capabilitySatisfierMask returns the bitmask of stored capability bits that
// directly grant or imply singleBit.
func capabilitySatisfierMask(singleBit RoleCapabilities) RoleCapabilities {
	switch singleBit {
	case capView:
		return draftReaders
	case capOwnContent:
		return capOwnContent | capContent
	case capReview:
		return capReview | capPublish
	case capTrash:
		return capTrash | capPublish
	default:
		return singleBit
	}
}

// customRoleSatisfiesSQL returns a SQL predicate over site_roles alias crAlias
// that matches iff effectiveCapabilities(cr.capabilities) contains every bit in required.
func customRoleSatisfiesSQL(crAlias string, required RoleCapabilities) (string, []any) {
	if required == 0 {
		return "1=1", nil
	}
	var parts []string
	var args []any
	for _, c := range roleCapabilities {
		if required&c.bit == 0 {
			continue
		}
		mask := capabilitySatisfierMask(c.bit)
		parts = append(parts, "(COALESCE("+crAlias+".capabilities,0) & ?)<>0")
		args = append(args, int64(mask))
	}
	if len(parts) == 0 {
		return "1=0", nil
	}
	if len(parts) == 1 {
		return parts[0], args
	}
	return "(" + strings.Join(parts, " AND ") + ")", args
}

// grantRoleHoldsSQL returns a SQL predicate over site_users alias uAlias,
// site_user_grants alias gAlias, and site_roles alias crAlias that is true when
// the grant's role holds every capability in required (or reads drafts when
// anyDraftRead), including implied capabilities and own_content ownership when
// ownerExpr is supplied.
func grantRoleHoldsSQL(uAlias, gAlias, crAlias, ownerExpr string, ownerArg any, required RoleCapabilities, anyDraftRead bool) (string, []any) {
	var branches []string
	var args []any
	if anyDraftRead {
		var roles []string
		for _, role := range builtInRoleOrder {
			if effectiveCapabilities(builtInRoles[role])&capView != 0 {
				roles = append(roles, "'"+role+"'")
			}
		}
		branches = append(branches, gAlias+".role IN ("+strings.Join(roles, ",")+")")
		branches = append(branches, "(COALESCE("+crAlias+".capabilities,0) & ?)<>0")
		args = append(args, int64(draftReaders))
	} else {
		var roles []string
		for _, role := range builtInRoleOrder {
			if effectiveCapabilities(builtInRoles[role])&required == required {
				roles = append(roles, "'"+role+"'")
			}
		}
		if len(roles) > 0 {
			branches = append(branches, gAlias+".role IN ("+strings.Join(roles, ",")+")")
		}
		customPred, customArgs := customRoleSatisfiesSQL(crAlias, required)
		branches = append(branches, customPred)
		args = append(args, customArgs...)
	}
	if ownerExpr != "" && (anyDraftRead || required == capContent) {
		ownBranch := "((" + gAlias + ".role='author' OR (COALESCE(" + crAlias + ".capabilities,0) & ?)<>0) AND " + uAlias + ".user_id=" + ownerExpr + ")"
		branches = append(branches, ownBranch)
		args = append(args, int64(capOwnContent))
		if ownerArg != nil {
			args = append(args, ownerArg)
		}
	}
	return "(" + strings.Join(branches, " OR ") + ")", args
}

// userHasArticleGrantSQL returns an EXISTS(...) SQL predicate over site_users alias uAlias
// that is true iff the user holds at least one active grant covering the article identified by
// (gardenExpr, localeExpr, typeExpr, ownerExpr) with required capabilities (or draft-reading when anyDraftRead).
// This is the SQL User-Finder form of the access rule, kept in exact parity with Access.Item
// and Reach.where across PostgreSQL, MySQL, and MariaDB.
func userHasArticleGrantSQL(uAlias, gardenExpr, localeExpr, typeExpr, ownerExpr string, required RoleCapabilities, anyDraftRead bool, now time.Time) (string, []any) {
	rolePred, roleArgs := grantRoleHoldsSQL(uAlias, "sug", "sugr", ownerExpr, nil, required, anyDraftRead)
	args := []any{now.UTC()}
	args = append(args, roleArgs...)
	sqlText := `EXISTS (
		SELECT 1 FROM site_user_grants sug
		LEFT JOIN site_roles sugr ON sugr.site_id=sug.site_id AND sugr.role_id=sug.custom_role
		WHERE sug.site_id=` + uAlias + `.site_id AND sug.user_id=` + uAlias + `.user_id
			AND (sug.ends_at IS NULL OR sug.ends_at>?)
			AND ` + rolePred + `
			AND (sug.all_gardens OR EXISTS (
				SELECT 1 FROM site_user_grant_gardens gg
				LEFT JOIN gardens cg ON cg.site_id=gg.site_id AND cg.parent_garden_id=gg.garden_id
				WHERE gg.site_id=sug.site_id AND gg.user_id=sug.user_id AND gg.ordinal=sug.ordinal
					AND (gg.garden_id=` + gardenExpr + ` OR cg.garden_id=` + gardenExpr + `)
			))
			AND (sug.all_locales OR EXISTS (
				SELECT 1 FROM site_user_grant_locales gl
				WHERE gl.site_id=sug.site_id AND gl.user_id=sug.user_id AND gl.ordinal=sug.ordinal
					AND gl.locale=` + localeExpr + `
			))
			AND (sug.all_types OR EXISTS (
				SELECT 1 FROM site_user_grant_types gt
				WHERE gt.site_id=sug.site_id AND gt.user_id=sug.user_id AND gt.ordinal=sug.ordinal
					AND gt.type_id=` + typeExpr + `
			))
	)`
	return sqlText, args
}

// userHasArticleGrantLitSQL is the literal-target variant of userHasArticleGrantSQL.
// It binds gardenID, locale, typeID, and optional ownerID safely so callers never duplicate parameters.
func (s *Store) userHasArticleGrantLitSQL(uAlias string, gardenID uuid.UUID, locale string, typeID, ownerID uuid.UUID, required RoleCapabilities, anyDraftRead bool, now time.Time) (string, []any) {
	ownerExpr := ""
	var ownerArg any
	if ownerID != uuid.Nil {
		ownerExpr = "?"
		ownerArg = s.id(ownerID)
	}
	rolePred, roleArgs := grantRoleHoldsSQL(uAlias, "sug", "sugr", ownerExpr, ownerArg, required, anyDraftRead)
	args := []any{now.UTC()}
	args = append(args, roleArgs...)
	args = append(args, s.id(gardenID), s.id(gardenID), locale, s.id(typeID))
	sqlText := `EXISTS (
		SELECT 1 FROM site_user_grants sug
		LEFT JOIN site_roles sugr ON sugr.site_id=sug.site_id AND sugr.role_id=sug.custom_role
		WHERE sug.site_id=` + uAlias + `.site_id AND sug.user_id=` + uAlias + `.user_id
			AND (sug.ends_at IS NULL OR sug.ends_at>?)
			AND ` + rolePred + `
			AND (sug.all_gardens OR EXISTS (
				SELECT 1 FROM site_user_grant_gardens gg
				LEFT JOIN gardens cg ON cg.site_id=gg.site_id AND cg.parent_garden_id=gg.garden_id
				WHERE gg.site_id=sug.site_id AND gg.user_id=sug.user_id AND gg.ordinal=sug.ordinal
					AND (gg.garden_id=? OR cg.garden_id=?)
			))
			AND (sug.all_locales OR EXISTS (
				SELECT 1 FROM site_user_grant_locales gl
				WHERE gl.site_id=sug.site_id AND gl.user_id=sug.user_id AND gl.ordinal=sug.ordinal
					AND gl.locale=?
			))
			AND (sug.all_types OR EXISTS (
				SELECT 1 FROM site_user_grant_types gt
				WHERE gt.site_id=sug.site_id AND gt.user_id=sug.user_id AND gt.ordinal=sug.ordinal
					AND gt.type_id=?
			))
	)`
	return sqlText, args
}

// userHasSiteGrantSQL returns an EXISTS(...) SQL predicate over site_users alias uAlias
// that is true iff the user holds at least one active unrestricted site-wide grant
// with the required capabilities.
func userHasSiteGrantSQL(uAlias string, required RoleCapabilities, now time.Time) (string, []any) {
	rolePred, roleArgs := grantRoleHoldsSQL(uAlias, "sug", "sugr", "", nil, required, false)
	args := []any{now.UTC()}
	args = append(args, roleArgs...)
	sqlText := `EXISTS (
		SELECT 1 FROM site_user_grants sug
		LEFT JOIN site_roles sugr ON sugr.site_id=sug.site_id AND sugr.role_id=sug.custom_role
		WHERE sug.site_id=` + uAlias + `.site_id AND sug.user_id=` + uAlias + `.user_id
			AND (sug.ends_at IS NULL OR sug.ends_at>?)
			AND sug.all_gardens AND sug.all_locales AND sug.all_types
			AND ` + rolePred + `
	)`
	return sqlText, args
}

// userIsSiteAdminSQL is an EXISTS(...) SQL predicate matching an active unrestricted administrator.
const userIsSiteAdminSQL = `EXISTS (
	SELECT 1 FROM site_user_grants sug
	WHERE sug.site_id=u.site_id AND sug.user_id=u.user_id
		AND sug.role='admin' AND sug.all_gardens AND sug.all_locales AND sug.all_types AND sug.ends_at IS NULL
)`

// minExpiry returns the earlier of sessionExpiry and grantExpiry (if grantExpiry != nil).
func minExpiry(sessionExpiry time.Time, grantExpiry *time.Time) time.Time {
	if grantExpiry != nil && grantExpiry.Before(sessionExpiry) {
		return *grantExpiry
	}
	return sessionExpiry
}

// userHoldsUnrestrictedAdmin reports whether any grant in grants is an unrestricted admin grant.
func userHoldsUnrestrictedAdmin(grants []Grant) bool {
	for _, g := range grants {
		if g.isUnrestrictedAdmin() {
			return true
		}
	}
	return false
}

// ActiveCredentialCounts reports how many live credentials an account currently holds.
type ActiveCredentialCounts struct {
	ActiveSessions         int
	ActivePersonalKeys     int
	ActiveAgentConnections int
}

func (s *Store) countActiveCredentialsTx(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID, credVersion int64, now time.Time) (ActiveCredentialCounts, error) {
	var c ActiveCredentialCounts
	site, user := s.id(siteID), s.id(userID)
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM user_sessions
		WHERE site_id=? AND user_id=? AND credential_version=? AND expires_at>?`),
		site, user, credVersion, now).Scan(&c.ActiveSessions); err != nil {
		return c, err
	}
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM site_api_keys
		WHERE site_id=? AND owner_id=? AND credential_version=? AND secret_digest IS NOT NULL AND revoked_at IS NULL AND expires_at>?`),
		site, user, credVersion, now).Scan(&c.ActivePersonalKeys); err != nil {
		return c, err
	}
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM agent_connections
		WHERE site_id=? AND actor_id=? AND credential_version=? AND revoked_at IS NULL AND expires_at>?`),
		site, user, credVersion, now).Scan(&c.ActiveAgentConnections); err != nil {
		return c, err
	}
	return c, nil
}

// grantDominates reports whether active grant wider covers every capability,
// garden, language, content type, and end-date bound of grant narrower.
// Both grants must already have custom-role Capabilities and EffectiveGardens populated.
func grantDominates(wider, narrower Grant, now time.Time) bool {
	if !wider.nonEmpty() {
		return false
	}
	if wider.EndsAt != nil && !now.Before(*wider.EndsAt) {
		return false
	}
	if narrower.isUnrestrictedAdmin() && !wider.isUnrestrictedAdmin() {
		return false
	}
	widerEff := effectiveCapabilities(wider.Held())
	narrowerEff := effectiveCapabilities(narrower.Held())
	if narrowerEff&^widerEff != 0 {
		return false
	}
	if !wider.AllGardens {
		if narrower.AllGardens {
			return false
		}
		widerGardens := wider.EffectiveGardens()
		for _, gid := range narrower.EffectiveGardens() {
			if !slices.Contains(widerGardens, gid) {
				return false
			}
		}
	}
	if !wider.AllLocales {
		if narrower.AllLocales {
			return false
		}
		for _, loc := range narrower.Locales {
			if !slices.Contains(wider.Locales, loc) {
				return false
			}
		}
	}
	if !wider.AllTypes {
		if narrower.AllTypes {
			return false
		}
		for _, tid := range narrower.Types {
			if !slices.Contains(wider.Types, tid) {
				return false
			}
		}
	}
	if wider.EndsAt != nil {
		if narrower.EndsAt == nil || wider.EndsAt.Before(*narrower.EndsAt) {
			return false
		}
	}
	return true
}

// grantsDominate reports whether every currently active grant in before is
// dominated by at least one active grant in after (strictly preserving or
// widening permissions with no active access removed).
func grantsDominate(after, before []Grant, now time.Time) bool {
	for _, b := range before {
		if !b.nonEmpty() {
			continue
		}
		if b.EndsAt != nil && !now.Before(*b.EndsAt) {
			continue
		}
		covered := false
		for _, a := range after {
			if grantDominates(a, b, now) {
				covered = true
				break
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

// carryForwardCredentialsTx advances active sessions, personal keys, AI agent
// connections, and pending recovery links to nextVersion when a grant update
// strictly preserves or widens permissions.
func (s *Store) carryForwardCredentialsTx(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID, oldVersion, nextVersion int64) error {
	site, user := s.id(siteID), s.id(userID)
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE user_sessions SET credential_version=?
		WHERE site_id=? AND user_id=? AND credential_version=?`), nextVersion, site, user, oldVersion); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE site_api_keys SET credential_version=?
		WHERE site_id=? AND owner_id=? AND credential_version=? AND secret_digest IS NOT NULL AND revoked_at IS NULL`), nextVersion, site, user, oldVersion); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE agent_connections SET credential_version=?
		WHERE site_id=? AND actor_id=? AND credential_version=? AND revoked_at IS NULL`), nextVersion, site, user, oldVersion); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE site_user_recovery SET credential_version=?
		WHERE site_id=? AND user_id=? AND credential_version=?`), nextVersion, site, user, oldVersion); err != nil {
		return err
	}
	return nil
}

// SetManagedSiteUserGrants replaces an account's complete multi-grant list,
// revoking credentials immediately on any narrowing/removal and preserving
// active credentials on strictly additive/widening updates, and records grant history.
func (s *Store) SetManagedSiteUserGrants(ctx context.Context, siteID, actorID, userID uuid.UUID, expected int64, grants []Grant) (ManagedSiteUser, error) {
	return s.setManagedSiteUserGrants(ctx, siteID, actorID, userID, expected, grants, false, func(apply func(*sql.Tx, UserGrant) error) error {
		return s.runWrite(ctx, func(tx *sql.Tx) error {
			actor, err := s.lockManagedActor(ctx, tx, siteID, actorID)
			if err != nil {
				return err
			}
			return apply(tx, actor)
		})
	})
}

// SetDeskSiteUserGrants replaces an account's complete multi-grant list under a live desk session.
func (s *Store) SetDeskSiteUserGrants(ctx context.Context, a EditorialAuthority, userID uuid.UUID, expected int64, grants []Grant) (ManagedSiteUser, error) {
	return s.SetDeskSiteUserGrantsWithOptions(ctx, a, userID, expected, grants, false)
}

// SetDeskSiteUserGrantsWithOptions replaces an account's complete multi-grant list under
// a live desk session, optionally forcing credential revocation even on additive changes.
func (s *Store) SetDeskSiteUserGrantsWithOptions(ctx context.Context, a EditorialAuthority, userID uuid.UUID, expected int64, grants []Grant, forceRevoke bool) (ManagedSiteUser, error) {
	return s.setManagedSiteUserGrants(ctx, a.SiteID, a.ActorID, userID, expected, grants, forceRevoke, func(apply func(*sql.Tx, UserGrant) error) error {
		return s.runDeskUserWrite(ctx, a, apply)
	})
}

func (s *Store) setManagedSiteUserGrants(ctx context.Context, siteID, actorID, userID uuid.UUID, expected int64, grants []Grant, forceRevoke bool,
	run func(func(*sql.Tx, UserGrant) error) error) (ManagedSiteUser, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || userID == uuid.Nil || expected < 1 || expected == 9223372036854775807 {
		return ManagedSiteUser{}, ErrInvalid
	}
	clean, err := normalizeUserGrants(grants)
	if err != nil {
		return ManagedSiteUser{}, err
	}
	var result ManagedSiteUser
	err = run(func(tx *sql.Tx, actor UserGrant) error {
		site, user := s.id(siteID), s.id(userID)
		var username string
		var version int64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT username,credential_version FROM site_users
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
		now := s.now().UTC()
		currentGrants, _, err := s.loadUserGrants(ctx, tx, siteID, userID, false, now)
		if err != nil {
			return err
		}
		if storedGrantsEqual(currentGrants, clean) {
			role, locale, _ := summarizeGrants(currentGrants)
			revoked := false
			result = ManagedSiteUser{UserID: userID, Username: username, Role: role, Locale: locale, Version: version, Grants: currentGrants, CredentialsRevoked: &revoked}
			return nil
		}
		if err := s.requireManagedAccount(ctx, tx, siteID, actor, userID); err != nil {
			return err
		}
		if err := s.requireGrantTargetsTx(ctx, tx, siteID, clean); err != nil {
			return err
		}
		if err := s.requireManagedGrants(ctx, tx, siteID, actor, clean); err != nil {
			return err
		}
		hydratedAfter, err := s.hydrateCandidateGrantsTx(ctx, tx, siteID, clean)
		if err != nil {
			return err
		}
		if userHoldsUnrestrictedAdmin(currentGrants) && !userHoldsUnrestrictedAdmin(clean) {
			if err := s.requireOtherAdministrator(ctx, tx, site, user); err != nil {
				return err
			}
		}
		if err := s.advanceAccess(ctx, tx, siteID, false); err != nil {
			return err
		}
		// Prove the issuer before updating credentials or deleting sessions in
		// case an administrator is changing their own grants.
		if err := s.proveIssuer(ctx, tx); err != nil {
			return err
		}
		if err := s.replaceUserGrantsTx(ctx, tx, siteID, userID, clean); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE site_users SET credential_version=credential_version+1
			WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		revokeNow := forceRevoke || !grantsDominate(hydratedAfter, currentGrants, now)
		if revokeNow {
			if err := s.clearAccountPasswordReset(ctx, tx, siteID, userID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id=?`), site, user); err != nil {
				return err
			}
			// Revoke active personal keys and AI connections immediately on any narrowing/removal.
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
		afterRole, afterLocale, _ := summarizeGrants(clean)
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
		afterJSON, err := encodeGrantsSnapshot(clean)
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
		revoked := revokeNow
		result = ManagedSiteUser{
			UserID:             userID,
			Username:           username,
			Role:               afterRole,
			Locale:             afterLocale,
			Version:            version + 1,
			Grants:             reloaded,
			CredentialsRevoked: &revoked,
		}
		if afterRole == "none" {
			result.Role = ""
		}
		return s.notifyRoleChangedTx(ctx, tx, siteID, actorID, userID, username, beforeRole, afterRole, result.Version)
	})
	if err != nil {
		return ManagedSiteUser{}, err
	}
	return result, nil
}

func storedGrantsEqual(a, b []Grant) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		ga, gb := a[i], b[i]
		if ga.Role != gb.Role || ga.AllGardens != gb.AllGardens || ga.AllLocales != gb.AllLocales || ga.AllTypes != gb.AllTypes {
			return false
		}
		if (ga.EndsAt == nil) != (gb.EndsAt == nil) {
			return false
		}
		if ga.EndsAt != nil && !ga.EndsAt.Equal(*gb.EndsAt) {
			return false
		}
		if !slices.Equal(ga.Gardens, gb.Gardens) || !slices.Equal(ga.Locales, gb.Locales) || !slices.Equal(ga.Types, gb.Types) {
			return false
		}
	}
	return true
}

// CreateSiteUserWithGrants creates an account with a complete multi-grant list.
func (s *Store) CreateSiteUserWithGrants(ctx context.Context, siteID uuid.UUID, username, verifier string, grants []Grant, bootstrap bool) (uuid.UUID, error) {
	if siteID == uuid.Nil || username == "" || verifier == "" {
		return uuid.Nil, ErrInvalid
	}
	clean, err := normalizeUserGrants(grants)
	if err != nil {
		return uuid.Nil, err
	}
	if bootstrap && !userHoldsUnrestrictedAdmin(clean) {
		return uuid.Nil, ErrInvalid
	}
	userID, err := s.newID()
	if err != nil {
		return uuid.Nil, err
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.createSiteUserWithGrantsTx(ctx, tx, siteID, userID, username, verifier, clean, bootstrap); err != nil || bootstrap {
			return err
		}
		role, _, _ := summarizeGrants(clean)
		return s.notifyUserCreatedTx(ctx, tx, siteID, uuid.Nil, userID, username, role)
	})
	if err != nil {
		return uuid.Nil, err
	}
	return userID, nil
}

func (s *Store) createSiteUserWithGrantsTx(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID, username, verifier string, grants []Grant, bootstrap bool) error {
	if err := s.advanceAccess(ctx, tx, siteID, bootstrap); err != nil {
		return err
	}
	for _, g := range grants {
		_, custom, err := persistedRole(g.Role)
		if err != nil {
			return err
		}
		if err := s.requireSiteRole(ctx, tx, siteID, custom); err != nil {
			return err
		}
		if !g.AllGardens {
			for _, gid := range g.Gardens {
				var exists bool
				if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM gardens WHERE site_id=? AND garden_id=?)`),
					s.id(siteID), s.id(gid)).Scan(&exists); err != nil {
					return err
				}
				if !exists {
					return ErrNotFound
				}
			}
		}
		if !g.AllTypes {
			for _, tid := range g.Types {
				var exists bool
				if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM content_types WHERE site_id=? AND type_id=?)`),
					s.id(siteID), s.id(tid)).Scan(&exists); err != nil {
					return err
				}
				if !exists {
					return ErrNotFound
				}
			}
		}
	}
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_users (site_id,user_id,username,password_verifier) VALUES (?,?,?,?)`),
		s.id(siteID), s.id(userID), username, verifier)
	if uniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return s.replaceUserGrantsTx(ctx, tx, siteID, userID, grants)
}

// ListSiteUsersForArticle uses the SQL User-Finder (Form 3) to list active user IDs
// that hold required capabilities on (gardenID, locale, typeID, ownerID). Primarily used to
// assert exact three-form parity across Go Access, SQL Reach, and SQL User-Finder.
func (s *Store) ListSiteUsersForArticle(ctx context.Context, siteID, gardenID uuid.UUID, locale string, typeID, ownerID uuid.UUID, required RoleCapabilities, anyDraftRead bool) ([]uuid.UUID, error) {
	pred, predArgs := s.userHasArticleGrantLitSQL("u", gardenID, locale, typeID, ownerID, required, anyDraftRead, s.now().UTC())
	args := make([]any, 0, len(predArgs)+1)
	args = append(args, s.id(siteID))
	args = append(args, predArgs...)
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT u.user_id FROM site_users u
		WHERE u.site_id=? AND u.username IS NOT NULL AND u.erased_at IS NULL AND `+pred+` ORDER BY u.user_id`), args...)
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
