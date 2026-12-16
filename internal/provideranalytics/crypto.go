package provideranalytics

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
)

const secretBoxPurpose = "github.com/RCooLeR/Pressprout/analytics-secrets/v1"

// SecretBox encrypts and decrypts per-site provider credentials using AES-256-GCM.
type SecretBox struct {
	aead cipher.AEAD
}

// NewSecretBox derives an AES-256-GCM cipher from AuthenticatorKey when configured,
// otherwise loads or generates a 32-byte key in privateFilesDir/analytics-secrets.key.
// Keep the legacy derivation for installations that have neither setting.
func NewSecretBox(authKey *access.AuthenticatorKey, privateFilesDir string) (*SecretBox, error) {
	if authKey != nil {
		aead, err := authKey.DeriveAEAD(secretBoxPurpose)
		if err != nil {
			return nil, err
		}
		return &SecretBox{aead: aead}, nil
	}
	var raw []byte
	if dir := strings.TrimSpace(privateFilesDir); dir != "" {
		var err error
		raw, err = fileSecretKey(dir)
		if err != nil {
			return nil, err
		}
	} else {
		sum := sha256.Sum256([]byte(secretBoxPurpose + ":ephemeral"))
		raw = sum[:]
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &SecretBox{aead: aead}, nil
}

// Publish a fully written key once. Concurrent first starts read the winner's
// file. Never replace a key that cannot be read or decoded.
func fileSecretKey(dir string) ([]byte, error) {
	path := filepath.Join(dir, "analytics-secrets.key")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		var pending *os.File
		pending, err = os.CreateTemp(dir, ".analytics-key-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(pending.Name())
		_, err = pending.WriteString(base64.StdEncoding.EncodeToString(key) + "\n")
		if err == nil {
			err = pending.Sync()
		}
		if err := errors.Join(err, pending.Close()); err != nil {
			return nil, err
		}
		if err := os.Link(pending.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(key) != 32 {
		return nil, errors.New("invalid analytics provider key file")
	}
	return key, nil
}

func secretAAD(siteID uuid.UUID, provider string) []byte {
	return []byte(secretBoxPurpose + ":" + siteID.String() + ":" + provider)
}

// SealJSON marshals v to JSON and encrypts it bound to (siteID, provider).
func (b *SecretBox) SealJSON(siteID uuid.UUID, provider string, v any) ([]byte, error) {
	if b == nil || b.aead == nil {
		return nil, errors.New("analytics secret box unavailable")
	}
	plain, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return b.aead.Seal(nil, nil, plain, secretAAD(siteID, provider)), nil
}

// OpenJSON decrypts ciphertext bound to (siteID, provider) and unmarshals into out.
func (b *SecretBox) OpenJSON(siteID uuid.UUID, provider string, ciphertext []byte, out any) error {
	if len(ciphertext) == 0 {
		return nil
	}
	if b == nil || b.aead == nil {
		return errors.New("analytics secret box unavailable")
	}
	plain, err := b.aead.Open(nil, nil, ciphertext, secretAAD(siteID, provider))
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, out)
}
