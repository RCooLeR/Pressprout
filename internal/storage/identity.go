package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// UserGrant is the role and optional language of a site user.
type UserGrant struct {
	Role         string
	Locale       string
	Capabilities RoleCapabilities
	// scope, when nonzero, narrows the grant to an agent connection's
	// granted scopes. Only agent authority sets it.
	scope RoleCapabilities
}

// AllowsPublication reports whether the grant can publish in the locale.
func (g UserGrant) AllowsPublication(locale string) bool {
	return g.Allows("publish", locale)
}

// Held is the grant's capability set: a built-in role's fixed set, or a custom
// role's own.
func (g UserGrant) Held() RoleCapabilities {
	held := builtInRoles[g.Role]
	if IsCustomRole(g.Role) {
		held = g.Capabilities
	}
	if g.scope != 0 {
		held &= g.scope
	}
	return held
}

// CapabilityNames names the capabilities the grant holds, in a stable order.
func (g UserGrant) CapabilityNames() []string { return capabilityNames(g.Held()) }

// Allows applies the grant's language, then whether the role holds the
// capability. A check on a site-wide area passes no locale, so a grant narrowed
// to a language never reaches one. "content.read_draft" and "content.preview"
// come with content, SEO or publishing.
func (g UserGrant) Allows(capability, locale string) bool {
	if g.Locale != "" && g.Locale != locale {
		return false
	}
	return g.Held().holds(capability)
}

// SiteUser identifies a user and their current site grant.
type SiteUser struct {
	UserID, SiteID uuid.UUID
	Username       string
	UserGrant
}

// UserCredential is the verifier and version read during sign-in.
type UserCredential struct {
	UserID   uuid.UUID
	Verifier string
	Version  int64
}

// SiteAccountID resolves a current login without reading its password verifier.
// Local operators pin the result before acting on an account that may later
// release its login for a new user.
func (s *Store) SiteAccountID(ctx context.Context, siteID uuid.UUID, username string) (uuid.UUID, error) {
	if siteID == uuid.Nil || username == "" || len(username) > 64 {
		return uuid.Nil, ErrInvalid
	}
	var id uuid.UUID
	err := s.db.QueryRowContext(ctx, s.bind("SELECT user_id FROM site_users WHERE site_id=? AND username=?"), s.id(siteID), username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return id, err
}

// CreateSiteUser creates a site-local account. Bootstrap reserves the first
// access-generation row and succeeds only before any user has been created.
func (s *Store) CreateSiteUser(ctx context.Context, siteID uuid.UUID, username, verifier string, grant UserGrant, bootstrap bool) (uuid.UUID, error) {
	if siteID == uuid.Nil || username == "" || verifier == "" || (bootstrap && grant.Role != "admin") {
		return uuid.Nil, ErrInvalid
	}
	if _, _, err := persistedRole(grant.Role); err != nil {
		return uuid.Nil, err
	}
	userID, err := s.newID()
	if err != nil {
		return uuid.Nil, err
	}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.createSiteUser(ctx, tx, siteID, userID, username, verifier, grant, bootstrap); err != nil || bootstrap {
			return err
		}
		// A trusted local operator command has no account: a nil actor.
		return s.notifyUserCreatedTx(ctx, tx, siteID, uuid.Nil, userID, username, grant.Role)
	})
	if err != nil {
		return uuid.Nil, err
	}
	return userID, nil
}

func (s *Store) createSiteUser(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID, username, verifier string, grant UserGrant, bootstrap bool) error {
	builtIn, custom, err := persistedRole(grant.Role)
	if err != nil {
		return err
	}
	// Serialize first-account creation with all subsequent grant writes.
	if err := s.advanceAccess(ctx, tx, siteID, bootstrap); err != nil {
		return err
	}
	if err := s.requireSiteRole(ctx, tx, siteID, custom); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO site_users
		(site_id,user_id,username,password_verifier,role,custom_role,locale) VALUES (?,?,?,?,?,?,?)`),
		s.id(siteID), s.id(userID), username, verifier, builtIn, custom, grant.Locale)
	if uniqueViolation(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) nullableID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return s.id(id)
}

// SiteUserCredential reads a site's verifier without granting access.
func (s *Store) SiteUserCredential(ctx context.Context, siteID uuid.UUID, username string) (UserCredential, error) {
	var account UserCredential
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT user_id,password_verifier,credential_version
		FROM site_users WHERE site_id=? AND username=?`), s.id(siteID), username).
		Scan(&account.UserID, &account.Verifier, &account.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return UserCredential{}, ErrNotFound
	}
	return account, err
}

