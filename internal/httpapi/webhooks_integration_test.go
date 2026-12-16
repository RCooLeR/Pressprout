package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type webhookTransport struct {
	references []string
}

func (tr *webhookTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	tr.references = append(tr.references, req.Header.Get("X-Pressprout-Delivery"))
	return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
}

func TestDisabledWebhookStorageContract(t *testing.T) {
	ctx, store, site := t.Context(), editorialAITestStore(t), uuid.New()
	in := storage.OutboundWebhookInput{Name: "Deploy", TargetURL: "https://example.com/hook", Events: []string{"content.published"}, Enabled: true}
	hook, err := store.CreateWebhook(ctx, site, in)
	if err != nil {
		t.Fatal(err)
	}
	pool := jobs.NewPool(store, site, "test")
	transport := &webhookTransport{}
	pool.SetWebhookClient(&http.Client{Transport: transport})
	// Exhaust after one attempt so the retry can be triggered without a backoff wait.
	job, _, err := store.EnqueueJob(ctx, storage.BackgroundJobInput{
		SiteID: site, Queue: "webhooks", JobType: jobs.WebhookDeliverJobType, MaxAttempts: 1,
		Payload: jobs.MarshalPayload(map[string]any{"webhook_id": hook.WebhookID, "event_name": "content.published", "body": struct{}{}}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(transport.references) != 1 || transport.references[0] != job.JobID.String() {
		t.Fatalf("delivery references %v", transport.references)
	}

	in.Enabled = false
	in.Events = []string{"form.submitted"}
	if _, err := store.UpdateWebhook(ctx, site, hook.WebhookID, in); err != nil {
		t.Fatal(err)
	}
	api := &API{store: store, siteID: site, jobPool: pool}
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", nil)
	req.SetPathValue("id", hook.WebhookID.String())
	res := httptest.NewRecorder()
	api.testWebhook(res, req, access.Principal{SiteID: site, UserID: uuid.New(), Role: access.Admin})
	if res.Code != http.StatusConflict {
		t.Fatalf("disabled test status %d", res.Code)
	}
	queued, err := store.ListBackgroundJobs(ctx, site, storage.BackgroundJobFilter{Queue: "webhooks", Limit: 10})
	if err != nil || len(queued) != 1 || queued[0].JobID != job.JobID {
		t.Fatalf("jobs after rejected test: %d, err=%v", len(queued), err)
	}

	if err := store.RetryBackgroundJob(ctx, site, job.JobID); err != nil {
		t.Fatal(err)
	}
	if err := pool.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	attempts, err := store.ListWebhookDeliveries(ctx, site, hook.WebhookID, 10)
	if err != nil || len(attempts) != 2 || len(transport.references) != 1 {
		t.Fatalf("attempts=%v posts=%d err=%v", attempts, len(transport.references), err)
	}
	outcomes := map[string]string{}
	for _, attempt := range attempts {
		if attempt.JobID != job.JobID {
			t.Fatalf("unexpected reference %v", attempt.JobID)
		}
		outcomes[attempt.Outcome] = attempt.ErrorDetail
	}
	if outcomes["failed"] != "HTTP 503" || outcomes["skipped"] != "webhook_disabled" {
		t.Fatalf("unexpected outcomes %v", outcomes)
	}
}
