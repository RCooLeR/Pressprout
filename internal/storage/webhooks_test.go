package storage

import (
	"database/sql"
	"testing"

	"github.com/google/uuid"
)

func TestWebhooksAndAuditFeedContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site := uuid.New()

	// Private/loopback and non-HTTPS targets must be rejected (P1-02).
	for _, bad := range []string{"http://example.com/hook", "https://127.0.0.1/hook", "https://localhost/hook", "https://10.0.0.1/hook"} {
		if _, err := store.CreateWebhook(ctx, site, OutboundWebhookInput{
			Name: "Bad", TargetURL: bad, Events: []string{"content.published"}, Enabled: true,
		}); err != ErrInvalid {
			t.Fatalf("CreateWebhook(%q) err = %v, want ErrInvalid", bad, err)
		}
	}

	// Sealed signing secrets are stored as ciphertext and round-trip cleanly (P2-12).
	store.SetWebhookSecretKey([]byte("0123456789abcdef0123456789abcdef"))
	hook, err := store.CreateWebhook(ctx, site, OutboundWebhookInput{
		Name:      "Deploy Hook",
		TargetURL: "https://example.com/hook",
		Events:    []string{"content.published"},
		Secret:    "top-secret",
		Enabled:   true,
	})
	if err != nil || !hook.HasSecret || !hook.Enabled {
		t.Fatalf("CreateWebhook = %+v, err=%v", hook, err)
	}
	var rawStoredSecret string
	if err := store.db.QueryRowContext(ctx, store.bind(`SELECT secret_hmac FROM outbound_webhooks WHERE site_id=? AND webhook_id=?`),
		store.id(site), store.id(hook.WebhookID)).Scan(&rawStoredSecret); err != nil {
		t.Fatal(err)
	}
	if rawStoredSecret == "top-secret" {
		t.Fatal("webhook secret was stored in plaintext despite sealing key")
	}
	_, openedSecret, err := store.ReadWebhookWithSecret(ctx, site, hook.WebhookID)
	if err != nil || openedSecret != "top-secret" {
		t.Fatalf("ReadWebhookWithSecret = %q, err=%v", openedSecret, err)
	}

	// Event fan-out enqueues once per subscribed enabled webhook with deduplication (P1-08).
	eventID := uuid.New().String()
	for range 2 {
		if err := store.runWrite(ctx, func(tx *sql.Tx) error {
			return store.EnqueueWebhookEventTx(ctx, tx, site, "content.published", eventID, map[string]any{"event_id": eventID})
		}); err != nil {
			t.Fatalf("EnqueueWebhookEventTx: %v", err)
		}
	}
	queued, err := store.ListBackgroundJobs(ctx, site, BackgroundJobFilter{Queue: "webhooks", Limit: 10})
	if err != nil || len(queued) != 1 || queued[0].JobType != WebhookDeliverJobType {
		t.Fatalf("expected 1 deduplicated webhook job, got %+v err=%v", queued, err)
	}

	list, err := store.ListWebhooks(ctx, site)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListWebhooks = %d, err=%v", len(list), err)
	}
	if err := store.RecordWebhookDelivery(ctx, site, OutboundWebhookDelivery{
		WebhookID: hook.WebhookID, EventName: "webhook.test", StatusCode: 200, DurationMS: 45, Outcome: "delivered",
	}); err != nil {
		t.Fatalf("RecordWebhookDelivery: %v", err)
	}
	deliv, err := store.ListWebhookDeliveries(ctx, site, hook.WebhookID, 10)
	if err != nil || len(deliv) != 1 || deliv[0].StatusCode != 200 {
		t.Fatalf("ListWebhookDeliveries = %+v, err=%v", deliv, err)
	}
	if err := store.DeleteWebhook(ctx, site, hook.WebhookID); err != nil {
		t.Fatalf("DeleteWebhook: %v", err)
	}

	auditEntries, err := store.ListAuditEntries(ctx, site, "", 20)
	if err != nil || len(auditEntries) != 0 {
		t.Fatalf("ListAuditEntries = %d, err=%v", len(auditEntries), err)
	}
}
