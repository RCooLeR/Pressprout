package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"
)

// AnalyticsProviderConnection stores per-site external analytics/webmaster provider
// settings and encrypted credentials (OAuth tokens, service account JSON, API keys).
type AnalyticsProviderConnection struct {
	Provider   string    `json:"provider"`
	Enabled    bool      `json:"enabled"`
	ConfigJSON []byte    `json:"config_json"`
	SecretsEnc []byte    `json:"-"`
	Version    int64     `json:"version"`
	UpdatedAt  time.Time `json:"updated_at,omitzero"`
}

// AnalyticsProviderCacheEntry stores a cached external provider report snapshot.
type AnalyticsProviderCacheEntry struct {
	Provider    string    `json:"provider"`
	ReportKey   string    `json:"report_key"`
	RangeKey    string    `json:"range_key"`
	PayloadJSON []byte    `json:"payload_json"`
	FetchedAt   time.Time `json:"fetched_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// ConsentAcceptanceSummary aggregates stored visitor consent receipts by category.
type ConsentAcceptanceSummary struct {
	Total       int64 `json:"total"`
	Preferences int64 `json:"preferences"`
	Analytics   int64 `json:"analytics"`
	Marketing   int64 `json:"marketing"`
}

var analyticsProviderSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func validAnalyticsProviderKey(v string) bool {
	return analyticsProviderSlugPattern.MatchString(v)
}

// ReadAnalyticsProviderConnection loads one provider connection for a site, or ErrNotFound.
func (s *Store) ReadAnalyticsProviderConnection(ctx context.Context, siteID uuid.UUID, provider string) (AnalyticsProviderConnection, error) {
	provider = strings.TrimSpace(provider)
	if siteID == uuid.Nil || !validAnalyticsProviderKey(provider) {
		return AnalyticsProviderConnection{}, ErrInvalid
	}
	var out AnalyticsProviderConnection
	var cfg string
	var secrets []byte
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT provider, enabled, config_json, secrets_enc, version, updated_at
		FROM analytics_provider_connections WHERE site_id = ? AND provider = ?`), s.id(siteID), provider).Scan(
		&out.Provider, &out.Enabled, &cfg, &secrets, &out.Version, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AnalyticsProviderConnection{}, ErrNotFound
	}
	if err != nil {
		return AnalyticsProviderConnection{}, err
	}
	out.ConfigJSON = []byte(cfg)
	out.SecretsEnc = secrets
	return out, nil
}

// ListAnalyticsProviderConnections lists all saved provider connections for a site.
func (s *Store) ListAnalyticsProviderConnections(ctx context.Context, siteID uuid.UUID) ([]AnalyticsProviderConnection, error) {
	if siteID == uuid.Nil {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT provider, enabled, config_json, secrets_enc, version, updated_at
		FROM analytics_provider_connections WHERE site_id = ? ORDER BY provider`), s.id(siteID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []AnalyticsProviderConnection
	for rows.Next() {
		var item AnalyticsProviderConnection
		var cfg string
		var secrets []byte
		if err := rows.Scan(&item.Provider, &item.Enabled, &cfg, &secrets, &item.Version, &item.UpdatedAt); err != nil {
			return nil, err
		}
		item.ConfigJSON = []byte(cfg)
		item.SecretsEnc = secrets
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return list, nil
}

// SaveAnalyticsProviderConnection creates or updates a provider connection using optimistic locking.
// When expectedVersion is 0, it inserts (or returns ErrConflict if a row already exists).
func (s *Store) SaveAnalyticsProviderConnection(ctx context.Context, siteID uuid.UUID, expectedVersion int64, in AnalyticsProviderConnection) (AnalyticsProviderConnection, error) {
	in.Provider = strings.TrimSpace(in.Provider)
	if siteID == uuid.Nil || !validAnalyticsProviderKey(in.Provider) || expectedVersion < 0 {
		return AnalyticsProviderConnection{}, ErrInvalid
	}
	cfg := string(in.ConfigJSON)
	if strings.TrimSpace(cfg) == "" {
		cfg = "{}"
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	site := s.id(siteID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AnalyticsProviderConnection{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if expectedVersion == 0 {
		var existing int64
		err = tx.QueryRowContext(ctx, s.bind(`SELECT version FROM analytics_provider_connections WHERE site_id = ? AND provider = ?`), site, in.Provider).Scan(&existing)
		if err == nil {
			return AnalyticsProviderConnection{}, ErrConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return AnalyticsProviderConnection{}, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO analytics_provider_connections
			(site_id, provider, enabled, config_json, secrets_enc, version, updated_at)
			VALUES (?, ?, ?, ?, ?, 1, ?)`),
			site, in.Provider, in.Enabled, cfg, in.SecretsEnc, now); err != nil {
			if uniqueViolation(err) {
				return AnalyticsProviderConnection{}, ErrConflict
			}
			return AnalyticsProviderConnection{}, err
		}
		in.Version = 1
	} else {
		res, err := tx.ExecContext(ctx, s.bind(`UPDATE analytics_provider_connections
			SET enabled = ?, config_json = ?, secrets_enc = ?, version = version + 1, updated_at = ?
			WHERE site_id = ? AND provider = ? AND version = ?`),
			in.Enabled, cfg, in.SecretsEnc, now, site, in.Provider, expectedVersion)
		if err != nil {
			return AnalyticsProviderConnection{}, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return AnalyticsProviderConnection{}, err
		}
		if n == 0 {
			return AnalyticsProviderConnection{}, ErrConflict
		}
		in.Version = expectedVersion + 1
	}
	in.ConfigJSON = []byte(cfg)
	in.UpdatedAt = now
	if err := tx.Commit(); err != nil {
		return AnalyticsProviderConnection{}, err
	}
	return in, nil
}

