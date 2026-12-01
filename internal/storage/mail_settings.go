package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"time"

	"github.com/google/uuid"
)

// MailSettings are the site's notification settings: the mailbox new
// notifications are sent from and the desk origin their links open. They are
// stored with the site so every process that queues a notification (serve,
// worker, the account commands) uses the same values. Version zero means the
// site never saved them, and no notification is sent until it has a sender.
type MailSettings struct {
	Version            int64  `json:"version"`
	NotificationSender string `json:"notification_sender"`
	DeskOrigin         string `json:"desk_origin"`
	// Locale is the language of notifications to the administration address.
	Locale    string     `json:"locale"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	UpdatedBy *uuid.UUID `json:"updated_by,omitempty"`
}

// ValidDeskOrigin checks an http(s) origin without a path, query or user.
func ValidDeskOrigin(origin string) bool {
	if origin == "" || len(origin) > 255 {
		return false
	}
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil &&
		u.Path == "" && u.RawQuery == "" && u.Fragment == "" && u.Opaque == "" && u.String() == origin
}

func scanMailSettings(row *sql.Row) (MailSettings, error) {
	var settings MailSettings
	var updatedAt time.Time
	var updatedBy uuid.NullUUID
	err := row.Scan(&settings.Version, &settings.NotificationSender, &settings.DeskOrigin, &settings.Locale, &updatedAt, &updatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return MailSettings{Locale: "en"}, nil
	}
	if err != nil {
		return MailSettings{}, err
	}
	updatedAt = updatedAt.UTC()
	settings.UpdatedAt = &updatedAt
	if updatedBy.Valid {
		settings.UpdatedBy = &updatedBy.UUID
	}
	return settings, nil
}

const readMailSettings = `SELECT version,notification_sender,desk_origin,locale,updated_at,updated_by FROM site_mail_settings WHERE site_id=?`

// MailSettings reads the site's notification settings.
func (s *Store) MailSettings(ctx context.Context, site uuid.UUID) (MailSettings, error) {
	if site == uuid.Nil {
		return MailSettings{}, ErrInvalid
	}
	return scanMailSettings(s.db.QueryRowContext(ctx, s.bind(readMailSettings), s.id(site)))
}

func (s *Store) mailSettingsTx(ctx context.Context, tx *sql.Tx, site uuid.UUID) (MailSettings, error) {
	return scanMailSettings(tx.QueryRowContext(ctx, s.bind(readMailSettings), s.id(site)))
}

// SaveMailSettings replaces the expected version (zero before the first save).
// An empty sender turns new notifications off. The desk origin is recorded by
// the server that saves, so notification links open the desk it serves.
func (s *Store) SaveMailSettings(ctx context.Context, site, actor uuid.UUID, expected int64, in MailSettings) (MailSettings, error) {
	sender, deskOrigin, locale := in.NotificationSender, in.DeskOrigin, in.Locale
	if site == uuid.Nil || expected < 0 || (sender != "" && !ValidMailAddress(sender)) || (deskOrigin != "" && !ValidDeskOrigin(deskOrigin)) ||
		!validNotificationLocale(locale) {
		return MailSettings{}, ErrInvalid
	}
	var saved MailSettings
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		current, err := scanMailSettings(tx.QueryRowContext(ctx, s.bind(readMailSettings+" FOR UPDATE"), s.id(site)))
		if err != nil {
			return err
		}
		if current.Version != expected {
			return ErrConflict
		}
		if expected > 0 && current.NotificationSender == sender && current.DeskOrigin == deskOrigin && current.Locale == locale {
			saved = current
			return nil
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		saved = MailSettings{Version: expected + 1, NotificationSender: sender, DeskOrigin: deskOrigin, Locale: locale, UpdatedAt: &now}
		if actor != uuid.Nil {
			saved.UpdatedBy = &actor
		}
		if expected == 0 {
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO site_mail_settings(site_id,version,notification_sender,desk_origin,locale,updated_at,updated_by)
				VALUES (?,?,?,?,?,?,?)`), s.id(site), saved.Version, sender, deskOrigin, locale, now, s.nullableID(actor))
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE site_mail_settings SET version=?,notification_sender=?,desk_origin=?,locale=?,updated_at=?,updated_by=?
			WHERE site_id=? AND version=?`), saved.Version, sender, deskOrigin, locale, now, s.nullableID(actor), s.id(site), expected)
		return err
	})
	if err != nil {
		return MailSettings{}, err
	}
	return saved, nil
}

// MailRoutes is the site's versioned mail transport document: the same
// connections, default, fallback and sender routes as a worker's routes file.
// Credentials appear only as references to files on each worker host; the
// database never holds a password or token. Workers that read the site's
// document reload it when its version changes. Version zero means none.
type MailRoutes struct {
	Version   int64           `json:"version"`
	Document  json.RawMessage `json:"document,omitempty"`
	UpdatedAt *time.Time      `json:"updated_at,omitempty"`
	UpdatedBy *uuid.UUID      `json:"updated_by,omitempty"`
}

// MaxMailRoutesBytes bounds the stored document, as the routes file is bounded.
const MaxMailRoutesBytes = 256 << 10

// MailRoutes reads the site's transport document.
func (s *Store) MailRoutes(ctx context.Context, site uuid.UUID) (MailRoutes, error) {
	if site == uuid.Nil {
		return MailRoutes{}, ErrInvalid
	}
	var routes MailRoutes
	var document string
	var updatedAt time.Time
	var updatedBy uuid.NullUUID
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT version,document,updated_at,updated_by FROM mail_routes WHERE site_id=?`), s.id(site)).
		Scan(&routes.Version, &document, &updatedAt, &updatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return MailRoutes{}, nil
	}
	if err != nil {
		return MailRoutes{}, err
	}
	updatedAt = updatedAt.UTC()
	routes.Document, routes.UpdatedAt = json.RawMessage(document), &updatedAt
	if updatedBy.Valid {
		routes.UpdatedBy = &updatedBy.UUID
	}
	return routes, nil
}

