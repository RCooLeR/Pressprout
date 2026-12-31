package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/federationidentity"
)

func federatedIdentityDigest(siteID uuid.UUID, issuer, subject string) ([sha256.Size]byte, error) {
	if siteID == uuid.Nil || !federationidentity.ValidIssuer(issuer) || !federationidentity.ValidSubject(subject) {
		return [sha256.Size]byte{}, ErrInvalid
	}
	h := sha256.New()
	h.Write([]byte("Pressprout federated identity v1\x00"))
	h.Write(siteID[:])
	var length [8]byte
	for _, value := range []string{issuer, subject} {
		binary.BigEndian.PutUint64(length[:], uint64(len(value)))
		h.Write(length[:])
		h.Write([]byte(value))
	}
	var digest [sha256.Size]byte
	h.Sum(digest[:0])
	return digest, nil
}

// LinkFederatedIdentity binds one exact provider identity to an existing local
// user. A link cannot replace a different identity or move a pair to a different
// user. Replaying an identical link leaves the existing binding untouched.
func (s *Store) LinkFederatedIdentity(ctx context.Context, siteID, userID uuid.UUID, issuer, subject string) error {
	digest, err := federatedIdentityDigest(siteID, issuer, subject)
	if err != nil || userID == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.lockSessionAccount(ctx, tx, siteID, userID); err != nil {
			return err
		}
		site, user := s.id(siteID), s.id(userID)
		var linked []byte
		err := tx.QueryRowContext(ctx, s.bind(`SELECT identity_digest FROM federated_identities WHERE site_id=? AND user_id=?`),
			site, user).Scan(&linked)
		switch {
		case err == nil:
			if len(linked) == sha256.Size && [sha256.Size]byte(linked) == digest {
				return nil
			}
			return ErrConflict
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO federated_identities (site_id,user_id,identity_digest) VALUES (?,?,?)`),
			site, user, digest[:])
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		// The trusted local operator command (pressprout federation link): a nil actor.
		return s.writeAccountAudit(ctx, tx, siteID, uuid.Nil, AuditFederationLinked, userID, "", nil)
	})
}

// UnlinkFederatedIdentity removes only the binding pinned by both identifiers
// and revokes the user's existing site sessions in the same transaction.
func (s *Store) UnlinkFederatedIdentity(ctx context.Context, siteID, userID uuid.UUID, issuer, subject string) error {
	digest, err := federatedIdentityDigest(siteID, issuer, subject)
	if err != nil || userID == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		site, user := s.id(siteID), s.id(userID)
		var erased bool
		err := tx.QueryRowContext(ctx, s.bind(`SELECT username IS NULL FROM site_users WHERE site_id=? AND user_id=? FOR UPDATE`),
			site, user).Scan(&erased)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var linked uuid.UUID
		var current []byte
		err = tx.QueryRowContext(ctx, s.bind(`SELECT user_id,identity_digest FROM federated_identities
			WHERE site_id=? AND (user_id=? OR identity_digest=?) LIMIT 1`), site, user, digest[:]).Scan(&linked, &current)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if linked != userID || erased || len(current) != sha256.Size || [sha256.Size]byte(current) != digest {
			return ErrConflict
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM federated_identities WHERE site_id=? AND user_id=? AND identity_digest=?`),
			site, user, digest[:]); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_users SET credential_version=credential_version+1 WHERE site_id=? AND user_id=?`),
			site, user); err != nil {
			return err
		}
		if err = s.clearAccountPasswordReset(ctx, tx, siteID, userID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		// The trusted local operator command (pressprout federation unlink): a nil actor.
		return s.writeAccountAudit(ctx, tx, siteID, uuid.Nil, AuditFederationUnlinked, userID, "", nil)
	})
}

// CreateFederatedSession resolves a binding after successful provider
// verification and atomically writes a bearer digest against its local grant.
func (s *Store) CreateFederatedSession(ctx context.Context, siteID uuid.UUID, issuer, subject string, token [sha256.Size]byte, expires time.Time) error {
	return s.createFederatedSession(ctx, siteID, issuer, subject, token, expires, false)
}

// CreateFederatedSessionWithMFA issues a session after the caller has verified
// the bound provider identity and its evidence of multi-factor authentication.
func (s *Store) CreateFederatedSessionWithMFA(ctx context.Context, siteID uuid.UUID, issuer, subject string, token [sha256.Size]byte, expires time.Time) error {
	return s.createFederatedSession(ctx, siteID, issuer, subject, token, expires, true)
}

func (s *Store) createFederatedSession(ctx context.Context, siteID uuid.UUID, issuer, subject string, token [sha256.Size]byte, expires time.Time, verifiedMFA bool) error {
	digest, err := federatedIdentityDigest(siteID, issuer, subject)
	if err != nil || token == ([sha256.Size]byte{}) || !expires.After(s.now().UTC()) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		const lookup = `SELECT user_id FROM federated_identities WHERE site_id=? AND identity_digest=?`
		site := s.id(siteID)
		var userID uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind(lookup), site, digest[:]).Scan(&userID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		version, err := s.lockSessionAccount(ctx, tx, siteID, userID)
		if err != nil {
			return err
		}
		// Match unlink and erasure lock order. Re-read the binding after
		// obtaining the user lock in case it changed during the first read.
		var current uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind(lookup), site, digest[:]).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && current != userID) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !verifiedMFA {
			if err := s.requireNoUserTOTP(ctx, tx, siteID, userID); err != nil {
				return err
			}
		}
		return s.insertUserSession(ctx, tx, siteID, userID, version, token, expires)
	})
}

// FederatedProvisionInput describes verified upstream claims used for optional
// group-to-role sync and verified-domain JIT account provisioning.
type FederatedProvisionInput struct {
	SiteID       uuid.UUID
	Issuer       string
	Subject      string
	Email        string
	Roles        []string
	InitialRoles []string
	SyncExisting bool
	AllowCreate  bool
}

var jitUsernameCleanup = regexp.MustCompile(`[^a-z0-9._-]+`)

func sanitizeJITUsername(email, fallbackHex string) string {
	base := strings.ToLower(strings.TrimSpace(email))
	if local, _, ok := strings.Cut(base, "@"); ok && local != "" {
		base = local
	}
	base = jitUsernameCleanup.ReplaceAllString(base, "-")
	base = strings.Trim(base, ".-_")
	if base == "" {
		base = "sso-" + fallbackHex[:8]
	}
	if len(base) > 48 {
		base = base[:48]
	}
	return base
}

func sameRoleGrants(existing, desired []Grant) bool {
	if len(existing) != len(desired) {
		return false
	}
	keyOf := func(g Grant) string {
		var b strings.Builder
		b.WriteString(g.Role)
		b.WriteByte('|')
		for _, id := range g.Gardens {
			b.WriteString(id.String())
			b.WriteByte(',')
		}
		b.WriteByte('|')
		b.WriteString(strings.Join(g.Locales, ","))
		b.WriteByte('|')
		for _, id := range g.Types {
			b.WriteString(id.String())
			b.WriteByte(',')
		}
		if g.EndsAt != nil {
			b.WriteByte('|')
			b.WriteString(g.EndsAt.UTC().Format(time.RFC3339))
		}
		return b.String()
	}
	a := make([]string, len(existing))
	b := make([]string, len(desired))
	for i := range existing {
		a[i] = keyOf(existing[i])
	}
	for i := range desired {
		b[i] = keyOf(desired[i])
	}
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// SyncFederatedAccount optionally updates role grants from verified OIDC group
// claims for a linked user, or just-in-time provisions and links a local user
// when AllowCreate is explicitly authorized by verified email domain rules.
func (s *Store) SyncFederatedAccount(ctx context.Context, in FederatedProvisionInput) (uuid.UUID, bool, error) {
	digest, err := federatedIdentityDigest(in.SiteID, in.Issuer, in.Subject)
	if err != nil {
		return uuid.Nil, false, ErrInvalid
	}
	buildRoleGrants := func(roles []string) ([]Grant, error) {
		if len(roles) == 0 {
			return []Grant{}, nil
		}
		rawGrants := make([]Grant, 0, len(roles))
		for _, role := range roles {
			rawGrants = append(rawGrants, LegacyGrant(role, "", 0))
		}
		return normalizeUserGrantsWithPolicy(rawGrants, false)
	}
	clean, err := buildRoleGrants(in.Roles)
	if err != nil {
		return uuid.Nil, false, err
	}
	initialRoles := in.InitialRoles
	if initialRoles == nil {
		initialRoles = in.Roles
	}
	initialClean, err := buildRoleGrants(initialRoles)
	if err != nil {
		return uuid.Nil, false, err
	}
	// Preserve legacy direct-caller behavior: if SyncExisting wasn't set
	// explicitly and InitialRoles wasn't separated, sync when Roles is non-empty.
	syncExisting := in.SyncExisting || (in.InitialRoles == nil && len(clean) > 0)
	var userID uuid.UUID
	var created bool
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		site := s.id(in.SiteID)
		var linked uuid.UUID
		lookupErr := tx.QueryRowContext(ctx, s.bind(`SELECT user_id FROM federated_identities WHERE site_id=? AND identity_digest=?`),
			site, digest[:]).Scan(&linked)
		if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
			return lookupErr
		}
		if lookupErr == nil {
			userID = linked
			if !syncExisting {
				return nil
			}
			if err := s.advanceAccess(ctx, tx, in.SiteID, false); err != nil {
				return err
			}
			if err := s.requireGrantTargetsTx(ctx, tx, in.SiteID, clean); err != nil {
				return err
			}
			var username sql.NullString
			var version int64
			err := tx.QueryRowContext(ctx, s.bind(`SELECT username,credential_version FROM site_users
				WHERE site_id=? AND user_id=? AND erased_at IS NULL FOR UPDATE`), site, s.id(linked)).Scan(&username, &version)
			if errors.Is(err, sql.ErrNoRows) || !username.Valid {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			// Re-verify the federated link row after taking the user lock.
			var verifiedLinked uuid.UUID
			if err := tx.QueryRowContext(ctx, s.bind(`SELECT user_id FROM federated_identities WHERE site_id=? AND identity_digest=?`),
				site, digest[:]).Scan(&verifiedLinked); err != nil || verifiedLinked != linked {
				if errors.Is(err, sql.ErrNoRows) || verifiedLinked != linked {
					return ErrNotFound
				}
				return err
			}
			now := s.now().UTC()
			prevGrants, _, err := s.loadUserGrants(ctx, tx, in.SiteID, linked, false, now)
			if err != nil {
				return err
			}
			if sameRoleGrants(prevGrants, clean) {
				return nil
			}
			if userHoldsUnrestrictedAdmin(prevGrants) && !userHoldsUnrestrictedAdmin(clean) {
				if err := s.requireOtherAdministrator(ctx, tx, site, s.id(linked)); err != nil {
					return err
				}
			}
			if err := s.replaceUserGrantsTx(ctx, tx, in.SiteID, linked, clean); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE site_users SET credential_version=credential_version+1
				WHERE site_id=? AND user_id=?`), site, s.id(linked)); err != nil {
				return err
			}
			if err := s.clearAccountPasswordReset(ctx, tx, in.SiteID, linked); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id=?`), site, s.id(linked)); err != nil {
				return err
			}
			if err := s.disarmPersonalKeysTx(ctx, tx, in.SiteID, linked, "owner_changed", false); err != nil {
				return err
			}
			if err := s.revokeUserAgentConnections(ctx, tx, in.SiteID, linked); err != nil {
				return err
			}
			prevRole, prevLocale, _ := summarizeGrants(prevGrants)
			nextRole, nextLocale, _ := summarizeGrants(clean)
			if prevRole == "" {
				prevRole = "none"
			}
			if nextRole == "" {
				nextRole = "none"
			}
			beforeJSON, err := encodeGrantsSnapshot(prevGrants)
			if err != nil {
				return err
			}
			afterJSON, err := encodeGrantsSnapshot(clean)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_grant_changes
				(site_id,user_id,version,actor_id,actor_source,changed_at,before_role,before_locale,after_role,after_locale,before_grants,after_grants)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`),
				site, s.id(linked), version+1, nil, GrantActorOIDC, now.Truncate(time.Microsecond),
				prevRole, prevLocale, nextRole, nextLocale, beforeJSON, afterJSON); err != nil {
				return err
			}
			return s.notifyRoleChangedFromTx(ctx, tx, in.SiteID, uuid.Nil, linked, username.String, prevRole, nextRole, version+1, GrantActorOIDC)
		}
		if !in.AllowCreate || len(initialClean) == 0 {
			return ErrNotFound
		}
		if err := s.requireGrantTargetsTx(ctx, tx, in.SiteID, initialClean); err != nil {
			return err
		}
		newID, err := s.newID()
		if err != nil {
			return err
		}
		var randBuf [24]byte
		if _, err := rand.Read(randBuf[:]); err != nil {
			return err
		}
		suffix := hex.EncodeToString(digest[:4])
		base := sanitizeJITUsername(in.Email, suffix)
		username := base
		var exists int
		if qErr := tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM site_users WHERE site_id=? AND username=?`), site, username).Scan(&exists); qErr == nil {
			username = base + "-" + suffix
		}
		// Unmatchable verifier prefix guarantees password sign-in is disabled
		// until an operator or account holder explicitly sets a local password.
		verifier := "oidc-jit:" + hex.EncodeToString(randBuf[:])
		if err := s.createSiteUserWithGrantsTx(ctx, tx, in.SiteID, newID, username, verifier, initialClean, false); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO federated_identities (site_id,user_id,identity_digest) VALUES (?,?,?)`),
			site, s.id(newID), digest[:]); err != nil {
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		if err := s.writeAccountAudit(ctx, tx, in.SiteID, uuid.Nil, AuditFederationLinked, newID, "", nil); err != nil {
			return err
		}
		userID = newID
		created = true
		return nil
	})
	if err != nil {
		return uuid.Nil, false, err
	}
	return userID, created, nil
}
