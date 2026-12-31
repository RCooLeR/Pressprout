package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrForbidden means the actor's current site grant does not allow the operation.
var ErrForbidden = errors.New("site grant does not allow this operation")

// ManagedSiteUser is the operator-facing account identity and current grant.
type ManagedSiteUser struct {
	UserID                 uuid.UUID
	Username, Role, Locale string
	DisplayName            string
	Version                int64
	Grants                 []Grant
	// Filled by account reads, not by grant writes.
	Authenticator, LinkedSignIn bool
	// Active credential counts filled by single-account reads (GET /users/{id}).
	ActiveSessions         *int
	ActivePersonalKeys     *int
	ActiveAgentConnections *int
	// Filled by grant writes to indicate whether active credentials were revoked.
	CredentialsRevoked *bool
}

const managedUserColumns = `user_id,username,credential_version`

func scanManagedSiteUser(row interface{ Scan(...any) error }) (ManagedSiteUser, error) {
	var user ManagedSiteUser
	err := row.Scan(&user.UserID, &user.Username, &user.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return ManagedSiteUser{}, ErrNotFound
	}
	return user, err
}

func (s *Store) populateManagedUserGrants(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, siteID uuid.UUID, user *ManagedSiteUser) error {
	grants, _, err := s.loadUserGrants(ctx, q, siteID, user.UserID, false, s.now().UTC())
	if err != nil {
		return err
	}
	user.Grants = grants
	user.Role, user.Locale, _ = summarizeGrants(grants)
	return nil
}

func (s *Store) populateManagedUsersGrants(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, siteID uuid.UUID, users []ManagedSiteUser) error {
	for i := range users {
		if err := s.populateManagedUserGrants(ctx, q, siteID, &users[i]); err != nil {
			return err
		}
	}
	return nil
}

func validUserListKey(value string) bool {
	if len(value) > 64 {
		return false
	}
	for i := range len(value) {
		if value[i] < ' ' || value[i] > '~' {
			return false
		}
	}
	return true
}

func (s *Store) requireUserAdministrator(ctx context.Context, tx *sql.Tx, siteID, actorID uuid.UUID) error {
	_, err := s.userAdministrator(ctx, tx, siteID, actorID)
	return err
}

// userAdministrator returns the actor's grant when it holds the users
// capability site-wide.
func (s *Store) userAdministrator(ctx context.Context, tx *sql.Tx, siteID, actorID uuid.UUID) (UserGrant, error) {
	grant, err := s.lockSiteUserGrant(ctx, tx, siteID, actorID)
	if errors.Is(err, ErrNotFound) || (err == nil && !grant.Access().Site(CapUsers)) {
		return UserGrant{}, ErrForbidden
	}
	return grant, err
}

// manages reports whether an actor holding the users capability site-wide may
// hand out, change or take away a role: an unrestricted administrator manages
// every role; anyone else only roles within the capabilities of their own
// site-wide users-bearing grant(s), never the administrator role.
func manages(actor Access, role string, bits RoleCapabilities) bool {
	if actor.isUnrestrictedAdmin() {
		return true
	}
	return role != "admin" && effectiveCapabilities(bits)&^actor.siteManagedCapabilities() == 0
}

// requireManagedGrants refuses any proposed grant that is not dominated in
// capabilities, garden/locale/type scope, and end-date bound by a single active
// CapUsers grant of actor.
func (s *Store) requireManagedGrants(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, actor UserGrant, grants []Grant) error {
	if actor.Access().isUnrestrictedAdmin() {
		return nil
	}
	hydrated, err := s.hydrateCandidateGrantsTx(ctx, tx, siteID, grants)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	actorGrants := actor.Access().Grants()
	for _, g := range hydrated {
		if !actorCoversGrant(actorGrants, g, now) {
			return ErrForbidden
		}
	}
	return nil
}

