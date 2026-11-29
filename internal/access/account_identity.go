package access

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/RCooLeR/kit/webauth"
	"github.com/google/uuid"

	"pressprout/internal/storage"
)

// Account identity changes made from the desk: a holder links a provider
// identity or sets a recovery mailbox, and an operator resets another account's
// authenticator. Each starts with a password check on the shared sign-in budget.

var (
	// ErrAlreadyLinked means the holder's account already has a provider link.
	ErrAlreadyLinked = errors.New("the account already has a provider link")
	// ErrOperatorAuthenticator means the operator has no authenticator of their own to confirm with.
	ErrOperatorAuthenticator = errors.New("the operator has no authenticator")
	// ErrRecoveryAddress means the mailbox is not a usable recovery address.
	ErrRecoveryAddress = errors.New("invalid recovery address")
	// ErrRecoveryUnchanged means the address is already the account's confirmed recovery address.
	ErrRecoveryUnchanged = errors.New("the address is already the recovery address")
	// ErrRecoveryLink covers every unusable recovery address confirmation link.
	ErrRecoveryLink = errors.New("recovery address link is invalid or expired")
	// ErrOwnAccount means an operator action that applies only to other accounts.
	ErrOwnAccount = errors.New("use your own profile for your account")
)

// FederatedLink is what a provider link start pins: the account, its verified
// credential version and the session that started it.
type FederatedLink struct {
	UserID  uuid.UUID
	Version int64
}

// BeginFederatedLink checks the holder's password before the browser goes to
// the identity provider. The caller pins the returned credential version, the
// account and the current session in the sign-in attempt.
func (s *Service) BeginFederatedLink(ctx context.Context, p Principal, password, client string) (FederatedLink, error) {
	account, err := s.verifyHolder(ctx, p, password, client)
	if err != nil {
		return FederatedLink{}, err
	}
	linked, err := s.store.FederatedIdentityLinked(ctx, p.SiteID, p.UserID)
	if err != nil {
		return FederatedLink{}, err
	}
	if linked {
		return FederatedLink{}, ErrAlreadyLinked
	}
	return FederatedLink{UserID: p.UserID, Version: account.Version}, nil
}

// ResetAuthenticator removes another account's authenticator for an operator
// who confirms their own password and a fresh code from their own
// authenticator. makeNotice builds the mail for the account's recovery
// address, if it has one. It reports whether a notice was queued.
func (s *Service) ResetAuthenticator(ctx context.Context, p Principal, target uuid.UUID, password, code, client string,
	makeNotice func(email string) (storage.MailIntent, error)) (bool, error) {
	if target == p.UserID {
		return false, ErrOwnAccount
	}
	if s.authenticator == nil {
		return false, ErrAuthenticatorUnavailable
	}
	// Ask for the operator's own factor before spending a password attempt.
	if _, err := s.store.UserTOTP(ctx, p.SiteID, p.UserID); errors.Is(err, storage.ErrNotFound) {
		return false, ErrOperatorAuthenticator
	} else if err != nil {
		return false, err
	}
	account, err := s.verifyHolder(ctx, p, password, client)
	if err != nil {
		return false, err
	}
	sealed, err := s.store.UserTOTP(ctx, p.SiteID, p.UserID)
	if errors.Is(err, storage.ErrNotFound) {
		return false, ErrOperatorAuthenticator
	}
	if err != nil {
		return false, err
	}
	secret, err := s.authenticator.aead.Open(nil, nil, sealed, authenticatorBinding(p.SiteID, p.UserID))
	if err != nil {
		return false, ErrAuthenticatorUnavailable
	}
	counter, ok := webauth.MatchTOTP(string(secret), code, s.now().UTC())
	clear(secret)
	if !ok {
		return false, ErrCredentials
	}
	notified, err := s.store.ResetManagedUserTOTP(ctx, p.SiteID, p.UserID, account.Version, counter, target, makeNotice)
	switch {
	case errors.Is(err, storage.ErrStaleCredential):
		return false, ErrCredentials
	case errors.Is(err, storage.ErrConflict):
		return false, ErrNotEnrolled
	}
	return notified, err
}

const (
	recoveryAddressAttempts = 5
	recoveryConfirmAttempts = 40
)

// RequestRecoveryEmail checks the holder's password and queues a confirmation
// link to the new address. makeMail receives the address and the link token.
// It returns when the link expires.
func (s *Service) RequestRecoveryEmail(ctx context.Context, p Principal, password, email, client string,
	makeMail func(email, token string) (storage.MailIntent, error)) (time.Time, error) {
	if !storage.ValidMailAddress(email) {
		return time.Time{}, ErrRecoveryAddress
	}
	// Each request sends mail to an address the holder chooses: keep a
	// separate, small budget per account on top of the password attempts.
	policy, err := s.store.SignInPolicy(ctx, p.SiteID)
	if err != nil {
		return time.Time{}, err
	}
	bucket := storage.NewSignInBucket(p.SiteID, "recovery-address-account", p.UserID.String(), recoveryAddressAttempts)
	if err := s.reserveRecoveryAttempts(ctx, p.SiteID, policy, client, bucket); err != nil {
		return time.Time{}, err
	}
	account, err := s.verifyHolder(ctx, p, password, client)
	if err != nil {
		return time.Time{}, err
	}
	var secret [sha256.Size]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return time.Time{}, err
	}
	token := rawBase64.EncodeToString(secret[:])
	expires, err := s.store.RequestRecoveryEmailChange(ctx, p.SiteID, p.UserID, account.Version, email, sha256.Sum256(secret[:]),
		func(email string) (storage.MailIntent, error) { return makeMail(email, token) })
	switch {
	case errors.Is(err, storage.ErrNotFound):
		return time.Time{}, ErrCredentials
	case errors.Is(err, storage.ErrConflict):
		return time.Time{}, ErrRecoveryUnchanged
	}
	return expires, err
}

// ConfirmRecoveryEmail redeems a link mailed by RequestRecoveryEmail. It needs
// no session: the link proves control of the new mailbox, and the holder's
// password was checked when the link was sent.
func (s *Service) ConfirmRecoveryEmail(ctx context.Context, site uuid.UUID, token, client string) error {
	policy, err := s.store.SignInPolicy(ctx, site)
	if err != nil {
		return err
	}
	source := storage.NewSignInBucket(site, "recovery-address-confirm", clientAddress(client), recoveryConfirmAttempts)
	if err := s.reserveRecoveryAttempts(ctx, site, policy, client, source); err != nil {
		return err
	}
	digest, ok := tokenDigest(token)
	if !ok {
		return ErrRecoveryLink
	}
	err = s.store.ConfirmRecoveryEmail(ctx, site, digest)
	if errors.Is(err, storage.ErrNotFound) {
		return ErrRecoveryLink
	}
	return err
}

// RemoveRecoveryEmail removes the holder's confirmed and pending recovery
// addresses after checking the password.
func (s *Service) RemoveRecoveryEmail(ctx context.Context, p Principal, password, client string) error {
	account, err := s.verifyHolder(ctx, p, password, client)
	if err != nil {
		return err
	}
	err = s.store.RemoveRecoveryEmail(ctx, p.SiteID, p.UserID, account.Version)
	if errors.Is(err, storage.ErrConflict) {
		return ErrNotEnrolled
	}
	return credentialChanged(err)
}
