package mail

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPostmarkResponseOutcomes(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   outcome
	}{
		{"accepted", 200, `{"ErrorCode":0,"MessageID":"d6eedb38-ee64-43c5-86c0-e6a604b3bcb2","Message":"private text"}`, outcome{state: "accepted", code: "postmark_200", receipt: storage.MailReceipt{Provider: "postmark", ID: "d6eedb38-ee64-43c5-86c0-e6a604b3bcb2"}}},
		{"missing receipt", 200, `{"ErrorCode":0}`, outcome{state: "unknown", code: "postmark_unconfirmed"}},
		{"duplicate code", 200, `{"ErrorCode":1,"ErrorCode":0,"MessageID":"d6eedb38-ee64-43c5-86c0-e6a604b3bcb2"}`, outcome{state: "unknown", code: "postmark_unconfirmed"}},
		{"large response", 200, strings.Repeat(" ", maxPostmarkReply+1), outcome{state: "unknown", code: "postmark_unconfirmed"}},
		{"recipient denied", 422, `{"ErrorCode":406,"Message":"private recipient"}`, outcome{state: "failed", code: "postmark_api_406"}},
		{"bad data", 422, "private response", outcome{state: "failed", code: "postmark_422"}},
		{"bad credentials", 401, "private response", outcome{state: "failed", code: "postmark_401"}},
		{"too many requests", 429, "private response", outcome{state: "transient", code: "postmark_429"}},
		{"maintenance", 503, `{"ErrorCode":100}`, outcome{state: "transient", code: "postmark_maintenance"}},
		{"ambiguous server failure", 500, `{"ErrorCode":101}`, outcome{state: "unknown", code: "postmark_unconfirmed"}},
		{"intermediary unavailable", 503, "private response", outcome{state: "unknown", code: "postmark_unconfirmed"}},
		{"intermediary timeout", 504, "private response", outcome{state: "unknown", code: "postmark_unconfirmed"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.body))}
			if got := postmarkResult(response); got != test.want {
				t.Fatalf("received %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestPostmarkTransportTLSAndRecoveryBody(t *testing.T) {
	key := fixtureRecoveryKey(t, "c2")
	transport, err := newPostmarkTransport("test-token", "outbound", "verified@example.test", key)
	if err != nil {
		t.Fatal(err)
	}
	intent := storage.MailIntent{SiteID: uuid.New(), From: "original@example.test", To: "recipient@example.test",
		Action: RecoveryAction, Subject: "Recovery subject"}
	intent.Body, err = key.Seal(intent.SiteID, intent.From, intent.To, "Rendered reset text")
	if err != nil {
		t.Fatal(err)
	}
	claim := storage.MailClaim{MailStatus: storage.MailStatus{ID: uuid.New()}, Intent: intent}
	var prepared atomic.Bool
	var requests atomic.Int64
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/redirected" {
			t.Error("Postmark transport followed a redirect")
			return
		}
		var message postmarkMessage
		if !prepared.Load() || !validPostmarkTestRequest(r, "test-token", &message) ||
			message.From != "verified@example.test" || message.To != intent.To || message.TextBody != "Rendered reset text" ||
			message.Subject != intent.Subject || message.MessageStream != "outbound" || message.TrackOpens || message.TrackLinks != "None" ||
			len(message.Headers) != 1 || message.Headers[0] != (postmarkHeader{Name: "Message-ID", Value: deliveryMessageID(claim)}) {
			t.Error("unexpected payload, tracking, or submission order")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, "/redirected", http.StatusTemporaryRedirect)
	}))
	usePostmarkFixture(transport, server)
	if got, err := transport.send(t.Context(), claim, func(context.Context) error { prepared.Store(true); return nil }); err != nil ||
		got != (outcome{state: "unknown", code: "postmark_unconfirmed"}) || requests.Load() != 1 {
		t.Fatalf("redirect received %+v, %v", got, err)
	}
	transport.recoveryKey = nil
	if got, err := transport.send(t.Context(), claim, func(context.Context) error { t.Fatal("submitted without key"); return nil }); err != nil ||
		got != (outcome{state: "transient", code: "recovery_key_unavailable"}) || requests.Load() != 1 {
		t.Fatalf("missing key received %+v, %v", got, err)
	}
}

func TestPostmarkRoutesConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "routes.json")
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte("postmark-fixture\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const config = `{"version":1,"default":"provider","connections":{"provider":{"transport":"postmark","token_file":"token","message_stream":"pressprout","from_address":"verified@example.test"}}}`
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(config)
	routes, err := LoadRoutes(path)
	if err != nil {
		t.Fatal(err)
	}
	provider := routes.connections["provider"].transport.(*postmarkTransport)
	if provider.token != "postmark-fixture" || provider.stream != "pressprout" || provider.from != "verified@example.test" {
		t.Fatal("invalid Postmark route configuration")
	}
	for _, invalid := range []string{
		strings.Replace(config, `"token_file":"token"`, `"token":"secret"`, 1),
		strings.Replace(config, `"transport":"postmark"`, `"transport":"smtp"`, 1),
		strings.Replace(config, `"token_file":"token"`, `"token_file":"token","address":"api.other.test:443"`, 1),
		strings.Replace(config, `"token_file":"token"`, `"token_file":"token","endpoint":"https://other.test/email"`, 1),
		strings.Replace(config, `"token_file":"token"`, `"token_file":"token","match_return_path":true`, 1),
	} {
		write(invalid)
		if _, err := LoadRoutes(path); err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), path) {
			t.Fatal("invalid Postmark settings were accepted or exposed")
		}
	}
}

func TestPostmarkWorkerContract(t *testing.T) {
	dsn, name := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_ENGINE") != "postgres" || dsn == "" {
		t.Skip("requires a disposable PostgreSQL mail fixture")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || !regexp.MustCompile(`^ps_[a-f0-9]{32}$`).MatchString(name) || config.Database != name ||
		config.Host != "127.0.0.1" || config.Port != 5432 || len(config.Fallbacks) != 0 {
		t.Fatal("not a local disposable PostgreSQL mail fixture")
	}
	ctx := t.Context()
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
	database, err := sql.Open("pgx", dsn)
	must(err)
	defer database.Close()
	primary, err := newPostmarkTransport("primary-token", "outbound", "", nil)
	must(err)
	backup, err := newPostmarkTransport("backup-token", "outbound", "", nil)
	must(err)
	var calls atomic.Int64
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		token := r.Header.Get("X-Postmark-Server-Token")
		var message postmarkMessage
		if (token != "primary-token" && token != "backup-token") || !validPostmarkTestRequest(r, token, &message) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch message.Subject {
		case "Possibly accepted":
			if token != "primary-token" {
				t.Error("unknown send reached fallback")
			}
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
			return
		case "Rate limited":
			if token == "primary-token" {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
		}
		fmt.Fprintln(w, `{"ErrorCode":0,"MessageID":"d6eedb38-ee64-43c5-86c0-e6a604b3bcb2","Message":"private response"}`)
	}))
	usePostmarkFixture(primary, server)
	usePostmarkFixture(backup, server)
	routes := &Routes{defaultKey: "primary", connections: map[string]namedConnection{
		"primary": {transport: primary, fallback: "backup"}, "backup": {transport: backup},
	}}
	site := uuid.New()
	send := func(subject, state, code string) uuid.UUID {
		t.Helper()
		queued, err := store.EnqueueMail(ctx, storage.MailIntent{SiteID: site, Key: uuid.NewString(),
			From: "from@example.test", To: "to@example.test", Subject: subject, Body: "Fixture body",
			Locale: "en", Template: "1", Action: "operator"})
		must(err)
		got, err := routes.RunNext(ctx, store, site, queued.ID)
		must(err)
		if got.State != state || got.Code != code {
			t.Fatalf("durable attempt returned %+v", got)
		}
		return got.ID
	}
	send("Accepted", "accepted", "postmark_200")
	unknown := send("Possibly accepted", "unknown", "postmark_ack_lost")
	if _, err := routes.RunNext(ctx, store, site, unknown); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("unknown send was claimable: %v", err)
	}
	rateLimited := send("Rate limited", "queued", "postmark_429")
	_, err = database.ExecContext(ctx, "UPDATE mail_intents SET available_at='2000-01-01' WHERE site_id=$1 AND mail_id=$2 AND state='queued'", site, rateLimited)
	must(err)
	got, err := routes.RunNext(ctx, store, site, rateLimited)
	must(err)
	detail, err := store.MailDetail(ctx, site, rateLimited)
	must(err)
	if got.State != "accepted" || calls.Load() != 4 || len(detail.History) != 2 ||
		detail.History[0].ConnectionKey != "backup" || detail.History[1].Code != "postmark_429" {
		t.Fatalf("definite retry did not reach the fallback: %+v", detail)
	}
}

func validPostmarkTestRequest(r *http.Request, token string, message *postmarkMessage) bool {
	return r.TLS != nil && r.Method == http.MethodPost && r.URL.Path == "/email" && r.Host == "api.postmarkapp.com" &&
		r.Header.Get("X-Postmark-Server-Token") == token && r.Header.Get("Accept") == "application/json" &&
		json.NewDecoder(r.Body).Decode(message) == nil
}

func usePostmarkFixture(provider *postmarkTransport, server *httptest.Server) {
	// The standard in-memory transport routes even the fixed Postmark authority
	// to this fixture. Retain the production redirect policy and timeout.
	provider.transport = server.Client().Transport
}
