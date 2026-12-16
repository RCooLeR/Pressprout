package mail

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSiteRoutesBuiltinFallbackSelection(t *testing.T) {
	configured := []byte(`{"version":1,"default":"provider","connections":{"provider":{"address":"smtp.example.test:587"}}}`)
	secretsDir := t.TempDir()
	missingToken, err := json.Marshal(filepath.Join(secretsDir, "missing-token"))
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
		{name: "never configured", wantDefault: "built-in-direct"},
		{name: "site provider takes precedence", snapshot: storage.MailRoutesSnapshot{Version: 1, Generation: 1, Document: configured}, wantDefault: "provider"},
		{name: "removed routes", snapshot: storage.MailRoutesSnapshot{Generation: 2}},
		{name: "invalid routes", snapshot: storage.MailRoutesSnapshot{Version: 1, Generation: 1, Document: []byte(`{}`)}, wantProblem: true},
		{name: "missing credentials", snapshot: storage.MailRoutesSnapshot{Version: 1, Generation: 1, Document: missingCredential}, wantProblem: true},
		{name: "snapshot failed", err: errors.New("private database detail"), wantProblem: true},
		{name: "inconsistent snapshot", snapshot: storage.MailRoutesSnapshot{Document: configured}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := &routesSnapshotFixture{snapshot: test.snapshot, err: test.err}
			worker := NewSiteRoutes(nil, uuid.New(), secretsDir, nil)
			worker.store = fixture
			before := Describe(worker, false)
			if !before.BuiltinFallback || before.BuiltinFallbackActive || len(before.Connections) != 0 {
				t.Fatalf("fallback active before checking storage: %+v", before)
			}
			if changed, err := worker.Refresh(t.Context()); !changed || !errors.Is(err, test.err) {
				t.Fatalf("initial refresh: %v %v", changed, err)
			}
			report := Describe(worker, false)
			if report.Configuration != "site" || report.Default != test.wantDefault || (report.Problem != "") != test.wantProblem ||
				!report.BuiltinFallback || report.BuiltinFallbackActive != (test.wantDefault == "built-in-direct") {
				t.Fatalf("selected transport: %+v", report)
			}
			if report.BuiltinFallbackActive && (report.Generation != 0 || len(report.Connections) != 1 ||
				report.Connections[0] != (ConnectionReport{Key: "built-in-direct", Transport: "direct", Security: "starttls"})) {
				t.Fatalf("built-in fallback report: %+v", report)
			}
			if !test.wantProblem {
				if changed, err := worker.Refresh(t.Context()); changed || err != nil {
					t.Fatalf("unchanged snapshot: %v %v", changed, err)
				}
			}
		})
	}

}

func TestSiteRoutesBuiltinFallbackStopsWhenSnapshotFails(t *testing.T) {
	fixture := &routesSnapshotFixture{}
	worker := NewSiteRoutes(nil, uuid.New(), "", nil)
	worker.store = fixture
	if _, err := worker.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	fixture.err = errors.New("database unavailable")
	if _, err := worker.Refresh(t.Context()); err == nil {
		t.Fatal("expected snapshot error")
	}
	if report := Describe(worker, false); report.BuiltinFallbackActive || len(report.Connections) != 0 || report.Problem == "" {
		t.Fatalf("fallback retained after failed authoritative check: %+v", report)
	}
	fixture.err = nil
	if _, err := worker.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !Describe(worker, false).BuiltinFallbackActive {
		t.Fatal("never-configured fallback did not recover")
	}
	fixture.set(storage.MailRoutesSnapshot{Generation: 2})
	if _, err := worker.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if Describe(worker, false).BuiltinFallbackActive {
		t.Fatal("removed routes activated the fallback")
	}
}

func TestSiteRoutesBuiltinFallbackWorkerContract(t *testing.T) {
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
	worker := NewSiteRoutes(store, site, "", key)
	_, err = worker.Refresh(ctx)
	must(err)
	if !Describe(worker, false).BuiltinFallbackActive {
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
	transport := worker.builtinFallback.connections["built-in-direct"].transport.(*directTransport)
	done := installDirectFixture(t, transport, "", nil)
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
	if report := Describe(worker, false); report.BuiltinFallbackActive || report.Default != "provider" {
		t.Fatalf("provider precedence: %+v", report)
	}
	if _, err := worker.RunNext(ctx, store, site, unknownID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("unknown mail switched transports: %v", err)
	}
	detail, err := store.MailDetail(ctx, site, unknownID)
	must(err)
	if len(detail.History) != 1 || detail.History[0].ConnectionKey != "built-in-direct" {
		t.Fatalf("unknown mail retried: %+v", detail)
	}
	_, err = store.SaveMailRoutes(ctx, site, uuid.Nil, saved.Version, nil)
	must(err)
	restarted := NewSiteRoutes(store, site, "", key)
	_, err = restarted.Refresh(ctx)
	must(err)
	if report := Describe(restarted, false); report.BuiltinFallbackActive || len(report.Connections) != 0 {
		t.Fatalf("removed routes activated fallback after restart: %+v", report)
	}
}
