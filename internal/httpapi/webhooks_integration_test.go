package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type webhookTransport struct {
	references []string
	urls       []string
}

func (tr *webhookTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	tr.urls = append(tr.urls, req.URL.String())
	tr.references = append(tr.references, req.Header.Get("X-Pressprout-Delivery"))
	return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
}

func TestWebhookSubscriptionRetryContract(t *testing.T) {
	ctx, store, site := t.Context(), editorialAITestStore(t), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	in := storage.OutboundWebhookInput{Name: "Deploy", TargetURL: "https://example.com/hook", Events: []string{"content.published"}, Enabled: true}
	hook, err := store.CreateWebhook(ctx, site, in)
	must(err)
	pool := jobs.NewPool(store, site, "test")
	transport := &webhookTransport{}
	pool.SetWebhookClient(&http.Client{Transport: transport})
	job, _, err := store.EnqueueJob(ctx, storage.BackgroundJobInput{
		SiteID: site, Queue: "webhooks", JobType: jobs.WebhookDeliverJobType, MaxAttempts: 1,
		Payload: jobs.MarshalPayload(map[string]any{"webhook_id": hook.WebhookID, "event_name": "content.published", "body": struct{}{}}),
	})
	must(err)
	must(pool.RunOnce(ctx))
	in.TargetURL = "https://example.org/corrected"
	corrected, err := store.UpdateWebhook(ctx, site, hook.WebhookID, hook.UpdatedAt, in)
	must(err)
	must(store.RetryBackgroundJob(ctx, site, job.JobID))
	must(pool.RunOnce(ctx))
	if len(transport.references) != 2 || transport.references[0] != transport.references[1] || transport.urls[1] != in.TargetURL {
		t.Fatalf("unexpected retry: %+v", transport)
	}
	in.TargetURL, in.Events, in.Enabled = "https://example.org/forms", []string{"form.submitted"}, false
	_, err = store.UpdateWebhook(ctx, site, hook.WebhookID, corrected.UpdatedAt, in)
	must(err)
	must(store.SetWebhookEnabled(ctx, site, hook.WebhookID, true))
	if _, err := store.UpdateWebhook(ctx, site, hook.WebhookID, corrected.UpdatedAt, in); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("stale save: %v", err)
	}
	current, _, err := store.ReadWebhookWithSecret(ctx, site, hook.WebhookID)
	must(err)
	if !current.Enabled || current.TargetURL != in.TargetURL || len(current.Events) != 1 || current.Events[0] != "form.submitted" {
		t.Fatalf("enable changed subscription: %+v", current)
	}
	must(store.RetryBackgroundJob(ctx, site, job.JobID))
	must(pool.RunOnce(ctx))
	attempts, err := store.ListWebhookDeliveries(ctx, site, hook.WebhookID, 10)
	must(err)
	if len(transport.references) != 2 || len(attempts) != 3 || attempts[0].Outcome != "skipped" || attempts[0].ErrorDetail != "event_unsubscribed" {
		t.Fatalf("unsubscribed retry: %+v", attempts)
	}
	_, err = jobs.EnqueueWebhookTest(ctx, store, pool, site, hook.WebhookID)
	must(err)
	must(pool.RunOnce(ctx))
	if len(transport.references) != 3 {
		t.Fatal("explicit test was filtered")
	}
}

type acceptingWebhook struct {
	posts  int
	before func()
}

func (tr *acceptingWebhook) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	tr.posts++
	if tr.before != nil {
		tr.before()
	}
	return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
}

// A request the receiver accepted is never sent again because its history row
// could not be written: a short outage is retried, a longer one is reported.
func TestWebhookDeliveryRecordContract(t *testing.T) {
	ctx, store, site := t.Context(), editorialAITestStore(t), uuid.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	driver := "mysql"
	if os.Getenv("PRESSPROUT_TEST_ENGINE") == string(storage.PostgreSQL) {
		driver = "pgx"
	}
	db, err := sql.Open(driver, os.Getenv("PRESSPROUT_TEST_DSN"))
	must(err)
	defer db.Close()
	rename := func(from, to string) {
		if _, err := db.ExecContext(ctx, "ALTER TABLE "+from+" RENAME TO "+to); err != nil {
			t.Error(err)
		}
	}
	const table, away = "outbound_webhook_deliveries", "outbound_webhook_deliveries_away"
	hook, err := store.CreateWebhook(ctx, site, storage.OutboundWebhookInput{Name: "Deploy", TargetURL: "https://example.com/hook",
		Events: []string{"content.published"}, Enabled: true})
	must(err)
	pool := jobs.NewPool(store, site, "test")
	deliver := func(before, after func()) (storage.BackgroundJobDetail, []storage.OutboundWebhookDelivery) {
		t.Helper()
		receiver := &acceptingWebhook{before: before}
		pool.SetWebhookClient(&http.Client{Transport: receiver})
		job, _, err := store.EnqueueJob(ctx, storage.BackgroundJobInput{SiteID: site, Queue: "webhooks", JobType: jobs.WebhookDeliverJobType,
			Payload: jobs.MarshalPayload(map[string]any{"webhook_id": hook.WebhookID, "event_name": "content.published", "body": struct{}{}})})
		must(err)
		must(pool.RunOnce(ctx))
		if after != nil {
			after()
		}
		must(pool.RunOnce(ctx))
		detail, err := store.GetBackgroundJobDetail(ctx, site, job.JobID)
		must(err)
		if receiver.posts != 1 || detail.Job.State != "completed" || len(detail.Attempts) != 1 {
			t.Fatalf("posts %d, job %+v", receiver.posts, detail)
		}
		history, err := store.ListWebhookDeliveries(ctx, site, hook.WebhookID, 10)
		must(err)
		return detail, history
	}

	detail, history := deliver(nil, nil)
	if len(history) != 1 || history[0].StatusCode != http.StatusNoContent || detail.Attempts[0].ErrorCode != "" {
		t.Fatalf("plain delivery: %+v %+v", detail, history)
	}
	restored := make(chan struct{})
	detail, history = deliver(func() {
		rename(table, away)
		time.AfterFunc(250*time.Millisecond, func() { rename(away, table); close(restored) })
	}, func() { <-restored })
	if len(history) != 2 || detail.Attempts[0].ErrorCode != "" {
		t.Fatalf("short outage: %+v %+v", detail, history)
	}
	detail, history = deliver(func() { rename(table, away) }, func() { rename(away, table) })
	if len(history) != 2 || detail.Attempts[0].ErrorCode != "delivery_unrecorded" || !strings.Contains(detail.Attempts[0].ErrorDetail, "HTTP 204") {
		t.Fatalf("longer outage: %+v %+v", detail, history)
	}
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
	if _, err := store.UpdateWebhook(ctx, site, hook.WebhookID, hook.UpdatedAt, in); err != nil {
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