// requireManagedRole refuses a built-in or custom role the actor may not manage.
func (s *Store) requireManagedRole(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, actor UserGrant, role string) error {
	if actor.Access().isUnrestrictedAdmin() {
		return nil
	}
	bits, ok := builtInRoles[role]
	if IsCustomRole(role) {
		err := tx.QueryRowContext(ctx, s.bind(`SELECT capabilities FROM site_roles WHERE site_id=? AND role_id=?`), s.id(siteID), role).Scan(&bits)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInvalid
		}
		if err != nil {
			return err
		}
	} else if !ok {
		return ErrInvalid
	}
	if !manages(actor.Access(), role, bits) {
		return ErrForbidden
	}
	return nil
}

// requireManagedAccount refuses an account holding any active grant the actor
// does not dominate in capabilities, scope, and end-date bound.
func (s *Store) requireManagedAccount(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, actor UserGrant, userID uuid.UUID) error {
	if actor.Access().isUnrestrictedAdmin() {
		return nil
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM site_users WHERE site_id=? AND user_id=?)`),
		s.id(siteID), s.id(userID)).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	now := s.now().UTC()
	grants, _, err := s.loadUserGrants(ctx, tx, siteID, userID, false, now)
	if err != nil {
		return err
	}
	actorGrants := actor.Access().Grants()
	for _, g := range grants {
		if !actorCoversGrant(actorGrants, g, now) {
			return ErrForbidden
		}
	}
	return nil
}

// ListManagedSiteUsers pages live site accounts in username order without exposing verifiers.
func (s *Store) ListManagedSiteUsers(ctx context.Context, siteID, actorID uuid.UUID, after, prefix string, limit int) ([]ManagedSiteUser, error) {
	return s.QueryManagedSiteUsers(ctx, siteID, actorID, ManagedUserQuery{After: after, Prefix: prefix}, limit)
}

// ManagedUserQuery narrows a managed account page: a username cursor, a
// username prefix, staff substring search and an effective role (built-in or custom).
type ManagedUserQuery struct {
	After, Prefix, Role, Search string
}

// The sign-in factors an operator sees beside each account. Neither exposes
// the factor itself: only whether an authenticator or a provider link exists.
const managedUserFactorColumns = `,EXISTS (SELECT 1 FROM site_user_totp t WHERE t.site_id=site_users.site_id AND t.user_id=site_users.user_id)` +
	`,EXISTS (SELECT 1 FROM federated_identities f WHERE f.site_id=site_users.site_id AND f.user_id=site_users.user_id)` +
	`,(SELECT p.preferences FROM site_user_preferences p WHERE p.site_id=site_users.site_id AND p.user_id=site_users.user_id AND p.preference_key='` + staffNameKey + `')`

func scanManagedSiteUserFactors(row interface{ Scan(...any) error }) (ManagedSiteUser, error) {
	var user ManagedSiteUser
	var raw []byte
	err := row.Scan(&user.UserID, &user.Username, &user.Version, &user.Authenticator, &user.LinkedSignIn, &raw)
	if err == nil && raw != nil {
		var stored staffName
		err = json.Unmarshal(raw, &stored)
		user.DisplayName = stored.Name
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ManagedSiteUser{}, ErrNotFound
	}
	return user, err
}

// QueryManagedSiteUsers pages live site accounts in username order, optionally
// in one effective role, with the presence of their extra sign-in factors.
func (s *Store) QueryManagedSiteUsers(ctx context.Context, siteID, actorID uuid.UUID, filter ManagedUserQuery, limit int) ([]ManagedSiteUser, error) {
	after, prefix := filter.After, filter.Prefix
	if siteID == uuid.Nil || actorID == uuid.Nil || !validUserListKey(after) || !validUserListKey(prefix) || !ValidStaffName(filter.Search) || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	if _, _, err := persistedRole(filter.Role); filter.Role != "" && err != nil {
		return nil, ErrInvalid
	}
	query := `SELECT ` + managedUserColumns + managedUserFactorColumns + ` FROM site_users WHERE site_id=? AND username>? AND erased_at IS NULL`
	args := []any{s.id(siteID), after}
	if filter.Role != "" {
		query += ` AND EXISTS (SELECT 1 FROM site_user_grants g WHERE g.site_id=site_users.site_id AND g.user_id=site_users.user_id AND COALESCE(g.custom_role,g.role)=?)`
		args = append(args, filter.Role)
	}
	if prefix != "" {
		// Usernames use a binary collation. Bound the indexed range by the
		// next ASCII prefix so SQL pattern characters remain literal.
		prefix = strings.ToLower(prefix)
		last := len(prefix) - 1
		upper := prefix[:last] + string(rune(prefix[last]+1))
		query += ` AND username>=? AND username<?`
		args = append(args, prefix, upper)
	}
	if filter.Search != "" {
		needle := foldStaffName(filter.Search)
		username, name := "LOCATE(?,username)>0", "LOCATE(?,JSON_UNQUOTE(JSON_EXTRACT(p.preferences,'$.search')))>0"
		if s.engine == PostgreSQL {
			username, name = "strpos(username,?)>0", "strpos(p.preferences->>'search',?)>0"
		}
		query += ` AND (` + username + ` OR EXISTS (SELECT 1 FROM site_user_preferences p
            WHERE p.site_id=site_users.site_id AND p.user_id=site_users.user_id AND p.preference_key=? AND ` + name + `))`
		args = append(args, needle, staffNameKey, needle)
	}
	query += ` ORDER BY username LIMIT ?`
	args = append(args, limit)
	var users []ManagedSiteUser
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireUserAdministrator(ctx, tx, siteID, actorID); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		users = make([]ManagedSiteUser, 0, limit)
		for rows.Next() {
			user, err := scanManagedSiteUserFactors(rows)
			if err != nil {
				rows.Close()
				return err
			}
			users = append(users, user)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		return s.populateManagedUsersGrants(ctx, tx, siteID, users)
	})
	if err != nil {
		return nil, err
	}
	return users, nil
}

// normalizeManagedGrant checks the role and language of a grant written
// through managed site access and canonicalizes its locale.
func normalizeManagedGrant(grant UserGrant) (UserGrant, any, any, error) {
	if (grant.Role == "admin" && grant.Locale != "") || (grant.Role == "translator" && grant.Locale == "") {
		return UserGrant{}, nil, nil, ErrInvalid
	}
	if grant.Locale != "" {
		locale, err := CanonicalLocale(grant.Locale)
		if err != nil || locale == "und" {
			return UserGrant{}, nil, nil, ErrInvalid
		}
		grant.Locale = locale
	}
	builtIn, custom, err := persistedRole(grant.Role)
	if err != nil {
		return UserGrant{}, nil, nil, err
	}
	return grant, builtIn, custom, nil
}

// lockManagedAccess takes the site's access-generation row and checks the
// actor's current operator grant. Managed writes lock before authorizing or
// counting administrators, matching CLI grant writes and erasure.
func (s *Store) lockManagedAccess(ctx context.Context, tx *sql.Tx, siteID, actorID uuid.UUID) error {
	_, err := s.lockManagedActor(ctx, tx, siteID, actorID)
	return err
}

// lockManagedActor is lockManagedAccess that returns the actor's grant.
func (s *Store) lockManagedActor(ctx context.Context, tx *sql.Tx, siteID, actorID uuid.UUID) (UserGrant, error) {
	if err := s.lockManagedAccessGeneration(ctx, tx, siteID); err != nil {
		return UserGrant{}, err
	}
	return s.userAdministrator(ctx, tx, siteID, actorID)
}

// lockManagedAccessGeneration serializes managed access changes before authority is locked.
func (s *Store) lockManagedAccessGeneration(ctx context.Context, tx *sql.Tx, siteID uuid.UUID) error {
	var generation int64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT generation FROM dependency_generations
		WHERE site_id=? AND scope='access' AND scope_key='' FOR UPDATE`), s.id(siteID)).Scan(&generation)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	return nil
}

