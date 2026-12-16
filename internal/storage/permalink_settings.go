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
// tag archives, site search, and RSS/Atom feeds. Any empty base keeps the
// built-in /_pressprout/... address for backward compatibility.
type PermalinkBases struct {
	CategoryBase string    `json:"category_base"`
	TagBase      string    `json:"tag_base"`
	SearchBase   string    `json:"search_base"`
	FeedBase     string    `json:"feed_base"`
	Version      int64     `json:"version"`
	UpdatedAt    time.Time `json:"updated_at,omitzero"`
}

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
		switch prefix {
		case "admin", "api", "preview", "assets", "media", "downloads", "download", "theme-assets":
			return fmt.Errorf("%w: %s cannot use reserved prefix %q", ErrInvalid, entry.name, prefix)
		}
		if other, dup := seen[v]; dup {
			return fmt.Errorf("%w: %s and %s cannot share the same base %q", ErrInvalid, other, entry.name, v)
		}
		seen[v] = entry.name
	}
	return nil
}

// ReadPermalinkBases returns the site's configured clean permalink bases.
// Version 0 means no custom bases have been saved yet.
func (s *Store) ReadPermalinkBases(ctx context.Context, siteID uuid.UUID) (PermalinkBases, error) {
	if siteID == uuid.Nil {
		return PermalinkBases{}, ErrInvalid
	}
	var b PermalinkBases
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT category_base, tag_base, search_base, feed_base, version, updated_at
		FROM site_permalink_settings WHERE site_id = ?`), s.id(siteID)).Scan(
		&b.CategoryBase, &b.TagBase, &b.SearchBase, &b.FeedBase, &b.Version, &b.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PermalinkBases{}, nil
	}
	if err != nil {
		return PermalinkBases{}, err
	}
	return b, nil
}

// SavePermalinkBases updates the site's clean permalink bases with optimistic locking.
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PermalinkBases{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if expectedVersion == 0 {
		var existing int64
		err = tx.QueryRowContext(ctx, s.bind(`SELECT version FROM site_permalink_settings WHERE site_id = ?`), site).Scan(&existing)
		if err == nil {
			return PermalinkBases{}, ErrConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return PermalinkBases{}, err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_permalink_settings
			(site_id, category_base, tag_base, search_base, feed_base, version, updated_at)
			VALUES (?, ?, ?, ?, ?, 1, ?)`),
			site, b.CategoryBase, b.TagBase, b.SearchBase, b.FeedBase, now); err != nil {
			if uniqueViolation(err) {
				return PermalinkBases{}, ErrConflict
			}
			return PermalinkBases{}, err
		}
		b.Version = 1
	} else {
		res, err := tx.ExecContext(ctx, s.bind(`UPDATE site_permalink_settings
			SET category_base = ?, tag_base = ?, search_base = ?, feed_base = ?, version = version + 1, updated_at = ?
			WHERE site_id = ? AND version = ?`),
			b.CategoryBase, b.TagBase, b.SearchBase, b.FeedBase, now, site, expectedVersion)
		if err != nil {
			return PermalinkBases{}, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return PermalinkBases{}, err
		}
		if n == 0 {
			return PermalinkBases{}, ErrConflict
		}
		b.Version = expectedVersion + 1
	}
	b.UpdatedAt = now
	if err := tx.Commit(); err != nil {
		return PermalinkBases{}, err
	}
	return b, nil
}
