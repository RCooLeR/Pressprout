package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/mail/templates"
)

// PasswordResetMinutes is how long a password reset link stays valid, for mail texts.
const PasswordResetMinutes = int(passwordResetLifetime / time.Minute)

// MailTemplate is a site's own subject and body for one notification in one
// locale. Without one, the notification's built-in text applies.
type MailTemplate struct {
	Notification string     `json:"notification"`
	Locale       string     `json:"locale"`
	Subject      string     `json:"subject"`
	Body         string     `json:"body"`
	Version      int64      `json:"version"`
	UpdatedAt    time.Time  `json:"updated_at"`
	UpdatedBy    *uuid.UUID `json:"updated_by,omitempty"`
}

const mailTemplateColumns = "notification,locale,subject,body,version,updated_at,updated_by"

type mailTemplateScanner interface{ Scan(...any) error }

func scanMailTemplate(row mailTemplateScanner) (MailTemplate, error) {
	var t MailTemplate
	var actor uuid.NullUUID
	if err := row.Scan(&t.Notification, &t.Locale, &t.Subject, &t.Body, &t.Version, &t.UpdatedAt, &actor); err != nil {
		return MailTemplate{}, err
	}
	t.UpdatedAt = t.UpdatedAt.UTC()
	if actor.Valid {
		t.UpdatedBy = &actor.UUID
	}
	return t, nil
}

func validMailTemplateKey(site uuid.UUID, notification, locale string) bool {
	_, known := templates.Lookup(notification)
	return site != uuid.Nil && known && templates.ValidLocale(locale)
}

// MailTemplates loads summaries only. The editor reads a body by its exact key.
func (s *Store) MailTemplates(ctx context.Context, site uuid.UUID, after string) (HistoryPage[MailTemplate], error) {
	var empty HistoryPage[MailTemplate]
	if site == uuid.Nil {
		return empty, ErrInvalid
	}
	query := "SELECT notification,locale,subject,'',version,updated_at,updated_by FROM mail_templates WHERE site_id=?"
	args := []any{s.id(site)}
	if after != "" {
		notification, locale, ok := strings.Cut(after, ":")
		if !ok || !validMailTemplateKey(site, notification, locale) {
			return empty, ErrInvalid
		}
		query += " AND (notification>? OR (notification=? AND locale>?))"
		args = append(args, notification, notification, locale)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY notification,locale LIMIT ?"), append(args, InventoryPageSize+1)...)
	if err != nil {
		return empty, err
	}
	defer rows.Close()
	saved := make([]MailTemplate, 0)
	for rows.Next() {
		t, err := scanMailTemplate(rows)
		if err != nil {
			return empty, err
		}
		saved = append(saved, t)
	}
	return inventoryPage(saved, func(t MailTemplate) string { return t.Notification + ":" + t.Locale }), rows.Err()
}

// MailTemplate reads one saved template, or ErrNotFound when the built-in text applies.
func (s *Store) MailTemplate(ctx context.Context, site uuid.UUID, notification, locale string) (MailTemplate, error) {
	if !validMailTemplateKey(site, notification, locale) {
		return MailTemplate{}, ErrInvalid
	}
	t, err := scanMailTemplate(s.db.QueryRowContext(ctx, s.bind("SELECT "+mailTemplateColumns+
		" FROM mail_templates WHERE site_id=? AND notification=? AND locale=?"), s.id(site), notification, locale))
	if errors.Is(err, sql.ErrNoRows) {
		return MailTemplate{}, ErrNotFound
	}
	return t, err
}

// MailTemplatesFor reads a notification's saved texts for the locales a
// message may use (templates.Candidates).
func (s *Store) MailTemplatesFor(ctx context.Context, site uuid.UUID, notification string, locales []string) (map[string]templates.Stored, error) {
	return s.mailTemplatesFor(ctx, s.db, site, notification, locales)
}

type mailTemplateQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) mailTemplatesFor(ctx context.Context, q mailTemplateQueryer, site uuid.UUID, notification string, locales []string) (map[string]templates.Stored, error) {
	if _, known := templates.Lookup(notification); site == uuid.Nil || !known || len(locales) > 8 {
		return nil, ErrInvalid
	}
	// A locale no template can have is skipped: the built-in text still applies.
	args := []any{s.id(site), notification}
	for _, locale := range locales {
		if templates.ValidLocale(locale) {
			args = append(args, locale)
		}
	}
	if len(args) == 2 {
		return map[string]templates.Stored{}, nil
	}
	rows, err := q.QueryContext(ctx, s.bind("SELECT "+mailTemplateColumns+" FROM mail_templates WHERE site_id=? AND notification=? AND locale IN (?"+
		strings.Repeat(",?", len(args)-3)+")"), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stored := make(map[string]templates.Stored, len(locales))
	for rows.Next() {
		t, err := scanMailTemplate(rows)
		if err != nil {
			return nil, err
		}
		stored[t.Locale] = templates.Stored{Text: templates.Text{Subject: t.Subject, Body: t.Body}, Version: t.Version}
	}
	return stored, rows.Err()
}

// SaveMailTemplate creates a site's template (expected 0) or replaces the
// expected version. The text must pass its notification's validation. Saving
// the same text again keeps the version.
func (s *Store) SaveMailTemplate(ctx context.Context, site, actor uuid.UUID, notification, locale string, expected int64, text templates.Text) (MailTemplate, error) {
	n, known := templates.Lookup(notification)
	if !validMailTemplateKey(site, notification, locale) || !known || expected < 0 || len(n.Validate(text)) != 0 {
		return MailTemplate{}, ErrInvalid
	}
	var saved MailTemplate
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		current, err := scanMailTemplate(tx.QueryRowContext(ctx, s.bind("SELECT "+mailTemplateColumns+
			" FROM mail_templates WHERE site_id=? AND notification=? AND locale=? FOR UPDATE"), s.id(site), notification, locale))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if current.Version != expected {
			return ErrConflict
		}
		if expected > 0 && current.Subject == text.Subject && current.Body == text.Body {
			saved = current
			return nil
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		saved = MailTemplate{Notification: notification, Locale: locale, Subject: text.Subject, Body: text.Body,
			Version: expected + 1, UpdatedAt: now}
		if actor != uuid.Nil {
			saved.UpdatedBy = &actor
		}
		if expected == 0 {
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO mail_templates(site_id,notification,locale,version,subject,body,updated_at,updated_by)
				VALUES (?,?,?,?,?,?,?,?)`), s.id(site), notification, locale, saved.Version, text.Subject, text.Body, now, s.nullableID(actor))
			if uniqueViolation(err) {
				return ErrConflict
			}
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE mail_templates SET version=?,subject=?,body=?,updated_at=?,updated_by=?
			WHERE site_id=? AND notification=? AND locale=? AND version=?`), saved.Version, text.Subject, text.Body, now, s.nullableID(actor),
			s.id(site), notification, locale, expected)
		return err
	})
	if err != nil {
		return MailTemplate{}, err
	}
	return saved, nil
}

