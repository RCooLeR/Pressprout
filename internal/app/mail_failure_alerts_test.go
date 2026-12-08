package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestMailFailureAlertsContract(t *testing.T) {
	ctx := t.Context()
	dsn := os.Getenv("PRESSPROUT_TEST_DSN")
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	if dsn == "" || engine == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("requires a disposable mail alert database")
	}
	driver, database, dsnFor := networkProvisionFixtureDSN(t, engine, dsn)
	if database != os.Getenv("PRESSPROUT_TEST_DATABASE") {
		t.Fatal("mail alert database does not match the disposable fixture")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	work := t.TempDir()
	write := func(name, value string) string {
		t.Helper()
		path := filepath.Join(work, name)
		must(os.WriteFile(path, []byte(value), 0600))
		return path
	}
	dsnPath := write("source.dsn", dsn)
	password := write("operator", uuid.NewString())
	cli := func(databasePath string, args ...string) ([]byte, error) {
		t.Helper()
		var output bytes.Buffer
		err := Run(ctx, append([]string{"pressprout", "--engine", string(engine), "--dsn-file", databasePath}, args...), &output)
		return output.Bytes(), err
	}
	run := func(databasePath string, args ...string) []byte {
		t.Helper()
		out, err := cli(databasePath, args...)
		must(err)
		return out
	}
	var installed storage.InstalledSite
	must(json.Unmarshal(run(dsnPath, "site", "init", "--username", "operator", "--password-file", password), &installed))
	site := installed.SiteID
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	broker, err := sql.Open(driver, dsn)
	must(err)
	defer broker.Close()
	exec := func(query string) {
		t.Helper()
		_, err := broker.ExecContext(ctx, query)
		must(err)
	}
	makeMail := func(outcome string) uuid.UUID {
		t.Helper()
		queued, err := store.EnqueueMail(ctx, storage.MailIntent{SiteID: site, Key: uuid.NewString(),
			From: "sensitive-sender@example.test", To: "sensitive-recipient@example.test", Subject: "sensitive subject",
			Body: "sensitive body and verification token", Locale: "en", Template: "1", Action: "operator"})
		must(err)
		claim, err := store.ClaimMail(ctx, site, queued.ID)
		must(err)
		if outcome == "unknown" || outcome == "accepted" || outcome == "crash" {
			must(store.BeginMailSubmission(ctx, claim))
		}
		if outcome == "crash" {
			// Only the disposable fixture changes the clock-visible lease.
			exec("UPDATE mail_intents SET available_at='2000-01-01' WHERE state='leased'")
			held, err := store.ClaimMail(ctx, site, queued.ID)
			must(err)
			if held.State != "unknown" {
				t.Fatal("expired submission lease was not quarantined")
			}
		} else {
			_, err := store.FinishMail(ctx, claim, outcome, "fixture_result")
			must(err)
		}
		return queued.ID
	}
	first := makeMail("unknown")
	var requests atomic.Int64
	var disconnect atomic.Bool
	disconnect.Store(true)
	type receivedAlert struct {
		event, mail string
		outcome     string
		body        string
	}
	seen := make(map[string]receivedAlert)
	var recorded sync.Mutex
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		var payload map[string]any
		if err != nil || json.Unmarshal(body, &payload) != nil || len(payload) != 7 ||
			payload["site_id"] != site.String() || payload["type"] != "mail.failure.v1" || payload["mail_attempt"] != float64(1) ||
			r.Header.Get("Authorization") != "Bearer sink-fixture-secret" || r.Header.Get("Idempotency-Key") != payload["event_id"] ||
			bytes.Contains(body, []byte("sensitive")) || bytes.Contains(body, []byte("fixture_result")) {
			t.Error("notification exposed private mail fields or used the wrong receiver contract")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		id, ok := payload["event_id"].(string)
		mailID, hasMail := payload["mail_id"].(string)
		outcome, hasOutcome := payload["outcome"].(string)
		if !ok || !hasMail || !hasOutcome {
			t.Error("notification lacks a stable event or mail identifier")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		event := receivedAlert{event: id, mail: mailID, outcome: outcome, body: string(body)}
		recorded.Lock()
		prior, exists := seen[id]
		if !exists {
			seen[id] = event
		}
		recorded.Unlock()
		if exists && prior != event {
			t.Error("a repeated idempotency key changed provenance or payload")
		}
		if disconnect.CompareAndSwap(true, false) {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer sink.Close()
	write("token", "sink-fixture-secret\r\n")
	config := write("alerts.json", `{"version":1,"site_id":"`+site.String()+`","endpoint":"`+sink.URL+`","token_file":"token"}`)
	flags := []string{"--mail-alerts-config-file", config}
	notify := append([]string{"mail", "notify", "--site-id", site.String()}, flags...)
	start, returns := make(chan struct{}), make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, err := cli(dsnPath, notify...)
			returns <- err
		}()
	}
	close(start)
	must(<-returns)
	must(<-returns)
	if requests.Load() != 1 {
		t.Fatal("two workers sent the same claimed event concurrently")
	}
	if got := run(dsnPath, notify...); len(got) != 0 || requests.Load() != 1 {
		t.Fatal("the missing acknowledgement was retried before backoff")
	}
	exec("UPDATE mail_failure_alerts SET available_at='2000-01-01' WHERE delivery_state='ready'")
	if got := run(dsnPath, notify...); !bytes.Contains(got, []byte(`"notification_state":"delivered"`)) || requests.Load() != 2 {
		t.Fatal("retry did not receive a durable acknowledgement")
	}
	_, err = store.ReconcileMail(ctx, site, first, "failed", false)
	must(err)
	failed, crashed := makeMail("failed"), makeMail("crash")
	makeMail("transient")
	makeMail("accepted")
	other := append([]string{"mail", "notify", "--site-id", uuid.NewString()}, flags...)
	if _, err := cli(dsnPath, other...); err == nil || requests.Load() != 2 {
		t.Fatal("another site's worker could use this site's sink")
	}
	run(dsnPath, "worker", "--once")
	if requests.Load() != 2 {
		t.Fatal("an unconfigured worker contacted the independent sink")
	}
	private, themes, bundle, artifacts := t.TempDir(), t.TempDir(), filepath.Join(work, "backup"), filepath.Join(work, "restored")
	run(dsnPath, "backup", "--output", bundle, "--private-files-dir", private, "--themes-dir", themes)
	run(dsnPath, append(notify, "--limit", "1")...)
	if requests.Load() != 3 {
		t.Fatal("source did not acknowledge an event after the snapshot")
	}
	destination := "ps_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	exec("CREATE DATABASE " + destination)
	destinationDSN := write("restored.dsn", dsnFor(destination))
	run(destinationDSN, "restore", "--input", bundle, "--assets-dir", artifacts)
	if _, err := cli(destinationDSN, notify...); !errors.Is(err, storage.ErrRestoreMaintenance) || requests.Load() != 3 {
		t.Fatalf("restore maintenance allowed the webhook or returned an unexpected error: %v", err)
	}
	run(destinationDSN, "restore", "finish", "--assets-dir", artifacts)
	worker := append([]string{"worker", "--once"}, flags...)
	workerResult := run(destinationDSN, worker...)
	nextResult := run(destinationDSN, worker...)
	if requests.Load() != 5 {
		restored, err := sql.Open(driver, dsnFor(destination))
		must(err)
		defer restored.Close()
		var all, ready int
		must(restored.QueryRowContext(ctx, "SELECT COUNT(*) FROM mail_failure_alerts").Scan(&all))
		must(restored.QueryRowContext(ctx, "SELECT COUNT(*) FROM mail_failure_alerts WHERE delivery_state='ready'").Scan(&ready))
		t.Fatalf("native replay sent %d requests; %d restored alerts, %d ready, workers %s / %s", requests.Load(), all, ready, workerResult, nextResult)
	}
	recorded.Lock()
	defer recorded.Unlock()
	got := make(map[string]string)
	for _, event := range seen {
		got[event.mail] = event.outcome
	}
	if len(seen) != 3 || got[first.String()] != "unknown" || got[failed.String()] != "failed" || got[crashed.String()] != "unknown" {
		t.Fatalf("receiver recorded the wrong alert episodes: %v", got)
	}
	t.Log("scoped webhook, concurrent claims, stable retry and native restore hold/replay passed")
}
