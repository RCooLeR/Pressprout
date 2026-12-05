package access

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"strings"

	"github.com/google/uuid"

	"pressprout/internal/storage"
)

// InviteManagedUser adds an account whose holder chooses the first password
// from a link mailed to the address the operator supplies. The account's
// verifier is for a random password nobody receives, so it cannot sign in
// until the link is redeemed. The address becomes its recovery address.
func (s *Service) InviteManagedUser(ctx context.Context, p Principal, username, email string, role Role, locale string, object uuid.UUID,
	makeMail func(email, token string) (storage.MailIntent, error)) (storage.ManagedSiteUser, error) {
	if p.UserID == uuid.Nil || p.SiteID == uuid.Nil || !ValidUsername(username) || makeMail == nil {
		return storage.ManagedSiteUser{}, storage.ErrInvalid
	}
	if !storage.ValidMailAddress(email) {
		return storage.ManagedSiteUser{}, ErrRecoveryAddress
	}
	grant, err := ParseUserGrant(role, locale, object)
	if err != nil {
		return storage.ManagedSiteUser{}, err
	}
	var unknown [32]byte
	rand.Read(unknown[:])
	verifier, err := s.newVerifier(ctx, rawBase64.EncodeToString(unknown[:]))
	if err != nil {
		return storage.ManagedSiteUser{}, err
	}
	var secret [sha256.Size]byte
	rand.Read(secret[:])
	return s.store.CreateInvitedSiteUser(ctx, p.SiteID, p.UserID, strings.ToLower(username), verifier, grant, email,
		sha256.Sum256(secret[:]), func(email string) (storage.MailIntent, error) {
			return makeMail(email, rawBase64.EncodeToString(secret[:]))
		})
}

// SendManagedPasswordReset mails another account a password reset link at an
// operator's request. The link is the one the account holder could request
// from the sign-in screen; the store refuses while an earlier one still works.
func (s *Service) SendManagedPasswordReset(ctx context.Context, p Principal, userID uuid.UUID,
	makeMail func(email, username, token string) (storage.MailIntent, error)) error {
	if p.UserID == uuid.Nil || p.SiteID == uuid.Nil || userID == uuid.Nil || makeMail == nil {
		return storage.ErrInvalid
	}
	var secret [sha256.Size]byte
	rand.Read(secret[:])
	return s.store.RequestManagedPasswordReset(ctx, p.SiteID, p.UserID, userID, sha256.Sum256(secret[:]),
		func(email, username string) (storage.MailIntent, error) {
			return makeMail(email, username, rawBase64.EncodeToString(secret[:]))
		})
}
