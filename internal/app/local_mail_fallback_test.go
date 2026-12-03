package app

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestLocalMailFallbackRejectsExplicitSMTPConfiguration(t *testing.T) {
	for _, name := range []string{"ADDR", "MODE", "USERNAME", "PASSWORD_FILE", "ALLOW_LOCAL_PLAINTEXT", "ROUTES_FILE"} {
		key := "PRESSPROUT_SMTP_" + name
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PRESSPROUT_MAIL_LOCAL_FALLBACK", "false")
	for _, flags := range [][]string{
		{"--smtp-addr", "smtp.example.test:587"}, {"--smtp-routes-file", "private-routes.json"},
		{"--smtp-mode", "starttls"}, {"--smtp-username", "fixture"}, {"--smtp-password-file", "private-password"}, {"--smtp-allow-local-plaintext"},
	} {
		err := Run(t.Context(), append([]string{"pressprout", "worker", "--once", "--mail-local-fallback"}, flags...), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "mail-local-fallback cannot be combined") {
			t.Fatalf("mixed local fallback and %s: %v", flags[0], err)
		}
	}
	t.Setenv("PRESSPROUT_MAIL_LOCAL_FALLBACK", "true")
	t.Setenv("PRESSPROUT_SMTP_ADDR", "smtp.example.test:587")
	err := Run(t.Context(), []string{"pressprout", "worker", "--once"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "mail-local-fallback cannot be combined") {
		t.Fatalf("mixed environment settings: %v", err)
	}
}

func TestLocalMailFallbackWorkerHelp(t *testing.T) {
	var output bytes.Buffer
	if err := Run(t.Context(), []string{"pressprout", "worker", "--help"}, &output); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--mail-local-fallback", "127.0.0.1:25", "PRESSPROUT_MAIL_LOCAL_FALLBACK"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("worker help omitted %s", want)
		}
	}
}
