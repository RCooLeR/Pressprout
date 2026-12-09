package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// SupportedWebhookEvents lists the canonical event names outbound webhooks can subscribe to.
var SupportedWebhookEvents = []string{
	"content.published",
	"content.unpublished",
	"form.submitted",
	"comment.created",
	"webhook.test",
}

// OutboundWebhook is a site-scoped outbound HTTP webhook subscription.
type OutboundWebhook struct {
	SiteID    uuid.UUID `json:"site_id"`
	WebhookID uuid.UUID `json:"webhook_id"`
	Name      string    `json:"name"`
	TargetURL string    `json:"target_url"`
	Events    []string  `json:"events"`
	HasSecret bool      `json:"has_secret"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// OutboundWebhookDelivery records one delivery attempt for an OutboundWebhook.
type OutboundWebhookDelivery struct {
	DeliveryID  uuid.UUID `json:"delivery_id"`
	WebhookID   uuid.UUID `json:"webhook_id"`
	EventName   string    `json:"event_name"`
	JobID       uuid.UUID `json:"job_id,omitzero"`
	StatusCode  int       `json:"status_code"`
	DurationMS  int64     `json:"duration_ms"`
	Outcome     string    `json:"outcome"`
	ErrorDetail string    `json:"error_detail,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// OutboundWebhookInput validates and creates or updates a webhook subscription.
type OutboundWebhookInput struct {
	Name      string
	TargetURL string
	Events    []string
	Secret    string
	Enabled   bool
}

func validateWebhookInput(in OutboundWebhookInput) (OutboundWebhookInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.TargetURL = strings.TrimSpace(in.TargetURL)
	if in.Name == "" || len(in.Name) > 120 || len(in.TargetURL) > 512 || len(in.Secret) > 128 {
		return in, ErrInvalid
	}
	u, err := url.Parse(in.TargetURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return in, ErrInvalid
	}
	var events []string
	for _, ev := range in.Events {
		ev = strings.TrimSpace(ev)
		if !slices.Contains(SupportedWebhookEvents, ev) {
			return in, ErrInvalid
		}
		if !slices.Contains(events, ev) {
			events = append(events, ev)
		}
	}
	if len(events) == 0 {
		return in, ErrInvalid
	}
	in.Events = events
	return in, nil
}

// ListWebhooks lists all configured outbound webhooks for a site (secrets redacted).
func (s *Store) ListWebhooks(ctx context.Context, siteID uuid.UUID) ([]OutboundWebhook, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT site_id,webhook_id,name,target_url,events_json,secret_hmac,enabled,created_at,updated_at
		FROM outbound_webhooks WHERE site_id=? ORDER BY created_at DESC LIMIT 100`), s.id(siteID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OutboundWebhook{}
	for rows.Next() {
		var w OutboundWebhook
		var evJSON, secret string
		if err := rows.Scan(&w.SiteID, &w.WebhookID, &w.Name, &w.TargetURL, &evJSON, &secret, &w.Enabled, &w.CreatedAt, &w.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(evJSON), &w.Events)
		w.HasSecret = secret != ""
		out = append(out, w)
	}
	return out, rows.Err()
}

// ReadWebhookWithSecret loads a single webhook including its signing secret for delivery workers.
func (s *Store) ReadWebhookWithSecret(ctx context.Context, siteID, webhookID uuid.UUID) (OutboundWebhook, string, error) {
	var w OutboundWebhook
	var evJSON, secret string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT site_id,webhook_id,name,target_url,events_json,secret_hmac,enabled,created_at,updated_at
		FROM outbound_webhooks WHERE site_id=? AND webhook_id=?`), s.id(siteID), s.id(webhookID)).Scan(
		&w.SiteID, &w.WebhookID, &w.Name, &w.TargetURL, &evJSON, &secret, &w.Enabled, &w.CreatedAt, &w.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return OutboundWebhook{}, "", ErrNotFound
	}
	if err != nil {
		return OutboundWebhook{}, "", err
	}
	_ = json.Unmarshal([]byte(evJSON), &w.Events)
	w.HasSecret = secret != ""
	return w, secret, nil
}

