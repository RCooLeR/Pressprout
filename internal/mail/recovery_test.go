package mail

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestRecoveryMailEncryption(t *testing.T) {
	key := fixtureRecoveryKey(t, "a5")
	intent := storage.MailIntent{SiteID: uuid.New(), Action: RecoveryAction, From: "sender@example.test", To: "recipient@example.test"}
	const body = "Reset link with test-only secret"
	var err error
	intent.Body, err = key.Seal(intent.SiteID, intent.From, intent.To, body)
	if err != nil || strings.Contains(intent.Body, body) {
		t.Fatal("expected sealed recovery mail")
	}
	second, err := key.Seal(intent.SiteID, intent.From, intent.To, body)
	if err != nil || second == intent.Body {
		t.Fatal("expected distinct envelopes for the same recovery mail")
	}
	if got, err := key.open(intent); err != nil || got != body {
		t.Fatal("could not recover authenticated message")
	}
	for _, change := range []func(*storage.MailIntent){
		func(in *storage.MailIntent) { in.SiteID = uuid.New() },
		func(in *storage.MailIntent) { in.From = "other@example.test" },
		func(in *storage.MailIntent) { in.To = "other@example.test" },
		func(in *storage.MailIntent) { in.Action = "operator" },
		func(in *storage.MailIntent) { in.Body += "%" },
	} {
		other := intent
		change(&other)
		if got, err := key.open(other); err == nil || got != "" {
			t.Fatal("opened a modified recovery envelope")
		}
	}
	if got, err := fixtureRecoveryKey(t, "3c").open(intent); err == nil || got != "" {
		t.Fatal("opened recovery mail with the wrong key")
	}
}

func TestSealedMailDesignMatchesPreview(t *testing.T) {
	n, _ := templates.Lookup(templates.PasswordReset)
	draft := templates.Text{Subject: "Recover", Body: templates.MJMLPrefix +
		`<mjml><mj-body><mj-section><mj-column><mj-button href="{{reset_link}}">Reset now</mj-button></mj-column></mj-section></mj-body></mjml>`}
	_, body := n.Render(draft, n.Samples())
	want, err := templates.MessageParts(body, "uk")
	if err != nil {
		t.Fatal(err)
	}
	key := fixtureRecoveryKey(t, "a5")
	intent := storage.MailIntent{SiteID: uuid.New(), Locale: "uk", Action: RecoveryAction, From: "sender@example.test", To: "recipient@example.test"}
	intent.Body, err = key.Seal(intent.SiteID, intent.From, intent.To, body)
	if err != nil || strings.Contains(intent.Body, "sample-link") || strings.Contains(intent.Body, "Reset now") {
		t.Fatal("expected the complete design to be sealed")
	}
	if got, result := deliveryParts(intent, key); result.state != "" || got != want || !strings.Contains(got.Text, n.Samples()["reset_link"]) {
		t.Fatal("delivery alternatives differ from the preview")
	}
}

func TestRecoveryEmailConfirmationIsSealedForItsAction(t *testing.T) {
	key := fixtureRecoveryKey(t, "a5")
	intent := storage.MailIntent{SiteID: uuid.New(), Action: RecoveryEmailAction, From: "sender@example.test", To: "new@example.test"}
	const body = "Confirm link with test-only secret"
	var err error
	intent.Body, err = key.SealFor(RecoveryEmailAction, intent.SiteID, intent.From, intent.To, body)
	if err != nil || strings.Contains(intent.Body, body) {
		t.Fatal("expected a sealed confirmation mail")
	}
	if got, result := deliveryBody(intent, key); got != body || result != (outcome{}) {
		t.Fatalf("worker could not open the confirmation: %q %+v", got, result)
	}
	// A confirmation cannot be replayed as a password reset, or the reverse.
	replayed := intent
	replayed.Action = RecoveryAction
	if got, err := key.open(replayed); err == nil || got != "" {
		t.Fatal("opened a confirmation envelope as a password reset")
	}
	if _, err := key.SealFor("account.password_changed", intent.SiteID, intent.From, intent.To, body); err == nil {
		t.Fatal("sealed a body for an action the worker does not open")
	}
	plain := intent
	plain.Action = "account.password_changed"
	if _, result := deliveryBody(plain, key); result.code != "recovery_envelope_mismatch" {
		t.Fatalf("a sealed body under another action was delivered: %+v", result)
	}
}

