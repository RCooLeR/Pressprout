package access

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/RCooLeR/kit/webauth"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Account holders change how they sign in from the desk. Every change rechecks
// the current password against the shared sign-in attempt budget, writes only if
// the credential is still the one that was verified, and ends all sessions.

// ErrNotEnrolled means the account has no authenticator or provider link to remove.
var ErrNotEnrolled = errors.New("the account has no such sign-in factor")

// SessionLifetime is how long every issued session lasts, so a session's sign-in
// time is its expiry minus this lifetime.
const SessionLifetime = sessionLifetime

func (s *Service) verifyHolder(ctx context.Context, p Principal, password, client string) (storage.UserCredential, error) {
	if p.UserID == uuid.Nil || p.SiteID == uuid.Nil {
		return storage.UserCredential{}, ErrCredentials
	}
	account, err := s.verifyLocalPassword(ctx, p.SiteID, p.Username, password, client)
	if err != nil {
		return storage.UserCredential{}, err
	}
	if account.UserID != p.UserID {
		return storage.UserCredential{}, ErrCredentials
	}
	return account, nil
}

// ChangePassword replaces the holder's password after checking the current one.
func (s *Service) ChangePassword(ctx context.Context, p Principal, current, next, client string) error {
	// Reject an unusable new password before spending a sign-in attempt.
	if len(next) > maxPasswordBytes || !utf8.ValidString(next) || utf8.RuneCountInString(next) < 15 {
		return ErrPassword
	}
	account, err := s.verifyHolder(ctx, p, current, client)
	if err != nil {
		return err
	}
	verifier, err := s.newVerifier(ctx, next)
	if err != nil {
		return err
	}
	return credentialChanged(s.store.ReplaceSiteUserPassword(ctx, p.SiteID, p.UserID, account.Version, verifier))
}

// DisableAuthenticator removes the holder's authenticator after checking the
// password and a fresh code from it.
func (s *Service) DisableAuthenticator(ctx context.Context, p Principal, password, code, client string) error {
	if s.authenticator == nil {
		return ErrAuthenticatorUnavailable
	}
	account, err := s.verifyHolder(ctx, p, password, client)
	if err != nil {
		return err
	}
	sealed, err := s.store.UserTOTP(ctx, p.SiteID, p.UserID)
	if errors.Is(err, storage.ErrNotFound) {
		return ErrNotEnrolled
	}
	if err != nil {
		return err
	}
	secret, err := s.authenticator.aead.Open(nil, nil, sealed, authenticatorBinding(p.SiteID, p.UserID))
	if err != nil {
		return ErrAuthenticatorUnavailable
	}
	counter, ok := webauth.MatchTOTP(string(secret), code, s.now().UTC())
	if !ok {
		return ErrCredentials
	}
	return credentialChanged(s.store.DisableUserTOTPWithCode(ctx, p.SiteID, p.UserID, account.Version, counter))
}

// UnlinkFederatedIdentity removes the holder's provider link after checking the password.
func (s *Service) UnlinkFederatedIdentity(ctx context.Context, p Principal, password, client string) error {
	account, err := s.verifyHolder(ctx, p, password, client)
	if err != nil {
		return err
	}
	err = s.store.UnlinkUserFederatedIdentity(ctx, p.SiteID, p.UserID, account.Version)
	if errors.Is(err, storage.ErrConflict) {
		return ErrNotEnrolled
	}
	return credentialChanged(err)
}

// CreateManagedUser adds an account for a site-wide operator. The store checks
// the operator's current grant and the role in the same transaction.
func (s *Service) CreateManagedUser(ctx context.Context, a storage.EditorialAuthority, username, password string, role Role, locale string) (storage.ManagedSiteUser, error) {
	if a.ActorID == uuid.Nil || a.SiteID == uuid.Nil || !ValidUsername(username) {
		return storage.ManagedSiteUser{}, storage.ErrInvalid
	}
	grant, err := ParseUserGrant(role, locale)
	if err != nil {
		return storage.ManagedSiteUser{}, err
	}
	if len(password) > maxPasswordBytes || !utf8.ValidString(password) || utf8.RuneCountInString(password) < 15 {
		return storage.ManagedSiteUser{}, ErrPassword
	}
	verifier, err := s.newVerifier(ctx, password)
	if err != nil {
		return storage.ManagedSiteUser{}, err
	}
	return s.store.CreateManagedSiteUser(ctx, a, strings.ToLower(username), verifier, grant)
}

// CreateManagedUserWithGrants adds an account with a full multi-grant list
// (which may be empty for a 0-grant account).
func (s *Service) CreateManagedUserWithGrants(ctx context.Context, a storage.EditorialAuthority, username, password string, grants []storage.Grant) (storage.ManagedSiteUser, error) {
	if a.ActorID == uuid.Nil || a.SiteID == uuid.Nil || !ValidUsername(username) {
		return storage.ManagedSiteUser{}, storage.ErrInvalid
	}
	if len(password) > maxPasswordBytes || !utf8.ValidString(password) || utf8.RuneCountInString(password) < 15 {
		return storage.ManagedSiteUser{}, ErrPassword
	}
	verifier, err := s.newVerifier(ctx, password)
	if err != nil {
		return storage.ManagedSiteUser{}, err
	}
	if grants == nil {
		grants = []storage.Grant{}
	}
	return s.store.CreateManagedSiteUserWithGrants(ctx, a, strings.ToLower(username), verifier, grants)
}

// newVerifier hashes a new password in one of the shared hashing slots.
func (s *Service) newVerifier(ctx context.Context, password string) (string, error) {
	select {
	case s.hashSlots <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-s.hashSlots }()
	return NewPasswordVerifier(password)
}

// A credential that changed after the password check is reported like a failed check.
func credentialChanged(err error) error {
	if errors.Is(err, storage.ErrNotFound) {
		return ErrCredentials
	}
	return err
}