// DeleteMailTemplate removes the expected version of a site's template, so
// the built-in text applies again. A missing or newer template is a conflict.
func (s *Store) DeleteMailTemplate(ctx context.Context, site uuid.UUID, notification, locale string, expected int64) error {
	if !validMailTemplateKey(site, notification, locale) || expected < 1 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM mail_templates WHERE site_id=? AND notification=? AND locale=? AND version=?`),
			s.id(site), notification, locale, expected)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil {
			return err
		} else if count != 1 {
			return ErrConflict
		}
		return nil
	})
}

// OperatorMailbox is the signed-in operator's own recovery address, the only
// recipient of desk test messages. ErrNotFound means none is enrolled.
func (s *Store) OperatorMailbox(ctx context.Context, site, user uuid.UUID) (string, error) {
	if site == uuid.Nil || user == uuid.Nil {
		return "", ErrInvalid
	}
	var email string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT r.email FROM site_user_recovery r JOIN site_users u ON u.site_id=r.site_id AND u.user_id=r.user_id
		WHERE r.site_id=? AND r.user_id=? AND u.erased_at IS NULL`), s.id(site), s.id(user)).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && email == "") {
		return "", ErrNotFound
	}
	return email, err
}

// formNotificationMail builds a form's notification from the site's template
// for the form's language, or the built-in text, inside the submission's transaction.
func (s *Store) formNotificationMail(ctx context.Context, tx *sql.Tx, site uuid.UUID, def FormDefinition, id uuid.UUID) (MailIntent, error) {
	stored, err := s.mailTemplatesFor(ctx, tx, site, templates.FormSubmission, templates.Candidates(def.Locale))
	if err != nil {
		return MailIntent{}, err
	}
	return renderFormMail(site, def, id, stored), nil
}

func renderFormMail(site uuid.UUID, def FormDefinition, id uuid.UUID, stored map[string]templates.Stored) MailIntent {
	n, _ := templates.Lookup(templates.FormSubmission)
	resolved := n.Resolve(def.Locale, stored)
	subject, body := n.Render(resolved.Text, map[string]string{"form_title": def.Title, "receipt_id": id.String()})
	return MailIntent{SiteID: site, Key: "public-form:" + def.Key + ":" + id.String(), From: def.NotifyFrom, To: def.NotifyTo,
		Subject: subject, Body: body, Locale: def.Locale, Template: resolved.TemplateVersion, Action: templates.FormSubmission}
}