func TestRecoveryMailRejectsBeforeDialing(t *testing.T) {
	key := fixtureRecoveryKey(t, "a5")
	intent := storage.MailIntent{SiteID: uuid.New(), Action: RecoveryAction, From: "sender@example.test", To: "recipient@example.test"}
	var err error
	intent.Body, err = key.Seal(intent.SiteID, intent.From, intent.To, "Reset link with test-only secret")
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	config := SMTPConfig{Address: listener.Addr().String(), Mode: "plain", AllowLocalPlaintext: true}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	for _, test := range []struct {
		key         *RecoveryKey
		action      string
		state, code string
	}{
		{nil, RecoveryAction, "transient", "recovery_key_unavailable"},
		{fixtureRecoveryKey(t, "3c"), RecoveryAction, "transient", "recovery_key_unavailable"},
		{key, "operator", "failed", "recovery_envelope_mismatch"},
	} {
		config.RecoveryKey, intent.Action = test.key, test.action
		smtp, err := NewSMTP(config)
		if err != nil {
			t.Fatal(err)
		}
		result, err := smtp.send(ctx, storage.MailClaim{Intent: intent}, func(context.Context) error {
			t.Fatal("unreadable recovery mail reached the submission marker")
			return nil
		})
		if err != nil || result != (outcome{state: test.state, code: test.code}) {
			t.Fatalf("unexpected recovery delivery result %+v, %v", result, err)
		}
	}
	if err = listener.SetDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if conn, err := listener.Accept(); err == nil {
		conn.Close()
		t.Fatal("unreadable recovery mail caused an SMTP connection")
	}
}

func TestSMTPDeliversAuthenticatedRecoveryBody(t *testing.T) {
	key := fixtureRecoveryKey(t, "a5")
	intent := storage.MailIntent{SiteID: uuid.New(), Action: RecoveryAction, From: "sender@example.test", To: "recipient@example.test", Subject: "A welcome"}
	var err error
	intent.Body, err = key.Seal(intent.SiteID, intent.From, intent.To, "Plain text.\n.\nTail")
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	config := SMTPConfig{Address: listener.Addr().String(), Mode: "plain", AllowLocalPlaintext: true, RecoveryKey: key}
	smtp, err := NewSMTP(config)
	if err != nil {
		t.Fatal(err)
	}
	var marker atomic.Bool
	server := make(chan error, 1)
	go func() { server <- acceptSMTPFixture(listener, "250 OK", "250 Queued", &marker) }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	status := storage.MailStatus{ID: uuid.New(), CreatedAt: time.Now().UTC()}
	result, err := smtp.send(ctx, storage.MailClaim{MailStatus: status, Intent: intent}, func(context.Context) error {
		marker.Store(true)
		return nil
	})
	if err != nil || result != (outcome{state: "accepted", code: "smtp_250"}) {
		t.Fatalf("recovery delivery result %+v, %v", result, err)
	}
	if err = <-server; err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryMailKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	const fixture = "KEY-FILE-CONTENTS"
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRecoveryKey(path); err == nil || strings.Contains(err.Error(), fixture) || strings.Contains(err.Error(), path) {
		t.Fatal("expected a redacted key format error")
	}
}

func fixtureRecoveryKey(t *testing.T, hexByte string) *RecoveryKey {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte(strings.Repeat(hexByte, 32)+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	key, err := LoadRecoveryKey(path)
	if err != nil {
		t.Fatal(err)
	}
	return key
}
