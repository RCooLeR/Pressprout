package access

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
	"time"

	"github.com/RCooLeR/kit/webauth"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

var (
	ErrAuthenticatorSetupExpired = errors.New("authenticator setup expired")
	ErrAuthenticatorRequired     = errors.New("authenticator code required")
	ErrAuthenticatorUnavailable  = errors.New("authenticator key unavailable")
)

// AuthenticatorKey protects seeds in the database and backups with a key shared by the installation’s replicas.
// A second key derived from it digests recovery codes, so a copied database cannot test guesses offline.
type AuthenticatorKey struct {
	aead       cipher.AEAD
	codesKey   [32]byte
	subkeyBase [32]byte
}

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
	key := &AuthenticatorKey{aead: a}
	mac := hmac.New(sha256.New, raw)
	mac.Write([]byte("github.com/RCooLeR/Pressprout/recovery-codes/v1"))
	copy(key.codesKey[:], mac.Sum(nil))
	sub := hmac.New(sha256.New, raw)
	sub.Write([]byte("github.com/RCooLeR/Pressprout/subkeys/v1"))
	copy(key.subkeyBase[:], sub.Sum(nil))
	return key, nil
}

// DeriveAEAD returns a domain-separated AES-256-GCM cipher derived from the installation key.
func (k *AuthenticatorKey) DeriveAEAD(purpose string) (cipher.AEAD, error) {
	if k == nil || purpose == "" {
		return nil, ErrAuthenticatorUnavailable
	}
	mac := hmac.New(sha256.New, k.subkeyBase[:])
	mac.Write([]byte(purpose))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// Bind ciphertext to both identities so a copied factor cannot authenticate a different account.
func authenticatorBinding(site, user uuid.UUID) []byte {
	return append(append([]byte("github.com/RCooLeR/Pressprout/totp/v1:"), site[:]...), user[:]...)
}

// AuthenticatorStatus reports this member's enrollment and whether the server has its installation key.
// RecoveryCodesRemaining counts the holder's unused recovery codes.
func (s *Service) RecoveryCodesRemaining(ctx context.Context, p Principal) (int, error) {
	return s.store.UserRecoveryCodesRemaining(ctx, p.SiteID, p.UserID)
}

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

func (k *AuthenticatorKey) openSetup(site, user uuid.UUID, version int64, token string, now time.Time) (string, error) {
	if len(token) > 256 {
		return "", ErrCredentials
	}
	ciphertext, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil {
		return "", ErrCredentials
	}
	payload, err := k.aead.Open(nil, nil, ciphertext, append(authenticatorBinding(site, user), "/setup"...))
	if err != nil || len(payload) != 48 || binary.BigEndian.Uint64(payload[8:16]) != uint64(version) {
		return "", ErrCredentials
	}
	if binary.BigEndian.Uint64(payload[:8]) <= uint64(now.Unix()) {
		return "", ErrAuthenticatorSetupExpired
	}
	return string(payload[16:]), nil
}

// EnableAuthenticator rechecks the current password before consuming the enrollment step.
// It returns the authenticator's recovery codes, which are shown once and never stored.
func (s *Service) EnableAuthenticator(ctx context.Context, p Principal, password, setupToken, code, client string) ([]string, error) {
	if s.authenticator == nil {
		return nil, ErrAuthenticatorUnavailable
	}
	account, err := s.verifyLocalPassword(ctx, p.SiteID, p.Username, password, client)
	if err != nil {
		return nil, err
	}
	if account.UserID != p.UserID {
		return nil, ErrCredentials
	}
	now := s.now().UTC()
	secret, err := s.authenticator.openSetup(p.SiteID, p.UserID, account.Version, setupToken, now)
	if err != nil {
		return nil, err
	}
	counter, ok := webauth.MatchTOTP(secret, code, now)
	if !ok {
		return nil, ErrCredentials
	}
	codes, digests := s.authenticator.newRecoveryCodes(p.SiteID, p.UserID)
	sealed := s.authenticator.aead.Seal(nil, nil, []byte(secret), authenticatorBinding(p.SiteID, p.UserID))
	if err := s.store.EnableUserTOTP(ctx, p.SiteID, p.UserID, account.Version, sealed, counter, digests); err != nil {
		return nil, err
	}
	return codes, nil
}

// ReplaceRecoveryCodes gives the holder new recovery codes after checking the
// password and a fresh authenticator code. The old codes stop working.
func (s *Service) ReplaceRecoveryCodes(ctx context.Context, p Principal, password, code, client string) ([]string, error) {
	if s.authenticator == nil {
		return nil, ErrAuthenticatorUnavailable
	}
	account, err := s.verifyHolder(ctx, p, password, client)
	if err != nil {
		return nil, err
	}
	sealed, err := s.store.UserTOTP(ctx, p.SiteID, p.UserID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, ErrNotEnrolled
	}
	if err != nil {
		return nil, err
	}
	secret, err := s.authenticator.aead.Open(nil, nil, sealed, authenticatorBinding(p.SiteID, p.UserID))
	if err != nil {
		return nil, ErrAuthenticatorUnavailable
	}
	counter, ok := webauth.MatchTOTP(string(secret), code, s.now().UTC())
	if !ok {
		return nil, ErrCredentials
	}
	codes, digests := s.authenticator.newRecoveryCodes(p.SiteID, p.UserID)
	if err := credentialChanged(s.store.ReplaceUserRecoveryCodes(ctx, p.SiteID, p.UserID, account.Version, counter, digests)); err != nil {
		return nil, err
	}
	return codes, nil
}

// recoveryAlphabet leaves out letters that read like digits or like each other.
const recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// newRecoveryCodes makes the codes shown to the holder ("xxxxx-xxxxx", about
// 49 bits each) and the digests the store keeps.
func (k *AuthenticatorKey) newRecoveryCodes(site, user uuid.UUID) ([]string, [][sha256.Size]byte) {
	codes := make([]string, 0, storage.RecoveryCodeCount)
	digests := make([][sha256.Size]byte, 0, storage.RecoveryCodeCount)
	seen := map[string]bool{}
	for len(codes) < storage.RecoveryCodeCount {
		code := randomRecoveryCode()
		if seen[code] {
			continue
		}
		seen[code] = true
		normalized, _ := normalizeRecoveryCode(code)
		codes = append(codes, code)
		digests = append(digests, k.recoveryDigest(site, user, normalized))
	}
	return codes, digests
}

// randomRecoveryCode draws ten symbols from the operating system's random
// source, rejecting bytes that would bias the alphabet.
func randomRecoveryCode() string {
	var b strings.Builder
	limit := byte(256 - 256%len(recoveryAlphabet))
	var buffer [32]byte
	for b.Len() < 11 {
		rand.Read(buffer[:])
		for _, value := range buffer {
			if value >= limit || b.Len() == 11 {
				continue
			}
			if b.Len() == 5 {
				b.WriteByte('-')
			}
			b.WriteByte(recoveryAlphabet[int(value)%len(recoveryAlphabet)])
		}
	}
	return b.String()
}

// normalizeRecoveryCode accepts a code as shown, in either case, with or
// without its hyphen and spaces.
func normalizeRecoveryCode(code string) (string, bool) {
	code = strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code)))
	if len(code) != 10 {
		return "", false
	}
	for _, r := range code {
		if !strings.ContainsRune(recoveryAlphabet, r) {
			return "", false
		}
	}
	return code, true
}

