package downloads

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// SignedLinkMaxTTL bounds how long a browser-clickable signed download link
// stays valid, independently of the underlying grant's lifetime.
const SignedLinkMaxTTL = 15 * time.Minute

const signedLinkPayloadBytes = 8 + sha256.Size + sha256.Size

// SignedLinkPath builds the relative URL path for a short-lived normal-link
// (<a href>) gated download without exposing the raw bearer token.
func SignedLinkPath(grantID uuid.UUID, ticket string) string {
	return PathPrefix + grantID.String() + "/link?t=" + ticket
}

// SignGrantLink seals a grant's bearer token into a short-lived, site- and
// grant-bound, authenticated URL ticket. The raw token is masked with a
// per-ticket keystream before MACing so it never appears verbatim in URLs,
// browser history, or server access logs.
func SignGrantLink(key []byte, siteID, grantID uuid.UUID, token string, expires time.Time) (string, error) {
	if len(key) < 32 || len(key) > 256 || siteID == uuid.Nil || grantID == uuid.Nil || expires.IsZero() {
		return "", storage.ErrInvalid
	}
	if len(token) != grantEncoding.EncodedLen(sha256.Size) {
		return "", storage.ErrInvalid
	}
	rawToken, err := grantEncoding.DecodeString(token)
	if err != nil || len(rawToken) != sha256.Size {
		return "", storage.ErrInvalid
	}
	var expBytes [8]byte
	binary.BigEndian.PutUint64(expBytes[:], uint64(expires.UTC().Unix()))

	mask := signedLinkMask(key, siteID, grantID, expBytes[:])
	var payload [signedLinkPayloadBytes]byte
	copy(payload[0:8], expBytes[:])
	for i := range sha256.Size {
		payload[8+i] = rawToken[i] ^ mask[i]
	}
	mac := signedLinkMAC(key, siteID, grantID, payload[0:8+sha256.Size])
	copy(payload[8+sha256.Size:], mac)
	return grantEncoding.EncodeToString(payload[:]), nil
}

// VerifyGrantLink authenticates a signed download link ticket, checks its
// expiry against now, and recovers the grant's bearer token for entitlement
// verification.
func VerifyGrantLink(key []byte, siteID, grantID uuid.UUID, ticket string, now time.Time) (token string, expires time.Time, ok bool) {
	if len(key) < 32 || len(key) > 256 || siteID == uuid.Nil || grantID == uuid.Nil {
		return "", time.Time{}, false
	}
	if len(ticket) != grantEncoding.EncodedLen(signedLinkPayloadBytes) {
		return "", time.Time{}, false
	}
	payload, err := grantEncoding.DecodeString(ticket)
	if err != nil || len(payload) != signedLinkPayloadBytes {
		return "", time.Time{}, false
	}
	expectedMAC := signedLinkMAC(key, siteID, grantID, payload[0:8+sha256.Size])
	if !hmac.Equal(payload[8+sha256.Size:], expectedMAC) {
		return "", time.Time{}, false
	}
	expUnix := int64(binary.BigEndian.Uint64(payload[0:8]))
	expires = time.Unix(expUnix, 0).UTC()
	if !now.UTC().Before(expires) {
		return "", time.Time{}, false
	}
	mask := signedLinkMask(key, siteID, grantID, payload[0:8])
	var rawToken [sha256.Size]byte
	for i := range sha256.Size {
		rawToken[i] = payload[8+i] ^ mask[i]
	}
	return grantEncoding.EncodeToString(rawToken[:]), expires, true
}

func signedLinkMask(key []byte, siteID, grantID uuid.UUID, expBytes []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("pressprout-download-link-enc-v1\x00"))
	h.Write(siteID[:])
	h.Write(grantID[:])
	h.Write(expBytes)
	return h.Sum(nil)
}

func signedLinkMAC(key []byte, siteID, grantID uuid.UUID, body []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("pressprout-download-link-mac-v1\x00"))
	h.Write(siteID[:])
	h.Write(grantID[:])
	h.Write(body)
	return h.Sum(nil)
}
