package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// MaxDownloadNotesBytes bounds the changelog notes of one bound version.
const MaxDownloadNotesBytes = 4 << 10

// ErrDownloadVersionGranted indicates a bound version that unexpired, unrevoked grants reference,
// which therefore stays bound.
var ErrDownloadVersionGranted = errors.New("download version has grants")

// ErrDownloadLastVersion indicates the only version of a package.
var ErrDownloadLastVersion = errors.New("a download keeps at least one file version")

// ErrDownloadAccountMode indicates a change between an account download limit
// and none: it would change which existing grants are eligible at all.
var ErrDownloadAccountMode = errors.New("a download's account requirement cannot change")

// DownloadLimits are a package's editable entitlement limits. Zero means
// unlimited; a nil ExpiresAt means the package does not expire.
type DownloadLimits struct {
	Quota                int64      `json:"quota"`
	DownloadLimit        int64      `json:"download_limit"`
	AccountDownloadLimit int64      `json:"account_download_limit"`
	ExpiresAt            *time.Time `json:"expires_at,omitempty"`
}

// DownloadLimitImpact counts what changing a package's limits does to the
// grants that can download now. Grants keep their tokens; a stopped grant
// stays visible but cannot transfer the file again.
type DownloadLimitImpact struct {
	// ActiveGrants counts the unexpired, unrevoked grants of the current policy.
	ActiveGrants int64 `json:"active_grants"`
	// ExhaustedGrants counts active grants that reach the new per-grant
	// download limit and so cannot download again.
	ExhaustedGrants int64 `json:"exhausted_grants"`
	// ShortenedGrants counts active grants that expire earlier, at the new expiry.
	ShortenedGrants int64 `json:"shortened_grants"`
	// AffectedGrants counts the distinct grants among both.
	AffectedGrants int64 `json:"affected_grants"`
	// ExhaustedAccounts counts accounts that reach the new account download limit.
	ExhaustedAccounts int64 `json:"exhausted_accounts"`
	// QuotaReached reports a grant quota at or below the grants already issued:
	// the package issues no more grants.
	QuotaReached bool `json:"quota_reached"`
}

// DownloadVersionNotes is the changelog of one bound version.
type DownloadVersionNotes struct {
	VersionID uuid.UUID `json:"version_id"`
	Notes     string    `json:"notes"`
	Revision  int64     `json:"notes_revision"`
}

func normalizeDownloadNotes(text string) (string, error) {
	if len(text) > MaxDownloadNotesBytes || !utf8.ValidString(text) || strings.ContainsFunc(text, func(r rune) bool {
		return unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t'
	}) {
		return "", ErrInvalid
	}
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	return text, nil
}

func (s *Store) lockDownloadRevision(ctx context.Context, tx *sql.Tx, site, packageID uuid.UUID) (downloadPolicy, int64, string, error) {
	policy, err := s.lockDownloadPolicy(ctx, tx, site, packageID)
	if err != nil {
		return downloadPolicy{}, 0, "", err
	}
	var revision int64
	var label string
	err = tx.QueryRowContext(ctx, s.bind(`SELECT revision,label FROM download_packages WHERE site_id=? AND package_id=?`),
		s.id(site), s.id(packageID)).Scan(&revision, &label)
	return policy, revision, label, err
}

