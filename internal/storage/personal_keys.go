package storage

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/RCooLeR/kit/webauth"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/machineops"
)

const (
	PersonalKeyPolicyVersion             = 1
	PersonalKeyMaxLifetime               = 90 * 24 * time.Hour
	PersonalKeyMaxConfigurableLifetime   = 365 * 24 * time.Hour
	PersonalKeyRetention                 = 90 * 24 * time.Hour
	PersonalKeyOwnerLimit                = 25
	PersonalKeySiteLimit                 = 1000
	PersonalKeyOwnerRetainedLimit        = 250
	PersonalKeySiteRetainedLimit         = 10000
	PersonalKeyLifecycleEventLimit       = 2000
	PersonalKeyRequestEventLimit         = 8000
	PersonalKeyLastUseInterval           = time.Minute
	PersonalKeyMaxVersion          int64 = 9007199254740991
	// The machine operations that read, save and list the history of one article.
	PersonalKeyArticle = "article"
	PersonalKeySave    = "save"
	PersonalKeyHistory = "history"
)

var ErrPersonalKeyQuota = errors.New("personal integration key quota reached")
var ErrPersonalKeyExpired = errors.New("personal integration key is not active")

// PersonalKeyPolicy is what a key may do: a subset of its owner's capabilities,
// optionally narrowed to one language, until it expires. The owner's current
// grant still applies on every request.
type PersonalKeyPolicy struct {
	Capabilities []string  `json:"capabilities"`
	Locale       string    `json:"locale,omitempty"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// PersonalKeyMetadata contains no secret, digest or private account data.
type PersonalKeyMetadata struct {
	ID         uuid.UUID         `json:"id"`
	OwnerID    uuid.UUID         `json:"owner_id"`
	Name       string            `json:"name"`
	Version    int64             `json:"version"`
	Status     string            `json:"status"`
	Policy     PersonalKeyPolicy `json:"policy"`
	CreatedAt  time.Time         `json:"created_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
	RevokedAt  *time.Time        `json:"revoked_at,omitempty"`
	LastUsedAt *time.Time        `json:"last_used_at,omitempty"`
}

// IssuedPersonalKey is returned once after a committed create/rotation.
// An error always returns its zero value. Never log or persist Credential.
type IssuedPersonalKey struct {
	Release    PersonalKeyRelease  `json:"-"`
	Key        PersonalKeyMetadata `json:"key"`
	Credential string              `json:"credential"`
}

type personalKeyPolicy struct {
	capabilities RoleCapabilities
	locale       string
	expires      time.Time
}

func normalizePersonalKeyPolicy(in PersonalKeyPolicy, now time.Time) (personalKeyPolicy, error) {
	return normalizePersonalKeyPolicyWithMax(in, now, PersonalKeyMaxLifetime)
}

func normalizePersonalKeyPolicyWithMax(in PersonalKeyPolicy, now time.Time, maxLifetime time.Duration) (personalKeyPolicy, error) {
	if maxLifetime <= 0 {
		maxLifetime = PersonalKeyMaxLifetime
	}
	capabilities, err := parseRoleCapabilities(in.Capabilities)
	// A key works in areas; connecting agents is never delegated to one.
	if err != nil || capabilities == 0 || capabilities&^areaCapabilities != 0 || in.ExpiresAt.IsZero() {
		return personalKeyPolicy{}, ErrInvalid
	}
	out := personalKeyPolicy{capabilities: capabilities, locale: in.Locale, expires: in.ExpiresAt.UTC().Truncate(time.Microsecond)}
	if out.locale != "" {
		canonical, err := CanonicalLocale(out.locale)
		// A key narrowed to a language carries language-scoped capabilities plus
		// media (enforced under garden/language/ownership media limits).
		if err != nil || canonical != out.locale || capabilities&^(languageCapabilities|capMedia) != 0 {
			return personalKeyPolicy{}, ErrInvalid
		}
	}
	if !now.Before(out.expires) || out.expires.After(now.Add(maxLifetime)) {
		return personalKeyPolicy{}, ErrInvalid
	}
	return out, nil
}

func (p personalKeyPolicy) public() PersonalKeyPolicy {
	return PersonalKeyPolicy{Capabilities: capabilityNames(p.capabilities), Locale: p.locale, ExpiresAt: p.expires}
}

// allows reports whether the key holds the operation's capability. The owner's
// grant and the operation's target are checked separately.
func (p personalKeyPolicy) allows(operation string) bool {
	definition, ok := machineops.Lookup(operation)
	return ok && holdsOperation(p.capabilities, definition)
}
func (p personalKeyPolicy) covers(status ContentStatus) bool {
	return p.locale == "" || p.locale == status.Locale
}
func (p personalKeyPolicy) reduces(old personalKeyPolicy) bool {
	return p.capabilities&^old.capabilities == 0 && (old.locale == "" || p.locale == old.locale) && !p.expires.After(old.expires)
}
func validPersonalKeyName(name string) bool {
	return name != "" && len(name) <= 320 && utf8.ValidString(name) && utf8.RuneCountInString(name) <= 80 && strings.TrimSpace(name) == name && strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || r == 0x2028 || r == 0x2029 }) < 0
}

// ParsePersonalKeyCredential uses the fixed UUID boundary: '_' is valid inside
// the base64url secret. Kit hashes the encoded secret string, not decoded bytes
// or the full ppk1 credential. The raw secret is never returned here.
func ParsePersonalKeyCredential(raw string) (uuid.UUID, [32]byte, error) {
	if len(raw) != 85 || !strings.HasPrefix(raw, "ppk1_") || raw[41] != '_' {
		return uuid.Nil, [32]byte{}, ErrEditorialCredentials
	}
	id, err := uuid.Parse(raw[5:41])
	if err != nil || id == uuid.Nil || id.String() != raw[5:41] {
		return uuid.Nil, [32]byte{}, ErrEditorialCredentials
	}
	secret := raw[42:]
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(secret)
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != secret {
		return uuid.Nil, [32]byte{}, ErrEditorialCredentials
	}
	var digest [32]byte
	copy(digest[:], webauth.HashToken(secret))
	return id, digest, nil
}
func newPersonalKeyCredential(id uuid.UUID) (string, []byte, error) {
	plain, digest, err := webauth.NewToken()
	if err != nil {
		return "", nil, err
	}
	return "ppk1_" + id.String() + "_" + plain, slices.Clone(digest), nil
}
