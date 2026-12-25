package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// RecaptchaSettings stores the public half of a site's Google reCAPTCHA v2 checkbox key.
// The secret key never enters SQL; the server reads it from a private file
// (--recaptcha-secret-file), so a database dump or the Desk cannot reveal it.
type RecaptchaSettings struct {
	// Enabled requires a verified token on every public form submission.
	Enabled   bool      `json:"enabled"`
	SiteKey   string    `json:"site_key"`
	Version   int64     `json:"version"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
}

// MaxRecaptchaSiteKey bounds the public site key. Google issues 40-character keys.
const MaxRecaptchaSiteKey = 128

var recaptchaSiteKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{20,128}$`)

// ValidateRecaptchaSettings normalizes and validates the public reCAPTCHA settings.
func ValidateRecaptchaSettings(in RecaptchaSettings) (RecaptchaSettings, error) {
	in.SiteKey = strings.TrimSpace(in.SiteKey)
	if in.SiteKey != "" && !recaptchaSiteKeyPattern.MatchString(in.SiteKey) {
		return RecaptchaSettings{}, fmt.Errorf("%w: site_key must be a reCAPTCHA site key of 20 to %d letters, digits, hyphens or underscores", ErrInvalid, MaxRecaptchaSiteKey)
	}
	if in.Enabled && in.SiteKey == "" {
		return RecaptchaSettings{}, fmt.Errorf("%w: site_key is required when reCAPTCHA is enabled", ErrInvalid)
	}
	return in, nil
}

// ReadRecaptchaSettings returns the site's reCAPTCHA settings, or disabled defaults (version 0).
func (s *Store) ReadRecaptchaSettings(ctx context.Context, siteID uuid.UUID) (RecaptchaSettings, error) {
	if siteID == uuid.Nil {
		return RecaptchaSettings{}, ErrInvalid
	}
	var out RecaptchaSettings
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT enabled, site_key, version, updated_at
		FROM site_recaptcha_settings WHERE site_id = ?`), s.id(siteID)).Scan(&out.Enabled, &out.SiteKey, &out.Version, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return RecaptchaSettings{}, nil
	}
	if err != nil {
		return RecaptchaSettings{}, err
	}
	return out, nil
}

// SaveRecaptchaSettings updates the site's reCAPTCHA settings with optimistic locking.
// An expected version of zero creates the first row.
func (s *Store) SaveRecaptchaSettings(ctx context.Context, siteID uuid.UUID, expectedVersion int64, in RecaptchaSettings) (RecaptchaSettings, error) {
	if siteID == uuid.Nil || expectedVersion < 0 {
		return RecaptchaSettings{}, ErrInvalid
	}
	clean, err := ValidateRecaptchaSettings(in)
	if err != nil {
		return RecaptchaSettings{}, err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	site := s.id(siteID)
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if expectedVersion == 0 {
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_recaptcha_settings
				(site_id, enabled, site_key, version, updated_at) VALUES (?, ?, ?, 1, ?)`),
				site, clean.Enabled, clean.SiteKey, now); err != nil {
				if uniqueViolation(err) {
					return ErrConflict
				}
				return err
			}
			clean.Version = 1
		} else {
			res, err := tx.ExecContext(ctx, s.bind(`UPDATE site_recaptcha_settings
				SET enabled = ?, site_key = ?, version = version + 1, updated_at = ?
				WHERE site_id = ? AND version = ?`),
				clean.Enabled, clean.SiteKey, now, site, expectedVersion)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrConflict
			}
			clean.Version = expectedVersion + 1
		}
		return nil
	})
	if err != nil {
		return RecaptchaSettings{}, err
	}
	clean.UpdatedAt = now
	return clean, nil
}
