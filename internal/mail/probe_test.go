package mail

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTestConnectionValidatesAPIAndSMTPConfig(t *testing.T) {
	ctx := context.Background()
	if res := TestConnection(ctx, ProbeRequest{Transport: "smtp", Address: "bad"}, ""); res.OK || res.Stage != "config" {
		t.Fatalf("expected smtp address error, got %+v", res)
	}
	if res := TestConnection(ctx, ProbeRequest{Transport: "ses", Region: "us-east-1"}, ""); !res.OK {
		t.Fatalf("expected ses config ok, got %+v", res)
	}
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "postmark-token")
	if err := os.WriteFile(tokenFile, []byte("secret-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := TestConnection(ctx, ProbeRequest{Transport: "postmark", TokenFile: tokenFile}, dir); !res.OK {
		t.Fatalf("expected postmark token ok, got %+v", res)
	}
	if res := TestConnection(ctx, ProbeRequest{Transport: "mailgun", Region: "eu", Domain: "", TokenFile: tokenFile}, dir); res.OK || res.Stage != "config" {
		t.Fatalf("expected mailgun missing domain error, got %+v", res)
	}
}

func TestSMTPProbeRejectsPrivateAndPlaintextDestinations(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, addr := range []string{"127.0.0.1:587", "[::1]:465", "[::ffff:10.0.0.1]:587", "localhost:587", "mail.internal:465", "192.168.1.1:25", "mail.example:https"} {
		for _, mode := range []string{"starttls", "implicit"} {
			if got := TestConnection(ctx, ProbeRequest{Address: addr, Mode: mode}, ""); got.OK || got.Stage != "config" {
				t.Errorf("expected configuration refusal for %s %s, got %s", addr, mode, got.Stage)
			}
		}
	}
	if got := TestConnection(ctx, ProbeRequest{Address: "smtp.example:25", Mode: "plain", AllowLocalPlaintext: true}, ""); got.Stage != "config" {
		t.Errorf("plaintext probe reached %s", got.Stage)
	}
}

func TestSMTPProbeValidatesReferencesWithoutOpeningCredentials(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // A valid credential can reach the dial step without making a connection.
	dir := t.TempDir()
	path := filepath.Join(dir, "smtp-password")
	// A credential need not even exist for a connectivity-only check.
	for _, mode := range []string{"starttls", "implicit"} {
		req := ProbeRequest{Address: "smtp.example:587", Mode: mode, Username: "mailer", PasswordFile: path}
		for _, root := range []string{"", t.TempDir(), dir} {
			want := "credentials"
			if root == dir {
				want = "dial"
			}
			res := TestConnection(ctx, req, root)
			if res.OK || res.Stage != want || strings.Contains(res.Detail, path) {
				t.Errorf("%s probe reached %s, want %s", mode, res.Stage, want)
			}
		}
	}
}
