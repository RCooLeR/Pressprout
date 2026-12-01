package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

var postmarkEventStream = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$`)
var ErrPostmarkEventConfiguration = errors.New("Postmark event configuration is unavailable or inconsistent")

// PostmarkEventKey is deployment-owned; raw key material is never serialized.
type PostmarkEventKey struct{ key [32]byte }

func NewPostmarkEventKey(raw [32]byte) *PostmarkEventKey   { return &PostmarkEventKey{key: raw} }
func (s *Store) UsePostmarkEventKey(key *PostmarkEventKey) { s.postmarkEventKey.Store(key) }
func (k *PostmarkEventKey) Fingerprint() string {
	h := sha256.New()
	h.Write([]byte("pressprout-postmark-event-key-v1\x00"))
	h.Write(k.key[:])
	return hex.EncodeToString(h.Sum(nil))
}
func (k *PostmarkEventKey) recipient(site uuid.UUID, address string) string {
	at := strings.LastIndexByte(address, '@')
	if at < 1 {
		return ""
	}
	normalized := address[:at+1] + strings.ToLower(address[at+1:])
	mac := hmac.New(sha256.New, k.key[:])
	mac.Write([]byte("pressprout-postmark-recipient-v1\x00"))
	mac.Write(site[:])
	mac.Write([]byte{0})
	mac.Write([]byte(normalized))
	return hex.EncodeToString(mac.Sum(nil))
}

type PostmarkEventSource struct {
	Generation      int64     `json:"generation"`
	Enabled         bool      `json:"enabled"`
	ServerID        int64     `json:"server_id"`
	Stream          string    `json:"stream"`
	KeyFingerprint  string    `json:"-"`
	AuthFingerprint string    `json:"-"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (s *Store) postmarkSource(ctx context.Context, tx *sql.Tx, site uuid.UUID, lock bool) (PostmarkEventSource, error) {
	var source PostmarkEventSource
	query := `SELECT generation,enabled,server_id,stream,recipient_key_fingerprint,auth_fingerprint,updated_at FROM postmark_event_sources WHERE site_id=?`
	if lock {
		query += " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, s.bind(query), s.id(site)).Scan(&source.Generation, &source.Enabled, &source.ServerID, &source.Stream, &source.KeyFingerprint, &source.AuthFingerprint, &source.UpdatedAt)
	return source, err
}

// SetPostmarkEventSource changes the activation generation using an expected version.
// Every arm, disarm or configuration change advances it, invalidating older events.
func (s *Store) SetPostmarkEventSource(ctx context.Context, site uuid.UUID, expected int64, enabled bool, serverID int64, stream string, key *PostmarkEventKey, authFingerprint string) (PostmarkEventSource, error) {
	if site == uuid.Nil || expected < 0 || serverID <= 0 || !postmarkEventStream.MatchString(stream) || key == nil || !hexDigest(authFingerprint) {
		return PostmarkEventSource{}, ErrInvalid
	}
	var result PostmarkEventSource
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.readyForPostmarkTx(ctx, tx); err != nil {
			return err
		}
		current, err := s.postmarkSource(ctx, tx, site, true)
		if errors.Is(err, sql.ErrNoRows) {
			if expected != 0 {
				return ErrConflict
			}
			now, err := s.outboxNow(ctx, tx)
			if err != nil {
				return err
			}
			result = PostmarkEventSource{1, enabled, serverID, stream, key.Fingerprint(), authFingerprint, now}
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO postmark_event_sources(site_id,generation,enabled,server_id,stream,recipient_key_fingerprint,auth_fingerprint,updated_at) VALUES(?,?,?,?,?,?,?,?)`), s.id(site), result.Generation, enabled, serverID, stream, result.KeyFingerprint, result.AuthFingerprint, now)
			return err
		}
		if err != nil {
			return err
		}
		if enabled && current.AuthFingerprint == authFingerprint {
			return ErrPostmarkEventConfiguration
		}
		if current.Generation != expected {
			return ErrConflict
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		result = PostmarkEventSource{current.Generation + 1, enabled, serverID, stream, key.Fingerprint(), authFingerprint, now}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE postmark_event_sources SET generation=?,enabled=?,server_id=?,stream=?,recipient_key_fingerprint=?,auth_fingerprint=?,updated_at=? WHERE site_id=?`), result.Generation, enabled, serverID, stream, result.KeyFingerprint, result.AuthFingerprint, now, s.id(site))
		return err
	})
	return result, err
}

