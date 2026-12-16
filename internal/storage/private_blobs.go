package storage

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// MaxPrivateBlobBatch bounds one reference lookup for the media prune.
const MaxPrivateBlobBatch = 100

// privateBlobReferenced is true while any record names the checksum: a file
// version of any site (an original, a generated image or a download bundle)
// or a prepared public rendition. Backup bundles keep their own copies.
const privateBlobReferenced = `(EXISTS (SELECT 1 FROM private_file_versions v WHERE v.checksum=%[1]s)
	OR EXISTS (SELECT 1 FROM public_featured_media f WHERE f.checksum=%[1]s)
	OR EXISTS (SELECT 1 FROM public_inline_media i WHERE i.checksum=%[1]s))`

// PrivateBlobState is what the database says about one content-addressed blob.
type PrivateBlobState struct {
	Checksum   string
	Referenced bool
	// ReleasedAt is when the last record naming it went away, or when a prune
	// first found it unreferenced; nil when neither has happened yet.
	ReleasedAt *time.Time
}

// releaseBlobs starts the prune grace period for checksums whose records the
// transaction removes. Other records may still name a checksum; the prune
// checks references again before deleting anything.
func (s *Store) releaseBlobs(ctx context.Context, tx *sql.Tx, checksums []string) error {
	checksums = slices.Compact(slices.Sorted(slices.Values(checksums)))
	if len(checksums) == 0 {
		return nil
	}
	when := s.now().UTC().Truncate(time.Microsecond)
	query := "INSERT INTO private_blob_releases(checksum,released_at) VALUES " + strings.TrimSuffix(strings.Repeat("(?,?),", len(checksums)), ",")
	if s.engine == PostgreSQL {
		query += " ON CONFLICT (checksum) DO UPDATE SET released_at=EXCLUDED.released_at"
	} else {
		query += " ON DUPLICATE KEY UPDATE released_at=VALUES(released_at)"
	}
	args := make([]any, 0, 2*len(checksums))
	for _, checksum := range checksums {
		if !downloadDigest(checksum) {
			return ErrInvalid
		}
		args = append(args, checksum, when)
	}
	_, err := tx.ExecContext(ctx, s.bind(query), args...)
	return err
}

// mediaFileBlobs lists the checksums a logical file's versions and their
// prepared renditions name.
func (s *Store) mediaFileBlobs(ctx context.Context, tx *sql.Tx, filter string, args []any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT v.checksum FROM private_file_versions v WHERE `+filter+`
		UNION SELECT f.checksum FROM public_featured_media f JOIN private_file_versions v ON v.site_id=f.site_id AND v.version_id=f.version_id
			WHERE `+filter+`
		UNION SELECT i.checksum FROM public_inline_media i JOIN private_file_versions v ON v.site_id=i.site_id AND v.version_id=i.version_id
			WHERE `+filter), slices.Concat(args, args, args)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var checksums []string
	for rows.Next() {
		var checksum string
		if err := rows.Scan(&checksum); err != nil {
			return nil, err
		}
		checksums = append(checksums, strings.TrimSpace(checksum))
	}
	return checksums, rows.Err()
}

// PrivateBlobStates reports references and release times for up to
// MaxPrivateBlobBatch checksums. Unknown checksums come back unreferenced
// with no release time.
func (s *Store) PrivateBlobStates(ctx context.Context, checksums []string) (map[string]PrivateBlobState, error) {
	if len(checksums) == 0 || len(checksums) > MaxPrivateBlobBatch {
		return nil, ErrInvalid
	}
	states := make(map[string]PrivateBlobState, len(checksums))
	args := make([]any, 0, len(checksums))
	for _, checksum := range checksums {
		if !downloadDigest(checksum) {
			return nil, ErrInvalid
		}
		states[checksum] = PrivateBlobState{Checksum: checksum}
		args = append(args, checksum)
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(checksums)), ",")
	for _, table := range []string{"private_file_versions", "public_featured_media", "public_inline_media"} {
		rows, err := s.db.QueryContext(ctx, s.bind(`SELECT DISTINCT checksum FROM `+table+` WHERE checksum IN (`+in+`)`), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var checksum string
			if err := rows.Scan(&checksum); err != nil {
				rows.Close()
				return nil, err
			}
			checksum = strings.TrimSpace(checksum)
			state := states[checksum]
			state.Referenced = true
			states[checksum] = state
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT checksum,released_at FROM private_blob_releases WHERE checksum IN (`+in+`)`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var checksum string
		var released time.Time
		if err := rows.Scan(&checksum, &released); err != nil {
			return nil, err
		}
		checksum = strings.TrimSpace(checksum)
		state := states[checksum]
		released = released.UTC()
		state.ReleasedAt = &released
		states[checksum] = state
	}
	return states, rows.Err()
}