// ChangeSiteUserGrant replaces the site's active grant and revokes issued sessions.
func (s *Store) ChangeSiteUserGrant(ctx context.Context, siteID uuid.UUID, username string, grant UserGrant) error {
	builtIn, custom, err := persistedRole(grant.Role)
	if err != nil {
		return err
	}
	return s.updateSiteUser(ctx, siteID, username, custom, func(tx *sql.Tx, userID uuid.UUID, previous string, version int64) error {
		return s.notifyRoleChangedTx(ctx, tx, siteID, uuid.Nil, userID, username, previous, grant.Role, version)
	}, "role=?,custom_role=?,locale=?", builtIn, custom, grant.Locale)
}

// RecoverSiteUser replaces the verifier and revokes issued sessions.
func (s *Store) RecoverSiteUser(ctx context.Context, siteID uuid.UUID, username, verifier string) error {
	if verifier == "" {
		return ErrInvalid
	}
	return s.updateSiteUser(ctx, siteID, username, nil, nil, "password_verifier=?", verifier)
}

// updateSiteUser changes one account and ends its sessions. After, if set,
// runs in the same transaction with the account's previous effective role and
// its new credential version.
func (s *Store) updateSiteUser(ctx context.Context, siteID uuid.UUID, username string, custom any,
	after func(tx *sql.Tx, userID uuid.UUID, previousRole string, version int64) error, fields string, args ...any) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		// Acquire the site's access-generation row before its user row.
		if err := s.advanceAccess(ctx, tx, siteID, false); err != nil {
			return err
		}
		if err := s.requireSiteRole(ctx, tx, siteID, custom); err != nil {
			return err
		}
		var userID uuid.UUID
		var previous string
		var version int64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT user_id,COALESCE(custom_role,role),credential_version FROM site_users
			WHERE site_id=? AND username=? FOR UPDATE`), s.id(siteID), username).Scan(&userID, &previous, &version)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		params := append(append([]any(nil), args...), s.id(siteID), s.id(userID))
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_users SET `+fields+
			`,credential_version=credential_version+1 WHERE site_id=? AND user_id=?`), params...); err != nil {
			return err
		}
		if err = s.clearAccountPasswordReset(ctx, tx, siteID, userID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind("DELETE FROM user_sessions WHERE site_id=? AND user_id=?"), s.id(siteID), s.id(userID)); err != nil {
			return err
		}
		if after != nil {
			return after(tx, userID, previous, version+1)
		}
		return nil
	})
}

func (s *Store) advanceAccess(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, bootstrap bool) error {
	query := "INSERT INTO dependency_generations(site_id,scope,scope_key,generation) VALUES (?,'access','',1)"
	if !bootstrap {
		if s.engine == PostgreSQL {
			query += " ON CONFLICT(site_id,scope,scope_key) DO UPDATE SET generation=dependency_generations.generation+1"
		} else {
			query += " ON DUPLICATE KEY UPDATE generation=generation+1"
		}
	}
	_, err := tx.ExecContext(ctx, s.bind(query), s.id(siteID))
	if uniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// CreateUserSession stores the digest only if the user's grant and credential
// still match those verified by the caller and the account has no TOTP factor.
func (s *Store) CreateUserSession(ctx context.Context, siteID, userID uuid.UUID, version int64, digest [32]byte, expiresAt time.Time) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		// A grant or password may have changed during the expensive password check.
		current, err := s.lockSessionAccount(ctx, tx, siteID, userID)
		if err != nil {
			return err
		}
		if current != version {
			return ErrNotFound
		}
		if err := s.requireNoUserTOTP(ctx, tx, siteID, userID); err != nil {
			return err
		}
		return s.insertUserSession(ctx, tx, siteID, userID, version, digest, expiresAt)
	})
}

