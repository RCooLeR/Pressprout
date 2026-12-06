package storage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMailContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	site := uuid.New()
	cleanupMailFixture(t, ctx, store, site)
	second, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	in := MailIntent{SiteID: site, Key: "fixture-1", From: "sender@example.test", To: "recipient@example.test",
		Subject: "Mail fixture", Body: "Message contents", Locale: "en", Template: "1", Action: "fixture"}
	assertJSONKey := func(value any, want bool) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil || strings.Contains(string(raw), `"connection_key"`) != want {
			t.Fatalf("unexpected connection_key visibility (want %v): %v", want, err)
		}
	}

	first, err := store.EnqueueMail(ctx, in)
	if err != nil || first.State != "queued" {
		t.Fatalf("enqueue returned %+v, %v", first, err)
	}
	again, err := second.EnqueueMail(ctx, in)
	if err != nil || again.ID != first.ID {
		t.Fatalf("idempotent enqueue returned %+v, %v", again, err)
	}
	different := in
	different.Body += " changed"
	if _, err = store.EnqueueMail(ctx, different); !errors.Is(err, ErrConflict) {
		t.Fatalf("different payload reused the same key: %v", err)
	}
	if _, _, err = second.MailStatus(ctx, uuid.New(), first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mail crossed site boundary: %v", err)
	}
	selectRoute := func(sender string, attemptInCycle int) string {
		if sender == in.From {
			switch attemptInCycle {
			case 1:
				return "primary"
			case 2:
				return "fallback"
			}
		}
		return ""
	}
	if _, err = store.ClaimMailWithRoute(ctx, site, first.ID, func(string, int) string { return "smtp.example.test" }); !errors.Is(err, ErrInvalid) {
		t.Fatalf("claim accepted an invalid connection alias: %v", err)
	}
	claim, err := store.ClaimMailWithRoute(ctx, site, first.ID, selectRoute)
	if err != nil || claim.State != "leased" || claim.Intent.To != in.To || claim.Attempts != 1 || claim.ConnectionKey != "primary" {
		t.Fatalf("claim returned %+v, %v", claim.MailStatus, err)
	}
	assertJSONKey(claim, false)
	unexpectedRoute := func(string, int) string {
		t.Error("route selector called without a new attempt")
		return ""
	}
	if _, err = second.ClaimMailWithRoute(ctx, site, first.ID, unexpectedRoute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second worker claimed the live lease: %v", err)
	}
	if _, err = store.FinishMail(ctx, claim, "accepted", "smtp_250"); !errors.Is(err, ErrConflict) {
		t.Fatalf("acceptance was recorded before the submission marker: %v", err)
	}
	past := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	expire := func() {
		t.Helper()
		if _, err := store.db.ExecContext(ctx, store.bind("UPDATE mail_intents SET available_at=? WHERE site_id=? AND mail_id=?"),
			past, store.id(site), store.id(first.ID)); err != nil {
			t.Fatal(err)
		}
	}
	expire()
	preData, err := second.ClaimMailWithRoute(ctx, site, first.ID, unexpectedRoute)
	if err != nil || preData.State != "queued" || preData.Code != "lease_before_data" {
		t.Fatalf("expired pre-DATA lease returned %+v, %v", preData.MailStatus, err)
	}
	expire()
	claim, err = second.ClaimMailWithRoute(ctx, site, first.ID, selectRoute)
	if err != nil || claim.State != "leased" || claim.Attempts != 2 || claim.ConnectionKey != "fallback" {
		t.Fatalf("second claim returned %+v, %v", claim.MailStatus, err)
	}
	if err = second.BeginMailSubmission(ctx, claim); err != nil {
		t.Fatal(err)
	}
	expire()
	afterData, err := store.ClaimMailWithRoute(ctx, site, first.ID, unexpectedRoute)
	if err != nil || afterData.State != "unknown" || afterData.Code != "lease_after_data" {
		t.Fatalf("expired post-DATA lease returned %+v, %v", afterData.MailStatus, err)
	}
	if _, err = store.ClaimMailWithRoute(ctx, site, first.ID, unexpectedRoute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown submission silently retried: %v", err)
	}
	if _, err = store.ReconcileMail(ctx, site, first.ID, "resend", false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("resend ignored duplicate acknowledgment: %v", err)
	}
	resent, err := store.ReconcileMail(ctx, site, first.ID, "resend", true)
	if err != nil || resent.State != "queued" || resent.ID != first.ID {
		t.Fatalf("operator resend returned %+v, %v", resent, err)
	}
	claim, err = store.ClaimMailWithRoute(ctx, site, first.ID, selectRoute)
	if err != nil || claim.State != "leased" || claim.Attempts != 3 || claim.ConnectionKey != "primary" {
		t.Fatalf("reconciled claim returned %+v, %v", claim.MailStatus, err)
	}
	if err = store.BeginMailSubmission(ctx, claim); err != nil {
		t.Fatal(err)
	}
	accepted, err := store.FinishMail(ctx, claim, "accepted", "smtp_250")
	if err != nil || accepted.State != "accepted" {
		t.Fatalf("acceptance returned %+v, %v", accepted, err)
	}
	status, attempts, err := second.MailStatus(ctx, site, first.ID)
	if err != nil || status.State != "accepted" || len(attempts) != 3 ||
		attempts[0].Outcome != "accepted" || attempts[0].ConnectionKey != "primary" ||
		attempts[1].Outcome != "unknown" || attempts[1].ConnectionKey != "fallback" ||
		attempts[2].Outcome != "transient" || attempts[2].ConnectionKey != "primary" {
		t.Fatalf("status/history returned %+v, %+v, %v", status, attempts, err)
	}
	assertJSONKey(attempts[0], true)
	detail, err := second.MailDetail(ctx, site, first.ID)
	if err != nil || len(detail.Decisions) != 1 || detail.Decisions[0].Resolution != "resend" ||
		detail.Decisions[0].Attempt != 2 || detail.Decisions[0].ActorID != nil {
		t.Fatalf("legacy operator decision = %+v, %v", detail.Decisions, err)
	}
	var recipient, body string
	if err = store.db.QueryRowContext(ctx, store.bind("SELECT recipient,message_body FROM mail_intents WHERE site_id=? AND mail_id=?"),
		store.id(site), store.id(first.ID)).Scan(&recipient, &body); err != nil || recipient != "" || body != "" {
		t.Fatalf("accepted payload was retained, err %v", err)
	}
}

func cleanupMailFixture(t *testing.T, ctx context.Context, store *Store, sites ...uuid.UUID) {
	t.Helper()
	t.Cleanup(func() {
		for _, site := range sites {
			for _, table := range []string{"mail_failure_alerts", "mail_reconciliations", "mail_attempts", "mail_intents"} {
				if _, err := store.db.ExecContext(ctx, store.bind("DELETE FROM "+table+" WHERE site_id=?"), store.id(site)); err != nil {
					t.Errorf("delete disposable mail fixture from %s: %v", table, err)
				}
			}
		}
	})
}
