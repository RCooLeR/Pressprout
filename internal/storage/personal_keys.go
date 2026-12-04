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
	"pressprout/internal/machineops"
)

const (
	PersonalKeyPolicyVersion             = 1
	PersonalKeyMaxLifetime               = 90 * 24 * time.Hour
	PersonalKeyRetention                 = 90 * 24 * time.Hour
	PersonalKeyOwnerLimit                = 25
	PersonalKeySiteLimit                 = 1000
	PersonalKeyOwnerRetainedLimit        = 250
	PersonalKeySiteRetainedLimit         = 10000
	PersonalKeyLifecycleEventLimit       = 2000
	PersonalKeyRequestEventLimit         = 8000
	PersonalKeyLastUseInterval           = time.Minute
	PersonalKeyMaxVersion          int64 = 9007199254740991
	PersonalKeyArticle                   = "article"
	PersonalKeySave                      = "save"
	PersonalKeyHistory                   = "history"
)

var ErrPersonalKeyQuota = errors.New("personal integration key quota reached")
var ErrPersonalKeyExpired = errors.New("personal integration key is not active")

type PersonalKeyScope struct {
	Locale    string     `json:"locale,omitempty"`
	TypeID    *uuid.UUID `json:"type_id,omitempty"`
	ContentID *uuid.UUID `json:"content_id,omitempty"`
}

type PersonalKeyPolicy struct {
	Operations []string         `json:"operations"`
	Scope      PersonalKeyScope `json:"scope"`
	ExpiresAt  time.Time        `json:"expires_at"`
}

// PersonalKeyMetadata contains no secret, digest or private account data.
type PersonalKeyMetadata struct {
	OperationVersions map[string]int    `json:"operation_versions,omitempty"`
	ID                uuid.UUID         `json:"id"`
	OwnerID           uuid.UUID         `json:"owner_id"`
	Name              string            `json:"name"`
	Version           int64             `json:"version"`
	Status            string            `json:"status"`
	Policy            PersonalKeyPolicy `json:"policy"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`
	RevokedAt         *time.Time        `json:"revoked_at,omitempty"`
	LastUsedAt        *time.Time        `json:"last_used_at,omitempty"`
}

// IssuedPersonalKey is returned once after a committed create/rotation.
// An error always returns its zero value. Never log or persist Credential.
type IssuedPersonalKey struct {
	Release    PersonalKeyRelease  `json:"-"`
	Key        PersonalKeyMetadata `json:"key"`
	Credential string              `json:"credential"`
}

type personalKeyPolicy struct {
	operations   machineops.Set
	locale       string
	typ, content uuid.UUID
	expires      time.Time
}

func policyOperations(operations machineops.Set) []string {
	result := []string{}
	// Keep published legacy presentation order; the immutable set itself is sorted.
	for _, id := range []string{PersonalKeyArticle, PersonalKeySave, PersonalKeyHistory} {
		if operations.ContainsID(id) {
			result = append(result, id)
		}
	}
	for _, id := range operations.IDs() {
		if id != PersonalKeyArticle && id != PersonalKeySave && id != PersonalKeyHistory {
			result = append(result, id)
		}
	}
	return result
}

func normalizePersonalKeyPolicy(in PersonalKeyPolicy, now time.Time) (personalKeyPolicy, error) {
	if len(in.Operations) < 1 || len(in.Operations) > machineops.MaxOperations || in.ExpiresAt.IsZero() {
		return personalKeyPolicy{}, ErrInvalid
	}
	out := personalKeyPolicy{locale: in.Scope.Locale, expires: in.ExpiresAt.UTC().Truncate(time.Microsecond)}
	var err error
	out.operations, err = machineops.New(in.Operations)
	if err != nil {
		return personalKeyPolicy{}, ErrInvalid
	}
	// Native authoring reads before save. Do not advertise write-only permission.
	if out.operations.Has(PersonalKeySave) && !out.operations.Has(PersonalKeyArticle) {
		return personalKeyPolicy{}, ErrInvalid
	}
	if out.locale != "" {
		canonical, err := CanonicalLocale(out.locale)
		if err != nil || canonical != out.locale {
			return personalKeyPolicy{}, ErrInvalid
		}
	}
	if in.Scope.TypeID != nil {
		if *in.Scope.TypeID == uuid.Nil {
			return personalKeyPolicy{}, ErrInvalid
		}
		out.typ = *in.Scope.TypeID
	}
	if in.Scope.ContentID != nil {
		if *in.Scope.ContentID == uuid.Nil {
			return personalKeyPolicy{}, ErrInvalid
		}
		out.content = *in.Scope.ContentID
	}
	if out.operations.Has("createTranslation") && (out.locale != "" || out.content != uuid.Nil) {
		return personalKeyPolicy{}, ErrInvalid
	}
	if out.operations.Has("listTaxonomyTerms") && (out.typ != uuid.Nil || out.content != uuid.Nil) {
		return personalKeyPolicy{}, ErrInvalid
	}
	if out.operations.Has("createDraft") && out.content != uuid.Nil {
		return personalKeyPolicy{}, ErrInvalid
	}
	if (out.operations.Has("listFormSubmissions") || out.operations.Has("getFormSubmission") || out.operations.Has("createDraftFromFormSubmission")) && out.content != uuid.Nil {
		return personalKeyPolicy{}, ErrInvalid
	}
	for _, id := range out.operations.IDs() {
		definition, _ := machineops.Lookup(id)
		if definition.ScopeKind == "site" && (out.locale != "" || out.typ != uuid.Nil || out.content != uuid.Nil) {
			return personalKeyPolicy{}, ErrInvalid
		}
	}
	if !now.Before(out.expires) || out.expires.After(now.Add(PersonalKeyMaxLifetime)) {
		return personalKeyPolicy{}, ErrInvalid
	}
	return out, nil
}

func (p personalKeyPolicy) public() PersonalKeyPolicy {
	out := PersonalKeyPolicy{Operations: policyOperations(p.operations), Scope: PersonalKeyScope{Locale: p.locale}, ExpiresAt: p.expires}
	if p.typ != uuid.Nil {
		out.Scope.TypeID = new(p.typ)
	}
	if p.content != uuid.Nil {
		out.Scope.ContentID = new(p.content)
	}
	return out
}
func (p personalKeyPolicy) allows(operation string) bool {
	return p.operations.Has(operation) && (operation != PersonalKeySave || p.operations.Has(PersonalKeyArticle))
}
func (p personalKeyPolicy) covers(status ContentStatus) bool {
	return (p.locale == "" || p.locale == status.Locale) && (p.typ == uuid.Nil || p.typ == status.TypeID) && (p.content == uuid.Nil || p.content == status.ContentID)
}
func (p personalKeyPolicy) reduces(old personalKeyPolicy) bool {
	return p.operations.IsSubsetOf(old.operations) && (old.locale == "" || p.locale == old.locale) && (old.typ == uuid.Nil || p.typ == old.typ) && (old.content == uuid.Nil || p.content == old.content) && !p.expires.After(old.expires)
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
