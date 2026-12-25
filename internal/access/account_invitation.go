package access

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// InviteManagedUser adds an account whose holder chooses the first password
// from a link mailed to the address the operator supplies. The account's
// verifier is for a random password nobody receives, so it cannot sign in
// until the link is redeemed. The address becomes its recovery address.
func (s *Service) InviteManagedUser(ctx context.Context, a storage.EditorialAuthority, username, email string, role Role, locale string,
	makeMail func(email, token string) (storage.MailIntent, error)) (storage.ManagedSiteUser, error) {
	if a.ActorID == uuid.Nil || a.SiteID == uuid.Nil || !ValidUsername(username) || makeMail == nil {
		return storage.ManagedSiteUser{}, storage.ErrInvalid
	}
	if !storage.ValidMailAddress(email) {
		return storage.ManagedSiteUser{}, ErrRecoveryAddress
	}
	grant, err := ParseUserGrant(role, locale)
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
	return s.store.CreateInvitedSiteUser(ctx, a, strings.ToLower(username), verifier, grant, email,
		sha256.Sum256(secret[:]), func(email string) (storage.MailIntent, error) {
			return makeMail(email, rawBase64.EncodeToString(secret[:]))
		})
}

// InviteManagedUserWithGrants adds an invited account with a full multi-grant list.
func (s *Service) InviteManagedUserWithGrants(ctx context.Context, a storage.EditorialAuthority, username, email string, grants []storage.Grant,
	makeMail func(email, token string) (storage.MailIntent, error)) (storage.ManagedSiteUser, error) {
	if a.ActorID == uuid.Nil || a.SiteID == uuid.Nil || !ValidUsername(username) || makeMail == nil {
		return storage.ManagedSiteUser{}, storage.ErrInvalid
	}
	if !storage.ValidMailAddress(email) {
		return storage.ManagedSiteUser{}, ErrRecoveryAddress
	}
	var unknown [32]byte
	rand.Read(unknown[:])
	verifier, err := s.newVerifier(ctx, rawBase64.EncodeToString(unknown[:]))
	if err != nil {
		return storage.ManagedSiteUser{}, err
	}
	var secret [sha256.Size]byte
	rand.Read(secret[:])
	if grants == nil {
		grants = []storage.Grant{}
	}
	return s.store.CreateInvitedSiteUser(ctx, a, strings.ToLower(username), verifier, storage.UserGrant{Grants: grants}, email,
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
