package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// PermalinkBases configures clean public URL prefixes for category archives,
// tag archives, site search, and RSS/Atom feeds, plus the site-wide trailing
// slash switch (on by default). Any empty base keeps the built-in /_pressprout/...
// address for backward compatibility.
type PermalinkBases struct {
	CategoryBase  string    `json:"category_base"`
	TagBase       string    `json:"tag_base"`
	SearchBase    string    `json:"search_base"`
	FeedBase      string    `json:"feed_base"`
	TrailingSlash *bool     `json:"trailing_slash,omitempty"`
	Version       int64     `json:"version"`
	UpdatedAt     time.Time `json:"updated_at,omitzero"`
}

// UseTrailingSlash reports whether public content, archive, and home URLs end
// with a trailing slash. Absent values default to true.
func (b PermalinkBases) UseTrailingSlash() bool {
	return b.TrailingSlash == nil || *b.TrailingSlash
}

func boolPtr(v bool) *bool { return &v }

const maxPermalinkBaseBytes = 80

func ValidatePermalinkBases(b PermalinkBases) error {
	values := []struct {
		name  string
		value string
	}{
		{"category_base", b.CategoryBase},
		{"tag_base", b.TagBase},
		{"search_base", b.SearchBase},
		{"feed_base", b.FeedBase},
	}
	seen := make(map[string]string, 4)
	for _, entry := range values {
		v := strings.TrimSpace(entry.value)
		if v == "" {
			continue
		}
		if len(v) > maxPermalinkBaseBytes || strings.HasPrefix(v, "_") || strings.HasPrefix(v, "/") || strings.HasSuffix(v, "/") {
			return fmt.Errorf("%w: %s must be a clean relative path without leading underscores or slashes", ErrInvalid, entry.name)
		}
		if err := validateArchiveSlug(v); err != nil {
			return fmt.Errorf("%w: %s is not a valid URL segment", ErrInvalid, entry.name)
		}
		prefix, _, _ := strings.Cut(v, "/")
		if IsReservedFirstSegment(prefix) && !(entry.name == "feed_base" && prefix == "feed") {
			return fmt.Errorf("%w: %s cannot use reserved prefix %q", ErrInvalid, entry.name, prefix)
		}
		switch prefix {
		case "assets", "media", "downloads":
			return fmt.Errorf("%w: %s cannot use reserved prefix %q", ErrInvalid, entry.name, prefix)
		}
		if other, dup := seen[v]; dup {
			return fmt.Errorf("%w: %s and %s cannot share the same base %q", ErrInvalid, other, entry.name, v)
		}
		seen[v] = entry.name
	}
	return nil
}

// ReadPermalinkBases returns the site's configured clean permalink bases and
// trailing-slash switch. Version 0 means no custom settings have been saved yet;
// trailing slashes default to on.
func (s *Store) ReadPermalinkBases(ctx context.Context, siteID uuid.UUID) (PermalinkBases, error) {
	if siteID == uuid.Nil {
		return PermalinkBases{}, ErrInvalid
	}
	return s.readPermalinkBases(ctx, s.db, siteID)
}

func (s *Store) readPermalinkBases(ctx context.Context, q rowQueryer, siteID uuid.UUID) (PermalinkBases, error) {
	var b PermalinkBases
	var trailing bool
	err := q.QueryRowContext(ctx, s.bind(`SELECT category_base, tag_base, search_base, feed_base, trailing_slash, version, updated_at
		FROM site_permalink_settings WHERE site_id = ?`), s.id(siteID)).Scan(
		&b.CategoryBase, &b.TagBase, &b.SearchBase, &b.FeedBase, &trailing, &b.Version, &b.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PermalinkBases{TrailingSlash: boolPtr(true)}, nil
	}
	if err != nil {
		return PermalinkBases{}, err
	}
	b.TrailingSlash = &trailing
	return b, nil
}

// SavePermalinkBases updates the site's clean permalink bases and trailing-slash
// setting with optimistic locking. Omitting TrailingSlash (nil) preserves the
// current setting (or defaults to true on first save).
func (s *Store) SavePermalinkBases(ctx context.Context, siteID uuid.UUID, expectedVersion int64, b PermalinkBases) (PermalinkBases, error) {
	if siteID == uuid.Nil || expectedVersion < 0 {
		return PermalinkBases{}, ErrInvalid
	}
	b.CategoryBase = strings.TrimSpace(b.CategoryBase)
	b.TagBase = strings.TrimSpace(b.TagBase)
	b.SearchBase = strings.TrimSpace(b.SearchBase)
	b.FeedBase = strings.TrimSpace(b.FeedBase)
	if err := ValidatePermalinkBases(b); err != nil {
		return PermalinkBases{}, err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	site := s.id(siteID)
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if expectedVersion == 0 {
			var existing int64
			err := tx.QueryRowContext(ctx, s.bind(`SELECT version FROM site_permalink_settings WHERE site_id = ? FOR UPDATE`), site).Scan(&existing)
			if err == nil {
				return ErrConflict
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			trailing := true
			if b.TrailingSlash != nil {
				trailing = *b.TrailingSlash
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_permalink_settings
				(site_id, category_base, tag_base, search_base, feed_base, trailing_slash, version, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, 1, ?)`),
				site, b.CategoryBase, b.TagBase, b.SearchBase, b.FeedBase, trailing, now); err != nil {
				if uniqueViolation(err) {
					return ErrConflict
				}
				return err
			}
			b.TrailingSlash = &trailing
			b.Version = 1
		} else {
			var curTrailing bool
			var curVersion int64
			err := tx.QueryRowContext(ctx, s.bind(`SELECT trailing_slash, version FROM site_permalink_settings WHERE site_id = ? FOR UPDATE`), site).Scan(&curTrailing, &curVersion)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && curVersion != expectedVersion) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			trailing := curTrailing
			if b.TrailingSlash != nil {
				trailing = *b.TrailingSlash
			}
			res, err := tx.ExecContext(ctx, s.bind(`UPDATE site_permalink_settings
				SET category_base = ?, tag_base = ?, search_base = ?, feed_base = ?, trailing_slash = ?, version = version + 1, updated_at = ?
				WHERE site_id = ? AND version = ?`),
				b.CategoryBase, b.TagBase, b.SearchBase, b.FeedBase, trailing, now, site, expectedVersion)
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
			b.TrailingSlash = &trailing
			b.Version = expectedVersion + 1
		}
		return s.advanceSettingsGeneration(ctx, tx, siteID)
	})
	if err != nil {
		return PermalinkBases{}, err
	}
	b.UpdatedAt = now
	return b, nil
}
