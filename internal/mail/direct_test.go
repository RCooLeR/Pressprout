package mail

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/kit/directmail"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type directFixtureResolver struct{}

func (directFixtureResolver) LookupMX(context.Context, string) ([]*net.MX, error) {
	return []*net.MX{{Host: "mx.example.test.", Pref: 10}}, nil
}
func (directFixtureResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
}

// A public-looking DNS result is pinned, but the injected dialer connects only
// to this process-local fixture. No network request reaches an external service.
func installDirectFixture(t *testing.T, transport *directTransport, finalReply string, message chan []byte) <-chan error {
	t.Helper()
	now := time.Now()
	caKey := tlsFixtureKey(t)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	parsedCA, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	leafKey := tlsFixtureKey(t)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, DNSNames: []string{"mx.example.test"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, parsedCA, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}
	roots := x509.NewCertPool()
	roots.AddCert(parsedCA)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	transport.options = directmail.Options{Timeout: 5 * time.Second, Resolver: directFixtureResolver{}, RootCAs: roots,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != "8.8.8.8:25" {
				return nil, errors.New("unexpected destination")
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", listener.Addr().String())
		}}
	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
		smtp := textproto.NewConn(conn)
		send := func(line string) error { return smtp.PrintfLine("%s", line) }
		read := func(prefix string) error {
			line, err := smtp.ReadLine()
			if err != nil {
				return err
			}
			if !strings.HasPrefix(strings.ToUpper(line), prefix) {
				return fmt.Errorf("unexpected SMTP command: %s", line)
			}
			return nil
		}
		if err = send("220 fixture"); err == nil {
			err = read("EHLO ")
		}
		if err == nil {
			err = send("250-fixture\r\n250 STARTTLS")
		}
		if err == nil {
			err = read("STARTTLS")
		}
		if err == nil {
			err = send("220 Ready")
		}
		if err != nil {
			done <- err
			return
		}
		secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
		if err = secure.Handshake(); err != nil {
			done <- err
			return
		}
		smtp = textproto.NewConn(secure)
		if err = read("EHLO "); err == nil {
			err = send("250 fixture")
		}
		if err == nil {
			err = read("MAIL FROM:")
		}
		if err == nil {
			err = send("250 OK")
		}
		if err == nil {
			err = read("RCPT TO:")
		}
		if err == nil {
			err = send("250 OK")
		}
		if err == nil {
			err = read("DATA")
		}
		if err == nil {
			err = send("354 Send data")
		}
		if err != nil {
			done <- err
			return
		}
		data, err := smtp.ReadDotBytes()
		if err != nil {
			done <- err
			return
		}
		if message != nil {
			message <- data
		}
		if finalReply != "" {
			err = send(finalReply)
		}
		done <- err
	}()
	return done
}

func TestDirectAdapterTLSAndBoundary(t *testing.T) {
	for _, tc := range []struct{ name, reply, state, code string }{
		{"accepted", "250 Queued", "accepted", "smtp_250"},
		{"lost acknowledgement", "", "unknown", "smtp_ack_lost"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := fixtureRecoveryKey(t, "a5")
			intent := storage.MailIntent{SiteID: uuid.New(), From: "sender@example.test", To: "recipient@example.test", Subject: "A welcome", Locale: "en", Action: RecoveryAction}
			var err error
			intent.Body, err = key.Seal(intent.SiteID, intent.From, intent.To, "Plain text.\n.\nTail")
			if err != nil {
				t.Fatal(err)
			}
			transport := &directTransport{recoveryKey: key}
			captured := make(chan []byte, 1)
			done := installDirectFixture(t, transport, tc.reply, captured)
			called := false
			result, err := transport.send(t.Context(), storage.MailClaim{MailStatus: storage.MailStatus{ID: uuid.New(), CreatedAt: time.Now().UTC()}, Intent: intent}, func(context.Context) error { called = true; return nil })
			if err != nil || result.state != tc.state || result.code != tc.code || !called {
				t.Fatalf("direct result: %+v %v boundary=%v", result, err, called)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			data := string(<-captured)
			if !strings.Contains(data, "Plain text.") || strings.Contains(data, recoveryEnvelope) || !strings.Contains(data, "Message-ID:") || !strings.Contains(data, "multipart/alternative") {
				t.Fatal("recovery MIME was not safely rendered")
			}
		})
	}
}

func TestDirectAdapterRejectsBadRecoveryBeforeDial(t *testing.T) {
	key := fixtureRecoveryKey(t, "a5")
	intent := storage.MailIntent{SiteID: uuid.New(), From: "sender@example.test", To: "recipient@example.test", Action: RecoveryAction, Body: "not a sealed recovery message"}
	transport := &directTransport{recoveryKey: key}
	submitted := false
	result, err := transport.send(t.Context(), storage.MailClaim{Intent: intent}, func(context.Context) error { submitted = true; return nil })
	if err != nil || result.state != "transient" || result.code != "recovery_key_unavailable" || submitted {
		t.Fatalf("invalid recovery envelope: %+v %v", result, err)
	}
}

func TestDirectAdapterMaxBody(t *testing.T) {
	intent := storage.MailIntent{SiteID: uuid.New(), From: "sender@example.test", To: "recipient@example.test", Subject: "Large message", Locale: "en", Action: "fixture", Body: strings.Repeat("<&", storage.MaxMailBodyBytes/2)}
	transport := &directTransport{}
	captured := make(chan []byte, 1)
	done := installDirectFixture(t, transport, "250 Queued", captured)
	result, err := transport.send(t.Context(), storage.MailClaim{MailStatus: storage.MailStatus{ID: uuid.New(), CreatedAt: time.Now().UTC()}, Intent: intent}, func(context.Context) error { return nil })
	if err != nil || result.state != "accepted" {
		t.Fatalf("maximum body: %+v %v", result, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(<-captured) <= storage.MaxMailBodyBytes {
		t.Fatal("expected expanded multipart message")
	}
}

func TestDirectAdapterAbortsWhenSubmissionMarkerFails(t *testing.T) {
	intent := storage.MailIntent{SiteID: uuid.New(), From: "sender@example.test", To: "recipient@example.test", Subject: "Test", Locale: "en", Action: "fixture", Body: "do not submit"}
	transport := &directTransport{}
	captured := make(chan []byte, 1)
	done := installDirectFixture(t, transport, "250 Queued", captured)
	markerError := errors.New("submission marker failed")
	_, err := transport.send(t.Context(), storage.MailClaim{MailStatus: storage.MailStatus{ID: uuid.New(), CreatedAt: time.Now().UTC()}, Intent: intent}, func(context.Context) error { return markerError })
	if !errors.Is(err, markerError) {
		t.Fatalf("marker failure not propagated: %v", err)
	}
	if err := <-done; err == nil {
		t.Fatal("server received a DATA terminator after marker failure")
	}
	select {
	case <-captured:
		t.Fatal("message submitted after marker failure")
	default:
	}
}
