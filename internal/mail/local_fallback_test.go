package mail

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"pressprout/internal/storage"
)

func TestSiteRoutesLocalFallbackSelection(t *testing.T) {
	configured := []byte(`{"version":1,"default":"provider","connections":{"provider":{"address":"smtp.example.test:587"}}}`)
	missingToken, err := json.Marshal(filepath.Join(t.TempDir(), "missing-token"))
	if err != nil {
		t.Fatal(err)
	}
	missingCredential := []byte(`{"version":1,"default":"provider","connections":{"provider":{"transport":"postmark","token_file":` + string(missingToken) + `}}}`)
	for _, test := range []struct {
		name        string
		snapshot    storage.MailRoutesSnapshot
		err         error
		wantDefault string
		wantProblem bool
	}{
		{name: "never configured", wantDefault: "local-server"},
		{name: "site provider takes precedence", snapshot: storage.MailRoutesSnapshot{Version: 1, Generation: 1, Document: configured}, wantDefault: "provider"},
		{name: "removed routes", snapshot: storage.MailRoutesSnapshot{Generation: 2}},
		{name: "invalid routes", snapshot: storage.MailRoutesSnapshot{Version: 1, Generation: 1, Document: []byte(`{}`)}, wantProblem: true},
		{name: "missing credentials", snapshot: storage.MailRoutesSnapshot{Version: 1, Generation: 1, Document: missingCredential}, wantProblem: true},
		{name: "snapshot failed", err: errors.New("private database detail"), wantProblem: true},
		{name: "inconsistent snapshot", snapshot: storage.MailRoutesSnapshot{Document: configured}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := &routesSnapshotFixture{snapshot: test.snapshot, err: test.err}
			worker, err := NewSiteRoutesWithLocalFallback(nil, uuid.New(), nil)
			if err != nil {
				t.Fatal(err)
			}
			worker.store = fixture
			before := Describe(worker, false)
			if !before.LocalFallback || before.LocalFallbackActive || len(before.Connections) != 0 {
				t.Fatalf("fallback active before checking storage: %+v", before)
			}
			if changed, err := worker.Refresh(t.Context()); !changed || !errors.Is(err, test.err) {
				t.Fatalf("initial refresh: %v %v", changed, err)
			}
			report := Describe(worker, false)
			if report.Configuration != "site" || report.Default != test.wantDefault || (report.Problem != "") != test.wantProblem ||
				!report.LocalFallback || report.LocalFallbackActive != (test.wantDefault == "local-server") {
				t.Fatalf("selected transport: %+v", report)
			}
			if report.LocalFallbackActive && (report.Generation != 0 || len(report.Connections) != 1 ||
				report.Connections[0] != (ConnectionReport{Key: "local-server", Transport: "smtp", Address: "127.0.0.1:25", Security: "plain"})) {
				t.Fatalf("local fallback report: %+v", report)
			}
			if !test.wantProblem {
				if changed, err := worker.Refresh(t.Context()); changed || err != nil {
					t.Fatalf("unchanged snapshot: %v %v", changed, err)
				}
			}
		})
	}
	fixture := &routesSnapshotFixture{}
	ordinary := NewSiteRoutes(nil, uuid.New(), nil)
	ordinary.store = fixture
	if _, err := ordinary.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if report := Describe(ordinary, false); report.LocalFallback || report.LocalFallbackActive || len(report.Connections) != 0 {
		t.Fatalf("default worker opted into local mail: %+v", report)
	}
}

func TestSiteRoutesLocalFallbackStopsWhenSnapshotFails(t *testing.T) {
	fixture := &routesSnapshotFixture{}
	worker, err := NewSiteRoutesWithLocalFallback(nil, uuid.New(), nil)
	if err != nil {
		t.Fatal(err)
	}
	worker.store = fixture
	if _, err := worker.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	fixture.err = errors.New("database unavailable")
	if _, err := worker.Refresh(t.Context()); err == nil {
		t.Fatal("expected snapshot error")
	}
	if report := Describe(worker, false); report.LocalFallbackActive || len(report.Connections) != 0 || report.Problem == "" {
		t.Fatalf("fallback retained after failed authoritative check: %+v", report)
	}
	fixture.err = nil
	if _, err := worker.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !Describe(worker, false).LocalFallbackActive {
		t.Fatal("never-configured fallback did not recover")
	}
	fixture.set(storage.MailRoutesSnapshot{Generation: 2})
	if _, err := worker.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if Describe(worker, false).LocalFallbackActive {
		t.Fatal("removed routes activated the fallback")
	}
}

