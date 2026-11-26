package storage

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestRestoredMailContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, other := uuid.New(), uuid.New()
	cleanupMailFixture(t, ctx, store, site, other)
	enqueue := func(siteID uuid.UUID, key string) MailStatus {
		t.Helper()
		status, err := store.EnqueueMail(ctx, MailIntent{
			SiteID: siteID, Key: key, From: "sender@example.test", To: "recipient@example.test",
			Subject: "Subject fixture", Body: "Body fixture", Locale: "en", Template: "1", Action: "fixture",
		})
		if err != nil {
			t.Fatal(err)
		}
		return status
	}
	claim := func(siteID, id uuid.UUID) MailClaim {
		t.Helper()
		mail, err := store.ClaimMailWithRoute(ctx, siteID, id, func(string, int) string { return "primary" })
		if err != nil || mail.State != "leased" {
			t.Fatalf("claim = %+v, %v", mail.MailStatus, err)
		}
		return mail
	}
	finish := func(mail MailClaim, outcome, code string) {
		t.Helper()
		if err := store.BeginMailSubmission(ctx, mail); err != nil {
			t.Fatal(err)
		}
		if _, err := store.FinishMail(ctx, mail, outcome, code); err != nil {
			t.Fatal(err)
		}
	}
	queued := enqueue(site, "queued")
	leased := claim(other, enqueue(other, "leased").ID)
	backedOff := claim(other, enqueue(other, "retry").ID)
	if _, err := store.FinishMail(ctx, backedOff, "transient", "smtp_451"); err != nil {
		t.Fatal(err)
	}
	unknown := claim(site, enqueue(site, "unknown").ID)
	finish(unknown, "unknown", "uncertain_fixture")
	accepted := claim(site, enqueue(site, "accepted").ID)
	finish(accepted, "accepted", "smtp_250")
	if err := store.HoldRestoredMail(ctx); !errors.Is(err, ErrConflict) {
		t.Fatalf("hold on original installation = %v", err)
	}
	for n := range restoreMailBatch {
		enqueue(other, strconv.Itoa(n))
	}

	if _, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO `+store.restoreTable()+
		` (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES (1,?,?,?,'restoring')`),
		site.String(), uuid.NewString(), strings.Repeat("0", 64)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := store.db.ExecContext(ctx, "DELETE FROM "+store.restoreTable()+" WHERE singleton=1"); err != nil {
			t.Error(err)
		}
	})
	if err := store.VerifyMailState(ctx); err != nil {
		t.Fatal(err)
	}
	changeLeaseAttempt := func(outcome string, finished bool) {
		t.Helper()
		finishedAt := "NULL"
		if finished {
			finishedAt = "started_at"
		}
		if _, err := store.db.ExecContext(ctx, store.bind("UPDATE mail_attempts SET outcome=?,finished_at="+finishedAt+
			" WHERE site_id=? AND mail_id=? AND attempt=?"), outcome, store.id(other), store.id(leased.ID), leased.Attempts); err != nil {
			t.Fatal(err)
		}
	}
	changeLeaseAttempt("transient", true)
	if err := store.VerifyMailState(ctx); err == nil {
		t.Fatal("verifier accepted a lease with a finished attempt")
	}
	if err := store.HoldRestoredMail(ctx); err == nil {
		t.Fatal("hold accepted a lease with a finished attempt")
	}
	if status, _, err := store.MailStatus(ctx, site, queued.ID); err != nil || status.State != "queued" {
		t.Fatalf("failed hold changed queued state: %+v, %v", status, err)
	}
	changeLeaseAttempt("started", false)
	if err := store.HoldRestoredMail(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.HoldRestoredMail(ctx); err != nil {
		t.Fatalf("repeat hold = %v", err)
	}
	for _, state := range []string{"queued", "leased"} {
		page, err := store.ListMail(ctx, other, state, uuid.Nil, 100)
		if err != nil || len(page.Items) != 0 || page.Next != "" {
			t.Fatalf("other site retains %s mail: %+v, %v", state, page, err)
		}
	}
	status, attempts, err := store.MailStatus(ctx, other, leased.ID)
	if err != nil || status.State != "unknown" || status.Code != "restore_snapshot" ||
		!status.RetainUntil.Equal(leased.RetainUntil) || len(attempts) != 1 || attempts[0].Outcome != "unknown" ||
		attempts[0].Code != "restore_snapshot" || attempts[0].ConnectionKey != "primary" || attempts[0].FinishedAt == nil {
		t.Fatalf("held lease = %+v, %+v, %v", status, attempts, err)
	}
	if _, err := store.FinishMail(ctx, leased, "failed", "smtp_550"); !errors.Is(err, ErrConflict) {
		t.Fatalf("held lease could still finish: %v", err)
	}
	status, attempts, err = store.MailStatus(ctx, site, queued.ID)
	if err != nil || status.State != "unknown" || status.Code != "restore_snapshot" ||
		status.Attempts != 0 || !status.RetainUntil.Equal(queued.RetainUntil) || len(attempts) != 0 {
		t.Fatalf("held queued mail = %+v, %+v, %v", status, attempts, err)
	}
	status, attempts, err = store.MailStatus(ctx, other, backedOff.ID)
	if err != nil || status.State != "unknown" || status.Code != "restore_snapshot" || status.Attempts != 1 ||
		len(attempts) != 1 || attempts[0].Outcome != "transient" || attempts[0].Code != "smtp_451" {
		t.Fatalf("held retry changed finished history: %+v, %+v, %v", status, attempts, err)
	}
	if _, err := store.ClaimMail(ctx, site, queued.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("held queued mail was eligible for delivery: %v", err)
	}
	for _, original := range []struct {
		id          uuid.UUID
		state, code string
	}{{unknown.ID, "unknown", "uncertain_fixture"}, {accepted.ID, "accepted", "smtp_250"}} {
		status, attempts, err := store.MailStatus(ctx, site, original.id)
		if err != nil || status.State != original.state || status.Code != original.code ||
			len(attempts) != 1 || attempts[0].Outcome != original.state || attempts[0].Code != original.code {
			t.Fatalf("existing %s mail changed: %+v, %+v, %v", original.state, status, attempts, err)
		}
	}
	if _, err := store.db.ExecContext(ctx, "UPDATE "+store.restoreTable()+" SET phase='verified' WHERE singleton=1"); err != nil {
		t.Fatal(err)
	}
	if err := store.HoldRestoredMail(ctx); !errors.Is(err, ErrConflict) {
		t.Fatalf("hold on verified installation = %v", err)
	}

	first, err := store.ListMail(ctx, site, "unknown", uuid.Nil, 1)
	if err != nil || len(first.Items) != 1 || first.Items[0].ID != unknown.ID || first.Next != unknown.ID.String() {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := store.ListMail(ctx, site, "unknown", unknown.ID, 1)
	if err != nil || len(second.Items) != 1 || second.Items[0].ID != queued.ID || second.Next != "" {
		t.Fatalf("second page = %+v, %v", second, err)
	}
	all, err := store.ListMail(ctx, site, "", uuid.Nil, 100)
	if err != nil || len(all.Items) != 3 || all.Items[0].ID != accepted.ID || all.Next != "" {
		t.Fatalf("unfiltered site page = %+v, %v", all, err)
	}
	empty, err := store.ListMail(ctx, uuid.New(), "", uuid.Nil, 100)
	if err != nil || empty.Items == nil || len(empty.Items) != 0 || empty.Next != "" {
		t.Fatalf("empty site page = %+v, %v", empty, err)
	}
	if _, err := store.ListMail(ctx, site, "invalid", uuid.Nil, 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid state filter = %v", err)
	}
	if _, err := store.ListMail(ctx, site, "", uuid.Nil, 101); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid page size = %v", err)
	}
	raw, err := json.Marshal(all)
	if err != nil || strings.Contains(string(raw), "example.test") || strings.Contains(string(raw), "Body fixture") ||
		strings.Contains(string(raw), "connection_key") || strings.Contains(string(raw), "lease_token") {
		t.Fatalf("listing disclosed message data: %v", err)
	}

	if _, err := store.ReconcileMailAttempt(ctx, site, queued.ID, -1, "accepted", false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative reviewed attempt = %v", err)
	}
	if _, err := store.ReconcileMailAttempt(ctx, site, queued.ID, 0, "resend", true); err != nil {
		t.Fatal(err)
	}
	retry := claim(site, queued.ID)
	finish(retry, "unknown", "new_uncertainty")
	if _, err := store.ReconcileMailAttempt(ctx, site, queued.ID, 0, "accepted", false); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale decision on newer attempt = %v", err)
	}
	actor := uuid.New()
	status, err = store.ReconcileMailAs(ctx, site, queued.ID, actor, 1, "accepted", false)
	if err != nil || status.State != "accepted" {
		t.Fatalf("current decision = %+v, %v", status, err)
	}
	detail, err := store.MailDetail(ctx, site, queued.ID)
	if err != nil || detail.State != "accepted" || len(detail.History) != 1 || detail.History[0].Outcome != "unknown" ||
		len(detail.Decisions) != 2 || detail.Decisions[0].Attempt != 1 || detail.Decisions[0].Resolution != "accepted" ||
		detail.Decisions[0].ActorID == nil || *detail.Decisions[0].ActorID != actor || detail.Decisions[0].DecidedAt.IsZero() ||
		detail.Decisions[1].Attempt != 0 || detail.Decisions[1].Resolution != "resend" || detail.Decisions[1].ActorID != nil {
		t.Fatalf("operator decision history = %+v, %v", detail, err)
	}
	if _, err := store.MailDetail(ctx, other, queued.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mail detail crossed site boundary: %v", err)
	}
	if err := store.VerifyMailState(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, store.bind("UPDATE mail_reconciliations SET attempt=? WHERE site_id=? AND mail_id=? AND decision_id=?"),
		2, store.id(site), store.id(queued.ID), store.id(detail.Decisions[0].ID)); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyMailState(ctx); err == nil {
		t.Fatal("verifier accepted a decision for a nonexistent future attempt")
	}
}
