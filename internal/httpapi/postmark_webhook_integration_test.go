package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPostmarkWebhookStorageContract(t *testing.T) {
	ctx, store := t.Context(), editorialAITestStore(t)
	site := uuid.New()
	key := storage.NewPostmarkEventKey([32]byte{1})
	store.UsePostmarkEventKey(key)
	password := strings.Repeat("a", 64)
	fingerprint, err := mail.PostmarkAuthFingerprint("events", password)
	if err != nil {
		t.Fatal(err)
	}
	source, err := store.SetPostmarkEventSource(ctx, site, 0, true, 23, "outbound", key, fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(path, []byte(password), 0600); err != nil {
		t.Fatal(err)
	}
	handler := &mail.PostmarkEventHandler{Store: store, SiteID: site, Username: "events", PasswordFile: path, Key: key}
	status, err := store.EnqueueMail(ctx, storage.MailIntent{SiteID: site, Key: "webhook", From: "sender@example.test", To: "Reader@example.test", Subject: "Subject", Body: "Body", Locale: "en", Template: "1", Action: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimMail(ctx, site, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.BeginPostmarkSubmission(ctx, claim, 23, "outbound"); err != nil {
		t.Fatal(err)
	}
	id := "d6eedb38-ee64-43c5-86c0-e6a604b3bcb2"
	if _, err := store.FinishMailWithReceipt(ctx, claim, "accepted", "postmark_200", storage.MailReceipt{Provider: "postmark", ID: id}); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"RecordType":"Delivery","ServerID":23,"MessageStream":"outbound","MessageID":%q,"Recipient":"Reader@example.test","DeliveredAt":%q,"FutureField":{"safe":true}}`, id, time.Now().UTC().Format(time.RFC3339Nano))
	send := func(generation string, trace string) int {
		r := httptest.NewRequest(http.MethodPost, "/hooks/postmark/"+generation, strings.NewReader(body))
		r.SetPathValue("generation", generation)
		r.SetBasicAuth("events", password)
		r.Header.Set("X-PM-Webhook-Trace-Id", trace)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), id) || strings.Contains(w.Body.String(), password) {
			t.Fatal("private webhook input exposed")
		}
		return w.Code
	}
	if got := send("1", "one"); got != http.StatusOK {
		t.Fatalf("first status: %d", got)
	}
	if got := send("1", "two"); got != http.StatusOK {
		t.Fatalf("duplicate status: %d", got)
	}
	if err := store.CorrelateNextPostmarkEvent(ctx, site); err != nil {
		t.Fatal(err)
	}
	detail, err := store.MailDetail(ctx, site, status.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.PostmarkEvents) != 1 || detail.PostmarkEvents[0].Kind != "delivery" || detail.State != "accepted" {
		t.Fatalf("unexpected facts: %+v", detail)
	}
	if _, err := store.DisarmPostmarkEventSource(ctx, site, source.Generation); err != nil {
		t.Fatal(err)
	}
	if got := send("1", "three"); got == http.StatusOK {
		t.Fatal("disarmed source accepted event")
	}
}
