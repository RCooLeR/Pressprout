package storage

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestWebhookSecretUpgradeContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site := uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	input := OutboundWebhookInput{Name: "Upgrade", TargetURL: "https://example.com/hook", Events: []string{"content.published"}}
	hook, err := store.CreateWebhook(ctx, site, input)
	must(err)
	input.Secret = strings.Repeat("s", 128)
	if _, err := store.UpdateWebhook(ctx, site, hook.WebhookID, hook.UpdatedAt, input); !errors.Is(err, ErrWebhookSecretKey) {
		t.Fatal("rotation without a key was not refused")
	}
	// Simulate a pre-upgrade subscription, without changing the public revision.
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE outbound_webhooks SET secret_hmac=? WHERE site_id=? AND webhook_id=?"),
		input.Secret, store.id(site), store.id(hook.WebhookID))
	must(err)
	if _, _, err := store.ReadWebhookWithSecret(ctx, site, hook.WebhookID); !errors.Is(err, ErrWebhookSecretKey) {
		t.Fatal("unsealed subscription was delivered")
	}
	key := []byte("0123456789abcdef0123456789abcdef")
	store.SetWebhookSecretKey(key)
	must(store.PrepareWebhookSecrets(ctx))
	must(store.PrepareWebhookSecrets(ctx))
	loaded, opened, err := store.ReadWebhookWithSecret(ctx, site, hook.WebhookID)
	must(err)
	if opened != input.Secret || !loaded.UpdatedAt.Equal(hook.UpdatedAt) {
		t.Fatal("migration changed the secret or the subscription revision")
	}
	store.SetWebhookSecretKey([]byte(strings.Repeat("b", 32)))
	if err := store.PrepareWebhookSecrets(ctx); err == nil {
		t.Fatal("accepted the wrong deployment key")
	}
	store.SetWebhookSecretKey(key)
	input.Secret = strings.Repeat("r", 128)
	updated, err := store.UpdateWebhook(ctx, site, hook.WebhookID, hook.UpdatedAt, input)
	must(err)
	input.Secret = ""
	_, err = store.UpdateWebhook(ctx, site, hook.WebhookID, updated.UpdatedAt, input)
	must(err)
	_, opened, err = store.ReadWebhookWithSecret(ctx, site, hook.WebhookID)
	must(err)
	if opened != strings.Repeat("r", 128) {
		t.Fatal("rotation or preservation changed the signing secret")
	}
}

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

	if _, err := store.CreateWebhook(ctx, site, OutboundWebhookInput{
		Name: "Signed", TargetURL: "https://example.com/hook", Events: []string{"content.published"}, Secret: "test-value",
	}); err == nil {
		t.Fatal("signed webhook accepted without a sealing key")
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
		t.Fatalf("signing secret round trip failed, err=%v", err)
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

	list, err := store.ListWebhooks(ctx, site, "")
	if err != nil || len(list.Items) != 1 || list.Next != "" {
		t.Fatalf("ListWebhooks = %d, err=%v", len(list.Items), err)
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
	// Fill an independent site with equal timestamps to force the ID tie-break.
	inventory := uuid.New()
	stamp := time.Now().UTC().Truncate(time.Microsecond)
	want := make(map[uuid.UUID]bool)
	var values []string
	var args []any
	for range InventoryPageSize + 1 {
		id := uuid.New()
		want[id] = true
		values = append(values, "(?,?,?,?,?,?,?,?,?)")
		args = append(args, store.id(inventory), store.id(id), "Hook", "https://example.com/hook", `["content.published"]`, "", false, stamp, stamp)
	}
	_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO outbound_webhooks(site_id,webhook_id,name,target_url,events_json,secret_hmac,enabled,created_at,updated_at) VALUES `+strings.Join(values, ",")), args...)
	if err != nil {
		t.Fatal(err)
	}
	after := ""
	for _, size := range []int{InventoryPageSize, 1} {
		page, err := store.ListWebhooks(ctx, inventory, after)
		if err != nil || len(page.Items) != size || (page.Next != "") != (size == InventoryPageSize) {
			t.Fatalf("webhook page: %d items, next=%q, %v", len(page.Items), page.Next, err)
		}
		for _, item := range page.Items {
			if !want[item.WebhookID] {
				t.Fatal("repeated or unexpected webhook")
			}
			delete(want, item.WebhookID)
		}
		after = page.Next
	}

	auditEntries, err := store.ListAuditEntries(ctx, site, "", 20)
	if err != nil || len(auditEntries) != 0 {
		t.Fatalf("ListAuditEntries = %d, err=%v", len(auditEntries), err)
	}
	if err := store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: contractType, Namespace: "contract", Key: "audit", Label: "Audit"}); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: site, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
		Locale: "en", Title: "Audit", Slug: "audit", Body: []byte("[]")})
	if err != nil {
		t.Fatal(err)
	}
	// Every entry has the same timestamp to exercise the ID tie-breaker.
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	err = store.runWrite(ctx, func(tx *sql.Tx) error {
		for range 501 {
			_, err := tx.ExecContext(ctx, store.bind(`INSERT INTO audit_entries
				(audit_id,site_id,content_id,actor_id,action,revision,publication_generation,created_at)
				VALUES (?,?,?,?,'content.published',1,1,?)`), store.id(uuid.New()), store.id(site), store.id(draft.ContentID), store.id(contractActor), at)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.AuditEntriesPage(ctx, site, AuditFilter{Action: "content.published"}, "", 500)
	if err != nil || len(first.Items) != 500 || first.Next == "" {
		t.Fatalf("first audit page %d, %v", len(first.Items), err)
	}
	last, err := store.AuditEntriesPage(ctx, site, AuditFilter{Action: "content.published"}, first.Next, 500)
	if err != nil || len(last.Items) != 1 || last.Next != "" || last.Items[0].AuditID.String() >= first.Items[499].AuditID.String() {
		t.Fatalf("second audit page %+v, %v", last, err)
	}
	count := 0
	if err := store.VisitAuditEntries(ctx, site, AuditFilter{Action: "content.published"}, func(AuditFeedEntry) error { count++; return nil }); err != nil || count != 501 {
		t.Fatalf("exported %d rows, %v", count, err)
	}
	period, err := store.AuditPeriod(ctx, site, "module.changed", "2026-01-01", "2026-01-02")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuditPeriod(ctx, site, "", "2026-01-02", "2026-01-02"); err == nil {
		t.Fatal("accepted empty period")
	}
	err = store.runWrite(ctx, func(tx *sql.Tx) error {
		for i := -1; i <= 201; i++ {
			stamp := period.Start.Add(time.Duration(i) * time.Second)
			if i == 201 {
				stamp = period.End
			}
			_, err := tx.ExecContext(ctx, store.bind(`INSERT INTO audit_entries (audit_id,site_id,content_id,actor_id,action,revision,publication_generation,created_at)
 VALUES (?,?,?,?,'module.changed',1,1,?)`), store.id(uuid.New()), store.id(site), store.id(draft.ContentID), store.id(contractActor), stamp)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	first, err = store.AuditEntriesPage(ctx, site, period, "", 200)
	if err != nil || len(first.Items) != 200 || first.Next == "" {
		t.Fatalf("first filtered page: %d %v", len(first.Items), err)
	}
	last, err = store.AuditEntriesPage(ctx, site, period, first.Next, 200)
	if err != nil || len(last.Items) != 1 || last.Next != "" || !last.Items[0].CreatedAt.Equal(period.Start) {
		t.Fatalf("last filtered page: %+v %v", last, err)
	}
	matches := append(first.Items, last.Items...)
	count = 0
	if err := store.VisitAuditEntries(ctx, site, period, func(e AuditFeedEntry) error {
		if count >= len(matches) || matches[count].AuditID != e.AuditID {
			t.Fatalf("export differs at %d", count)
		}
		count++
		return nil
	}); err != nil || count != len(matches) {
		t.Fatalf("filtered export: %d %v", count, err)
	}
}
