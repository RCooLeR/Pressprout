package mail

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSMTPEffectBoundary(t *testing.T) {
	for _, test := range []struct {
		name, recipientReply, dataReply, state, code string
	}{
		{"accepted", "250 OK", "250 Queued", "accepted", "smtp_250"},
		{"lost acknowledgment", "250 OK", "", "unknown", "smtp_ack_lost"},
		{"temporarily refused after DATA", "250 OK", "451 Retry later", "transient", "smtp_451"},
		{"permanently refused before DATA", "550 Rejected", "", "failed", "smtp_550"},
	} {
		t.Run(test.name, func(t *testing.T) {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var boundary atomic.Bool
			server := make(chan error, 1)
			go func() { server <- acceptSMTPFixture(listener, test.recipientReply, test.dataReply, &boundary) }()
			transport, err := NewSMTP(SMTPConfig{Address: listener.Addr().String(), Mode: "plain", AllowLocalPlaintext: true})
			if err != nil {
				t.Fatal(err)
			}
			message := storage.MailClaim{MailStatus: storage.MailStatus{ID: uuid.New(), CreatedAt: time.Now().UTC()},
				Intent: storage.MailIntent{From: "sender@example.test", To: "recipient@example.test", Subject: "A welcome",
					Body: "Plain text.\n.\nTail"}}
			got, err := transport.send(ctx, message, func(context.Context) error {
				boundary.Store(true)
				return nil
			})
			if err != nil || got.state != test.state || got.code != test.code {
				t.Fatalf("SMTP result %+v, %v", got, err)
			}
			if test.recipientReply[:3] != "250" && boundary.Load() {
				t.Fatal("submission marker was written before SMTP accepted DATA")
			}
			if err = <-server; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func acceptSMTPFixture(listener net.Listener, recipientReply, dataReply string, marker *atomic.Bool) error {
	conn, err := listener.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	smtp := textproto.NewConn(conn)
	if err = smtp.PrintfLine("220 fixture"); err != nil {
		return err
	}
	for _, step := range []struct{ command, response string }{
		{"EHLO localhost", "250 fixture"}, {"MAIL FROM:<sender@example.test>", "250 OK"},
		{"RCPT TO:<recipient@example.test>", recipientReply},
	} {
		line, err := smtp.ReadLine()
		if err != nil || line != step.command {
			return fmt.Errorf("SMTP command %q, want %q: %w", line, step.command, err)
		}
		if err = smtp.PrintfLine("%s", step.response); err != nil {
			return err
		}
	}
	if !strings.HasPrefix(recipientReply, "250") {
		return nil
	}
	line, err := smtp.ReadLine()
	if err != nil || line != "DATA" {
		return fmt.Errorf("SMTP DATA command %q: %w", line, err)
	}
	if err = smtp.PrintfLine("354 Send data"); err != nil {
		return err
	}
	data, err := smtp.ReadDotBytes()
	if err != nil {
		return err
	}
	if !marker.Load() {
		return errors.New("SMTP terminator arrived before durable marker")
	}
	for _, wanted := range []string{"To: recipient@example.test\n", "Subject: A welcome\n", "Plain text.\n.\nTail"} {
		if !strings.Contains(string(data), wanted) {
			return fmt.Errorf("fixture DATA missing %q", wanted)
		}
	}
	if dataReply == "" {
		return nil // Lose the connection after submission and before acknowledgment.
	}
	return smtp.PrintfLine("%s", dataReply)
}

func TestSMTPPlaintextPolicy(t *testing.T) {
	for _, config := range []SMTPConfig{
		{Address: "127.0.0.1:2525", Mode: "plain"},
		{Address: "192.0.2.1:2525", Mode: "plain", AllowLocalPlaintext: true},
		{Address: "localhost:2525", Mode: "plain", AllowLocalPlaintext: true},
		{Address: "127.0.0.1:2525", Mode: "plain", AllowLocalPlaintext: true, Username: "account", Password: "fixture"},
	} {
		if _, err := NewSMTP(config); err == nil {
			t.Fatal("insecure SMTP configuration was accepted")
		}
	}
}
