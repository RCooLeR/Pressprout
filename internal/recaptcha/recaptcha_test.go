package recaptcha

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	siteSecret = "site-secret-0123456789abcdefghij"
	goodToken  = "03AFcWeA6-token_value"
)

func fakeGoogle(t *testing.T, handle func(w http.ResponseWriter, r *http.Request)) (*Verifier, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		handle(w, r)
	}))
	t.Cleanup(server.Close)
	return NewWithClient(siteSecret, server.URL, server.Client()), &calls
}

func answerWith(body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

func TestVerifySendsSecretAndTokenOnly(t *testing.T) {
	verifier, calls := fakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("request %s %q", r.Method, r.Header.Get("Content-Type"))
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.PostForm.Get("secret") != siteSecret || r.PostForm.Get("response") != goodToken || len(r.PostForm) != 2 {
			t.Errorf("unexpected verification form with %d values", len(r.PostForm))
		}
		answerWith(`{"success":true,"challenge_ts":"2026-12-14T10:00:00Z","hostname":"Kahanets.org"}`)(w, r)
	})
	if err := verifier.Verify(context.Background(), goodToken, Hosts("https://kahanets.org", "http://localhost:28260")); err != nil {
		t.Fatalf("valid token: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d", calls.Load())
	}
}

func TestVerifyRejectsAndFailsClosed(t *testing.T) {
	hosts := []string{"kahanets.org"}
	cases := []struct {
		name   string
		handle func(http.ResponseWriter, *http.Request)
		want   error
	}{
		{"failed check", answerWith(`{"success":false,"error-codes":["invalid-input-response"]}`), ErrRejected},
		{"used token", answerWith(`{"success":false,"error-codes":["timeout-or-duplicate"]}`), ErrRejected},
		{"other host", answerWith(`{"success":true,"hostname":"evil.example"}`), ErrRejected},
		{"no host", answerWith(`{"success":true}`), ErrRejected},
		{"wrong secret", answerWith(`{"success":false,"error-codes":["invalid-input-secret"]}`), ErrUnavailable},
		{"bad request", answerWith(`{"success":false,"error-codes":["bad-request"]}`), ErrUnavailable},
		{"server error", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }, ErrUnavailable},
		{"not json", answerWith(`<html>`), ErrUnavailable},
		{"huge answer", answerWith(`{"success":true,"hostname":"kahanets.org","pad":"` + strings.Repeat("x", maxResponseBytes) + `"}`), ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			verifier, _ := fakeGoogle(t, tc.handle)
			if err := verifier.Verify(context.Background(), goodToken, hosts); !errors.Is(err, tc.want) {
				t.Fatalf("Verify = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestVerifyChecksLocallyBeforeTheNetwork(t *testing.T) {
	verifier, calls := fakeGoogle(t, answerWith(`{"success":true,"hostname":"kahanets.org"}`))
	for _, token := range []string{"", "has space", "quote\"", strings.Repeat("a", MaxTokenBytes+1)} {
		if err := verifier.Verify(context.Background(), token, []string{"kahanets.org"}); !errors.Is(err, ErrRejected) {
			t.Fatalf("token of %d bytes: %v", len(token), err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("malformed tokens reached the network %d times", calls.Load())
	}
	var missing *Verifier
	if missing.Configured() || !errors.Is(missing.Verify(context.Background(), goodToken, nil), ErrUnavailable) {
		t.Fatal("a verifier without a secret must fail closed")
	}
	if !errors.Is(NewWithClient("", "http://127.0.0.1:1", http.DefaultClient).Verify(context.Background(), goodToken, nil), ErrUnavailable) {
		t.Fatal("an empty secret must fail closed")
	}
}

func TestVerifyTimesOut(t *testing.T) {
	release := make(chan struct{})
	verifier, _ := fakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	if err := verifier.Verify(ctx, goodToken, []string{"kahanets.org"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("slow verification = %v", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("verification waited %s", elapsed)
	}
}

func TestGoogleTestSecretSkipsTheHostCheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(answerWith(`{"success":true,"hostname":"testkey.google.com"}`)))
	defer server.Close()
	if err := NewWithClient(testSecret, server.URL, server.Client()).Verify(context.Background(), goodToken, []string{"localhost"}); err != nil {
		t.Fatalf("test pair: %v", err)
	}
}

func TestReadSecretFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "recaptcha.secret")
	if err := os.WriteFile(path, []byte(siteSecret+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadSecretFile(path); err != nil || got != siteSecret {
		t.Fatalf("ReadSecretFile = %q, %v", got, err)
	}
	for name, content := range map[string]string{"empty": "", "two words": "one two-0123456789abcdefgh", "too long": strings.Repeat("a", maxSecretBytes+1)} {
		bad := filepath.Join(dir, strings.ReplaceAll(name, " ", "-"))
		if err := os.WriteFile(bad, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadSecretFile(bad); err == nil || content != "" && strings.Contains(err.Error(), content) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := ReadSecretFile(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing file accepted")
	}
}

func TestHosts(t *testing.T) {
	got := Hosts("https://Kahanets.org", "https://kahanets.org:443", "http://localhost:28260", "not a url", "")
	if strings.Join(got, ",") != "kahanets.org,localhost" {
		t.Fatalf("Hosts = %v", got)
	}
}
