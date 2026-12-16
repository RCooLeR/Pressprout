package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	delivery "github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestMailTestSimulation(t *testing.T) {
	args := []string{"pressprout", "mail", "test", "--site-id", uuid.NewString(), "--simulate",
		"--idempotency-key", "simulate", "--from", "sender@example.org", "--to", "recipient@example.org"}
	var output bytes.Buffer
	if err := Run(t.Context(), args, &output); err != nil || strings.TrimSpace(output.String()) != `{"state":"simulated"}` {
		t.Fatalf("simulation returned %s, %v", output.String(), err)
	}
	if err := Run(t.Context(), append(args, "--require-accepted"), &output); err == nil {
		t.Fatal("simulation allowed required acceptance")
	}
}

func TestMailRoutingCLIContract(t *testing.T) {
	dsn, database := os.Getenv("PRESSPROUT_TEST_DSN"), os.Getenv("PRESSPROUT_TEST_DATABASE")
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || dsn == "" {
		t.Skip("SMTP routing CLI contract requires a disposable database")
	}
	if !regexp.MustCompile(`^ps_[0-9a-f]{32}$`).MatchString(database) {
		t.Fatal("expected a disposable storage contract database")
	}
	engine := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE"))
	checkBackupTestDSN(t, engine, dsn, database)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"ADDR", "MODE", "USERNAME", "PASSWORD_FILE", "ALLOW_LOCAL_PLAINTEXT", "ROUTES_FILE"} {
		key := "PRESSPROUT_SMTP_" + name
		t.Setenv(key, "")
		check(os.Unsetenv(key))
	}
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		check(os.WriteFile(path, []byte(body), 0600))
		return path
	}
	primary := listenMailRoute(t)
	bulk := listenMailRoute(t)
	backup := listenMailRoute(t)
	const primaryFrom, backupFrom = "primary@relay.example.net", "backup@relay.example.net"
	routes := write("routes.json", fmt.Sprintf(`{
		"version":1,"default":"primary","fallback":"backup",
		"connections":{
			"primary":{"address":%q,"mode":"plain","allow_local_plaintext":true},
			"bulk":{"address":%q,"mode":"plain","allow_local_plaintext":true},
			"backup":{"address":%q,"mode":"plain","allow_local_plaintext":true}
		},"senders":{"list@example.org":"bulk"}
	}`, primary.Addr().String(), bulk.Addr().String(), backup.Addr().String()))
	overrideRoutes := write("override-routes.json", fmt.Sprintf(`{
		"version":1,"default":"primary","fallback":"backup",
		"connections":{
			"primary":{"address":%q,"mode":"plain","allow_local_plaintext":true,"from_address":%q,"match_return_path":true},
			"bulk":{"address":%q,"mode":"plain","allow_local_plaintext":true,"use_fallback":true},
			"backup":{"address":%q,"mode":"plain","allow_local_plaintext":true,"from_address":%q}
		},"senders":{"list@example.org":"bulk"}
	}`, primary.Addr().String(), primaryFrom, bulk.Addr().String(), backup.Addr().String(), backupFrom))
	base := []string{"pressprout", "--engine", string(engine), "--dsn-file", write("database", dsn)}
	check(Run(ctx, append(base, "migrate"), &bytes.Buffer{}))
	site := uuid.New()
	const sender, list, recipient = "sender@example.org", "list@example.org", "recipient@example.org"
	const subject, body = "Routing fixture subject", "Routing fixture body"
	bodyFile := write("body", body)
	type result struct {
		storage.MailStatus
		ConnectionKey         string                `json:"connection_key"`
		FallbackConnectionKey string                `json:"fallback_connection_key"`
		History               []storage.MailAttempt `json:"history"`
	}
	cli := func(args ...string) (string, error) {
		var output bytes.Buffer
		err := Run(ctx, append(base, append(args, "--site-id", site.String())...), &output)
		return output.String(), err
	}
	read := func(args ...string) result {
		t.Helper()
		output, err := cli(args...)
		check(err)
		var got result
		check(json.Unmarshal([]byte(output), &got))
		return got
	}
	mailTest := func(key, from string, flags ...string) []string {
		return append([]string{"mail", "test", "--idempotency-key", key, "--from", from, "--to", recipient}, flags...)
	}
	enqueue := func(key, from string) uuid.UUID {
		t.Helper()
		got := read("mail", "enqueue", "--idempotency-key", key, "--from", from, "--to", recipient,
			"--subject", subject, "--body-file", bodyFile, "--template-version", "1")
		if got.ID == uuid.Nil || got.State != "queued" || got.Attempts != 0 {
			t.Fatalf("enqueue %s returned %+v", key, got.MailStatus)
		}
		return got.ID
	}
	checkHistory := func(id uuid.UUID, state string, want ...storage.MailAttempt) {
		t.Helper()
		output, err := cli("mail", "status", "--mail-id", id.String())
		check(err)
		var got result
		check(json.Unmarshal([]byte(output), &got))
		if got.ID != id || got.State != state || got.Attempts != len(want) || len(got.History) != len(want) {
			t.Fatalf("status returned %+v, want %s and %d attempts", got, state, len(want))
		}
		for i, attempt := range got.History {
			if attempt.Number != len(want)-i || attempt.FinishedAt == nil || attempt.ConnectionKey != want[i].ConnectionKey ||
				attempt.Outcome != want[i].Outcome || attempt.Code != want[i].Code {
				t.Fatalf("mail history entry %+v, want route %q, outcome %q and code %q", attempt, want[i].ConnectionKey, want[i].Outcome, want[i].Code)
			}
		}
		for _, private := range []string{sender, list, recipient, subject, body, routes, overrideRoutes, primaryFrom, backupFrom,
			primary.Addr().String(), bulk.Addr().String(), backup.Addr().String()} {
			if strings.Contains(output, private) {
				t.Fatal("mail status exposed private delivery data")
			}
		}
	}
	routeFlag := []string{"--smtp-routes-file", routes}
	driver := "mysql"
	if engine == storage.PostgreSQL {
		driver = "pgx"
	}
	db, err := sql.Open(driver, dsn)
	check(err)
	t.Cleanup(func() { _ = db.Close() })

	var rowsBefore, rowsAfter int
	check(db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mail_intents").Scan(&rowsBefore))
	for _, fixture := range []struct{ sender, route, fallback string }{{sender, "primary", "backup"}, {"list@EXAMPLE.ORG", "bulk", ""}} {
		plan := read(mailTest("simulate", fixture.sender, "--simulate", routeFlag[0], routeFlag[1])...)
		if plan.State != "simulated" || plan.ConnectionKey != fixture.route || plan.FallbackConnectionKey != fixture.fallback || plan.ID != uuid.Nil {
			t.Fatalf("simulation chose unexpected relay: %+v", plan)
		}
	}
	if _, err := cli(mailTest("ambiguous", sender, routeFlag[0], routeFlag[1], "--smtp-addr", primary.Addr().String())...); err == nil {
		t.Fatal("accepted a routes file alongside legacy SMTP flags")
	}
	for _, listener := range []*net.TCPListener{primary, bulk, backup} {
		assertMailRouteIdle(t, listener)
	}
	check(db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mail_intents").Scan(&rowsAfter))
	if rowsBefore != rowsAfter {
		t.Fatal("simulation or ambiguous SMTP settings persisted a mail intent")
	}

	drain := append([]string{"mail", "drain", "--limit", "1"}, routeFlag...)
	worker := append([]string{"worker", "--once"}, routeFlag...)
	accepted := startMailRoute(t, bulk, list, recipient, "250 fixture accepted")
	got := read(mailTest("bulk", list, "--require-accepted", routeFlag[0], routes)...)
	accepted(got.ID)
	checkHistory(got.ID, "accepted", storage.MailAttempt{ConnectionKey: "bulk", Outcome: "accepted", Code: "smtp_250"})

	// A second claimant arriving after delivery must see the completed attempt.
	store, err := storage.Open(ctx, engine, dsn)
	check(err)
	defer store.Close()
	transport, err := delivery.LoadRoutes(routes)
	check(err)
	current, err := runMailAttempt(ctx, store, transport, site, got.ID)
	check(err)
	if current.ID != got.ID || current.State != "accepted" || current.Attempts != 1 {
		t.Fatalf("late claim returned %+v", current)
	}

	deny := startMailRoute(t, primary, sender, recipient, "550 fixture rejection")
	output, err := cli(mailTest("strict", sender, "--require-accepted", routeFlag[0], routes)...)
	if err == nil {
		t.Fatal("required acceptance succeeded despite rejection")
	}
	var refused result
	check(json.Unmarshal([]byte(output), &refused))
	deny(refused.ID)
	if refused.State != "failed" || read(mailTest("strict", sender, routeFlag...)...).State != "failed" {
		t.Fatal("rejection did not preserve the failed JSON result")
	}

	failed := enqueue("permanent", sender)
	rejected := startMailRoute(t, primary, sender, recipient, "550 fixture rejection")
	read(drain...)
	rejected(failed)
	checkHistory(failed, "failed", storage.MailAttempt{ConnectionKey: "primary", Outcome: "failed", Code: "smtp_550"})
	assertMailRouteIdle(t, backup)

	retried := enqueue("retry", sender)
	temporary := startMailRoute(t, primary, sender, recipient, "451 fixture retry")
	read(drain...)
	temporary(retried)
	primaryRetry := storage.MailAttempt{ConnectionKey: "primary", Outcome: "transient", Code: "smtp_451"}
	checkHistory(retried, "queued", primaryRetry)
	assertMailRouteIdle(t, backup)
	makeRetryDue := func(id uuid.UUID) {
		t.Helper()
		// Advance only this intent's availability in the disposable database.
		query := "UPDATE mail_intents SET available_at='2000-01-01 00:00:00' WHERE state='queued' AND site_id=? AND mail_id=?"
		var siteArg, mailArg any = site[:], id[:]
		if engine == storage.PostgreSQL {
			query = "UPDATE mail_intents SET available_at='2000-01-01 00:00:00' WHERE state='queued' AND site_id=$1 AND mail_id=$2"
			siteArg, mailArg = site.String(), id.String()
		}
		updated, err := db.ExecContext(ctx, query, siteArg, mailArg)
		check(err)
		count, err := updated.RowsAffected()
		check(err)
		if count != 1 {
			t.Fatalf("expected one queued retry, updated %d rows", count)
		}
	}
	makeRetryDue(retried)
	unknown := startMailRoute(t, backup, sender, recipient, "")
	_, err = cli(worker...)
	check(err)
	unknown(retried)
	backupUnknown := storage.MailAttempt{ConnectionKey: "backup", Outcome: "unknown", Code: "smtp_ack_lost"}
	checkHistory(retried, "unknown", backupUnknown, primaryRetry)
	_, err = cli(worker...)
	check(err)
	assertMailRouteIdle(t, primary)
	assertMailRouteIdle(t, backup)
	resend := []string{"mail", "reconcile", "--mail-id", retried.String(), "--outcome", "resend"}
	if _, err := cli(resend...); err == nil {
		t.Fatal("reconciliation accepted a resend without duplicate acknowledgment")
	}
	checkHistory(retried, "unknown", backupUnknown, primaryRetry)
	read(append(resend, "--accept-duplicate")...)
	redelivered := startMailRoute(t, primary, sender, recipient, "250 fixture accepted")
	_, err = cli(worker...)
	check(err)
	redelivered(retried)
	checkHistory(retried, "accepted", storage.MailAttempt{ConnectionKey: "primary", Outcome: "accepted", Code: "smtp_250"}, backupUnknown, primaryRetry)
	assertMailRouteIdle(t, backup)

	const routesFlag = "--smtp-routes-file"
	plan := read(mailTest("opt-in-plan", list, "--simulate", routesFlag, overrideRoutes)...)
	if plan.State != "simulated" || plan.ConnectionKey != "bulk" || plan.FallbackConnectionKey != "backup" {
		t.Fatalf("simulation chose unexpected routes for opted-in sender: %+v", plan)
	}
	optedIn := enqueue("opt-in-retry", list)
	bulkRejected := startMailRoute(t, bulk, list, recipient, "451 fixture retry")
	read("mail", "drain", "--limit", "1", routesFlag, overrideRoutes)
	bulkRejected(optedIn)
	bulkRetry := storage.MailAttempt{ConnectionKey: "bulk", Outcome: "transient", Code: "smtp_451"}
	checkHistory(optedIn, "queued", bulkRetry)
	assertMailRouteIdle(t, backup)
	makeRetryDue(optedIn)
	fallback := startMailRouteWithSender(t, backup, mailRouteSender{original: list, envelope: list, header: backupFrom}, recipient, "250 fixture accepted")
	_, err = cli("worker", "--once", routesFlag, overrideRoutes)
	check(err)
	fallback(optedIn)
	checkHistory(optedIn, "accepted", storage.MailAttempt{ConnectionKey: "backup", Outcome: "accepted", Code: "smtp_250"}, bulkRetry)

	matched := startMailRouteWithSender(t, primary, mailRouteSender{original: sender, envelope: primaryFrom, header: primaryFrom}, recipient, "250 fixture accepted")
	got = read(mailTest("matching-return-path", sender, routesFlag, overrideRoutes)...)
	matched(got.ID)
	checkHistory(got.ID, "accepted", storage.MailAttempt{ConnectionKey: "primary", Outcome: "accepted", Code: "smtp_250"})

	legacy := startMailRoute(t, bulk, sender, recipient, "250 fixture accepted")
	got = read(mailTest("legacy", sender, "--smtp-addr", bulk.Addr().String(), "--smtp-mode", "plain", "--smtp-allow-local-plaintext")...)
	legacy(got.ID)
	checkHistory(got.ID, "accepted", storage.MailAttempt{Outcome: "accepted", Code: "smtp_250"})
}

func listenMailRoute(t *testing.T) *net.TCPListener {
	t.Helper()
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func assertMailRouteIdle(t *testing.T, listener *net.TCPListener) {
	t.Helper()
	if err := listener.SetDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	conn, err := listener.AcceptTCP()
	if err == nil {
		_ = conn.Close()
		t.Fatal("unexpected SMTP connection")
	}
	if networkErr, ok := err.(net.Error); !ok || !networkErr.Timeout() {
		t.Fatalf("could not verify no SMTP connection: %v", err)
	}
	if err := listener.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
}

func startMailRoute(t *testing.T, listener *net.TCPListener, sender, recipient, reply string) func(uuid.UUID) {
	t.Helper()
	return startMailRouteWithSender(t, listener, mailRouteSender{original: sender, envelope: sender, header: sender}, recipient, reply)
}

type mailRouteSender struct {
	original string
	envelope string
	header   string
}

func startMailRouteWithSender(t *testing.T, listener *net.TCPListener, sender mailRouteSender, recipient, reply string) func(uuid.UUID) {
	t.Helper()
	type result struct {
		message *mail.Message
		err     error
	}
	if err := listener.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	done := make(chan result, 1)
	go func() {
		message, err := acceptMailRoute(listener, sender.envelope, recipient, reply)
		done <- result{message, err}
	}()
	return func(id uuid.UUID) {
		t.Helper()
		got := <-done
		if got.err != nil {
			t.Fatal(got.err)
		}
		if from := got.message.Header.Get("From"); from != sender.header {
			t.Fatalf("MIME From %q, want %q", from, sender.header)
		}
		_, domain, _ := strings.Cut(sender.original, "@")
		want := fmt.Sprintf("<%s@%s>", id, domain)
		if messageID := got.message.Header.Get("Message-ID"); messageID != want {
			t.Fatalf("Message-ID %q, want %q", messageID, want)
		}
	}
}

func acceptMailRoute(listener *net.TCPListener, sender, recipient, reply string) (*mail.Message, error) {
	conn, err := listener.AcceptTCP()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return nil, err
	}
	smtp := textproto.NewConn(conn)
	if err := smtp.PrintfLine("220 fixture"); err != nil {
		return nil, err
	}
	for _, step := range []struct{ command, response string }{
		{"EHLO localhost", "250 fixture"},
		{"MAIL FROM:<" + sender + ">", "250 OK"},
		{"RCPT TO:<" + recipient + ">", "250 OK"},
		{"DATA", "354 Send data"},
	} {
		line, err := smtp.ReadLine()
		if err != nil {
			return nil, err
		}
		if line != step.command {
			return nil, fmt.Errorf("SMTP command %q, want %q", line, step.command)
		}
		if err := smtp.PrintfLine("%s", step.response); err != nil {
			return nil, err
		}
	}
	data, err := smtp.ReadDotBytes()
	if err != nil {
		return nil, err
	}
	message, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if reply != "" {
		err = smtp.PrintfLine("%s", reply)
	}
	return message, err
}