// requireManagedGrantTargets checks that a custom role in a grant is defined
// on this site.
func (s *Store) requireManagedGrantTargets(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, custom any) error {
	if err := s.requireSiteRole(ctx, tx, siteID, custom); errors.Is(err, ErrNotFound) {
		return ErrInvalid
	} else if err != nil {
		return err
	}
	return nil
}

// A desk account write locks the issuing session and its current grant after
// serializing access changes. Recheck expiry after all side effects, on every retry.
func (s *Store) runDeskUserWrite(ctx context.Context, a EditorialAuthority, apply func(*sql.Tx, UserGrant) error) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockManagedAccessGeneration(ctx, tx, a.SiteID); err != nil {
			return err
		}
		actor, expiry, err := s.lockDeskSession(ctx, tx, a)
		if err != nil {
			return err
		}
		if !actor.Access().Site(CapUsers) {
			return ErrForbidden
		}
		if err := apply(tx, actor); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}

// SetDeskSiteUserGrant changes an account's grant under a live desk session.
func (s *Store) SetDeskSiteUserGrant(ctx context.Context, a EditorialAuthority, userID uuid.UUID, expected int64, grant UserGrant) (ManagedSiteUser, error) {
	return s.setManagedSiteUserGrant(ctx, a.SiteID, a.ActorID, userID, expected, grant, func(apply func(*sql.Tx, UserGrant) error) error {
		return s.runDeskUserWrite(ctx, a, apply)
	})
}

