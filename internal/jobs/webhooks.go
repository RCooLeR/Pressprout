package jobs

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const WebhookDeliverJobType = "core.webhook.deliver"

type webhookDeliverPayload struct {
	WebhookID uuid.UUID       `json:"webhook_id"`
	EventName string          `json:"event_name"`
	Body      json.RawMessage `json:"body"`
}

// RegisterWebhooks binds the core outbound webhook delivery job to the worker pool.
func (p *Pool) RegisterWebhooks() {
	client := &http.Client{Timeout: 15 * time.Second}
	p.Register(WebhookDeliverJobType, "webhooks", func(ctx context.Context, job storage.BackgroundJob) error {
		var payload webhookDeliverPayload
		if err := json.Unmarshal(job.Payload, &payload); err != nil || payload.WebhookID == uuid.Nil {
			return fmt.Errorf("invalid webhook payload: %w", err)
		}
		hook, secret, err := p.store.ReadWebhookWithSecret(ctx, job.SiteID, payload.WebhookID)
		if errors.Is(err, storage.ErrNotFound) || !hook.Enabled {
			return nil
		}
		if err != nil {
			return err
		}
		envelope, err := json.Marshal(map[string]any{
			"event":       payload.EventName,
			"site_id":     job.SiteID,
			"delivery_id": job.JobID,
			"timestamp":   time.Now().UTC().Format(time.RFC3339),
			"data":        payload.Body,
		})
		if err != nil {
			return err
		}

		started := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.TargetURL, bytes.NewReader(envelope))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Pressprout-Webhooks/1.0")
		req.Header.Set("X-Pressprout-Event", payload.EventName)
		req.Header.Set("X-Pressprout-Delivery", job.JobID.String())
		if secret != "" {
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write(envelope)
			req.Header.Set("X-Pressprout-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}

		res, reqErr := client.Do(req)
		elapsedMS := time.Since(started).Milliseconds()
		statusCode := 0
		outcome := "delivered"
		errDetail := ""
		if reqErr != nil {
			outcome = "failed"
			errDetail = reqErr.Error()
		} else {
			statusCode = res.StatusCode
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
			res.Body.Close()
			if statusCode < 200 || statusCode >= 300 {
				outcome = "failed"
				errDetail = fmt.Sprintf("HTTP %d", statusCode)
			}
		}

		_ = p.store.RecordWebhookDelivery(ctx, job.SiteID, storage.OutboundWebhookDelivery{
			WebhookID:   hook.WebhookID,
			EventName:   payload.EventName,
			JobID:       job.JobID,
			StatusCode:  statusCode,
			DurationMS:  elapsedMS,
			Outcome:     outcome,
			ErrorDetail: errDetail,
		})
		if outcome != "delivered" {
			return fmt.Errorf("webhook delivery failed: %s", errDetail)
		}
		return nil
	})
}

// EnqueueWebhookTest dispatches an immediate test delivery job for webhookID.
func EnqueueWebhookTest(ctx context.Context, store *storage.Store, pool *Pool, siteID, webhookID uuid.UUID) (storage.BackgroundJob, error) {
	raw, err := json.Marshal(webhookDeliverPayload{
		WebhookID: webhookID,
		EventName: "webhook.test",
		Body:      json.RawMessage(`{"message":"Pressprout webhook test event"}`),
	})
	if err != nil {
		return storage.BackgroundJob{}, err
	}
	in := storage.BackgroundJobInput{
		SiteID:         siteID,
		Queue:          "webhooks",
		JobType:        WebhookDeliverJobType,
		Payload:        raw,
		PayloadSummary: "Test webhook " + webhookID.String()[:8],
		MaxAttempts:    3,
		TimeoutSeconds: 20,
	}
	if pool != nil {
		job, _, err := pool.Enqueue(ctx, in)
		return job, err
	}
	job, _, err := store.EnqueueJob(ctx, in)
	return job, err
}
