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
// If neither is available (e.g. unit tests), it falls back to an ephemeral in-memory key.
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
		keyPath := filepath.Join(dir, "analytics-secrets.key")
		data, err := os.ReadFile(keyPath)
		if err == nil {
			decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
			if decErr == nil && len(decoded) == 32 {
				raw = decoded
			}
		}
		if len(raw) != 32 {
			raw = make([]byte, 32)
			if _, err := rand.Read(raw); err != nil {
				return nil, err
			}
			if mkErr := os.MkdirAll(dir, 0o700); mkErr == nil {
				encoded := base64.StdEncoding.EncodeToString(raw) + "\n"
				_ = os.WriteFile(keyPath, []byte(encoded), 0o600)
			}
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
