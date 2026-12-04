package app

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestDirectMailExplicitSMTPValidation(t *testing.T) {
	for _, name := range []string{"ADDR", "MODE", "USERNAME", "PASSWORD_FILE", "ALLOW_LOCAL_PLAINTEXT", "ROUTES_FILE"} {
		key := "PRESSPROUT_SMTP_" + name
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		args    []string
		message string
	}{
		{[]string{"--smtp-username", "fixture"}, "SMTP host and port"},
		{[]string{"--smtp-mode", "starttls"}, "SMTP host and port"},
		{[]string{"--smtp-password-file", "missing-fixture-password"}, "read SMTP password file"},
		{[]string{"--smtp-allow-local-plaintext"}, "SMTP host and port"},
	} {
		args := append([]string{"pressprout", "worker", "--once"}, tc.args...)
		if err := Run(t.Context(), args, io.Discard); err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Fatalf("partial explicit SMTP %s must not activate direct mail: %v", tc.args[0], err)
		}
	}
	// An explicitly requested invalid SMTP route must fail before the DB is
	// opened; it must never silently select automatic delivery instead.
	err := Run(t.Context(), []string{"pressprout", "worker", "--once", "--smtp-addr", "invalid"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "SMTP host and port") {
		t.Fatalf("invalid explicit SMTP was not rejected: %v", err)
	}
	err = Run(t.Context(), []string{"pressprout", "worker", "--once", "--smtp-routes-file", "nonexistent.json", "--smtp-addr", "smtp.example.test:587"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "configure either") {
		t.Fatalf("mixed explicit routes were not rejected: %v", err)
	}
}

func TestDirectMailDeprecatedLocalFallbackOption(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  string
		args []string
	}{
		{name: "flag enabled", args: []string{"--mail-local-fallback"}},
		{name: "flag disabled", args: []string{"--mail-local-fallback=false"}},
		{name: "environment enabled", env: "true"},
		{name: "environment disabled", env: "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PRESSPROUT_MAIL_LOCAL_FALLBACK", tc.env)
			args := append([]string{"pressprout", "worker", "--once"}, tc.args...)
			args = append(args, "--smtp-addr", "invalid")
			err := Run(t.Context(), args, io.Discard)
			if err == nil || !strings.Contains(err.Error(), "SMTP host and port") {
				t.Fatalf("deprecated option must parse and preserve explicit SMTP validation: %v", err)
			}
		})
	}
}

func TestDirectMailWorkerHelp(t *testing.T) {
	var output bytes.Buffer
	if err := Run(t.Context(), []string{"pressprout", "worker", "--help"}, &output); err != nil {
		t.Fatal(err)
	}
	help := output.String()
	if strings.Contains(help, "--mail-local-fallback") || strings.Contains(help, "PRESSPROUT_MAIL_LOCAL_FALLBACK") {
		t.Fatal("obsolete local fallback flag remains in worker help")
	}
	if !strings.Contains(strings.ToLower(help), "direct") {
		t.Fatal("worker help does not describe automatic direct delivery")
	}
}