// SetManagedSiteUserGrant is for trusted, non-HTTP callers without a desk session.
func (s *Store) SetManagedSiteUserGrant(ctx context.Context, siteID, actorID, userID uuid.UUID, expected int64, grant UserGrant) (ManagedSiteUser, error) {
	return s.setManagedSiteUserGrant(ctx, siteID, actorID, userID, expected, grant, func(apply func(*sql.Tx, UserGrant) error) error {
		return s.runWrite(ctx, func(tx *sql.Tx) error {
			actor, err := s.lockManagedActor(ctx, tx, siteID, actorID)
			if err != nil {
				return err
			}
			return apply(tx, actor)
		})
	})
}

func (s *Store) setManagedSiteUserGrant(ctx context.Context, siteID, actorID, userID uuid.UUID, expected int64, grant UserGrant,
	run func(func(*sql.Tx, UserGrant) error) error) (ManagedSiteUser, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || userID == uuid.Nil || expected < 1 || expected == math.MaxInt64 {
		return ManagedSiteUser{}, ErrInvalid
	}
	var grants []Grant
	if grant.Grants != nil {
		grants = grant.Grants
	} else {
		var err error
		grant, _, _, err = normalizeManagedGrant(grant)
		if err != nil {
			return ManagedSiteUser{}, err
		}
		grants = []Grant{LegacyGrant(grant.Role, grant.Locale, grant.Capabilities)}
	}
	return s.setManagedSiteUserGrants(ctx, siteID, actorID, userID, expected, grants, false, run)
}

const (
	GrantActorOperator = "operator"
	GrantActorOIDC     = "oidc"
)

// ManagedGrantChange records a change made through managed site access.
type ManagedGrantChange struct {
	Version                   int64
	ActorID                   uuid.UUID
	ActorSource               string
	ChangedAt                 time.Time
	Before, After             UserGrant
	BeforeGrants, AfterGrants []Grant
}

