package access

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func sha1Upper(s string) string {
	sum := sha1.Sum([]byte(s))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func TestParseAndLoadBreachedPasswords(t *testing.T) {
	pwA := "correct-horse-battery-staple"
	pwB := "another-very-known-breached-password"
	pwClean := "unique-unbreached-passphrase-2026!"

	content := "\xef\xbb\xbf# HIBP offline sample\r\n" +
		"\r\n" +
		sha1Upper(pwB) + ":42\r\n" +
		"  " + strings.ToLower(sha1Upper(pwA)) + "  \n" +
		sha1Upper(pwB) + ":99\n"

	dir := t.TempDir()
	path := filepath.Join(dir, "hibp.txt")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	list, err := LoadBreachedPasswords(path)
	if err != nil {
		t.Fatalf("LoadBreachedPasswords failed: %v", err)
	}
	if list.Count() != 2 {
		t.Fatalf("Count() = %d, want 2 (deduplicated)", list.Count())
	}
	if !list.Contains(pwA) || !list.Contains(pwB) {
		t.Fatal("expected breached passwords to match")
	}
	if list.Contains(pwClean) {
		t.Fatal("clean password falsely matched")
	}
	if !list.ContainsHash(sha1Upper(pwA)) || list.ContainsHash("not-a-hash") {
		t.Fatal("ContainsHash mismatch")
	}

	var nilList *BreachedPasswords
	if nilList.Count() != 0 || nilList.Contains(pwA) || nilList.ContainsHash(sha1Upper(pwA)) {
		t.Fatal("nil BreachedPasswords must report empty and never match")
	}

	for _, bad := range []string{
		"1234",
		strings.Repeat("z", 40) + ":1",
		strings.Repeat("a", 39) + ":5",
	} {
		if _, err := ParseBreachedPasswords(strings.NewReader(bad)); err == nil {
			t.Errorf("ParseBreachedPasswords(%q) succeeded, want error", bad)
		}
	}

	if _, err := LoadBreachedPasswords(filepath.Join(dir, "missing.txt")); err == nil {
		t.Fatal("expected error for missing breached passwords file")
	}
}

func TestServiceRejectsBreachedAccountPasswords(t *testing.T) {
	breached := "known-compromised-long-passphrase"
	list, err := ParseBreachedPasswords(strings.NewReader(sha1Upper(breached) + ":12345\n"))
	if err != nil {
		t.Fatal(err)
	}

	svc := New(nil, WithBreachedPasswords(list))
	siteID := uuid.New()
	userID := uuid.New()
	principal := Principal{SiteID: siteID, UserID: userID, Username: "alice"}
	authority := storage.EditorialAuthority{SiteID: siteID, ActorID: userID}

	if _, err := svc.CreateUser(t.Context(), siteID, "alice", breached, Admin, "", false); !errors.Is(err, ErrPasswordBreached) {
		t.Fatalf("CreateUser err = %v, want ErrPasswordBreached", err)
	}
	if err := svc.RecoverUser(t.Context(), siteID, "alice", breached); !errors.Is(err, ErrPasswordBreached) {
		t.Fatalf("RecoverUser err = %v, want ErrPasswordBreached", err)
	}
	if err := svc.ChangePassword(t.Context(), principal, "old-password-12345", breached, "127.0.0.1"); !errors.Is(err, ErrPasswordBreached) {
		t.Fatalf("ChangePassword err = %v, want ErrPasswordBreached", err)
	}
	if _, err := svc.CreateManagedUser(t.Context(), authority, "bob", breached, Editor, ""); !errors.Is(err, ErrPasswordBreached) {
		t.Fatalf("CreateManagedUser err = %v, want ErrPasswordBreached", err)
	}
	if _, err := svc.CreateManagedUserWithGrants(t.Context(), authority, "bob", breached, nil); !errors.Is(err, ErrPasswordBreached) {
		t.Fatalf("CreateManagedUserWithGrants err = %v, want ErrPasswordBreached", err)
	}

	// Short passwords still return ErrPassword before breached check.
	if err := svc.ChangePassword(t.Context(), principal, "old-password-12345", "short", "127.0.0.1"); !errors.Is(err, ErrPassword) {
		t.Fatalf("ChangePassword short err = %v, want ErrPassword", err)
	}

	// Process-wide SetBreachedPasswords works for services created without explicit option.
	t.Cleanup(func() { SetBreachedPasswords(nil) })
	SetBreachedPasswords(list)
	defaultSvc := New(nil)
	if err := defaultSvc.RecoverUser(t.Context(), siteID, "alice", breached); !errors.Is(err, ErrPasswordBreached) {
		t.Fatalf("default Service with SetBreachedPasswords err = %v, want ErrPasswordBreached", err)
	}
}