// SetDownloadPackageLabel renames a package when expected is its current
// revision. Renaming keeps grants, tokens and the audit; it also works on a
// revoked or expired package. A stale edit returns ErrConflict.
func (s *Store) SetDownloadPackageLabel(ctx context.Context, site, packageID uuid.UUID, expected int64, label string) (int64, error) {
	if site == uuid.Nil || packageID == uuid.Nil || expected < 1 || !fileText(label, 255) {
		return 0, ErrInvalid
	}
	var revision int64
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		_, current, currentLabel, err := s.lockDownloadRevision(ctx, tx, site, packageID)
		if err != nil {
			return err
		}
		revision = current
		if current != expected {
			return ErrConflict
		}
		if currentLabel == label {
			return nil
		}
		if current == math.MaxInt64 {
			return ErrInvalid
		}
		revision = current + 1
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE download_packages SET label=?,revision=? WHERE site_id=? AND package_id=?`),
			label, revision, s.id(site), s.id(packageID)); err != nil {
			return err
		}
		_, err = s.insertDownloadAudit(ctx, tx, site, packageID, uuid.Nil, "package_changed", false)
		return err
	})
	if err != nil {
		return 0, err
	}
	return revision, nil
}

func (s *Store) validDownloadLimits(policy downloadPolicy, limits *DownloadLimits, now time.Time) error {
	if limits.Quota < 0 || limits.DownloadLimit < 0 || limits.AccountDownloadLimit < 0 {
		return ErrInvalid
	}
	if (policy.accountDownloadLimit > 0) != (limits.AccountDownloadLimit > 0) {
		return ErrDownloadAccountMode
	}
	if limits.ExpiresAt != nil {
		deadline := limits.ExpiresAt.UTC().Truncate(time.Microsecond)
		if !deadline.After(now) || deadline.Year() > 9999 {
			return ErrInvalid
		}
		limits.ExpiresAt = &deadline
	}
	return nil
}

// DownloadPackageLimitImpact counts, without changing anything, what setting
// limits would do to the package's active grants and accounts.
func (s *Store) DownloadPackageLimitImpact(ctx context.Context, site, packageID uuid.UUID, limits DownloadLimits) (DownloadLimitImpact, error) {
	if site == uuid.Nil || packageID == uuid.Nil {
		return DownloadLimitImpact{}, ErrInvalid
	}
	var impact DownloadLimitImpact
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		policy, err := s.lockDownloadPolicy(ctx, tx, site, packageID)
		if err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		if policy.revoked {
			return ErrDownloadPackageClosed
		}
		if err := s.validDownloadLimits(policy, &limits, now); err != nil {
			return err
		}
		impact, err = s.downloadLimitImpact(ctx, tx, site, packageID, policy, limits, now)
		return err
	})
	return impact, err
}

func (s *Store) downloadLimitImpact(ctx context.Context, tx *sql.Tx, site, packageID uuid.UUID, policy downloadPolicy,
	limits DownloadLimits, now time.Time) (DownloadLimitImpact, error) {
	impact := DownloadLimitImpact{QuotaReached: limits.Quota > 0 && policy.issued >= limits.Quota}
	if policy.revoked || (policy.expires.Valid && !policy.expires.Time.After(now)) {
		return impact, nil
	}
	// A grant without a limit counts no transfers, so a new limit starts from
	// its admitted transfers in the audit.
	used := "g.downloads_used"
	if policy.downloadLimit == 0 && limits.DownloadLimit > 0 {
		used = `(SELECT COUNT(*) FROM download_audit a WHERE a.site_id=g.site_id AND a.package_id=g.package_id AND a.grant_id=g.grant_id AND ` +
			downloadAdmissionEvent + `)`
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT g.downloads_used,`+used+`,g.expires_at FROM download_grants g
		WHERE g.site_id=? AND g.package_id=? AND g.generation=? AND NOT g.revoked AND g.expires_at>?`),
		s.id(site), s.id(packageID), policy.generation, now)
	if err != nil {
		return impact, err
	}
	defer rows.Close()
	for rows.Next() {
		var stored, next int64
		var expires time.Time
		if err := rows.Scan(&stored, &next, &expires); err != nil {
			return impact, err
		}
		impact.ActiveGrants++
		before := policy.downloadLimit == 0 || stored < policy.downloadLimit
		exhausted := before && limits.DownloadLimit > 0 && next >= limits.DownloadLimit
		shortened := limits.ExpiresAt != nil && expires.After(*limits.ExpiresAt)
		if exhausted {
			impact.ExhaustedGrants++
		}
		if shortened {
			impact.ShortenedGrants++
		}
		if exhausted || shortened {
			impact.AffectedGrants++
		}
	}
	if err := rows.Err(); err != nil {
		return impact, err
	}
	if limits.AccountDownloadLimit > 0 && limits.AccountDownloadLimit < policy.accountDownloadLimit {
		err = tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM download_account_usage
			WHERE site_id=? AND package_id=? AND downloads_used>=? AND downloads_used<?`),
			s.id(site), s.id(packageID), limits.AccountDownloadLimit, policy.accountDownloadLimit).Scan(&impact.ExhaustedAccounts)
	}
	return impact, err
}

// SetDownloadPackageLimits changes the grant quota, the per-grant and per-account
// download limits and the expiry of an unrevoked package when expected is its
// current revision. Limits may rise or fall: existing grants take the new
// per-grant limit (a grant at or over it is exhausted), an earlier expiry caps
// their expiry, and a later one reopens an expired package. The account
// requirement itself cannot change. It returns the new revision and what the
// change did, as DownloadPackageLimitImpact would have counted it.
func (s *Store) SetDownloadPackageLimits(ctx context.Context, site, packageID uuid.UUID, expected int64, limits DownloadLimits) (int64, DownloadLimitImpact, error) {
	if site == uuid.Nil || packageID == uuid.Nil || expected < 1 {
		return 0, DownloadLimitImpact{}, ErrInvalid
	}
	var revision int64
	var impact DownloadLimitImpact
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		policy, current, _, err := s.lockDownloadRevision(ctx, tx, site, packageID)
		if err != nil {
			return err
		}
		revision = current
		if current != expected {
			return ErrConflict
		}
		if policy.revoked {
			return ErrDownloadPackageClosed
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		if err := s.validDownloadLimits(policy, &limits, now); err != nil {
			return err
		}
		sameExpiry := (limits.ExpiresAt == nil) == !policy.expires.Valid &&
			(limits.ExpiresAt == nil || limits.ExpiresAt.Equal(policy.expires.Time))
		if limits.Quota == policy.quota && limits.DownloadLimit == policy.downloadLimit &&
			limits.AccountDownloadLimit == policy.accountDownloadLimit && sameExpiry {
			impact, err = s.downloadLimitImpact(ctx, tx, site, packageID, policy, limits, now)
			return err
		}
		if current == math.MaxInt64 {
			return ErrInvalid
		}
		if impact, err = s.downloadLimitImpact(ctx, tx, site, packageID, policy, limits, now); err != nil {
			return err
		}
		if err := s.applyDownloadLimits(ctx, tx, site, packageID, policy, limits); err != nil {
			return err
		}
		var expires any
		if limits.ExpiresAt != nil {
			expires = *limits.ExpiresAt
		}
		public := policy.publicVersion.UUID
		if limits.Quota > 0 || limits.DownloadLimit > 0 || limits.AccountDownloadLimit > 0 {
			public = uuid.Nil
		}
		revision = current + 1
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE download_packages SET grant_quota=?,download_limit=?,account_download_limit=?,
			expires_at=?,revision=?,public_version_id=? WHERE site_id=? AND package_id=?`), limits.Quota, limits.DownloadLimit, limits.AccountDownloadLimit,
			expires, revision, s.nullableID(public), s.id(site), s.id(packageID)); err != nil {
			return err
		}
		_, err = s.insertDownloadAudit(ctx, tx, site, packageID, uuid.Nil, "package_changed", false)
		return err
	})
	if err != nil {
		return 0, DownloadLimitImpact{}, err
	}
	return revision, impact, nil
}

