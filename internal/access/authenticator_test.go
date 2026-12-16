package access

import (
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"

	"github.com/RCooLeR/kit/webauth"
	"github.com/google/uuid"
)

func TestAuthenticatorSetupScopeAndLifetime(t *testing.T) {
	keyBytes := make([]byte, 32)
	rand.Read(keyBytes)
	key, err := ParseAuthenticatorKey(base64.StdEncoding.EncodeToString(keyBytes) + "\n")
	if err != nil {
		t.Fatal(err)
	}
	site, user := uuid.New(), uuid.New()
	now := time.Unix(1800000000, 0)
	secret, err := webauth.NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	token := key.setupToken(site, user, 4, secret, now)
	if got, err := key.openSetup(site, user, 4, token, now.Add(9*time.Minute)); err != nil || got != secret {
		t.Fatal("valid setup was rejected")
	}
	for _, elapsed := range []time.Duration{10 * time.Minute, 11 * time.Minute} {
		if _, err := key.openSetup(site, user, 4, token, now.Add(elapsed)); err != ErrAuthenticatorSetupExpired {
			t.Fatalf("setup after %v: got %v, want expired", elapsed, err)
		}
	}
	for _, tc := range []struct {
		name       string
		site, user uuid.UUID
		version    int64
		at         time.Time
	}{
		{"different site", uuid.New(), user, 4, now},
		{"different user", site, uuid.New(), 4, now},
		{"credentials changed", site, user, 5, now},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := key.openSetup(tc.site, tc.user, tc.version, token, tc.at); err != ErrCredentials {
				t.Fatal("setup unexpectedly accepted")
			}
		})
	}
	// A durable seed ciphertext is never a valid enrollment ticket, or vice versa.
	durable := key.aead.Seal(nil, nil, []byte(secret), authenticatorBinding(site, user))
	if _, err := key.openSetup(site, user, 4, base64.RawURLEncoding.EncodeToString(durable), now); err != ErrCredentials {
		t.Fatal("durable seed used for enrollment")
	}
	encoded, _ := base64.RawURLEncoding.DecodeString(token)
	if _, err := key.aead.Open(nil, nil, encoded, authenticatorBinding(site, user)); err == nil {
		t.Fatal("setup ticket used for sign-in")
	}
	encoded[len(encoded)-1] ^= 1
	if _, err := key.openSetup(site, user, 4, base64.RawURLEncoding.EncodeToString(encoded), now); err != ErrCredentials {
		t.Fatal("modified setup accepted")
	}
}