func (s *Store) readyForPostmarkTx(ctx context.Context, tx *sql.Tx) error {
	var phase string
	err := tx.QueryRowContext(ctx, "SELECT phase FROM "+s.restoreTable()+" WHERE singleton=1 FOR UPDATE").Scan(&phase)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if phase != "ready" {
		return ErrRestoreMaintenance
	}
	return nil
}

// PostmarkSource reports credential-free operator configuration.
func (s *Store) PostmarkSource(ctx context.Context, site uuid.UUID) (PostmarkEventSource, error) {
	var result PostmarkEventSource
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT generation,enabled,server_id,stream,recipient_key_fingerprint,auth_fingerprint,updated_at FROM postmark_event_sources WHERE site_id=?`), s.id(site)).Scan(&result.Generation, &result.Enabled, &result.ServerID, &result.Stream, &result.KeyFingerprint, &result.AuthFingerprint, &result.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrNotFound
	}
	return result, err
}

// BeginPostmarkSubmission snapshots the actual connection and recipient before
// the delivery boundary. A disarmed source adds no event binding.
func (s *Store) BeginPostmarkSubmission(ctx context.Context, claim MailClaim, serverID int64, stream string) error {
	_, err := s.changeMailClaim(ctx, claim, func(tx *sql.Tx, m *mailRecord, now time.Time) error {
		if m.submissionStarted || !m.RetainUntil.After(now) {
			return ErrConflict
		}
		source, err := s.postmarkSource(ctx, tx, claim.Intent.SiteID, true)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && source.Enabled && serverID == source.ServerID && stream == source.Stream {
			key := s.postmarkEventKey.Load()
			if key == nil || key.Fingerprint() != source.KeyFingerprint {
				return ErrPostmarkEventConfiguration
			}
			recipient := key.recipient(claim.Intent.SiteID, m.Intent.To)
			if recipient == "" {
				return ErrPostmarkEventConfiguration
			}
			result, err := tx.ExecContext(ctx, s.bind(`UPDATE mail_attempts SET postmark_generation=?,postmark_server_id=?,postmark_stream=?,postmark_recipient_digest=? WHERE site_id=? AND mail_id=? AND attempt=?`), source.Generation, serverID, stream, recipient, s.id(claim.Intent.SiteID), s.id(claim.ID), claim.Attempts)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if count != 1 {
				return ErrConflict
			}
		}
		m.submissionStarted = true
		return nil
	})
	return err
}

func hexDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// DisarmPostmarkEventSource invalidates the current generation without needing
// the endpoint or correlation secrets, so a lost key cannot prevent shutdown.
func (s *Store) DisarmPostmarkEventSource(ctx context.Context, site uuid.UUID, expected int64) (PostmarkEventSource, error) {
	if site == uuid.Nil || expected <= 0 {
		return PostmarkEventSource{}, ErrInvalid
	}
	var result PostmarkEventSource
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.readyForPostmarkTx(ctx, tx); err != nil {
			return err
		}
		source, err := s.postmarkSource(ctx, tx, site, true)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if source.Generation != expected {
			return ErrConflict
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		source.Generation++
		source.Enabled = false
		source.UpdatedAt = now
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE postmark_event_sources SET enabled=false,generation=?,updated_at=? WHERE site_id=?`), source.Generation, now, s.id(site))
		result = source
		return err
	})
	return result, err
}
