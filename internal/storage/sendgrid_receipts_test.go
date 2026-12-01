package storage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSendGridReceiptContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site := uuid.New()
	cleanupMailFixture(t, ctx, store, site)
	status, err := store.EnqueueMail(ctx, MailIntent{SiteID: site, Key: "sendgrid-receipt", From: "sender@example.test", To: "recipient@example.test", Subject: "Subject", Body: "private", Locale: "en", Template: "1", Action: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimMail(ctx, site, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.BeginMailSubmission(ctx, claim); err != nil {
		t.Fatal(err)
	}
	receipt := MailReceipt{Provider: "sendgrid", ID: "<Case-Sensitive@example.test>"}
	if _, err = store.FinishMailWithReceipt(ctx, claim, "accepted", "sendgrid_accepted", receipt); err != nil {
		t.Fatal(err)
	}
	detail, err := store.MailDetail(ctx, site, status.ID)
	if err != nil || len(detail.History) != 1 || detail.History[0].Provider != "sendgrid" || !detail.History[0].ReceiptAvailable {
		t.Fatal("missing private receipt")
	}
	raw, err := json.Marshal(detail)
	if err != nil || strings.Contains(string(raw), receipt.ID) {
		t.Fatal("receipt leaked")
	}
	checkGuardedDowngrade(t, store, "000284_sendgrid_receipts", "retained SendGrid receipts")
	if _, err = store.db.ExecContext(ctx, store.bind("UPDATE mail_attempts SET provider=NULL,provider_receipt=NULL WHERE site_id=? AND mail_id=?"), store.id(site), store.id(status.ID)); err != nil {
		t.Fatal(err)
	}
	family := "mysql"
	if store.engine == PostgreSQL {
		family = "postgres"
	}
	for _, direction := range []string{"down", "up"} {
		sql, err := coreMigrations.ReadFile("migrations/" + family + "/000284_sendgrid_receipts." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if store.engine == PostgreSQL || direction == "up" {
			_, err = store.db.ExecContext(ctx, string(sql))
		} else {
			err = (mysqlMigrationDriver{db: store.db, ctx: ctx, engine: store.engine}).Run(strings.NewReader(string(sql)))
		}
		if err != nil {
			t.Fatalf("migration %s: %v", direction, err)
		}
	}
}

func TestSendGridReceiptRestoreSource(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	status, err := store.EnqueueMail(ctx, MailIntent{SiteID: contractSite, Key: "sendgrid-restore", From: "sender@example.test", To: "recipient@example.test", Subject: "Subject", Body: "Body", Locale: "en", Template: "1", Action: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimMail(ctx, contractSite, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.BeginMailSubmission(ctx, claim); err != nil {
		t.Fatal(err)
	}
	if _, err = store.FinishMailWithReceipt(ctx, claim, "accepted", "sendgrid_accepted", MailReceipt{Provider: "sendgrid", ID: "<restore@example.test>"}); err != nil {
		t.Fatal(err)
	}
}

func TestSendGridReceiptRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	if err := store.VerifyMailState(ctx); err != nil {
		t.Fatal(err)
	}
	var id uuid.UUID
	var created, expiry time.Time
	var receipt string
	err := store.db.QueryRowContext(ctx, store.bind("SELECT m.mail_id,m.created_at,m.retain_until,a.provider_receipt FROM mail_intents m JOIN mail_attempts a ON a.site_id=m.site_id AND a.mail_id=m.mail_id WHERE m.site_id=? AND a.provider='sendgrid'"), store.id(contractSite)).Scan(&id, &created, &expiry, &receipt)
	if err != nil || receipt != "<restore@example.test>" || expiry.Sub(created) != mailRetention {
		t.Fatal("native restore changed SendGrid receipt or expiry")
	}
	detail, err := store.MailDetail(ctx, contractSite, id)
	if err != nil || len(detail.History) != 1 || !detail.History[0].ReceiptAvailable {
		t.Fatal("restored receipt unavailable")
	}
	raw, err := json.Marshal(detail)
	if err != nil || strings.Contains(string(raw), receipt) {
		t.Fatal("restored receipt leaked")
	}
}
