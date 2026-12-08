package mail

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSMTPAuthenticatedTLS(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("test requires a process-local SSL_CERT_FILE trust store")
	}
	const fixtureProcess = "PRESSPROUT_SMTP_TLS_FIXTURE"
	if os.Getenv(fixtureProcess) != "1" {
		command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSMTPAuthenticatedTLS$", "-test.v")
		command.Env = append(os.Environ(), fixtureProcess+"=1")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("SMTP TLS fixture failed: %v\n%s", err, output)
		}
		t.Logf("%s", output)
		return
	}
	dir := t.TempDir()
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign}
	caKey := tlsFixtureKey(t)
	root, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caPath := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", caPath)
	t.Setenv("SSL_CERT_DIR", dir)
	issue := func(ip string) tls.Certificate {
		t.Helper()
		key := tlsFixtureKey(t)
		leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
			IPAddresses: []net.IP{net.ParseIP(ip)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	}
	valid := issue("127.0.0.1")
	mismatch := issue("192.0.2.1")
	if err := os.WriteFile(filepath.Join(dir, "relay-password"), []byte("synthetic-password"), 0600); err != nil {
		t.Fatal(err)
	}
	var store *storage.Store
	if dsn := os.Getenv("PRESSPROUT_SMTP_TLS_DISPOSABLE_POSTGRES"); dsn != "" {
		config, err := pgx.ParseConfig(dsn)
		if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || err != nil || config.Host != "127.0.0.1" ||
			config.Database != "smtp_tls_fixture" || len(config.Fallbacks) != 0 {
			t.Fatal("SMTP TLS database must be an explicitly disposable loopback smtp_tls_fixture")
		}
		if err := storage.Migrate(t.Context(), "postgres", dsn); err != nil {
			t.Fatal("could not migrate the disposable SMTP test database")
		}
		store, err = storage.Open(t.Context(), "postgres", dsn)
		if err != nil {
			t.Fatal("could not open the disposable SMTP test database")
		}
		defer store.Close()
	}
	for _, tc := range []struct {
		name, mode, state, code string
		cert                    *tls.Certificate
	}{
		{"STARTTLS", "starttls", "accepted", "smtp_250", &valid},
		{"implicit", "implicit", "accepted", "smtp_250", &valid},
		{"STARTTLS hostname mismatch", "starttls", "failed", "smtp_certificate", &mismatch},
		{"implicit hostname mismatch", "implicit", "failed", "smtp_certificate", &mismatch},
		{"STARTTLS unavailable", "starttls", "failed", "smtp_tls_required", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			_ = listener.SetDeadline(time.Now().Add(5 * time.Second))
			fallback, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer fallback.Close()
			path := filepath.Join(dir, "routes.json")
			routesJSON := fmt.Sprintf(`{"version":1,"default":"primary","fallback":"backup","connections":{
				"primary":{"address":%q,"mode":%q,"username":"fixture","password_file":"relay-password"},
				"backup":{"address":%q,"mode":"plain","allow_local_plaintext":true}
			}}`, listener.Addr().String(), tc.mode, fallback.Addr().String())
			if err := os.WriteFile(path, []byte(routesJSON), 0600); err != nil {
				t.Fatal(err)
			}
			routes, err := LoadRoutes(path)
			if err != nil {
				t.Fatal(err)
			}
			intent := storage.MailIntent{SiteID: uuid.New(), Key: "smtp-tls-fixture", From: "sender@example.test",
				To: "recipient@example.test", Subject: "TLS fixture", Body: "Synthetic message.", Locale: "en",
				Template: "1", Action: "smtp.test"}
			done := make(chan error, 1)
			go func() { done <- serveTLSFixture(listener, tc.mode, tc.cert, tc.state == "accepted") }()
			if store != nil {
				enqueued, err := store.EnqueueMail(t.Context(), intent)
				if err != nil {
					t.Fatal(err)
				}
				status, err := routes.RunNext(t.Context(), store, intent.SiteID, enqueued.ID)
				if err != nil || status.State != tc.state || status.Code != tc.code || status.Attempts != 1 {
					t.Fatalf("durable delivery = %+v, %v", status, err)
				}
				_, history, err := store.MailStatus(t.Context(), intent.SiteID, enqueued.ID)
				if err != nil || len(history) != 1 || history[0].ConnectionKey != "primary" {
					t.Fatalf("durable history = %+v, %v", history, err)
				}
				if _, err := routes.RunNext(t.Context(), store, intent.SiteID, enqueued.ID); !errors.Is(err, storage.ErrNotFound) {
					t.Fatalf("terminal mail remained claimable: %v", err)
				}
			} else {
				transport := routes.connections[routes.connectionKey(intent.From, 1)].transport
				submitted := false
				claim := storage.MailClaim{MailStatus: storage.MailStatus{ID: uuid.New(), CreatedAt: now}, Intent: intent}
				got, err := transport.send(t.Context(), claim, func(context.Context) error {
					submitted = true
					return nil
				})
				if err != nil || got.state != tc.state || got.code != tc.code || submitted != (tc.state == "accepted") {
					t.Fatalf("delivery = %+v, %v, submitted=%t", got, err, submitted)
				}
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			_ = fallback.SetDeadline(time.Now().Add(20 * time.Millisecond))
			if conn, err := fallback.Accept(); err == nil {
				conn.Close()
				t.Fatal("terminal SMTP result opened the fallback connection")
			} else if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("could not check fallback connection: %v", err)
			}
		})
	}
}

func tlsFixtureKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func serveTLSFixture(listener *net.TCPListener, mode string, cert *tls.Certificate, accept bool) error {
	conn, err := listener.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	type step struct{ command, response string }
	reply := func(smtp *textproto.Conn, steps ...step) error {
		for _, step := range steps {
			line, err := smtp.ReadLine()
			if err != nil || line != step.command {
				return errors.New("unexpected SMTP command at this stage")
			}
			if err := smtp.PrintfLine("%s", step.response); err != nil {
				return err
			}
		}
		return nil
	}
	if mode == "starttls" {
		smtp := textproto.NewConn(conn)
		if err := smtp.PrintfLine("220 fixture"); err != nil {
			return err
		}
		extensions := "250-fixture\r\n250 AUTH PLAIN"
		if cert != nil {
			extensions = "250-fixture\r\n250-AUTH PLAIN\r\n250 STARTTLS"
		}
		if err := reply(smtp, step{"EHLO localhost", extensions}); err != nil {
			return err
		}
		if cert == nil {
			// AUTH is advertised in cleartext to check the client refuses it.
			if _, err := smtp.ReadLine(); !errors.Is(err, io.EOF) {
				return errors.New("SMTP client did not close the cleartext session")
			}
			return nil
		}
		if err := reply(smtp, step{"STARTTLS", "220 Begin TLS"}); err != nil {
			return err
		}
	}
	secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{*cert}, MinVersion: tls.VersionTLS12})
	if err := secure.Handshake(); err != nil {
		if !accept {
			return nil
		}
		return err
	}
	if !accept {
		return errors.New("SMTP client accepted a certificate for another host")
	}
	smtp := textproto.NewConn(secure)
	if mode == "implicit" {
		if err := smtp.PrintfLine("220 fixture"); err != nil {
			return err
		}
	}
	auth := "AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00fixture\x00synthetic-password"))
	if err := reply(smtp, step{"EHLO localhost", "250-fixture\r\n250 AUTH PLAIN"}, step{auth, "235 Authenticated"},
		step{"MAIL FROM:<sender@example.test>", "250 OK"}, step{"RCPT TO:<recipient@example.test>", "250 OK"},
		step{"DATA", "354 Send data"}); err != nil {
		return err
	}
	if _, err := smtp.ReadDotBytes(); err != nil {
		return err
	}
	return smtp.PrintfLine("250 Queued")
}
