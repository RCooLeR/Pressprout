package access

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"strings"

	"github.com/google/uuid"

	"pressprout/internal/storage"
)

// ErrResetLink covers every unusable link, including a concurrent redemption.
var ErrResetLink = errors.New("password reset link is invalid or expired")

// RequestPasswordReset never discloses whether the username has an enrolled
// mailbox. The store calls makeMail only while reserving a fresh challenge.
func (s *Service) RequestPasswordReset(ctx context.Context, site uuid.UUID, username, client string, makeMail func(email, token string) (storage.MailIntent, error)) error {
	username = strings.ToLower(username)
	policy, err := s.store.SignInPolicy(ctx, site)
	if err != nil {
		return err
	}
	buckets := []storage.SignInBucket{storage.NewSignInBucket(site, "password-reset-source", clientAddress(client), policy.ResetSourceAttempts)}
	if ValidUsername(username) {
		buckets = append(buckets, storage.NewSignInBucket(site, "password-reset-account", username, policy.ResetAccountAttempts))
	}
	if err := s.reserveRecoveryAttempts(ctx, site, policy, client, buckets...); err != nil {
		return err
	}
	if !ValidUsername(username) {
		return nil
	}
	var secret [sha256.Size]byte
	rand.Read(secret[:])
	return s.store.RequestPasswordReset(ctx, site, username, sha256.Sum256(secret[:]), func(email string) (storage.MailIntent, error) {
		return makeMail(email, rawBase64.EncodeToString(secret[:]))
	})
}

// ResetPassword spends the password hashing budget only after a cheap indexed
// challenge check. Consumption rechecks everything after hashing under lock.
func (s *Service) ResetPassword(ctx context.Context, site uuid.UUID, token, password, client string, makeNotice func(email string) (storage.MailIntent, error)) error {
	policy, err := s.store.SignInPolicy(ctx, site)
	if err != nil {
		return err
	}
	source := storage.NewSignInBucket(site, "password-reset-confirm", clientAddress(client), policy.ResetConfirmAttempts)
	if err := s.reserveRecoveryAttempts(ctx, site, policy, client, source); err != nil {
		return err
	}
	digest, ok := tokenDigest(token)
	if !ok {
		return ErrResetLink
	}
	valid, err := s.store.PasswordResetValid(ctx, site, digest)
	if err != nil {
		return err
	}
	if !valid {
		return ErrResetLink
	}
	select {
	case s.hashSlots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	verifier, err := NewPasswordVerifier(password)
	<-s.hashSlots
	if err != nil {
		return err
	}
	err = s.store.ConsumePasswordReset(ctx, site, digest, verifier, makeNotice)
	if errors.Is(err, storage.ErrNotFound) {
		return ErrResetLink
	}
	return err
}

func (s *Service) reserveRecoveryAttempts(ctx context.Context, site uuid.UUID, policy storage.SignInPolicy, client string, buckets ...storage.SignInBucket) error {
	wait, err := s.reserve(ctx, site, policy.Window(), client, buckets...)
	if err == nil && wait > 0 {
		return &RateLimitError{RetryAfter: wait}
	}
	return err
}