// PrivateBlobReferenced reports whether any record names the checksum now.
func (s *Store) PrivateBlobReferenced(ctx context.Context, checksum string) (bool, error) {
	if !downloadDigest(checksum) {
		return false, ErrInvalid
	}
	var used bool
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT `+strings.ReplaceAll(privateBlobReferenced, "%[1]s", "?")),
		checksum, checksum, checksum).Scan(&used)
	return used, err
}

// SiteBlobReferenced reports whether a site's file versions name the
// checksum: the private mirror keeps one copy per site and checksum.
func (s *Store) SiteBlobReferenced(ctx context.Context, site uuid.UUID, checksum string) (bool, error) {
	if site == uuid.Nil || !downloadDigest(checksum) {
		return false, ErrInvalid
	}
	var used bool
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM private_file_versions WHERE site_id=? AND checksum=?)`),
		s.id(site), checksum).Scan(&used)
	return used, err
}

// PruneMirrorCopy serializes the last eligibility check and object deletion
// against mirrored imports. A changed or missing release clock cancels deletion.
func (s *Store) PruneMirrorCopy(ctx context.Context, site uuid.UUID, checksum string, releasedAt time.Time, remove func() error) (bool, error) {
	var deleted bool
	err := s.writeOnce(ctx, func(tx *sql.Tx) error {
		var observed time.Time
		err := tx.QueryRowContext(ctx, s.bind("SELECT released_at FROM private_blob_releases WHERE checksum=? FOR UPDATE"), checksum).Scan(&observed)
		if err == sql.ErrNoRows || err == nil && !observed.Equal(releasedAt) {
			return nil
		}
		if err != nil {
			return err
		}
		var used bool
		if err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS (SELECT 1 FROM private_file_versions WHERE site_id=? AND checksum=?)"), s.id(site), checksum).Scan(&used); err != nil || used {
			return err
		}
		if err := remove(); err != nil {
			return err
		}
		deleted = true
		return nil
	})
	return deleted, err
}

// ObservePrivateBlobs starts the grace period of unreferenced checksums that
// have no release time yet (left by an interrupted import, or released before
// release times were kept). A checksum with a release time keeps it.
func (s *Store) ObservePrivateBlobs(ctx context.Context, checksums []string, at time.Time) error {
	if len(checksums) == 0 {
		return nil
	}
	if len(checksums) > MaxPrivateBlobBatch {
		return ErrInvalid
	}
	query := "INSERT INTO private_blob_releases(checksum,released_at) VALUES " + strings.TrimSuffix(strings.Repeat("(?,?),", len(checksums)), ",")
	if s.engine == PostgreSQL {
		query += " ON CONFLICT (checksum) DO NOTHING"
	} else {
		query += " ON DUPLICATE KEY UPDATE released_at=released_at"
	}
	args := make([]any, 0, 2*len(checksums))
	for _, checksum := range checksums {
		if !downloadDigest(checksum) {
			return ErrInvalid
		}
		args = append(args, checksum, at.UTC().Truncate(time.Microsecond))
	}
	_, err := s.db.ExecContext(ctx, s.bind(query), args...)
	return err
}

// ForgetPrivateBlobReleases drops only the observed release times of
// unreferenced checksums, preserving any newer releases.
func (s *Store) ForgetPrivateBlobReleases(ctx context.Context, releases map[string]time.Time) error {
	if len(releases) == 0 {
		return nil
	}
	if len(releases) > MaxPrivateBlobBatch {
		return ErrInvalid
	}
	args := make([]any, 0, 2*len(releases))
	for checksum, at := range releases {
		if !downloadDigest(checksum) || at.IsZero() {
			return ErrInvalid
		}
		args = append(args, checksum, at.UTC())
	}
	in := strings.TrimSuffix(strings.Repeat("(?,?),", len(releases)), ",")
	used := strings.ReplaceAll(privateBlobReferenced, "%[1]s", "private_blob_releases.checksum")
	_, err := s.db.ExecContext(ctx, s.bind(`DELETE FROM private_blob_releases WHERE (checksum,released_at) IN (`+in+`) AND NOT `+used), args...)
	return err
}