// applyDownloadLimits moves the package's grants and account balances to new
// limits. Every grant carries the package's per-grant limit, and no balance
// exceeds its limit (VerifyDownloadTransferLimits and VerifyDownloadAccountQuotas).
func (s *Store) applyDownloadLimits(ctx context.Context, tx *sql.Tx, site, packageID uuid.UUID, policy downloadPolicy, limits DownloadLimits) error {
	scope := []any{s.id(site), s.id(packageID)}
	var err error
	switch next := limits.DownloadLimit; {
	case next == policy.downloadLimit:
	case next == 0:
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE download_grants SET download_limit=0,downloads_used=0 WHERE site_id=? AND package_id=?`), scope...)
	case next > policy.downloadLimit:
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE download_grants SET download_limit=?,downloads_used=LEAST(?,GREATEST(downloads_used,(SELECT COUNT(*) FROM download_audit a
			WHERE a.site_id=download_grants.site_id AND a.package_id=download_grants.package_id AND a.grant_id=download_grants.grant_id AND `+
			downloadAdmissionEvent+`))) WHERE site_id=? AND package_id=?`), append([]any{next, next}, scope...)...)
	default:
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE download_grants SET download_limit=?,downloads_used=LEAST(downloads_used,?)
			WHERE site_id=? AND package_id=?`), append([]any{next, next}, scope...)...)
	}
	if err != nil {
		return err
	}
	if next := limits.AccountDownloadLimit; next > policy.accountDownloadLimit {
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE download_account_usage SET downloads_used=LEAST(?,GREATEST(downloads_used,
			(SELECT COUNT(*) FROM download_audit a JOIN download_grants g ON g.site_id=a.site_id AND g.grant_id=a.grant_id
			WHERE a.site_id=download_account_usage.site_id AND a.package_id=download_account_usage.package_id
			AND g.account_id=download_account_usage.account_id AND `+downloadAdmissionEvent+`)))
			WHERE site_id=? AND package_id=?`), next, scope[0], scope[1]); err != nil {
			return err
		}
	} else if next > 0 && next < policy.accountDownloadLimit {
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE download_account_usage SET downloads_used=?
			WHERE site_id=? AND package_id=? AND downloads_used>?`), next, scope[0], scope[1], next); err != nil {
			return err
		}
	}
	if limits.ExpiresAt != nil && (!policy.expires.Valid || limits.ExpiresAt.Before(policy.expires.Time)) {
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE download_grants SET expires_at=? WHERE site_id=? AND package_id=? AND expires_at>?`),
			*limits.ExpiresAt, scope[0], scope[1], *limits.ExpiresAt)
	}
	return err
}