func TestSiteRoutesLocalFallbackSMTPBoundary(t *testing.T) {
	for _, reply := range []string{"250 Queued", ""} {
		t.Run(reply, func(t *testing.T) {
			key := fixtureRecoveryKey(t, "a5")
			worker, err := NewSiteRoutesWithLocalFallback(nil, uuid.New(), key)
			if err != nil {
				t.Fatal(err)
			}
			worker.store = &routesSnapshotFixture{}
			if _, err := worker.Refresh(t.Context()); err != nil {
				t.Fatal(err)
			}
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			routes, _, _ := worker.state()
			transport := routes.connections["local-server"].transport.(*SMTP)
			// Keep tests off the host MTA; only the fixture's ephemeral port changes.
			transport.config.Address = listener.Addr().String()
			intent := storage.MailIntent{SiteID: worker.siteID, From: "sender@example.test", To: "recipient@example.test", Subject: "A welcome", Action: RecoveryAction}
			intent.Body, err = key.Seal(intent.SiteID, intent.From, intent.To, "Plain text.\n.\nTail")
			if err != nil {
				t.Fatal(err)
			}
			var boundary atomic.Bool
			done := make(chan error, 1)
			go func() { done <- acceptSMTPFixture(listener, "250 OK", reply, &boundary) }()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			result, err := transport.send(ctx, storage.MailClaim{MailStatus: storage.MailStatus{ID: uuid.New(), CreatedAt: time.Now().UTC()}, Intent: intent},
				func(context.Context) error { boundary.Store(true); return nil })
			want := outcome{state: "accepted", code: "smtp_250"}
			if reply == "" {
				want = outcome{state: "unknown", code: "smtp_ack_lost"}
			}
			if err != nil || result != want {
				t.Fatalf("local SMTP result: %+v %v", result, err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSiteRoutesLocalFallbackWorkerContract(t *testing.T) {
	dsn, name := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_ENGINE") != "postgres" || dsn == "" {
		t.Skip("requires a disposable PostgreSQL mail fixture")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || !regexp.MustCompile(`^ps_[a-f0-9]{32}$`).MatchString(name) || config.Database != name ||
		config.Host != "127.0.0.1" || config.Port != 5432 || len(config.Fallbacks) != 0 {
		t.Fatal("not a local disposable PostgreSQL mail fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, storage.PostgreSQL, dsn))
	store, err := storage.Open(ctx, storage.PostgreSQL, dsn)
	must(err)
	defer store.Close()
	site := uuid.New()
	key := fixtureRecoveryKey(t, "a5")
	worker, err := NewSiteRoutesWithLocalFallback(store, site, key)
	must(err)
	_, err = worker.Refresh(ctx)
	must(err)
	if !Describe(worker, false).LocalFallbackActive {
		t.Fatal("never-configured site did not select local mail")
	}
	_, err = store.CreateSiteUser(ctx, site, "person", "fixture-verifier", storage.UserGrant{Role: "editor"}, false)
	must(err)
	must(store.SetRecoveryEmail(ctx, site, "person", "recipient@example.test"))
	must(store.RequestPasswordReset(ctx, site, "person", sha256.Sum256([]byte("fixture-token")), func(email string) (storage.MailIntent, error) {
		body, err := key.Seal(site, "sender@example.test", email, "Plain text.\n.\nTail")
		return storage.MailIntent{SiteID: site, Key: "recovery", From: "sender@example.test", To: email, Subject: "A welcome", Body: body,
			Locale: "en", Template: "1", Action: RecoveryAction}, err
	}))
	page, err := store.ListMail(ctx, site, "queued", uuid.Nil, 20)
	must(err)
	if len(page.Items) != 1 {
		t.Fatalf("expected one recovery mail, got %d", len(page.Items))
	}
	unknownID := page.Items[0].ID
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	must(err)
	defer listener.Close()
	worker.localFallback.connections["local-server"].transport.(*SMTP).config.Address = listener.Addr().String()
	var marker atomic.Bool
	marker.Store(true) // Submission ordering is checked by the isolated SMTP boundary test.
	done := make(chan error, 1)
	go func() { done <- acceptSMTPFixture(listener, "250 OK", "", &marker) }()
	result, err := worker.RunNext(ctx, store, site, unknownID)
	must(err)
	must(<-done)
	if result.State != "unknown" || result.Code != "smtp_ack_lost" {
		t.Fatalf("lost acknowledgement: %+v", result)
	}
	doc := []byte(`{"version":1,"default":"provider","connections":{"provider":{"address":"smtp.example.test:587"}}}`)
	saved, err := store.SaveMailRoutes(ctx, site, uuid.Nil, 0, doc)
	must(err)
	_, err = worker.Refresh(ctx)
	must(err)
	if report := Describe(worker, false); report.LocalFallbackActive || report.Default != "provider" {
		t.Fatalf("provider precedence: %+v", report)
	}
	if _, err := worker.RunNext(ctx, store, site, unknownID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("unknown mail switched transports: %v", err)
	}
	detail, err := store.MailDetail(ctx, site, unknownID)
	must(err)
	if len(detail.History) != 1 || detail.History[0].ConnectionKey != "local-server" {
		t.Fatalf("unknown mail retried: %+v", detail)
	}
	_, err = store.SaveMailRoutes(ctx, site, uuid.Nil, saved.Version, nil)
	must(err)
	restarted, err := NewSiteRoutesWithLocalFallback(store, site, key)
	must(err)
	_, err = restarted.Refresh(ctx)
	must(err)
	if report := Describe(restarted, false); report.LocalFallbackActive || len(report.Connections) != 0 {
		t.Fatalf("removed routes activated fallback after restart: %+v", report)
	}
}