func (k *AuthenticatorKey) recoveryDigest(site, user uuid.UUID, normalized string) [sha256.Size]byte {
	mac := hmac.New(sha256.New, k.codesKey[:])
	mac.Write(site[:])
	mac.Write(user[:])
	mac.Write([]byte(normalized))
	var digest [sha256.Size]byte
	copy(digest[:], mac.Sum(nil))
	return digest
}

// SignInWithRecoveryCode spends one recovery code in place of an authenticator
// code. It shares the password attempt budget with every other sign-in.
func (s *Service) SignInWithRecoveryCode(ctx context.Context, site uuid.UUID, username, password, code string, client ...string) (Session, error) {
	account, err := s.verifyLocalPassword(ctx, site, username, password, client...)
	if err != nil {
		return Session{}, err
	}
	if s.authenticator == nil {
		return Session{}, ErrAuthenticatorUnavailable
	}
	normalized, ok := normalizeRecoveryCode(code)
	if !ok {
		return Session{}, ErrCredentials
	}
	digest := s.authenticator.recoveryDigest(site, account.UserID, normalized)
	session, err := s.issueSession(func(token [32]byte, expires time.Time) error {
		_, err := s.store.CreateUserSessionWithRecoveryCode(ctx, site, account.UserID, account.Version, token, expires, digest)
		return err
	})
	if errors.Is(err, storage.ErrNotFound) {
		return Session{}, ErrCredentials
	}
	if err == nil {
		s.settleSignIn(ctx, site, username, client...)
	}
	return session, err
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
		session, err := s.issueSession(func(digest [32]byte, expires time.Time) error {
			return s.store.CreateUserSession(ctx, site, account.UserID, account.Version, digest, expires)
		})
		if err == nil {
			s.settleSignIn(ctx, site, username, client...)
		}
		return session, err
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
	session, err := s.issueSession(func(digest [32]byte, expires time.Time) error {
		return s.store.CreateUserSessionWithTOTP(ctx, site, account.UserID, account.Version, digest, expires, counter)
	})
	if err == nil {
		s.settleSignIn(ctx, site, username, client...)
	}
	return session, err
}