// RefreshAnalyticsProviderSecrets replaces only the credentials that were
// read before a refresh. A settings edit, disconnect or newer refresh wins.
// Token rotation by itself leaves the operator's settings ETag unchanged.
func (s *Store) RefreshAnalyticsProviderSecrets(ctx context.Context, siteID uuid.UUID, previous AnalyticsProviderConnection, sealed []byte) error {
	if siteID == uuid.Nil || !validAnalyticsProviderKey(previous.Provider) || previous.Version < 1 || len(previous.SecretsEnc) == 0 || len(sealed) == 0 {
		return ErrInvalid
	}
	res, err := s.db.ExecContext(ctx, s.bind(`UPDATE analytics_provider_connections SET secrets_enc=?
		WHERE site_id=? AND provider=? AND version=? AND updated_at=? AND secrets_enc=?`),
		sealed, s.id(siteID), previous.Provider, previous.Version, previous.UpdatedAt, previous.SecretsEnc)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrConflict
	}
	return err
}

// DeleteAnalyticsProviderConnection removes a provider connection and its cached reports.
func (s *Store) DeleteAnalyticsProviderConnection(ctx context.Context, siteID uuid.UUID, provider string) error {
	provider = strings.TrimSpace(provider)
	if siteID == uuid.Nil || !validAnalyticsProviderKey(provider) {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	site := s.id(siteID)
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM analytics_provider_cache WHERE site_id = ? AND provider = ?`), site, provider); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM analytics_provider_connections WHERE site_id = ? AND provider = ?`), site, provider); err != nil {
		return err
	}
	return tx.Commit()
}

