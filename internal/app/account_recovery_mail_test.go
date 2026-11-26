package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestAccountRecoveryMailCLIConfiguration(t *testing.T) {
	site := []string{"--site-id", uuid.NewString()}
	serve := append([]string{"serve", "--host-id", uuid.NewString(), "--admin-origin", "https://admin.example.test"}, site...)
	worker := append([]string{"worker", "--once", "--smtp-addr", "smtp.example.test:587"}, site...)
	drain := append([]string{"mail", "drain", "--smtp-addr", "smtp.example.test:587"}, site...)
	keyFile := filepath.Join(t.TempDir(), "secret-file")
	const badKey = "malformed key fixture"
	if err := os.WriteFile(keyFile, []byte(badKey), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name    string
		command []string
		flags   []string
		want    string
	}{
		{"serve requires sender", serve, []string{"--account-recovery-key-file", keyFile}, "account recovery requires admin-origin"},
		{"serve requires key", serve, []string{"--account-recovery-from", "admin@example.test"}, "account recovery requires admin-origin"},
		{"serve validates key", serve, []string{"--account-recovery-from", "admin@example.test", "--account-recovery-key-file", keyFile}, "64 hexadecimal characters"},
		{"worker validates key", worker, []string{"--account-recovery-key-file", keyFile}, "64 hexadecimal characters"},
		{"mail drain validates key", drain, []string{"--account-recovery-key-file", keyFile}, "64 hexadecimal characters"},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := append(append([]string{"pressprout"}, test.command...), test.flags...)
			err := Run(t.Context(), args, io.Discard)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected account recovery configuration error %q, got %v", test.want, err)
			}
			if strings.Contains(err.Error(), keyFile) || strings.Contains(err.Error(), badKey) {
				t.Fatal("account recovery configuration error exposed key file details")
			}
		})
	}
}
