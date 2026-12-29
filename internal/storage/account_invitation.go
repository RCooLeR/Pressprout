package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// An invitation is an ordinary password reset challenge with a longer life: the
// reset form redeems it, and any credential, recovery address or role change
// cancels it like any other outstanding link.
const (
	InvitationLifetime = 72 * time.Hour
	InvitationHours    = int(InvitationLifetime / time.Hour)
)

// Account audit actions for operator-initiated recovery mail. Neither entry
// holds the address or the link.
const (
	AuditAccountInvited    = "account.invited"
	AuditPasswordResetSent = "account.password_reset_sent"
)

// ErrNoRecoveryAddress means the account has no recovery address to mail.
var ErrNoRecoveryAddress = errors.New("the account has no recovery address")

// ErrResetPending means an earlier link for the account is still usable.
var ErrResetPending = errors.New("an earlier password link is still usable")

// CreateInvitedSiteUser adds an account for an unrestricted site administrator
// like CreateManagedSiteUser, with a verifier nobody knows. In the same
// transaction it enrolls the operator-supplied address as the account's
// recovery address and queues a link that chooses the first password. The
// mail builder may be called again on a transaction retry.
func (s *Store) CreateInvitedSiteUser(ctx context.Context, a EditorialAuthority, username, verifier string, grant UserGrant,
	email string, digest [32]byte, makeMail func(email string) (MailIntent, error)) (ManagedSiteUser, error) {
	if !ValidMailAddress(email) || makeMail == nil || digest == [32]byte{} {
		return ManagedSiteUser{}, ErrInvalid
	}
	siteID := a.SiteID
	return s.createManagedSiteUser(ctx, a, username, verifier, grant, func(tx *sql.Tx, user ManagedSiteUser) error {
		mailID, created, err := s.enqueueRecoveryLink(ctx, tx, siteID, email, makeMail)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_recovery
			(site_id,user_id,email,token_digest,expires_at,credential_version,mail_id) VALUES (?,?,?,?,?,?,?)`),
			s.id(siteID), s.id(user.UserID), email, digest[:], created.Add(s.Limits().InvitationLifetime()), user.Version, s.id(mailID)); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, a.ActorID, AuditAccountInvited, user.UserID, "", nil)
	})
}

// RequestManagedPasswordReset queues a password reset link to another
// account's recovery address at the request of a current unrestricted site
// administrator. Unlike the anonymous request, it tells the operator what
// happened: ErrNoRecoveryAddress when there is nowhere to send it and
// ErrResetPending while an earlier link still works. makeMail receives the
// address and the account's username.
func (s *Store) RequestManagedPasswordReset(ctx context.Context, siteID, actorID, userID uuid.UUID, digest [32]byte,
	makeMail func(email, username string) (MailIntent, error)) error {
	if siteID == uuid.Nil || actorID == uuid.Nil || userID == uuid.Nil || makeMail == nil || digest == [32]byte{} {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		actor, err := s.lockManagedActor(ctx, tx, siteID, actorID)
		if err != nil {
			return err
		}
		if err := s.requireManagedAccount(ctx, tx, siteID, actor, userID); err != nil {
			return err
		}
		site, user := s.id(siteID), s.id(userID)
		var username string
		var version int64
		err = tx.QueryRowContext(ctx, s.bind(`SELECT username,credential_version FROM site_users
			WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL FOR UPDATE`), site, user).Scan(&username, &version)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var email string
		var active bool
		err = tx.QueryRowContext(ctx, s.bind(`SELECT email,COALESCE(credential_version=? AND expires_at>`+s.databaseClock()+`,FALSE)
			FROM site_user_recovery WHERE site_id=? AND user_id=? FOR UPDATE`), version, site, user).Scan(&email, &active)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return ErrNoRecoveryAddress
		case err != nil:
			return err
		case active:
			return ErrResetPending
		}
		mailID, created, err := s.enqueueRecoveryLink(ctx, tx, siteID, email, func(email string) (MailIntent, error) {
			return makeMail(email, username)
		})
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_user_recovery SET token_digest=?,expires_at=?,credential_version=?,mail_id=?
			WHERE site_id=? AND user_id=?`), digest[:], created.Add(s.Limits().PasswordResetLifetime()), version, s.id(mailID), site, user); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, actorID, AuditPasswordResetSent, userID, "", nil)
	})
}

// enqueueRecoveryLink queues one message that carries a password link and
// checks that the builder addressed it to the enrolled mailbox of this site.
func (s *Store) enqueueRecoveryLink(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, email string,
	makeMail func(email string) (MailIntent, error)) (uuid.UUID, time.Time, error) {
	intent, err := makeMail(email)
	if err != nil {
		return uuid.Nil, time.Time{}, err
	}
	if intent.SiteID != siteID || intent.To != email {
		return uuid.Nil, time.Time{}, ErrInvalid
	}
	mail, err := s.enqueueMailTx(ctx, tx, intent)
	if err != nil {
		return uuid.Nil, time.Time{}, err
	}
	return mail.ID, mail.CreatedAt, nil
}