// CreateWebhook inserts a new outbound webhook subscription.
func (s *Store) CreateWebhook(ctx context.Context, siteID uuid.UUID, in OutboundWebhookInput) (OutboundWebhook, error) {
	in, err := validateWebhookInput(in)
	if err != nil || siteID == uuid.Nil {
		return OutboundWebhook{}, ErrInvalid
	}
	evRaw, _ := json.Marshal(in.Events)
	id := uuid.New()
	var out OutboundWebhook
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO outbound_webhooks(site_id,webhook_id,name,target_url,events_json,secret_hmac,enabled,created_at,updated_at)
			VALUES (?,?,?,?,?,?,?,?,?)`),
			s.id(siteID), s.id(id), in.Name, in.TargetURL, string(evRaw), in.Secret, in.Enabled, now, now)
		if err != nil {
			return err
		}
		out = OutboundWebhook{
			SiteID: siteID, WebhookID: id, Name: in.Name, TargetURL: in.TargetURL,
			Events: in.Events, HasSecret: in.Secret != "", Enabled: in.Enabled, CreatedAt: now, UpdatedAt: now,
		}
		return nil
	})
	return out, err
}

// UpdateWebhook updates an existing webhook; empty Secret preserves the existing signing secret.
func (s *Store) UpdateWebhook(ctx context.Context, siteID, webhookID uuid.UUID, in OutboundWebhookInput) (OutboundWebhook, error) {
	in, err := validateWebhookInput(in)
	if err != nil || siteID == uuid.Nil || webhookID == uuid.Nil {
		return OutboundWebhook{}, ErrInvalid
	}
	evRaw, _ := json.Marshal(in.Events)
	var out OutboundWebhook
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		var existingSecret string
		var createdAt time.Time
		err = tx.QueryRowContext(ctx, s.bind(`SELECT secret_hmac,created_at FROM outbound_webhooks WHERE site_id=? AND webhook_id=? FOR UPDATE`),
			s.id(siteID), s.id(webhookID)).Scan(&existingSecret, &createdAt)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		secret := existingSecret
		if in.Secret != "" {
			secret = in.Secret
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE outbound_webhooks SET name=?,target_url=?,events_json=?,secret_hmac=?,enabled=?,updated_at=?
			WHERE site_id=? AND webhook_id=?`),
			in.Name, in.TargetURL, string(evRaw), secret, in.Enabled, now, s.id(siteID), s.id(webhookID))
		if err != nil {
			return err
		}
		out = OutboundWebhook{
			SiteID: siteID, WebhookID: webhookID, Name: in.Name, TargetURL: in.TargetURL,
			Events: in.Events, HasSecret: secret != "", Enabled: in.Enabled, CreatedAt: createdAt.UTC(), UpdatedAt: now,
		}
		return nil
	})
	return out, err
}

// DeleteWebhook removes a webhook and its delivery log.
func (s *Store) DeleteWebhook(ctx context.Context, siteID, webhookID uuid.UUID) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.bind(`DELETE FROM outbound_webhooks WHERE site_id=? AND webhook_id=?`),
			s.id(siteID), s.id(webhookID))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// RecordWebhookDelivery logs one outbound HTTP webhook attempt outcome.
func (s *Store) RecordWebhookDelivery(ctx context.Context, siteID uuid.UUID, d OutboundWebhookDelivery) error {
	if len(d.ErrorDetail) > 512 {
		d.ErrorDetail = d.ErrorDetail[:512]
	}
	if d.DeliveryID == uuid.Nil {
		d.DeliveryID = uuid.New()
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO outbound_webhook_deliveries(
			site_id,delivery_id,webhook_id,event_name,job_id,status_code,duration_ms,outcome,error_detail,created_at
		) VALUES (?,?,?,?,?,?,?,?,?,?)`),
			s.id(siteID), s.id(d.DeliveryID), s.id(d.WebhookID), d.EventName, s.nullableID(d.JobID),
			d.StatusCode, d.DurationMS, d.Outcome, d.ErrorDetail, now)
		return err
	})
}

// ListWebhookDeliveries returns recent delivery attempts for one webhook.
func (s *Store) ListWebhookDeliveries(ctx context.Context, siteID, webhookID uuid.UUID, limit int) ([]OutboundWebhookDelivery, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT delivery_id,webhook_id,event_name,job_id,status_code,duration_ms,outcome,error_detail,created_at
		FROM outbound_webhook_deliveries WHERE site_id=? AND webhook_id=? ORDER BY created_at DESC LIMIT ?`),
		s.id(siteID), s.id(webhookID), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OutboundWebhookDelivery{}
	for rows.Next() {
		var d OutboundWebhookDelivery
		var jobID uuid.NullUUID
		if err := rows.Scan(&d.DeliveryID, &d.WebhookID, &d.EventName, &jobID, &d.StatusCode, &d.DurationMS, &d.Outcome, &d.ErrorDetail, &d.CreatedAt); err != nil {
			return nil, err
		}
		if jobID.Valid {
			d.JobID = jobID.UUID
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