// SetDownloadVersionNotes replaces the changelog notes of a bound version when
// expected is their current revision (zero before the first edit). Notes are
// at most 4 KiB of text; blank notes clear them. A stale edit returns the
// current notes with ErrConflict.
func (s *Store) SetDownloadVersionNotes(ctx context.Context, site, packageID, versionID uuid.UUID, expected int64, notes string) (DownloadVersionNotes, error) {
	notes, err := normalizeDownloadNotes(notes)
	if err != nil || site == uuid.Nil || packageID == uuid.Nil || versionID == uuid.Nil || expected < 0 {
		return DownloadVersionNotes{}, ErrInvalid
	}
	current := DownloadVersionNotes{VersionID: versionID}
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.lockDownloadPolicy(ctx, tx, site, packageID); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, s.bind(`SELECT notes,notes_revision FROM download_package_files
			WHERE NOT archived AND site_id=? AND package_id=? AND version_id=? FOR UPDATE`), s.id(site), s.id(packageID), s.id(versionID)).
			Scan(&current.Notes, &current.Revision)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current.Revision != expected {
			return ErrConflict
		}
		if current.Notes == notes {
			return nil
		}
		if current.Revision == math.MaxInt64 {
			return ErrInvalid
		}
		current = DownloadVersionNotes{VersionID: versionID, Notes: notes, Revision: current.Revision + 1}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE download_package_files SET notes=?,notes_revision=?
			WHERE site_id=? AND package_id=? AND version_id=?`), notes, current.Revision, s.id(site), s.id(packageID), s.id(versionID))
		return err
	})
	if err != nil && !errors.Is(err, ErrConflict) {
		return DownloadVersionNotes{}, err
	}
	return current, err
}

// RemoveDownloadPackageFile archives a version with historical grants, or
// unbinds it if never granted. The package lock orders it with grant issuance, so a grant cannot
// appear for the version meanwhile. The last version stays bound.
func (s *Store) RemoveDownloadPackageFile(ctx context.Context, site, packageID, versionID uuid.UUID) error {
	if site == uuid.Nil || packageID == uuid.Nil || versionID == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		policy, err := s.lockDownloadPolicy(ctx, tx, site, packageID)
		if err != nil {
			return err
		}
		if policy.publicVersion.UUID == versionID {
			return ErrDownloadVersionPublic
		}
		var bound, files, grants, live int64
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(CASE WHEN version_id=? THEN 1 END),COUNT(*)
			FROM download_package_files WHERE NOT archived AND site_id=? AND package_id=?`), s.id(versionID), s.id(site), s.id(packageID)).Scan(&bound, &files); err != nil {
			return err
		}
		if bound == 0 {
			return ErrNotFound
		}
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*),COUNT(CASE WHEN NOT revoked AND expires_at>`+s.databaseClock()+` THEN 1 END)
			FROM download_grants WHERE site_id=? AND package_id=? AND version_id=?`),
			s.id(site), s.id(packageID), s.id(versionID)).Scan(&grants, &live); err != nil {
			return err
		}
		if live > 0 {
			return ErrDownloadVersionGranted
		}
		if files <= 1 {
			return ErrDownloadLastVersion
		}
		statement := "DELETE FROM download_package_files"
		if grants > 0 {
			statement = "UPDATE download_package_files SET archived=true"
		}
		if _, err := tx.ExecContext(ctx, s.bind(statement+` WHERE site_id=? AND package_id=? AND version_id=?`),
			s.id(site), s.id(packageID), s.id(versionID)); err != nil {
			return err
		}
		_, err = s.insertDownloadAudit(ctx, tx, site, packageID, uuid.Nil, "version_removed", false)
		return err
	})
}
