package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// OperationalSettings stores non-secret runtime settings that operators can manage
// from Settings › Operations instead of repeating non-secret flags in container env.
type OperationalSettings struct {
	TrustedProxies        string    `json:"trusted_proxies"`
	ClientIPHeader        string    `json:"client_ip_header"`
	NewsPublicationName   string    `json:"news_publication_name"`
	SearchFallbackLocale  string    `json:"search_fallback_locale"`
	ContentFallbackLocale string    `json:"content_fallback_locale"`
	TraceEvery            int       `json:"trace_every"`
	TraceRetentionMinutes int       `json:"trace_retention_minutes"`
	BackupAllowDownload   bool      `json:"backup_allow_download"`
	MaintenanceMode             bool      `json:"maintenance_mode"`
	MaintenanceMessage          string    `json:"maintenance_message"`
	PublicContentSecurityPolicy string    `json:"public_content_security_policy"`
	Version                     int64     `json:"version"`
	UpdatedAt                   time.Time `json:"updated_at,omitzero"`
}

const (
	DefaultTraceEvery            = 16
	MaxTraceEvery                = 10000
	DefaultTraceRetentionMinutes = 15
	MinTraceRetentionMinutes     = 1
	MaxTraceRetentionMinutes     = 1440
	MaxPublicCSPBytes            = 4096
)

// DefaultOperationalSettings returns the unsaved defaults (version 0).
func DefaultOperationalSettings() OperationalSettings {
	return OperationalSettings{
		TraceEvery:            DefaultTraceEvery,
		TraceRetentionMinutes: DefaultTraceRetentionMinutes,
	}
}

// ValidateOperationalSettings normalizes and checks bounds on operational settings.
func ValidateOperationalSettings(in OperationalSettings) (OperationalSettings, error) {
	in.TrustedProxies = strings.TrimSpace(in.TrustedProxies)
	if len(in.TrustedProxies) > 1024 {
		return OperationalSettings{}, fmt.Errorf("%w: trusted_proxies exceeds 1024 characters", ErrInvalid)
	}
	in.ClientIPHeader = strings.ToLower(strings.TrimSpace(in.ClientIPHeader))
	switch in.ClientIPHeader {
	case "", "x-forwarded-for", "x-real-ip", "cf-connecting-ip":
	default:
		return OperationalSettings{}, fmt.Errorf("%w: client_ip_header must be x-forwarded-for, x-real-ip, or cf-connecting-ip", ErrInvalid)
	}
	in.NewsPublicationName = strings.TrimSpace(in.NewsPublicationName)
	if len(in.NewsPublicationName) > 120 || strings.ContainsAny(in.NewsPublicationName, "\r\n\t") {
		return OperationalSettings{}, fmt.Errorf("%w: news_publication_name must be a single line up to 120 characters", ErrInvalid)
	}
	if locale := strings.TrimSpace(in.SearchFallbackLocale); locale != "" {
		canonical, err := CanonicalLocale(locale)
		if err != nil {
			return OperationalSettings{}, fmt.Errorf("%w: search_fallback_locale is not a valid BCP 47 language tag", ErrInvalid)
		}
		in.SearchFallbackLocale = canonical
	} else {
		in.SearchFallbackLocale = ""
	}
	if locale := strings.TrimSpace(in.ContentFallbackLocale); locale != "" {
		canonical, err := CanonicalLocale(locale)
		if err != nil {
			return OperationalSettings{}, fmt.Errorf("%w: content_fallback_locale is not a valid BCP 47 language tag", ErrInvalid)
		}
		in.ContentFallbackLocale = canonical
	} else {
		in.ContentFallbackLocale = ""
	}
	if in.TraceEvery < 0 || in.TraceEvery > MaxTraceEvery {
		return OperationalSettings{}, fmt.Errorf("%w: trace_every must be between 0 and %d", ErrInvalid, MaxTraceEvery)
	}
	if in.TraceRetentionMinutes < MinTraceRetentionMinutes || in.TraceRetentionMinutes > MaxTraceRetentionMinutes {
		return OperationalSettings{}, fmt.Errorf("%w: trace_retention_minutes must be between %d and %d", ErrInvalid, MinTraceRetentionMinutes, MaxTraceRetentionMinutes)
	}
	in.MaintenanceMessage = strings.TrimSpace(in.MaintenanceMessage)
	if utf8.RuneCountInString(in.MaintenanceMessage) > 500 {
		return OperationalSettings{}, fmt.Errorf("%w: maintenance_message exceeds 500 characters", ErrInvalid)
	}
	in.PublicContentSecurityPolicy = strings.TrimSpace(in.PublicContentSecurityPolicy)
	if len(in.PublicContentSecurityPolicy) > MaxPublicCSPBytes || !utf8.ValidString(in.PublicContentSecurityPolicy) ||
		strings.IndexFunc(in.PublicContentSecurityPolicy, unicode.IsControl) >= 0 {
		return OperationalSettings{}, fmt.Errorf("%w: public_content_security_policy must be a single line up to %d bytes without control characters", ErrInvalid, MaxPublicCSPBytes)
	}
	return in, nil
}

