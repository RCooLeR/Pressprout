package storage

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMailReceiptValidation(t *testing.T) {
	for _, tc := range []struct {
		receipt MailReceipt
		want    bool
	}{
		{MailReceipt{}, true},
		{MailReceipt{Provider: "ses", ID: "Case-Sensitive-123"}, true},
		{MailReceipt{Provider: "mailgun", ID: "<Case-Sensitive@example.test>"}, true},
		{MailReceipt{Provider: "sendgrid", ID: "Case-Sensitive-ID"}, true},
		{MailReceipt{Provider: "sendgrid", ID: "bad id"}, false},
		{MailReceipt{Provider: "mailgun", ID: "invalid\nreceipt"}, false},
		{MailReceipt{Provider: "postmark", ID: "d6eedb38-ee64-43c5-86c0-e6a604b3bcb2"}, true},
		{MailReceipt{Provider: "ses", ID: " space"}, false},
		{MailReceipt{Provider: "ses", ID: strings.Repeat("x", 257)}, false},
		{MailReceipt{Provider: "ses", ID: "x\ny"}, false},
		{MailReceipt{Provider: "postmark", ID: "D6EEDB38-EE64-43C5-86C0-E6A604B3BCB2"}, false},
		{MailReceipt{Provider: "postmark", ID: uuid.Nil.String()}, false},
		{MailReceipt{Provider: "other", ID: "id"}, false},
		{MailReceipt{Provider: "ses"}, false},
		{MailReceipt{ID: "id"}, false},
	} {
		if got := validMailReceipt(tc.receipt); got != tc.want {
			t.Errorf("receipt validity = %v, want %v", got, tc.want)
		}
	}
}

func TestMailReceiptContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site := uuid.New()
	cleanupMailFixture(t, ctx, store, site)
	intent := MailIntent{SiteID: site, Key: "receipt-fixture", From: "sender@example.test", To: "recipient@example.test", Subject: "Subject", Body: "Private message", Locale: "en", Template: "1", Action: "fixture"}
	status, err := store.EnqueueMail(ctx, intent)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimMail(ctx, site, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	receipt := MailReceipt{Provider: "ses", ID: "Case-Sensitive-Receipt"}
	if _, err := store.FinishMailWithReceipt(ctx, claim, "unknown", "ses_unknown", receipt); !errors.Is(err, ErrInvalid) {
		t.Fatalf("receipt on unknown: %v", err)
	}
	if err := store.BeginMailSubmission(ctx, claim); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishMailWithReceipt(ctx, claim, "accepted", "ses_accepted", receipt); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishMailWithReceipt(ctx, claim, "accepted", "ses_accepted", receipt); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale completion: %v", err)
	}
	var provider, id, body string
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT a.provider,a.provider_receipt,m.message_body FROM mail_attempts a JOIN mail_intents m ON m.site_id=a.site_id AND m.mail_id=a.mail_id WHERE a.site_id=? AND a.mail_id=? AND a.attempt=1`), store.id(site), store.id(status.ID)).Scan(&provider, &id, &body); err != nil {
		t.Fatal(err)
	}
	if provider != "ses" || id != receipt.ID || body != "" {
		t.Fatal("accepted outcome, receipt and body erasure were not committed together")
	}
	detail, err := store.MailDetail(ctx, site, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.History) != 1 || detail.History[0].Provider != "ses" || !detail.History[0].ReceiptAvailable {
		t.Fatalf("detail=%+v", detail)
	}
	raw, err := json.Marshal(detail)
	if err != nil || strings.Contains(string(raw), receipt.ID) {
		t.Fatal("provider receipt leaked in operator detail")
	}
	// Database constraints reject incomplete pairs, and restore validation rejects
	// syntactically invalid legacy data even if it bypassed application validation.
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE mail_attempts SET provider=NULL WHERE site_id=? AND mail_id=? AND attempt=1`), store.id(site), store.id(status.ID)); err == nil {
		t.Fatal("database accepted an incomplete receipt pair")
	}
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE mail_attempts SET provider_receipt='bad space' WHERE site_id=? AND mail_id=? AND attempt=1`), store.id(site), store.id(status.ID)); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyMailState(ctx); err == nil {
		t.Fatal("restore verifier accepted malformed receipt")
	}
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE mail_attempts SET provider_receipt=? WHERE site_id=? AND mail_id=? AND attempt=1`), receipt.ID, store.id(site), store.id(status.ID)); err != nil {
		t.Fatal(err)
	}
	checkGuardedDowngrade(t, store, "000267_mail_receipts", "retained provider receipts")
	// A synthetic history exceeds normal retry limits to exercise the 128-row bound.
	for attempt := 2; attempt <= 130; attempt++ {
		if _, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO mail_attempts(site_id,mail_id,attempt,started_at,finished_at,outcome,outcome_code,provider,provider_receipt) VALUES (?,?,?,?,?,'accepted','ses_accepted','ses',?)`), store.id(site), store.id(status.ID), attempt, status.CreatedAt, status.CreatedAt, receipt.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE mail_intents SET attempts=130 WHERE site_id=? AND mail_id=?`), store.id(site), store.id(status.ID)); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyMailState(ctx); err != nil {
		t.Fatal(err)
	}
	originalExpiry := status.RetainUntil
	if _, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO `+store.restoreTable()+` (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES (1,?,?,?,'restoring')`), site.String(), uuid.NewString(), strings.Repeat("0", 64)); err != nil {
		t.Fatal(err)
	}
	if err := store.HoldRestoredMail(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `DELETE FROM `+store.restoreTable()+` WHERE singleton=1`); err != nil {
		t.Fatal(err)
	}
	restored, _, err := store.MailStatus(ctx, site, status.ID)
	if err != nil || !restored.RetainUntil.Equal(originalExpiry) {
		t.Fatal("restore changed the receipt retention deadline")
	}
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE mail_intents SET retain_until=? WHERE site_id=? AND mail_id=?`), time.Now().Add(-time.Minute), store.id(site), store.id(status.ID)); err != nil {
		t.Fatal(err)
	}
	detail, err = store.MailDetail(ctx, site, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.History[0].ReceiptAvailable || detail.History[0].Provider != "" {
		t.Fatal("expired receipt visible before pruning")
	}
	more, err := store.PruneMail(ctx, site)
	if err != nil || !more {
		t.Fatalf("receipt prune: more=%v err=%v", more, err)
	}
	var remaining int
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM mail_attempts WHERE site_id=? AND mail_id=? AND provider_receipt IS NOT NULL`), store.id(site), store.id(status.ID)).Scan(&remaining); err != nil || remaining != 2 {
		t.Fatalf("bounded prune retained %d, err=%v", remaining, err)
	}
	more, err = store.PruneMail(ctx, site)
	if err != nil || !more {
		t.Fatalf("second prune: more=%v err=%v", more, err)
	}
	other := intent
	other.Key = "other-expired-parent"
	otherStatus, err := store.EnqueueMail(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	otherClaim, err := store.ClaimMail(ctx, site, otherStatus.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.BeginMailSubmission(ctx, otherClaim); err != nil {
		t.Fatal(err)
	}
	lower := MailReceipt{Provider: "ses", ID: "case-sensitive-receipt"}
	if _, err := store.FinishMailWithReceipt(ctx, otherClaim, "accepted", "ses_accepted", lower); err != nil {
		t.Fatal(err)
	}
	var storedLower string
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT provider_receipt FROM mail_attempts WHERE site_id=? AND mail_id=? AND attempt=1`), store.id(site), store.id(otherStatus.ID)).Scan(&storedLower); err != nil || storedLower != lower.ID {
		t.Fatal("SES receipt case was not preserved")
	}
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE mail_intents SET retain_until=? WHERE site_id=? AND mail_id=?`), time.Now().Add(-time.Minute), store.id(site), store.id(otherStatus.ID)); err != nil {
		t.Fatal(err)
	}
	more, err = store.PruneMail(ctx, site)
	if err != nil || !more {
		t.Fatalf("alternate parent prune: more=%v err=%v", more, err)
	}
	more, err = store.PruneMail(ctx, site)
	if err != nil || more {
		t.Fatalf("drained prune: more=%v err=%v", more, err)
	}
	// Exercise actual engine downgrade guards: 268 first, then 267 after pruning.
	family := "mysql"
	if store.engine == PostgreSQL {
		family = "postgres"
	}
	runDDL := func(name string) {
		t.Helper()
		ddl, err := coreMigrations.ReadFile("migrations/" + family + "/" + name + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if store.engine == PostgreSQL || name != "000267_mail_receipts.down" {
			_, err = store.db.ExecContext(ctx, string(ddl))
		} else {
			driver := mysqlMigrationDriver{db: store.db, ctx: ctx, engine: store.engine}
			err = driver.Run(strings.NewReader(string(ddl)))
		}
		if err != nil {
			t.Fatalf("migration %s: %v", name, err)
		}
	}
	runDDL("000268_mail_receipt_lookup.down")
	runDDL("000267_mail_receipts.down")
	runDDL("000267_mail_receipts.up")
	runDDL("000268_mail_receipt_lookup.up")
}

func TestMailReceiptFailures(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site := uuid.New()
	cleanupMailFixture(t, ctx, store, site)
	makeClaim := func(key string) MailClaim {
		t.Helper()
		status, err := store.EnqueueMail(ctx, MailIntent{SiteID: site, Key: key, From: "sender@example.test", To: "recipient@example.test", Subject: "Subject", Body: "Body", Locale: "en", Template: "1", Action: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		claim, err := store.ClaimMail(ctx, site, status.ID)
		if err != nil {
			t.Fatal(err)
		}
		return claim
	}
	receipt := MailReceipt{Provider: "ses", ID: "private-Receipt"}
	rejected := makeClaim("rejected")
	if _, err := store.FinishMailWithReceipt(ctx, rejected, "failed", "ses_rejected", receipt); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rejected receipt: %v", err)
	}
	expired := makeClaim("expired")
	if err := store.BeginMailSubmission(ctx, expired); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, store.bind(`UPDATE mail_intents SET available_at=? WHERE site_id=? AND mail_id=?`), time.Now().Add(-time.Minute), store.id(site), store.id(expired.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishMailWithReceipt(ctx, expired, "accepted", "ses_accepted", receipt); !errors.Is(err, ErrConflict) {
		t.Fatalf("expired claim finish: %v", err)
	}
	interrupted := makeClaim("rollback")
	if err := store.BeginMailSubmission(ctx, interrupted); err != nil {
		t.Fatal(err)
	}
	// Simulate a broken attempt row after acknowledgement; the failed finish must
	// roll back intent state and body erasure instead of inventing acceptance.
	if _, err := store.db.ExecContext(ctx, store.bind(`DELETE FROM mail_attempts WHERE site_id=? AND mail_id=? AND attempt=?`), store.id(site), store.id(interrupted.ID), interrupted.Attempts); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishMailWithReceipt(ctx, interrupted, "accepted", "ses_accepted", receipt); !errors.Is(err, ErrConflict) {
		t.Fatalf("missing attempt finish: %v", err)
	}
	var state, body string
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT state,message_body FROM mail_intents WHERE site_id=? AND mail_id=?`), store.id(site), store.id(interrupted.ID)).Scan(&state, &body); err != nil || state != "leased" || body == "" {
		t.Fatalf("failed transaction state=%s body-retained=%v err=%v", state, body != "", err)
	}
	var count int
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM mail_attempts WHERE site_id=? AND provider_receipt IS NOT NULL`), store.id(site)).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unexpected stored receipt count=%d err=%v", count, err)
	}
}

func TestMailReceiptRestoreSource(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	status, err := store.EnqueueMail(ctx, MailIntent{SiteID: contractSite, Key: "receipt-restore", From: "sender@example.test", To: "recipient@example.test", Subject: "Subject", Body: "Body", Locale: "en", Template: "1", Action: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimMail(ctx, contractSite, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.BeginMailSubmission(ctx, claim); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishMailWithReceipt(ctx, claim, "accepted", "ses_accepted", MailReceipt{Provider: "ses", ID: "restore-Receipt"}); err != nil {
		t.Fatal(err)
	}
}

func TestMailReceiptRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	if err := store.VerifyMailState(ctx); err != nil {
		t.Fatal(err)
	}
	var id uuid.UUID
	var created, expiry time.Time
	var receipt string
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT m.mail_id,m.created_at,m.retain_until,a.provider_receipt FROM mail_intents m JOIN mail_attempts a ON a.site_id=m.site_id AND a.mail_id=m.mail_id WHERE m.site_id=? AND a.provider='ses'`), store.id(contractSite)).Scan(&id, &created, &expiry, &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt != "restore-Receipt" || expiry.Sub(created) != mailRetention {
		t.Fatal("native restore changed receipt or retention deadline")
	}
	detail, err := store.MailDetail(ctx, contractSite, id)
	if err != nil || len(detail.History) != 1 || !detail.History[0].ReceiptAvailable {
		t.Fatalf("restored receipt availability: %+v %v", detail, err)
	}
	raw, err := json.Marshal(detail)
	if err != nil || strings.Contains(string(raw), receipt) {
		t.Fatal("restored receipt leaked")
	}
}
