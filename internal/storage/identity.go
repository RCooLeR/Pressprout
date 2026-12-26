package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// UserGrant is the active access grant(s) of a site user.
// Role, Locale and Capabilities summarize grant 0 for legacy single-grant callers;
// Grants holds the complete multi-grant list when loaded from site_user_grants.
type UserGrant struct {
	UserID       uuid.UUID
	Role         string
	Locale       string
	Capabilities RoleCapabilities
	Grants       []Grant
	NextExpiry   *time.Time
}

// Held is the grant's capability set: union across all active Grants when loaded,
// or the single role's capability set for legacy callers.
func (g UserGrant) Held() RoleCapabilities {
	if g.Grants != nil {
		var union RoleCapabilities
		for _, gr := range g.Grants {
			if gr.nonEmpty() {
				union |= gr.Held()
			}
		}
		return union
	}
	if IsCustomRole(g.Role) {
		return g.Capabilities
	}
	return builtInRoles[g.Role]
}

// CapabilityNames names the capabilities the grant holds, in a stable order.
func (g UserGrant) CapabilityNames() []string { return capabilityNames(g.Held()) }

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
	var grants []Grant
	if grant.Grants != nil {
		grants = grant.Grants
	} else {
		if _, _, err := persistedRole(grant.Role); err != nil {
			return err
		}
		grants = []Grant{LegacyGrant(grant.Role, grant.Locale, grant.Capabilities)}
	}
	clean, err := normalizeUserGrantsWithPolicy(grants, bootstrap)
	if err != nil {
		return err
	}
	return s.createSiteUserWithGrantsTx(ctx, tx, siteID, userID, username, verifier, clean, bootstrap)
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
	var grants []Grant
	if grant.Grants != nil {
		grants = grant.Grants
	} else {
		if _, _, err := persistedRole(grant.Role); err != nil {
			return err
		}
		grants = []Grant{LegacyGrant(grant.Role, grant.Locale, grant.Capabilities)}
	}
	clean, err := normalizeUserGrantsWithPolicy(grants, false)
	if err != nil {
		return err
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.advanceAccess(ctx, tx, siteID, false); err != nil {
			return err
		}
		if err := s.requireGrantTargetsTx(ctx, tx, siteID, clean); err != nil {
			return err
		}
		var userID uuid.UUID
		var version int64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT user_id,credential_version FROM site_users
			WHERE site_id=? AND username=? AND erased_at IS NULL FOR UPDATE`), s.id(siteID), username).Scan(&userID, &version)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		prevGrants, _, err := s.loadUserGrants(ctx, tx, siteID, userID, false, s.now().UTC())
		if err != nil {
			return err
		}
		if userHoldsUnrestrictedAdmin(prevGrants) && !userHoldsUnrestrictedAdmin(clean) {
			if err := s.requireOtherAdministrator(ctx, tx, s.id(siteID), s.id(userID)); err != nil {
				return err
			}
		}
		if err := s.replaceUserGrantsTx(ctx, tx, siteID, userID, clean); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE site_users SET credential_version=credential_version+1
			WHERE site_id=? AND user_id=?`), s.id(siteID), s.id(userID)); err != nil {
			return err
		}
		if err := s.clearAccountPasswordReset(ctx, tx, siteID, userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM user_sessions WHERE site_id=? AND user_id=?"), s.id(siteID), s.id(userID)); err != nil {
			return err
		}
		// Owner Decision Q4: revoke active personal keys and AI connections immediately.
		if err := s.disarmPersonalKeysTx(ctx, tx, siteID, userID, "owner_changed", false); err != nil {
			return err
		}
		if err := s.revokeUserAgentConnections(ctx, tx, siteID, userID); err != nil {
			return err
		}
		prevRole, _, _ := summarizeGrants(prevGrants)
		nextRole, _, _ := summarizeGrants(clean)
		return s.notifyRoleChangedTx(ctx, tx, siteID, uuid.Nil, userID, username, prevRole, nextRole, version+1)
	})
}

// RecoverSiteUser replaces the verifier and revokes issued sessions.
func (s *Store) RecoverSiteUser(ctx context.Context, siteID uuid.UUID, username, verifier string) error {
	if verifier == "" {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.advanceAccess(ctx, tx, siteID, false); err != nil {
			return err
		}
		var userID uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind(`SELECT user_id FROM site_users
			WHERE site_id=? AND username=? AND erased_at IS NULL FOR UPDATE`), s.id(siteID), username).Scan(&userID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_users SET password_verifier=?,
			credential_version=credential_version+1 WHERE site_id=? AND user_id=?`), verifier, s.id(siteID), s.id(userID)); err != nil {
			return err
		}
		if err = s.clearAccountPasswordReset(ctx, tx, siteID, userID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind("DELETE FROM user_sessions WHERE site_id=? AND user_id=?"), s.id(siteID), s.id(userID))
		return err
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

// UserForSession resolves the active grants through the live user and session rows.
func (s *Store) UserForSession(ctx context.Context, siteID uuid.UUID, digest [32]byte, now time.Time) (SiteUser, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return SiteUser{}, err
	}
	defer tx.Rollback()
	user := SiteUser{SiteID: siteID}
	err = tx.QueryRowContext(ctx, s.bind(`SELECT u.user_id,u.username
		FROM user_sessions s JOIN site_users u
		ON u.site_id=s.site_id AND u.user_id=s.user_id AND u.username IS NOT NULL AND u.erased_at IS NULL AND u.credential_version=s.credential_version
		WHERE s.site_id=? AND s.token_digest=? AND s.expires_at>?`), s.id(siteID), digest[:], now.UTC()).
		Scan(&user.UserID, &user.Username)
	if errors.Is(err, sql.ErrNoRows) {
		return SiteUser{}, ErrNotFound
	}
	if err != nil {
		return SiteUser{}, err
	}
	grants, nextExp, err := s.loadUserGrants(ctx, tx, siteID, user.UserID, true, now.UTC())
	if err != nil {
		return SiteUser{}, err
	}
	user.UserGrant = buildUserGrant(user.UserID, grants, nextExp)
	return user, tx.Commit()
}

// RevokeUserSession deletes one site-local session, as when a new sign-in
// replaces it or a user signs out. It runs directly outside runWrite so
// sign-out succeeds even if the session already ended. Repeated calls are safe.
func (s *Store) RevokeUserSession(ctx context.Context, siteID uuid.UUID, digest [32]byte) error {
	_, err := s.db.ExecContext(ctx, s.bind("DELETE FROM user_sessions WHERE site_id=? AND token_digest=?"),
		s.id(siteID), digest[:])
	return err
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
	if err == nil {
		expires = minExpiry(expires.UTC(), grant.NextExpiry)
		s.noteIssuerSessionProof(ctx, tx, siteID, actorID, digest, grant.Access(), expires)
	}
	return grant, expires, err
}
