package access

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
	"time"

	"github.com/RCooLeR/kit/webauth"
	"github.com/google/uuid"

	"pressprout/internal/storage"
)

var (
	ErrAuthenticatorRequired    = errors.New("authenticator code required")
	ErrAuthenticatorUnavailable = errors.New("authenticator key unavailable")
)

// AuthenticatorKey protects seeds in the database and backups with a key shared by the installation’s replicas.
type AuthenticatorKey struct{ aead cipher.AEAD }

// ParseAuthenticatorKey accepts one base64-encoded, independent AES-256 key.
func ParseAuthenticatorKey(text string) (*AuthenticatorKey, error) {
	text = strings.TrimSuffix(strings.TrimSuffix(text, "\n"), "\r")
	if len(text) != base64.StdEncoding.EncodedLen(32) {
		return nil, errors.New("authenticator key must be a base64-encoded 32-byte key")
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(text)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("authenticator key must be a base64-encoded 32-byte key")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	a, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &AuthenticatorKey{aead: a}, nil
}

// Bind ciphertext to both identities so a copied factor cannot authenticate a different account.
func authenticatorBinding(site, user uuid.UUID) []byte {
	return append(append([]byte("pressprout/totp/v1:"), site[:]...), user[:]...)
}

// AuthenticatorStatus reports this member's enrollment and whether the server has its installation key.
func (s *Service) AuthenticatorStatus(ctx context.Context, p Principal) (enabled, available bool, err error) {
	_, err = s.store.UserTOTP(ctx, p.SiteID, p.UserID)
	if errors.Is(err, storage.ErrNotFound) {
		return false, s.authenticator != nil, nil
	}
	return err == nil, s.authenticator != nil, err
}

// AuthenticatorSetup is returned only to the enrolling member. A setup ticket expires
// after ten minutes; the seed and ticket must never be logged or saved by the browser.
type AuthenticatorSetup struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
	Token  string `json:"setup_token"`
}

func (s *Service) BeginAuthenticator(ctx context.Context, p Principal, issuer string) (AuthenticatorSetup, error) {
	enabled, available, err := s.AuthenticatorStatus(ctx, p)
	if err != nil {
		return AuthenticatorSetup{}, err
	}
	if enabled {
		return AuthenticatorSetup{}, storage.ErrConflict
	}
	if !available {
		return AuthenticatorSetup{}, ErrAuthenticatorUnavailable
	}
	account, err := s.store.SiteUserCredential(ctx, p.SiteID, p.Username)
	if err != nil {
		return AuthenticatorSetup{}, err
	}
	if account.UserID != p.UserID {
		return AuthenticatorSetup{}, ErrCredentials
	}
	secret, err := webauth.NewTOTPSecret()
	if err != nil {
		return AuthenticatorSetup{}, err
	}
	uri, err := webauth.TOTPProvisioningURI(issuer, p.Username, secret)
	if err != nil {
		return AuthenticatorSetup{}, err
	}
	token := s.authenticator.setupToken(p.SiteID, p.UserID, account.Version, secret, s.now())
	return AuthenticatorSetup{Secret: secret, URI: uri, Token: token}, nil
}

// Separate the transient enrollment and durable login ciphertexts even under the same key.
// A credential change invalidates an outstanding setup, including after an operator reset.
func (k *AuthenticatorKey) setupToken(site, user uuid.UUID, version int64, secret string, now time.Time) string {
	payload := binary.BigEndian.AppendUint64(nil, uint64(now.Add(10*time.Minute).Unix()))
	payload = binary.BigEndian.AppendUint64(payload, uint64(version))
	payload = append(payload, secret...)
	ciphertext := k.aead.Seal(nil, nil, payload, append(authenticatorBinding(site, user), "/setup"...))
	return base64.RawURLEncoding.EncodeToString(ciphertext)
}

func (k *AuthenticatorKey) openSetup(site, user uuid.UUID, version int64, token string, now time.Time) (string, bool) {
	if len(token) > 256 {
		return "", false
	}
	ciphertext, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil {
		return "", false
	}
	payload, err := k.aead.Open(nil, nil, ciphertext, append(authenticatorBinding(site, user), "/setup"...))
	if err != nil || len(payload) != 48 || binary.BigEndian.Uint64(payload[:8]) <= uint64(now.Unix()) || binary.BigEndian.Uint64(payload[8:16]) != uint64(version) {
		return "", false
	}
	return string(payload[16:]), true
}

// EnableAuthenticator rechecks the current password before consuming the enrollment step.
func (s *Service) EnableAuthenticator(ctx context.Context, p Principal, password, setupToken, code, client string) error {
	if s.authenticator == nil {
		return ErrAuthenticatorUnavailable
	}
	account, err := s.verifyLocalPassword(ctx, p.SiteID, p.Username, password, client)
	if err != nil {
		return err
	}
	if account.UserID != p.UserID {
		return ErrCredentials
	}
	now := s.now().UTC()
	secret, ok := s.authenticator.openSetup(p.SiteID, p.UserID, account.Version, setupToken, now)
	if !ok {
		return ErrCredentials
	}
	counter, ok := webauth.MatchTOTP(secret, code, now)
	if !ok {
		return ErrCredentials
	}
	sealed := s.authenticator.aead.Seal(nil, nil, []byte(secret), authenticatorBinding(p.SiteID, p.UserID))
	return s.store.EnableUserTOTP(ctx, p.SiteID, p.UserID, account.Version, sealed, counter)
}

// SignInWithAuthenticator uses the same shared password attempt budget for every factor attempt.
// The store checks enrollment again under its account lock before committing a session.
func (s *Service) SignInWithAuthenticator(ctx context.Context, site uuid.UUID, username, password, code string, client ...string) (Session, error) {
	account, err := s.verifyLocalPassword(ctx, site, username, password, client...)
	if err != nil {
		return Session{}, err
	}
	sealed, err := s.store.UserTOTP(ctx, site, account.UserID)
	if errors.Is(err, storage.ErrNotFound) {
		return s.issueSession(func(digest [32]byte, expires time.Time) error {
			return s.store.CreateUserSession(ctx, site, account.UserID, account.Version, digest, expires)
		})
	}
	if err != nil {
		return Session{}, err
	}
	if s.authenticator == nil {
		return Session{}, ErrAuthenticatorUnavailable
	}
	if code == "" {
		return Session{}, ErrAuthenticatorRequired
	}
	secret, err := s.authenticator.aead.Open(nil, nil, sealed, authenticatorBinding(site, account.UserID))
	if err != nil {
		return Session{}, ErrAuthenticatorUnavailable
	}
	counter, ok := webauth.MatchTOTP(string(secret), code, s.now().UTC())
	if !ok {
		return Session{}, ErrCredentials
	}
	return s.issueSession(func(digest [32]byte, expires time.Time) error {
		return s.store.CreateUserSessionWithTOTP(ctx, site, account.UserID, account.Version, digest, expires, counter)
	})
}
