package storage

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPostmarkEventContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.New()
	cleanupMailFixture(t, ctx, s, site)
	t.Cleanup(func() {
		for _, table := range []string{"postmark_event_traces", "postmark_events", "postmark_event_sources"} {
			if _, err := s.db.ExecContext(ctx, s.bind("DELETE FROM "+table+" WHERE site_id=?"), s.id(site)); err != nil {
				t.Error(err)
			}
		}
	})
	var raw [32]byte
	for i := range raw {
		raw[i] = byte(i + 1)
	}
	key := NewPostmarkEventKey(raw)
	s.UsePostmarkEventKey(key)
	auth := strings.Repeat("a", 64)
	source, err := s.SetPostmarkEventSource(ctx, site, 0, true, 23, "outbound", key, auth)
	if err != nil || source.Generation != 1 {
		t.Fatalf("arm source: %+v %v", source, err)
	}
	// An armed source with a missing key must not cross the send boundary.
	blocked, err := s.EnqueueMail(ctx, MailIntent{SiteID: site, Key: "event-key-mismatch", From: "sender@example.test", To: "other@example.test", Subject: "Subject", Body: "Body", Locale: "en", Template: "1", Action: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	blockedClaim, err := s.ClaimMail(ctx, site, blocked.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.UsePostmarkEventKey(nil)
	if err := s.BeginPostmarkSubmission(ctx, blockedClaim, 23, "outbound"); !errors.Is(err, ErrPostmarkEventConfiguration) {
		t.Fatalf("missing key crossed boundary: %v", err)
	}
	var began bool
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT submission_started FROM mail_intents WHERE site_id=? AND mail_id=?`), s.id(site), s.id(blocked.ID)).Scan(&began); err != nil || began {
		t.Fatal("failed source check changed durable boundary")
	}
	// A different server is deliberately untracked and does not require this key.
	if err := s.BeginPostmarkSubmission(ctx, blockedClaim, 24, "outbound"); err != nil {
		t.Fatalf("unrelated Postmark route blocked: %v", err)
	}
	var bound bool
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT postmark_generation IS NOT NULL FROM mail_attempts WHERE site_id=? AND mail_id=? AND attempt=?`), s.id(site), s.id(blocked.ID), blockedClaim.Attempts).Scan(&bound); err != nil || bound {
		t.Fatal("unrelated route acquired an event binding")
	}
	if _, err := s.FinishMail(ctx, blockedClaim, "unknown", "postmark_unconfirmed"); err != nil {
		t.Fatal(err)
	}
	s.UsePostmarkEventKey(key)
	status, err := s.EnqueueMail(ctx, MailIntent{SiteID: site, Key: "event-fixture", From: "sender@example.test", To: "Reader@example.test", Subject: "Subject", Body: "Body", Locale: "en", Template: "1", Action: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.ClaimMail(ctx, site, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BeginPostmarkSubmission(ctx, claim, 23, "outbound"); err != nil {
		t.Fatal(err)
	}
	messageID := "d6eedb38-ee64-43c5-86c0-e6a604b3bcb2"
	event := PostmarkEvent{Kind: "delivery", MessageID: messageID, Recipient: "Reader@example.test", Stream: "outbound", ServerID: 23, TraceID: "trace-one", OccurredAt: time.Now().UTC()}
	got, err := s.IngestPostmarkEvent(ctx, site, source.Generation, auth, key, event)
	if err != nil || got.Duplicate {
		t.Fatalf("ingest: %+v %v", got, err)
	}
	event.TraceID = "trace-two"
	got, err = s.IngestPostmarkEvent(ctx, site, source.Generation, auth, key, event)
	if err != nil || !got.Duplicate {
		t.Fatalf("semantic duplicate: %+v %v", got, err)
	}
	var originalExpiry time.Time
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT expires_at FROM postmark_events WHERE site_id=?`), s.id(site)).Scan(&originalExpiry); err != nil {
		t.Fatal(err)
	}
	for _, trace := range []string{"trace-three", "trace-four", "trace-five", "trace-six", "trace-seven", "trace-eight"} {
		event.TraceID = trace
		got, err = s.IngestPostmarkEvent(ctx, site, source.Generation, auth, key, event)
		if err != nil || !got.Duplicate {
			t.Fatalf("trace alias: %+v %v", got, err)
		}
	}
	event.TraceID = "trace-nine"
	if _, err := s.IngestPostmarkEvent(ctx, site, source.Generation, auth, key, event); !errors.Is(err, ErrPostmarkEventCapacity) {
		t.Fatalf("alias quota: %v", err)
	}
	var expiryAfter time.Time
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT expires_at FROM postmark_events WHERE site_id=?`), s.id(site)).Scan(&expiryAfter); err != nil || !expiryAfter.Equal(originalExpiry) {
		t.Fatal("duplicate extended event retention")
	}
	if err := s.CorrelateNextPostmarkEvent(ctx, site); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishMailWithReceipt(ctx, claim, "accepted", "postmark_200", MailReceipt{Provider: "postmark", ID: messageID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`UPDATE postmark_events SET next_attempt_at=? WHERE site_id=?`), time.Now().Add(-time.Minute), s.id(site)); err != nil {
		t.Fatal(err)
	}
	if err := s.CorrelateNextPostmarkEvent(ctx, site); err != nil {
		t.Fatal(err)
	}
	detail, err := s.MailDetail(ctx, site, status.ID)
	if err != nil || len(detail.PostmarkEvents) != 1 || detail.PostmarkEvents[0].Kind != "delivery" {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
	payload, err := json.Marshal(detail)
	if err != nil || strings.Contains(string(payload), messageID) || strings.Contains(string(payload), event.Recipient) {
		t.Fatal("event exposed private data")
	}
	// A later accepted attempt with the same bound receipt must revoke a
	// previously matched fact, rather than leaving an arbitrary winner.
	second, err := s.EnqueueMail(ctx, MailIntent{SiteID: site, Key: "receipt-collision", From: "sender@example.test", To: "Reader@example.test", Subject: "Subject", Body: "Body", Locale: "en", Template: "1", Action: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	secondClaim, err := s.ClaimMail(ctx, site, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BeginPostmarkSubmission(ctx, secondClaim, 23, "outbound"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishMailWithReceipt(ctx, secondClaim, "accepted", "postmark_200", MailReceipt{Provider: "postmark", ID: messageID}); err != nil {
		t.Fatal(err)
	}
	detail, err = s.MailDetail(ctx, site, status.ID)
	if err != nil || len(detail.PostmarkEvents) != 0 {
		t.Fatalf("late receipt collision remained projected: %+v %v", detail, err)
	}
	event.TraceID = "trace-one"
	event.Kind = "bounce"
	event.BounceID = 42
	event.BounceType = 1
	event.OccurredAt = event.OccurredAt.Add(time.Second)
	got, err = s.IngestPostmarkEvent(ctx, site, source.Generation, auth, key, event)
	if err != nil || !got.Quarantined {
		t.Fatalf("trace collision: %+v %v", got, err)
	}
	detail, err = s.MailDetail(ctx, site, status.ID)
	if err != nil || len(detail.PostmarkEvents) != 0 {
		t.Fatalf("collision left a promoted fact: %+v %v", detail, err)
	}
	source, err = s.DisarmPostmarkEventSource(ctx, site, source.Generation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPostmarkEventSource(ctx, site, source.Generation, true, 23, "outbound", key, auth); !errors.Is(err, ErrPostmarkEventConfiguration) {
		t.Fatalf("reused endpoint credentials: %v", err)
	}
	newAuth := strings.Repeat("b", 64)
	source, err = s.SetPostmarkEventSource(ctx, site, source.Generation, true, 23, "outbound", key, newAuth)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.IngestPostmarkEvent(ctx, site, 1, auth, key, event); !errors.Is(err, ErrPostmarkEventConfiguration) {
		t.Fatalf("old generation accepted: %v", err)
	}
	event.TraceID = "new-trace"
	event.Kind = "delivery"
	event.BounceID = 0
	event.BounceType = 0
	if _, err := s.IngestPostmarkEvent(ctx, site, source.Generation, newAuth, key, event); err != nil {
		t.Fatal(err)
	}
	if err := s.CorrelateNextPostmarkEvent(ctx, site); err != nil {
		t.Fatal(err)
	}
	detail, err = s.MailDetail(ctx, site, status.ID)
	if err != nil || len(detail.PostmarkEvents) != 0 {
		t.Fatalf("old attempt promoted after rearm: %+v %v", detail, err)
	}
}

func TestPostmarkEventRestoreSource(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	var raw [32]byte
	raw[0] = 1
	key := NewPostmarkEventKey(raw)
	s.UsePostmarkEventKey(key)
	auth := strings.Repeat("a", 64)
	source, err := s.SetPostmarkEventSource(ctx, contractSite, 0, true, 23, "outbound", key, auth)
	if err != nil {
		t.Fatal(err)
	}
	status, err := s.EnqueueMail(ctx, MailIntent{SiteID: contractSite, Key: "postmark-restore", From: "sender@example.test", To: "Reader@example.test", Subject: "Subject", Body: "Body", Locale: "en", Template: "1", Action: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.ClaimMail(ctx, contractSite, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BeginPostmarkSubmission(ctx, claim, 23, "outbound"); err != nil {
		t.Fatal(err)
	}
	id := "d6eedb38-ee64-43c5-86c0-e6a604b3bcb2"
	if _, err := s.FinishMailWithReceipt(ctx, claim, "accepted", "postmark_200", MailReceipt{Provider: "postmark", ID: id}); err != nil {
		t.Fatal(err)
	}
	event := PostmarkEvent{Kind: "delivery", MessageID: id, Recipient: "Reader@example.test", Stream: "outbound", ServerID: 23, TraceID: "restore-trace", OccurredAt: time.Now().UTC()}
	if _, err := s.IngestPostmarkEvent(ctx, contractSite, source.Generation, auth, key, event); err != nil {
		t.Fatal(err)
	}
	if err := s.CorrelateNextPostmarkEvent(ctx, contractSite); err != nil {
		t.Fatal(err)
	}
	var eventID uuid.UUID
	var expiry, started time.Time
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT event_id,expires_at FROM postmark_events WHERE site_id=?`), s.id(contractSite)).Scan(&eventID, &expiry); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT started_at FROM mail_attempts WHERE site_id=? AND mail_id=? AND attempt=1`), s.id(contractSite), s.id(status.ID)).Scan(&started); err != nil {
		t.Fatal(err)
	}
	// Direct SQL simulates malformed restored data without bypassing the verifier.
	if _, err := s.db.ExecContext(ctx, s.bind(`UPDATE postmark_events SET expires_at=? WHERE site_id=? AND event_id=?`), time.Now().Add(8*24*time.Hour), s.id(contractSite), s.id(eventID)); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyPostmarkState(ctx); err == nil {
		t.Fatal("restore accepted excessive event retention")
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`UPDATE postmark_events SET expires_at=? WHERE site_id=? AND event_id=?`), expiry, s.id(contractSite), s.id(eventID)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`UPDATE mail_attempts SET started_at=? WHERE site_id=? AND mail_id=? AND attempt=1`), time.Now().Add(time.Hour), s.id(contractSite), s.id(status.ID)); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyPostmarkState(ctx); err == nil {
		t.Fatal("restore accepted a fact before its attempt")
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`UPDATE mail_attempts SET started_at=? WHERE site_id=? AND mail_id=? AND attempt=1`), started, s.id(contractSite), s.id(status.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO mail_attempts(site_id,mail_id,attempt,started_at,finished_at,outcome,outcome_code,connection_key,provider,provider_receipt,postmark_generation,postmark_server_id,postmark_stream,postmark_recipient_digest) SELECT site_id,mail_id,2,started_at,finished_at,outcome,outcome_code,connection_key,provider,provider_receipt,postmark_generation,postmark_server_id,postmark_stream,postmark_recipient_digest FROM mail_attempts WHERE site_id=? AND mail_id=? AND attempt=1`), s.id(contractSite), s.id(status.ID)); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyPostmarkState(ctx); err == nil {
		t.Fatal("restore accepted an ambiguous matched receipt")
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`DELETE FROM mail_attempts WHERE site_id=? AND mail_id=? AND attempt=2`), s.id(contractSite), s.id(status.ID)); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyMailState(ctx); err != nil {
		t.Fatal(err)
	}
}
func TestPostmarkEventRestored(t *testing.T) {
	ctx, s, _, _ := contractStore(t, true)
	if err := s.VerifyMailState(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO `+s.restoreTable()+` (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES (1,?,?,?,'restoring')`), contractSite.String(), uuid.NewString(), strings.Repeat("0", 64)); err != nil {
		t.Fatal(err)
	}
	if err := s.HoldRestoredMail(ctx); err != nil {
		t.Fatal(err)
	}
	source, err := s.PostmarkSource(ctx, contractSite)
	if err != nil || source.Enabled || source.Generation != 2 {
		t.Fatalf("restored source=%+v err=%v", source, err)
	}
	if err := s.HoldRestoredMail(ctx); err != nil {
		t.Fatal(err)
	}
	again, err := s.PostmarkSource(ctx, contractSite)
	if err != nil || again.Generation != source.Generation {
		t.Fatal("repeated restore changed disarmed generation")
	}
	if err := s.VerifyMailState(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestPostmarkEventRejectsOutOfRangeTimestamp(t *testing.T) {
	key := NewPostmarkEventKey([32]byte{1})
	event := PostmarkEvent{Kind: "delivery", MessageID: "d6eedb38-ee64-43c5-86c0-e6a604b3bcb2", Recipient: "reader@example.test", Stream: "outbound", ServerID: 23, OccurredAt: time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)}
	_, err := (&Store{}).IngestPostmarkEvent(t.Context(), uuid.New(), 1, strings.Repeat("a", 64), key, event)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid timestamp: %v", err)
	}
}

func TestPostmarkEventFactsAndExpiry(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.New()
	cleanupMailFixture(t, ctx, s, site)
	t.Cleanup(func() {
		for _, table := range []string{"postmark_event_traces", "postmark_events", "postmark_event_sources"} {
			if _, err := s.db.ExecContext(ctx, s.bind("DELETE FROM "+table+" WHERE site_id=?"), s.id(site)); err != nil {
				t.Error(err)
			}
		}
	})
	key := NewPostmarkEventKey([32]byte{1})
	s.UsePostmarkEventKey(key)
	auth := strings.Repeat("a", 64)
	source, err := s.SetPostmarkEventSource(ctx, site, 0, true, 23, "outbound", key, auth)
	if err != nil {
		t.Fatal(err)
	}
	status, err := s.EnqueueMail(ctx, MailIntent{SiteID: site, Key: "events-facts", From: "sender@example.test", To: "reader@example.test", Subject: "Subject", Body: "Body", Locale: "en", Template: "1", Action: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.ClaimMail(ctx, site, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BeginPostmarkSubmission(ctx, claim, 23, "outbound"); err != nil {
		t.Fatal(err)
	}
	id := "d6eedb38-ee64-43c5-86c0-e6a604b3bcb2"
	if _, err := s.FinishMailWithReceipt(ctx, claim, "accepted", "postmark_200", MailReceipt{Provider: "postmark", ID: id}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	events := []PostmarkEvent{
		{Kind: "complaint", MessageID: id, Recipient: "reader@example.test", Stream: "outbound", ServerID: 23, BounceID: 3, BounceType: 100001, OccurredAt: now.Add(3 * time.Second)},
		{Kind: "delivery", MessageID: id, Recipient: "reader@example.test", Stream: "outbound", ServerID: 23, OccurredAt: now.Add(time.Second)},
		{Kind: "bounce", MessageID: id, Recipient: "reader@example.test", Stream: "outbound", ServerID: 23, BounceID: 2, BounceType: 1, OccurredAt: now.Add(2 * time.Second)},
	}
	for _, event := range events {
		if _, err := s.IngestPostmarkEvent(ctx, site, source.Generation, auth, key, event); err != nil {
			t.Fatal(err)
		}
		if err := s.CorrelateNextPostmarkEvent(ctx, site); err != nil {
			t.Fatal(err)
		}
	}
	detail, err := s.MailDetail(ctx, site, status.ID)
	if err != nil || detail.State != "accepted" || len(detail.PostmarkEvents) != 3 {
		t.Fatalf("reported facts: %+v %v", detail, err)
	}
	if detail.PostmarkEvents[0].Kind != "complaint" || detail.PostmarkEvents[1].Kind != "bounce" || detail.PostmarkEvents[2].Kind != "delivery" {
		t.Fatalf("facts lost provider-time order: %+v", detail.PostmarkEvents)
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`UPDATE mail_intents SET retain_until=? WHERE site_id=? AND mail_id=?`), time.Now().Add(-time.Minute), s.id(site), s.id(status.ID)); err != nil {
		t.Fatal(err)
	}
	detail, err = s.MailDetail(ctx, site, status.ID)
	if err != nil || len(detail.PostmarkEvents) != 0 {
		t.Fatal("facts remained visible after the parent deadline")
	}
	if _, err := s.PruneMail(ctx, site); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyMailState(ctx); err != nil {
		t.Fatalf("valid pruned history rejected: %v", err)
	}
}

func TestPostmarkEventDowngradeGuards(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.New()
	key := NewPostmarkEventKey([32]byte{1})
	s.UsePostmarkEventKey(key)
	auth := strings.Repeat("a", 64)
	source, err := s.SetPostmarkEventSource(ctx, site, 0, true, 23, "outbound", key, auth)
	if err != nil {
		t.Fatal(err)
	}
	status, err := s.EnqueueMail(ctx, MailIntent{SiteID: site, Key: "guard", From: "sender@example.test", To: "reader@example.test", Subject: "Subject", Body: "Body", Locale: "en", Template: "1", Action: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.ClaimMail(ctx, site, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BeginPostmarkSubmission(ctx, claim, 23, "outbound"); err != nil {
		t.Fatal(err)
	}
	event := PostmarkEvent{Kind: "delivery", MessageID: uuid.NewString(), Recipient: "reader@example.test", Stream: "outbound", ServerID: 23, TraceID: "trace", OccurredAt: time.Now().UTC()}
	if _, err := s.IngestPostmarkEvent(ctx, site, source.Generation, auth, key, event); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ migration, message string }{
		{"000272_postmark_event_traces", "retained Postmark event traces"},
		{"000271_postmark_events", "retained Postmark events"},
		{"000270_postmark_attempt_binding", "retained Postmark attempt bindings"},
		{"000269_postmark_event_sources", "retained Postmark event configuration"},
	} {
		checkGuardedDowngrade(t, s, tc.migration, tc.message)
	}
}
