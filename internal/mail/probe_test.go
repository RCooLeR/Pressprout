package mail

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestTestConnectionValidatesAPIAndSMTPConfig(t *testing.T) {
	ctx := context.Background()
	if res := TestConnection(ctx, ProbeRequest{Transport: "smtp", Address: "bad"}); res.OK || res.Stage != "config" {
		t.Fatalf("expected smtp address error, got %+v", res)
	}
	if res := TestConnection(ctx, ProbeRequest{Transport: "ses", Region: "us-east-1"}); !res.OK {
		t.Fatalf("expected ses config ok, got %+v", res)
	}
	tokenFile := filepath.Join(t.TempDir(), "postmark-token")
	if err := os.WriteFile(tokenFile, []byte("secret-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := TestConnection(ctx, ProbeRequest{Transport: "postmark", TokenFile: tokenFile}); !res.OK {
		t.Fatalf("expected postmark token ok, got %+v", res)
	}
	if res := TestConnection(ctx, ProbeRequest{Transport: "mailgun", Region: "eu", Domain: "", TokenFile: tokenFile}); res.OK || res.Stage != "config" {
		t.Fatalf("expected mailgun missing domain error, got %+v", res)
	}
}
