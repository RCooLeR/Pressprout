package storage

import (
	"testing"

	"github.com/google/uuid"
)

func TestWebhooksAndAuditFeedContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site := uuid.New()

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
