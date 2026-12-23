package storage

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/outboundhttp"
)

const (
	// WebhookDeliverJobType is the durable background job type used to deliver outbound webhooks.
	WebhookDeliverJobType = "core.webhook.deliver"
	webhookSecretEncPref  = "enc:v1:"
)

// ErrWebhookSecretKey prevents unsigned fallback for a signed subscription.
var ErrWebhookSecretKey = errors.New("a webhook signing secret requires --webhook-secret-key-file")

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

// SetWebhookSecretKey configures a 32-byte key (derived via SHA-256 if not 32 bytes)
// used to seal outbound webhook signing secrets with AES-256-GCM before persisting
// them to SQL. Passing nil disables signed webhooks.
func (s *Store) SetWebhookSecretKey(raw []byte) {
	if len(raw) == 0 {
		s.webhookSecretKey.Store(nil)
		return
	}
	var key [32]byte
	if len(raw) == 32 {
		copy(key[:], raw)
	} else {
		key = sha256.Sum256(raw)
	}
	s.webhookSecretKey.Store(&key)
}

func (s *Store) sealWebhookSecret(siteID, webhookID uuid.UUID, plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	key := s.webhookSecretKey.Load()
	if key == nil {
		return "", ErrWebhookSecretKey
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	aad := append(siteID[:], webhookID[:]...)
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), aad)
	return webhookSecretEncPref + base64.RawStdEncoding.EncodeToString(sealed), nil
}

func (s *Store) openWebhookSecret(siteID, webhookID uuid.UUID, stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	key := s.webhookSecretKey.Load()
	if key == nil || !strings.HasPrefix(stored, webhookSecretEncPref) {
		return "", ErrWebhookSecretKey
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(stored, webhookSecretEncPref))
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("corrupt webhook signing secret ciphertext")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	aad := append(siteID[:], webhookID[:]...)
	plain, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// HasSealedWebhookSecrets distinguishes first setup from a missing deployment key.
func (s *Store) HasSealedWebhookSecrets(ctx context.Context) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS (SELECT 1 FROM outbound_webhooks WHERE secret_hmac LIKE ?)"), webhookSecretEncPref+"%").Scan(&found)
	return found, err
}

// PrepareWebhookSecrets verifies the deployment key and seals pre-upgrade
// values before serving or delivering. Keep one transaction so a wrong key
// cannot leave some subscriptions encrypted under a different key.
func (s *Store) PrepareWebhookSecrets(ctx context.Context) error {
	if s.webhookSecretKey.Load() == nil {
		return ErrWebhookSecretKey
	}
	type record struct {
		site, hook uuid.UUID
		value      string
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		const batchSize = 64
		var after []any
		for {
			query := "SELECT site_id,webhook_id,secret_hmac FROM outbound_webhooks WHERE secret_hmac<>''"
			if after != nil {
				query += " AND (site_id,webhook_id)>(?,?)"
			}
			query += fmt.Sprintf(" ORDER BY site_id,webhook_id LIMIT %d FOR UPDATE", batchSize)
			rows, err := tx.QueryContext(ctx, s.bind(query), after...)
			if err != nil {
				return err
			}
			var batch []record
			for rows.Next() {
				var r record
				if err := rows.Scan(&r.site, &r.hook, &r.value); err != nil {
					rows.Close()
					return err
				}
				batch = append(batch, r)
			}
			if err := rows.Err(); err != nil {
				return err
			}
			for _, r := range batch {
				if strings.HasPrefix(r.value, webhookSecretEncPref) {
					if _, err := s.openWebhookSecret(r.site, r.hook, r.value); err != nil {
						return errors.New("cannot decrypt a stored webhook signing secret with the configured key")
					}
					continue
				}
				sealed, err := s.sealWebhookSecret(r.site, r.hook, r.value)
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, s.bind("UPDATE outbound_webhooks SET secret_hmac=? WHERE site_id=? AND webhook_id=?"),
					sealed, s.id(r.site), s.id(r.hook)); err != nil {
					return err
				}
			}
			if len(batch) < batchSize {
				return nil
			}
			last := batch[len(batch)-1]
			after = []any{s.id(last.site), s.id(last.hook)}
		}
	})
}