func (s *Store) lockSessionAccount(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID) (int64, error) {
	var version int64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT credential_version FROM site_users
		WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL FOR UPDATE`),
		s.id(siteID), s.id(userID)).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return version, err
}

func (s *Store) insertUserSession(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID, version int64, digest [32]byte, expiresAt time.Time) error {
	site, user := s.id(siteID), s.id(userID)
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id=? AND expires_at<=?`), site, user, s.now().UTC()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO user_sessions
		(site_id,user_id,token_digest,credential_version,expires_at) VALUES (?,?,?,?,?)`),
		site, user, digest[:], version, expiresAt.UTC()); err != nil {
		return err
	}
	return s.recordSignInDeviceTx(ctx, tx, siteID, userID)
}

// UserForSession resolves the grant through the live user and session rows.
func (s *Store) UserForSession(ctx context.Context, siteID uuid.UUID, digest [32]byte, now time.Time) (SiteUser, error) {
	user := SiteUser{SiteID: siteID}
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT u.user_id,u.username,u.locale,`+effectiveRole+`
		FROM user_sessions s JOIN site_users u
		ON u.site_id=s.site_id AND u.user_id=s.user_id AND u.username IS NOT NULL AND u.credential_version=s.credential_version`+siteRoleJoin+`
		WHERE s.site_id=? AND s.token_digest=? AND s.expires_at>?`), s.id(siteID), digest[:], now.UTC()).
		Scan(&user.UserID, &user.Username, &user.Locale, &user.Role, &user.Capabilities)
	if errors.Is(err, sql.ErrNoRows) {
		return SiteUser{}, ErrNotFound
	}
	return user, err
}

// RevokeUserSession deletes one site-local session, as when a new sign-in
// replaces it. Repeated calls are safe.
func (s *Store) RevokeUserSession(ctx context.Context, siteID uuid.UUID, digest [32]byte) error {
	_, err := s.db.ExecContext(ctx, s.bind("DELETE FROM user_sessions WHERE site_id=? AND token_digest=?"),
		s.id(siteID), digest[:])
	return err
}

// SignOutUserSession deletes one session for a desk sign-out and ends the
// agent connections of its user: signing out disconnects the user's agents
// (D1). Repeated calls are safe.
func (s *Store) SignOutUserSession(ctx context.Context, siteID uuid.UUID, digest [32]byte) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		var user uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind("SELECT user_id FROM user_sessions WHERE site_id=? AND token_digest=?"), s.id(siteID), digest[:]).Scan(&user)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM user_sessions WHERE site_id=? AND token_digest=?"), s.id(siteID), digest[:]); err != nil {
			return err
		}
		return s.revokeUserAgentConnections(ctx, tx, siteID, user)
	})
}

// Lock the current user and issuing session until the operation commits. Session
// deletion, credential rotation and grant changes then order with the operation.
func (s *Store) lockSessionGrant(ctx context.Context, tx *sql.Tx, siteID, actorID uuid.UUID, digest [32]byte) (UserGrant, time.Time, error) {
	grant, err := s.lockSiteUserGrant(ctx, tx, siteID, actorID)
	if err != nil {
		return UserGrant{}, time.Time{}, err
	}
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	var expires time.Time
	err = tx.QueryRowContext(ctx, s.bind(`SELECT sess.expires_at FROM user_sessions sess
		JOIN site_users u ON u.site_id=sess.site_id AND u.user_id=sess.user_id AND u.credential_version=sess.credential_version
		WHERE sess.site_id=? AND sess.user_id=? AND sess.token_digest=? AND sess.expires_at>?`+lock),
		s.id(siteID), s.id(actorID), digest[:], s.now().UTC()).Scan(&expires)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return grant, expires, err
}