// ManagedUserGrantHistory pages managed grant changes in descending version order.
func (s *Store) ManagedUserGrantHistory(ctx context.Context, siteID, actorID, userID uuid.UUID, before int64, limit int) ([]ManagedGrantChange, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || userID == uuid.Nil || before < 0 || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	site, user := s.id(siteID), s.id(userID)
	query := `SELECT version,actor_id,actor_source,changed_at,before_role,before_locale,after_role,after_locale,before_grants,after_grants
		FROM site_user_grant_changes WHERE site_id=? AND user_id=?`
	args := []any{site, user}
	if before != 0 {
		query += ` AND version<?`
		args = append(args, before)
	}
	query += ` ORDER BY version DESC LIMIT ?`
	args = append(args, limit)
	var changes []ManagedGrantChange
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireUserAdministrator(ctx, tx, siteID, actorID); err != nil {
			return err
		}
		var exists bool
		err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM site_users
			WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL)`), site, user).Scan(&exists)
		if err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		changes = make([]ManagedGrantChange, 0, limit)
		for rows.Next() {
			var change ManagedGrantChange
			var actor uuid.NullUUID
			var beforeRaw, afterRaw sql.NullString
			if err := rows.Scan(&change.Version, &actor, &change.ActorSource, &change.ChangedAt, &change.Before.Role, &change.Before.Locale,
				&change.After.Role, &change.After.Locale, &beforeRaw, &afterRaw); err != nil {
				return err
			}
			if actor.Valid {
				change.ActorID = actor.UUID
			}
			if change.Before.Role == "none" {
				change.Before.Role = ""
			}
			if change.After.Role == "none" {
				change.After.Role = ""
			}
			change.BeforeGrants = decodeGrantsSnapshot(beforeRaw)
			change.AfterGrants = decodeGrantsSnapshot(afterRaw)
			change.Before.Grants = change.BeforeGrants
			change.After.Grants = change.AfterGrants
			change.ChangedAt = change.ChangedAt.UTC()
			changes = append(changes, change)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return changes, nil
}

// ManagedRoleCount is the number of live accounts holding one effective role.
type ManagedRoleCount struct {
	Role  string
	Count int64
}

// ManagedSiteUserCounts counts live accounts per effective role in role order,
// leaving out roles that nobody holds.
func (s *Store) ManagedSiteUserCounts(ctx context.Context, siteID, actorID uuid.UUID) ([]ManagedRoleCount, error) {
	return s.managedSiteUserCounts(ctx, siteID, actorID, 0)
}

// ManagedSiteUserCountsBounded limits the returned role groups; the caller must detect overflow.
func (s *Store) ManagedSiteUserCountsBounded(ctx context.Context, siteID, actorID uuid.UUID, limit int) ([]ManagedRoleCount, error) {
	if limit < 1 || limit > 1025 {
		return nil, ErrInvalid
	}
	return s.managedSiteUserCounts(ctx, siteID, actorID, limit)
}

func (s *Store) managedSiteUserCounts(ctx context.Context, siteID, actorID uuid.UUID, limit int) ([]ManagedRoleCount, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil {
		return nil, ErrInvalid
	}
	var counts []ManagedRoleCount
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireUserAdministrator(ctx, tx, siteID, actorID); err != nil {
			return err
		}
		query := `SELECT COALESCE(g.custom_role,g.role),COUNT(DISTINCT g.user_id)
			FROM site_user_grants g
			JOIN site_users u ON u.site_id=g.site_id AND u.user_id=g.user_id
			WHERE g.site_id=? AND u.username IS NOT NULL AND u.erased_at IS NULL
			GROUP BY COALESCE(g.custom_role,g.role) ORDER BY COALESCE(g.custom_role,g.role)`
		args := []any{s.id(siteID)}
		if limit > 0 {
			query += " LIMIT ?"
			args = append(args, limit)
		}
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		counts = []ManagedRoleCount{}
		for rows.Next() {
			var count ManagedRoleCount
			if err := rows.Scan(&count.Role, &count.Count); err != nil {
				return err
			}
			counts = append(counts, count)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return counts, nil
}

// ReadManagedSiteUser reads one live account and its current grant for an operator.
func (s *Store) ReadManagedSiteUser(ctx context.Context, siteID, actorID, userID uuid.UUID) (ManagedSiteUser, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || userID == uuid.Nil {
		return ManagedSiteUser{}, ErrInvalid
	}
	var user ManagedSiteUser
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.requireUserAdministrator(ctx, tx, siteID, actorID); err != nil {
			return err
		}
		var err error
		user, err = scanManagedSiteUserFactors(tx.QueryRowContext(ctx, s.bind(`SELECT `+managedUserColumns+managedUserFactorColumns+
			` FROM site_users WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL`), s.id(siteID), s.id(userID)))
		if err != nil {
			return err
		}
		if err := s.populateManagedUserGrants(ctx, tx, siteID, &user); err != nil {
			return err
		}
		counts, err := s.countActiveCredentialsTx(ctx, tx, siteID, userID, user.Version, s.now().UTC())
		if err != nil {
			return err
		}
		user.ActiveSessions = &counts.ActiveSessions
		user.ActivePersonalKeys = &counts.ActivePersonalKeys
		user.ActiveAgentConnections = &counts.ActiveAgentConnections
		return nil
	})
	if err != nil {
		return ManagedSiteUser{}, err
	}
	return user, nil
}

// CreateManagedSiteUser adds an account with an initial password verifier for a
// current site-wide operator. The username must already be lower case; a login
// another live account holds is a conflict.
func (s *Store) CreateManagedSiteUser(ctx context.Context, a EditorialAuthority, username, verifier string, grant UserGrant) (ManagedSiteUser, error) {
	return s.createManagedSiteUser(ctx, a, username, verifier, grant, nil)
}

// CreateManagedSiteUserWithGrants adds an account with an initial password verifier
// and a complete multi-grant list (which may be empty for a 0-grant account).
func (s *Store) CreateManagedSiteUserWithGrants(ctx context.Context, a EditorialAuthority, username, verifier string, grants []Grant) (ManagedSiteUser, error) {
	return s.createManagedSiteUser(ctx, a, username, verifier, UserGrant{Grants: grants}, nil)
}

// createManagedSiteUser runs after, when set, in the creating transaction once
// the account and its first grant exist.
func (s *Store) createManagedSiteUser(ctx context.Context, a EditorialAuthority, username, verifier string, grant UserGrant,
	after func(tx *sql.Tx, user ManagedSiteUser) error) (ManagedSiteUser, error) {
	siteID, actorID := a.SiteID, a.ActorID
	if siteID == uuid.Nil || actorID == uuid.Nil || username == "" || username != strings.ToLower(username) || !validUserListKey(username) || verifier == "" {
		return ManagedSiteUser{}, ErrInvalid
	}
	var grants []Grant
	if grant.Grants != nil {
		grants = grant.Grants
	} else {
		var err error
		grant, _, _, err = normalizeManagedGrant(grant)
		if err != nil {
			return ManagedSiteUser{}, err
		}
		grants = []Grant{LegacyGrant(grant.Role, grant.Locale, grant.Capabilities)}
	}
	clean, err := normalizeUserGrants(grants)
	if err != nil {
		return ManagedSiteUser{}, err
	}
	userID, err := s.newID()
	if err != nil {
		return ManagedSiteUser{}, err
	}
	var result ManagedSiteUser
	err = s.runDeskUserWrite(ctx, a, func(tx *sql.Tx, actor UserGrant) error {
		if err := s.requireGrantTargetsTx(ctx, tx, siteID, clean); err != nil {
			return err
		}
		if err := s.requireManagedGrants(ctx, tx, siteID, actor, clean); err != nil {
			return err
		}
		if err := s.createSiteUserWithGrantsTx(ctx, tx, siteID, userID, username, verifier, clean, false); err != nil {
			return err
		}
		result, err = scanManagedSiteUser(tx.QueryRowContext(ctx, s.bind(`SELECT `+managedUserColumns+` FROM site_users
			WHERE site_id=? AND user_id=?`), s.id(siteID), s.id(userID)))
		if err != nil {
			return err
		}
		if err := s.populateManagedUserGrants(ctx, tx, siteID, &result); err != nil {
			return err
		}
		afterRole := result.Role
		if afterRole == "" {
			afterRole = "none"
		}
		afterJSON, err := encodeGrantsSnapshot(result.Grants)
		if err != nil {
			return err
		}
		// The first grant is history entry 1, with no grant before it.
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_grant_changes
			(site_id,user_id,version,actor_id,changed_at,before_role,before_locale,after_role,after_locale,before_grants,after_grants)
			VALUES (?,?,?,?,?,'','',?,?,'[]',?)`), s.id(siteID), s.id(userID), result.Version, s.id(actorID),
			s.now().UTC().Truncate(time.Microsecond), afterRole, result.Locale, afterJSON)
		if err != nil {
			return err
		}
		if err = s.notifyUserCreatedTx(ctx, tx, siteID, actorID, userID, username, result.Role); err != nil || after == nil {
			return err
		}
		return after(tx, result)
	})
	if err != nil {
		return ManagedSiteUser{}, err
	}
	return result, nil
}