// MailRoutesVersion reads only the version, for workers polling for a change.
func (s *Store) MailRoutesVersion(ctx context.Context, site uuid.UUID) (int64, error) {
	if site == uuid.Nil {
		return 0, ErrInvalid
	}
	var version int64
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT version FROM mail_routes WHERE site_id=?`), s.id(site)).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return version, err
}

// SaveMailRoutes stores a JSON object as the next version when expected is
// the current one (zero before the first save). The caller validates the
// document's settings (mail.ValidateRoutesDocument); the store checks only
// that it is a bounded JSON object. A nil document removes the routes, so
// workers that read them stop delivering until routes are saved again.
func (s *Store) SaveMailRoutes(ctx context.Context, site, actor uuid.UUID, expected int64, document []byte) (MailRoutes, error) {
	var object map[string]json.RawMessage
	if site == uuid.Nil || expected < 0 || len(document) > MaxMailRoutesBytes ||
		(document != nil && (json.Unmarshal(document, &object) != nil || object == nil)) || (document == nil && expected == 0) {
		return MailRoutes{}, ErrInvalid
	}
	var saved MailRoutes
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		generation, err := s.lockMailRoutesGeneration(ctx, tx, site)
		if err != nil {
			return err
		}
		var current int64
		var stored string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT version,document FROM mail_routes WHERE site_id=? FOR UPDATE`), s.id(site)).Scan(&current, &stored)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if current != expected {
			return ErrConflict
		}
		if expected > 0 && document != nil && stored == string(document) {
			// An identical save remains a no-op, including for legacy rows
			// whose version predates the durable counter.
			previous := max(current, generation-1)
			if err := s.setMailRoutesGeneration(ctx, tx, site, previous); err != nil {
				return err
			}
			saved, err = s.mailRoutesTx(ctx, tx, site)
			return err
		}
		if generation <= current {
			if current == math.MaxInt64 {
				return ErrConflict
			}
			generation = current + 1
			if err := s.setMailRoutesGeneration(ctx, tx, site, generation); err != nil {
				return err
			}
		}
		if document == nil {
			_, err = tx.ExecContext(ctx, s.bind(`DELETE FROM mail_routes WHERE site_id=? AND version=?`), s.id(site), expected)
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		saved = MailRoutes{Version: generation, Document: json.RawMessage(document), UpdatedAt: &now}
		if actor != uuid.Nil {
			saved.UpdatedBy = &actor
		}
		if expected == 0 {
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO mail_routes(site_id,version,document,updated_at,updated_by) VALUES (?,?,?,?,?)`),
				s.id(site), saved.Version, string(document), now, s.nullableID(actor))
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE mail_routes SET version=?,document=?,updated_at=?,updated_by=? WHERE site_id=? AND version=?`),
			saved.Version, string(document), now, s.nullableID(actor), s.id(site), expected)
		return err
	})
	if err != nil {
		return MailRoutes{}, err
	}
	return saved, nil
}

func (s *Store) mailRoutesTx(ctx context.Context, tx *sql.Tx, site uuid.UUID) (MailRoutes, error) {
	var routes MailRoutes
	var document string
	var updatedAt time.Time
	var updatedBy uuid.NullUUID
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT version,document,updated_at,updated_by FROM mail_routes WHERE site_id=?`), s.id(site)).
		Scan(&routes.Version, &document, &updatedAt, &updatedBy); err != nil {
		return MailRoutes{}, err
	}
	updatedAt = updatedAt.UTC()
	routes.Document, routes.UpdatedAt = json.RawMessage(document), &updatedAt
	if updatedBy.Valid {
		routes.UpdatedBy = &updatedBy.UUID
	}
	return routes, nil
}