// ReadAnalyticsProviderCache loads one cached report snapshot, or ErrNotFound.
func (s *Store) ReadAnalyticsProviderCache(ctx context.Context, siteID uuid.UUID, provider, reportKey, rangeKey string) (AnalyticsProviderCacheEntry, error) {
	if siteID == uuid.Nil || !validAnalyticsProviderKey(provider) || !validAnalyticsProviderKey(reportKey) || !validAnalyticsProviderKey(rangeKey) {
		return AnalyticsProviderCacheEntry{}, ErrInvalid
	}
	var out AnalyticsProviderCacheEntry
	var payload string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT provider, report_key, range_key, payload_json, fetched_at, expires_at
		FROM analytics_provider_cache WHERE site_id = ? AND provider = ? AND report_key = ? AND range_key = ?`),
		s.id(siteID), provider, reportKey, rangeKey).Scan(
		&out.Provider, &out.ReportKey, &out.RangeKey, &payload, &out.FetchedAt, &out.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AnalyticsProviderCacheEntry{}, ErrNotFound
	}
	if err != nil {
		return AnalyticsProviderCacheEntry{}, err
	}
	out.PayloadJSON = []byte(payload)
	return out, nil
}

// WriteAnalyticsProviderCache upserts a cached report snapshot across Postgres, MySQL and MariaDB.
func (s *Store) WriteAnalyticsProviderCache(ctx context.Context, siteID uuid.UUID, entry AnalyticsProviderCacheEntry) error {
	if siteID == uuid.Nil || !validAnalyticsProviderKey(entry.Provider) || !validAnalyticsProviderKey(entry.ReportKey) || !validAnalyticsProviderKey(entry.RangeKey) {
		return ErrInvalid
	}
	if len(entry.PayloadJSON) == 0 {
		return fmt.Errorf("%w: empty cache payload", ErrInvalid)
	}
	fetched := entry.FetchedAt.UTC().Truncate(time.Microsecond)
	if fetched.IsZero() {
		fetched = time.Now().UTC().Truncate(time.Microsecond)
	}
	expires := entry.ExpiresAt.UTC().Truncate(time.Microsecond)
	if expires.IsZero() {
		expires = fetched.Add(time.Hour)
	}
	site := s.id(siteID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM analytics_provider_cache WHERE site_id = ? AND provider = ? AND report_key = ? AND range_key = ?`),
		site, entry.Provider, entry.ReportKey, entry.RangeKey); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO analytics_provider_cache
		(site_id, provider, report_key, range_key, payload_json, fetched_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`),
		site, entry.Provider, entry.ReportKey, entry.RangeKey, string(entry.PayloadJSON), fetched, expires); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteAnalyticsProviderCache clears all cached reports for a site's provider.
func (s *Store) DeleteAnalyticsProviderCache(ctx context.Context, siteID uuid.UUID, provider string) error {
	if siteID == uuid.Nil || !validAnalyticsProviderKey(provider) {
		return ErrInvalid
	}
	_, err := s.db.ExecContext(ctx, s.bind(`DELETE FROM analytics_provider_cache WHERE site_id = ? AND provider = ?`), s.id(siteID), provider)
	return err
}

// SummarizeConsentReceipts returns aggregate consent acceptance counts for a site
// over the most recent stored receipts (up to 1000).
func (s *Store) SummarizeConsentReceipts(ctx context.Context, siteID uuid.UUID) (ConsentAcceptanceSummary, error) {
	if siteID == uuid.Nil {
		return ConsentAcceptanceSummary{}, ErrInvalid
	}
	return s.consentCounts(ctx, "WHERE site_id = ? ORDER BY received_at DESC LIMIT 1000", s.id(siteID))
}

// ConsentReceiptsBetween counts the dashboard's entire half-open site interval.
// The operational metric uses a separately labelled sample.
func (s *Store) ConsentReceiptsBetween(ctx context.Context, siteID uuid.UUID, from, until time.Time) (ConsentAcceptanceSummary, error) {
	if siteID == uuid.Nil || from.IsZero() || !from.Before(until) {
		return ConsentAcceptanceSummary{}, ErrInvalid
	}
	return s.consentCounts(ctx, "WHERE site_id=? AND received_at>=? AND received_at<?", s.id(siteID), from.UTC(), until.UTC())
}

func (s *Store) consentCounts(ctx context.Context, predicate string, args ...any) (ConsentAcceptanceSummary, error) {
	rows, err := s.db.QueryContext(ctx, s.bind("SELECT receipt_json FROM consent_receipts "+predicate), args...)
	if err != nil {
		return ConsentAcceptanceSummary{}, err
	}
	defer rows.Close()
	var out ConsentAcceptanceSummary
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return ConsentAcceptanceSummary{}, err
		}
		choices, ok := consentReceiptChoices(raw)
		if !ok {
			continue
		}
		out.Total++
		if choices.Preferences {
			out.Preferences++
		}
		if choices.Analytics {
			out.Analytics++
		}
		if choices.Marketing {
			out.Marketing++
		}
	}
	if err := rows.Err(); err != nil {
		return ConsentAcceptanceSummary{}, err
	}
	return out, nil
}

// consentReceiptChoices reads the visitor's choices from a stored receipt_json,
// which is a consent.Receipt: the choices live in its submission, not at the top
// level. Receipts without three boolean choices are reported as unreadable.
func consentReceiptChoices(raw string) (consent.Choices, bool) {
	var doc struct {
		Submission struct {
			Choices *consent.Choices `json:"choices"`
		} `json:"submission"`
	}
	if json.Unmarshal([]byte(raw), &doc) != nil || doc.Submission.Choices == nil {
		return consent.Choices{}, false
	}
	return *doc.Submission.Choices, true
}
