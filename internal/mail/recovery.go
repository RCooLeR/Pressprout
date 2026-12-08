package mail

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// RecoveryAction marks password reset intents whose bodies are encrypted.
const RecoveryAction = "account.password_reset"

// RecoveryEmailAction marks recovery address confirmations, whose bodies carry
// a single-use link and are encrypted like password reset mail.
const RecoveryEmailAction = "account.recovery_email_confirm"

// sealedAction reports whether intents of this action carry an encrypted body.
func sealedAction(action string) bool {
	return action == RecoveryAction || action == RecoveryEmailAction
}

const recoveryEnvelope = "pressprout-recovery-v1:"

var errRecoveryBody = errors.New("invalid password recovery mail body")

// RecoveryKey authenticates password reset mail envelopes queued in storage.
type RecoveryKey struct {
	aead cipher.AEAD
}

// LoadRecoveryKey reads 32 random bytes encoded as 64 hexadecimal characters.
// The file may end with a single LF or CRLF.
func LoadRecoveryKey(path string) (*RecoveryKey, error) {
	data, err := readRouteFile(path, 66)
	if err != nil {
		return nil, errors.New("read account recovery key file")
	}
	defer clear(data)
	value := bytes.TrimSuffix(data, []byte("\n"))
	if len(value) != len(data) {
		value = bytes.TrimSuffix(value, []byte("\r"))
	}
	var raw [32]byte
	if len(value) != hex.EncodedLen(len(raw)) {
		return nil, errors.New("account recovery key file must contain 64 hexadecimal characters")
	}
	defer clear(raw[:])
	if _, err = hex.Decode(raw[:], value); err != nil {
		return nil, errors.New("account recovery key file must contain 64 hexadecimal characters")
	}
	derive := hmac.New(sha256.New, raw[:])
	derive.Write([]byte("Pressprout password recovery mail v1"))
	key := derive.Sum(nil)
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errors.New("initialize account recovery key")
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, errors.New("initialize account recovery key")
	}
	return &RecoveryKey{aead: aead}, nil
}

// Seal encrypts a password reset body for the specified site, sender and recipient.
func (k *RecoveryKey) Seal(siteID uuid.UUID, from, to, body string) (string, error) {
	return k.SealFor(RecoveryAction, siteID, from, to, body)
}

// SealFor encrypts a body of a sealed action (password reset or recovery
// address confirmation) for the specified site, sender and recipient.
func (k *RecoveryKey) SealFor(action string, siteID uuid.UUID, from, to, body string) (string, error) {
	if k == nil || k.aead == nil || !sealedAction(action) || siteID == uuid.Nil || !storage.ValidMailAddress(from) || !storage.ValidMailAddress(to) ||
		len(body) == 0 || len(recoveryEnvelope)+base64.RawURLEncoding.EncodedLen(len(body)+k.aead.Overhead()) > storage.MaxMailBodyBytes {
		return "", errRecoveryBody
	}
	sealed := k.aead.Seal(nil, nil, []byte(body), recoveryMailAAD(action, siteID, from, to))
	return recoveryEnvelope + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (k *RecoveryKey) open(in storage.MailIntent) (string, error) {
	encoded, ok := strings.CutPrefix(in.Body, recoveryEnvelope)
	if !ok || k == nil || k.aead == nil || !sealedAction(in.Action) || len(in.Body) > storage.MaxMailBodyBytes {
		return "", errRecoveryBody
	}
	sealed, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return "", errRecoveryBody
	}
	plaintext, err := k.aead.Open(nil, nil, sealed, recoveryMailAAD(in.Action, in.SiteID, in.From, in.To))
	if err != nil {
		return "", errRecoveryBody
	}
	return string(plaintext), nil
}

func recoveryMailAAD(action string, siteID uuid.UUID, from, to string) []byte {
	// Bare mailboxes contain no NUL, so the boundaries are unambiguous. The
	// action keeps a sealed body from being replayed as another kind of mail.
	return []byte(recoveryEnvelope + action + "\x00" + siteID.String() + "\x00" + from + "\x00" + to)
}
