package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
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