// ReadOperationalSettings returns the site's saved operational settings, or defaults (version 0).
func (s *Store) ReadOperationalSettings(ctx context.Context, siteID uuid.UUID) (OperationalSettings, error) {
	if siteID == uuid.Nil {
		return OperationalSettings{}, ErrInvalid
	}
	var out OperationalSettings
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT trusted_proxies, client_ip_header, news_publication_name,
		search_fallback_locale, content_fallback_locale, trace_every, trace_retention_minutes,
		backup_allow_download, maintenance_mode, maintenance_message, public_content_security_policy, version, updated_at
		FROM site_operational_settings WHERE site_id = ?`), s.id(siteID)).Scan(
		&out.TrustedProxies, &out.ClientIPHeader, &out.NewsPublicationName,
		&out.SearchFallbackLocale, &out.ContentFallbackLocale, &out.TraceEvery,
		&out.TraceRetentionMinutes, &out.BackupAllowDownload, &out.MaintenanceMode, &out.MaintenanceMessage,
		&out.PublicContentSecurityPolicy, &out.Version, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultOperationalSettings(), nil
	}
	if err != nil {
		return OperationalSettings{}, err
	}
	return out, nil
}

// SaveOperationalSettings holds the site's current settings grant and session through commit.
func (s *Store) SaveOperationalSettings(ctx context.Context, a EditorialAuthority, expectedVersion int64, in OperationalSettings) (OperationalSettings, error) {
	if expectedVersion < 0 {
		return OperationalSettings{}, ErrInvalid
	}
	clean, err := ValidateOperationalSettings(in)
	if err != nil {
		return OperationalSettings{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return OperationalSettings{}, err
	}
	defer func() { _ = tx.Rollback() }()

	grant, expiry, err := s.lockDeskSession(ctx, tx, a)
	if err != nil {
		return OperationalSettings{}, err
	}
	if !grant.Access().Site(CapSettings) {
		return OperationalSettings{}, ErrForbidden
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	site := s.id(a.SiteID)
	if expectedVersion == 0 {
		var existing int64
		err = tx.QueryRowContext(ctx, s.bind(`SELECT version FROM site_operational_settings WHERE site_id = ?`), site).Scan(&existing)
		if err == nil {
			return OperationalSettings{}, ErrConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return OperationalSettings{}, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_operational_settings
			(site_id, trusted_proxies, client_ip_header, news_publication_name,
			 search_fallback_locale, content_fallback_locale, trace_every, trace_retention_minutes,
			 backup_allow_download, maintenance_mode, maintenance_message, public_content_security_policy, version, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?)`),
			site, clean.TrustedProxies, clean.ClientIPHeader, clean.NewsPublicationName,
			clean.SearchFallbackLocale, clean.ContentFallbackLocale, clean.TraceEvery,
			clean.TraceRetentionMinutes, clean.BackupAllowDownload, clean.MaintenanceMode, clean.MaintenanceMessage,
			clean.PublicContentSecurityPolicy, now); err != nil {
			if uniqueViolation(err) {
				return OperationalSettings{}, ErrConflict
			}
			return OperationalSettings{}, err
		}
		clean.Version = 1
	} else {
		res, err := tx.ExecContext(ctx, s.bind(`UPDATE site_operational_settings
			SET trusted_proxies = ?, client_ip_header = ?, news_publication_name = ?,
			    search_fallback_locale = ?, content_fallback_locale = ?, trace_every = ?,
			    trace_retention_minutes = ?, backup_allow_download = ?, maintenance_mode = ?,
			    maintenance_message = ?, public_content_security_policy = ?, version = version + 1, updated_at = ?
			WHERE site_id = ? AND version = ?`),
			clean.TrustedProxies, clean.ClientIPHeader, clean.NewsPublicationName,
			clean.SearchFallbackLocale, clean.ContentFallbackLocale, clean.TraceEvery,
			clean.TraceRetentionMinutes, clean.BackupAllowDownload, clean.MaintenanceMode,
			clean.MaintenanceMessage, clean.PublicContentSecurityPolicy, now, site, expectedVersion)
		if err != nil {
			return OperationalSettings{}, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return OperationalSettings{}, err
		}
		if n == 0 {
			return OperationalSettings{}, ErrConflict
		}
		clean.Version = expectedVersion + 1
	}
	clean.UpdatedAt = now
	if !s.now().Before(expiry) {
		return OperationalSettings{}, ErrEditorialCredentials
	}
	if err := tx.Commit(); err != nil {
		return OperationalSettings{}, err
	}
	return clean, nil
}