func validateWebhookInput(in OutboundWebhookInput) (OutboundWebhookInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.TargetURL = strings.TrimSpace(in.TargetURL)
	if in.Name == "" || len(in.Name) > 120 || len(in.TargetURL) > 512 || len(in.Secret) > 128 {
		return in, ErrInvalid
	}
	if _, err := outboundhttp.ValidatePublicURL(in.TargetURL, true); err != nil {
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

// ListWebhooks pages through every configured subscription, including disabled ones.
func (s *Store) ListWebhooks(ctx context.Context, siteID uuid.UUID, after string) (HistoryPage[OutboundWebhook], error) {
	var empty HistoryPage[OutboundWebhook]
	if siteID == uuid.Nil {
		return empty, ErrInvalid
	}
	query := `SELECT site_id,webhook_id,name,target_url,events_json,secret_hmac,enabled,created_at,updated_at
		FROM outbound_webhooks WHERE site_id=?`
	args := []any{s.id(siteID)}
	if after != "" {
		stamp, id, err := parseHistoryCursor(after)
		if err != nil {
			return empty, err
		}
		query += " AND (created_at<? OR (created_at=? AND webhook_id<?))"
		args = append(args, stamp, stamp, s.id(id))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY created_at DESC,webhook_id DESC LIMIT ?"), append(args, InventoryPageSize+1)...)
	if err != nil {
		return empty, err
	}
	defer rows.Close()
	out := []OutboundWebhook{}
	for rows.Next() {
		var w OutboundWebhook
		var evJSON, secret string
		if err := rows.Scan(&w.SiteID, &w.WebhookID, &w.Name, &w.TargetURL, &evJSON, &secret, &w.Enabled, &w.CreatedAt, &w.UpdatedAt); err != nil {
			return empty, err
		}
		_ = json.Unmarshal([]byte(evJSON), &w.Events)
		w.HasSecret = secret != ""
		out = append(out, w)
	}
	return inventoryPage(out, func(w OutboundWebhook) string { return historyCursor(w.CreatedAt, w.WebhookID) }), rows.Err()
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
	opened, err := s.openWebhookSecret(siteID, webhookID, secret)
	if err != nil {
		return OutboundWebhook{}, "", err
	}
	return w, opened, nil
}

// CreateWebhook inserts a new outbound webhook subscription.
func (s *Store) CreateWebhook(ctx context.Context, siteID uuid.UUID, in OutboundWebhookInput) (OutboundWebhook, error) {
	in, err := validateWebhookInput(in)
	if err != nil || siteID == uuid.Nil {
		return OutboundWebhook{}, ErrInvalid
	}
	evRaw, _ := json.Marshal(in.Events)
	id := uuid.New()
	storedSecret, err := s.sealWebhookSecret(siteID, id, in.Secret)
	if err != nil {
		return OutboundWebhook{}, err
	}
	var out OutboundWebhook
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO outbound_webhooks(site_id,webhook_id,name,target_url,events_json,secret_hmac,enabled,created_at,updated_at)
			VALUES (?,?,?,?,?,?,?,?,?)`),
			s.id(siteID), s.id(id), in.Name, in.TargetURL, string(evRaw), storedSecret, in.Enabled, now, now)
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

// SetWebhookEnabled changes only delivery status, even when the list is stale.
func (s *Store) SetWebhookEnabled(ctx context.Context, siteID, webhookID uuid.UUID, enabled bool) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		var previous time.Time
		err := tx.QueryRowContext(ctx, s.bind("SELECT updated_at FROM outbound_webhooks WHERE site_id=? AND webhook_id=? FOR UPDATE"),
			s.id(siteID), s.id(webhookID)).Scan(&previous)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now, err := s.nextWebhookRevision(ctx, tx, previous)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE outbound_webhooks SET enabled=?,updated_at=? WHERE site_id=? AND webhook_id=?"),
			enabled, now, s.id(siteID), s.id(webhookID))
		return err
	})
}

// Keep the stored timestamp monotonic across same-tick edits and clock adjustments.
func (s *Store) nextWebhookRevision(ctx context.Context, tx *sql.Tx, previous time.Time) (time.Time, error) {
	now, err := s.outboxNow(ctx, tx)
	if err == nil && !now.After(previous) {
		now = previous.UTC().Add(time.Microsecond)
	}
	return now, err
}

// UpdateWebhook updates an existing webhook; empty Secret preserves the existing signing secret.
func (s *Store) UpdateWebhook(ctx context.Context, siteID, webhookID uuid.UUID, expected time.Time, in OutboundWebhookInput) (OutboundWebhook, error) {
	in, err := validateWebhookInput(in)
	if err != nil || siteID == uuid.Nil || webhookID == uuid.Nil {
		return OutboundWebhook{}, ErrInvalid
	}
	evRaw, _ := json.Marshal(in.Events)
	var out OutboundWebhook
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		var existingSecret string
		var createdAt, updatedAt time.Time
		err := tx.QueryRowContext(ctx, s.bind(`SELECT secret_hmac,created_at,updated_at FROM outbound_webhooks WHERE site_id=? AND webhook_id=? FOR UPDATE`),
			s.id(siteID), s.id(webhookID)).Scan(&existingSecret, &createdAt, &updatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !updatedAt.Equal(expected) {
			return ErrConflict
		}
		now, err := s.nextWebhookRevision(ctx, tx, updatedAt)
		if err != nil {
			return err
		}
		secret := existingSecret
		if in.Secret != "" {
			sealed, err := s.sealWebhookSecret(siteID, webhookID, in.Secret)
			if err != nil {
				return err
			}
			secret = sealed
		} else if _, err := s.openWebhookSecret(siteID, webhookID, existingSecret); err != nil {
			return err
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

// RecordWebhookDelivery logs one outbound HTTP webhook attempt outcome. A caller
// that sets DeliveryID can repeat an uncertain write without a second row.
func (s *Store) RecordWebhookDelivery(ctx context.Context, siteID uuid.UUID, d OutboundWebhookDelivery) error {
	if len(d.ErrorDetail) > 512 {
		d.ErrorDetail = d.ErrorDetail[:512]
	}
	repeatable := d.DeliveryID != uuid.Nil
	if !repeatable {
		d.DeliveryID = uuid.New()
	}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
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
	if repeatable && uniqueViolation(err) {
		return nil
	}
	return err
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

// EnqueueWebhookEventTx durably enqueues one delivery job per enabled outbound
// webhook subscribed to eventName inside the caller's committing transaction.
// Deduplication is keyed by (eventName, eventKey, webhookID) so replays never
// dispatch duplicates and rolled-back transactions never enqueue deliveries.
func (s *Store) EnqueueWebhookEventTx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, eventName, eventKey string, data any) error {
	if siteID == uuid.Nil || eventName == "" || eventKey == "" {
		return nil
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT webhook_id,events_json FROM outbound_webhooks WHERE site_id=? AND enabled=TRUE`), s.id(siteID))
	if err != nil {
		return err
	}
	var targets []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		var evJSON string
		if err := rows.Scan(&id, &evJSON); err != nil {
			rows.Close()
			return err
		}
		var events []string
		if err := json.Unmarshal([]byte(evJSON), &events); err != nil {
			continue
		}
		if slices.Contains(events, eventName) {
			targets = append(targets, id)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if len(targets) == 0 {
		return nil
	}
	bodyRaw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	for _, webhookID := range targets {
		payloadRaw, err := json.Marshal(struct {
			WebhookID uuid.UUID       `json:"webhook_id"`
			EventName string          `json:"event_name"`
			Body      json.RawMessage `json:"body"`
		}{
			WebhookID: webhookID,
			EventName: eventName,
			Body:      bodyRaw,
		})
		if err != nil {
			return err
		}
		key := fmt.Sprintf("wh:%s:%s:%s", eventName, eventKey, webhookID.String())
		if len(key) > 128 {
			sum := sha256.Sum256([]byte(key))
			key = fmt.Sprintf("wh:%x", sum[:20])
		}
		if _, _, err := s.EnqueueJobTx(ctx, tx, BackgroundJobInput{
			SiteID:         siteID,
			Queue:          "webhooks",
			JobType:        WebhookDeliverJobType,
			UniqueKey:      key,
			Payload:        payloadRaw,
			PayloadSummary: "Webhook " + eventName,
			MaxAttempts:    5,
			TimeoutSeconds: 20,
		}); err != nil {
			return err
		}
	}
	return nil
}
