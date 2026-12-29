package storage

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// ErrDownloadPackageClosed indicates a revoked or expired package, which takes no new file versions.
var ErrDownloadPackageClosed = errors.New("download package is revoked or expired")

// ErrDownloadPackageFull indicates a package that already binds MaxDownloadPackageFiles versions.
var ErrDownloadPackageFull = errors.New("download package file limit reached")

// Download package states for the operator list. A revoked package stays revoked
// after its expiry; expired and active depend on the database clock.
const (
	DownloadStatusActive  = "active"
	DownloadStatusExpired = "expired"
	DownloadStatusRevoked = "revoked"
)

// DownloadLogEvents are the audit events the operator log can filter by.
// package_changed covers label, limits, expiry or public selection changes.
var DownloadLogEvents = []string{"grant_issued", "get", "head", "grant_revoked", "package_revoked", "package_changed", "version_removed"}

// MaxDownloadLogPage bounds one page of the operator log.
const MaxDownloadLogPage = 100

// DownloadPackageQuery filters and orders the operator's package list.
type DownloadPackageQuery struct {
	Status  string    // "", active, expired or revoked
	Search  string    // literal, case-insensitive substring of the label
	After   uuid.UUID // the last package of the previous page, in the chosen order
	Limit   int
	Newest  bool        // descending package IDs; packages created by the store have time-ordered IDs
	Gardens []uuid.UUID // see Store.DownloadGardens
}

// DownloadPackageCounts holds the totals behind the list's status views.
type DownloadPackageCounts struct {
	All     int64 `json:"all"`
	Active  int64 `json:"active"`
	Expired int64 `json:"expired"`
	Revoked int64 `json:"revoked"`
}

// DownloadPackageVersion is one file version bound to a package, with its lifetime use.
type DownloadPackageVersion struct {
	VersionID   uuid.UUID `json:"version_id"`
	FileID      uuid.UUID `json:"file_id"`
	Name        string    `json:"name"`
	Size        int64     `json:"bytes"`
	ContentType string    `json:"detected_type"`
	Checksum    string    `json:"sha256"`
	UploadedAt  time.Time `json:"uploaded_at"`
	Archivable  bool      `json:"archivable,omitempty"`
	Grants      int64     `json:"grants_issued"`
	Transfers   int64     `json:"transfers"`
	// Notes is the version's changelog, shown to recipients on the terms page;
	// NotesRevision orders edits of it (zero before the first edit).
	Notes         string `json:"notes"`
	NotesRevision int64  `json:"notes_revision"`
}

// DownloadPackageDetail is a package with its terms and password versions and its bound file versions, newest upload first.
// Revision orders edits of the label, limits, expiry and public link.
type DownloadPackageDetail struct {
	DownloadPackageSummary
	Revision        int64                    `json:"revision"`
	TermsVersion    int64                    `json:"terms_version"`
	PasswordVersion int64                    `json:"password_version"`
	Versions        []DownloadPackageVersion `json:"versions"`
}

// DownloadGrantSummary describes an issued grant without its digests or its account.
type DownloadGrantSummary struct {
	GrantID       uuid.UUID  `json:"grant_id"`
	VersionID     uuid.UUID  `json:"version_id"`
	FileName      string     `json:"file_name"`
	IssuedAt      *time.Time `json:"issued_at,omitempty"`
	ExpiresAt     time.Time  `json:"expires_at"`
	Revoked       bool       `json:"revoked"`
	Current       bool       `json:"current"`
	DownloadLimit int64      `json:"download_limit"`
	DownloadsUsed int64      `json:"downloads_used"`
	AccountBound  bool       `json:"account_bound"`
	TermsAccepted int64      `json:"terms_accepted"`
}

type DownloadGrantPage struct {
	Items []DownloadGrantSummary `json:"items"`
	Next  string                 `json:"next,omitempty"`
}

// DownloadLogQuery selects audit entries in [From, Until), newest first.
type DownloadLogQuery struct {
	PackageID   uuid.UUID
	Event       string
	From, Until time.Time
	Before      DownloadLogCursor
	Limit       int
	Gardens     []uuid.UUID // see Store.DownloadGardens
}

// DownloadLogCursor continues the log after the last entry of a page.
type DownloadLogCursor struct {
	OccurredAt time.Time
	AuditID    uuid.UUID
}

// DownloadLogEntry is one audit row. The audit stores no address, browser or
// account, so neither does the entry.
type DownloadLogEntry struct {
	OccurredAt     time.Time  `json:"occurred_at"`
	PackageID      uuid.UUID  `json:"package_id"`
	Label          string     `json:"label"`
	GrantID        *uuid.UUID `json:"grant_id,omitempty"`
	VersionID      *uuid.UUID `json:"version_id,omitempty"`
	FileName       string     `json:"file_name,omitempty"`
	Event          string     `json:"event"`
	RangeRequested bool       `json:"range_requested"`
	StatusCode     *int64     `json:"status_code,omitempty"`
	BytesWritten   *int64     `json:"bytes_written,omitempty"`
	auditID        uuid.UUID
}

type DownloadLogPage struct {
	From  time.Time          `json:"from"`
	Until time.Time          `json:"until"`
	Items []DownloadLogEntry `json:"items"`
	Next  string             `json:"next,omitempty"`
}

// DownloadDay counts completed transfers (200 or 206 with recorded bytes) in one UTC day of a window.
type DownloadDay struct {
	Day       string `json:"day"`
	Transfers int64  `json:"transfers"`
	Bytes     int64  `json:"bytes"`
}

type DownloadDailyStatistics struct {
	PackageID uuid.UUID     `json:"package_id"`
	From      time.Time     `json:"from"`
	Until     time.Time     `json:"until"`
	Days      []DownloadDay `json:"days"`
}

// Admission spends a limited grant before bytes are written, even if the result is never recorded.
const downloadAdmissionEvent = `a.event_name='get' AND a.status_code IN (200,206)`

// A completed transfer is a GET answered with the file or a part of it whose
// response writer recorded its bytes, the full and partial responses of the report.
const downloadTransferEvent = downloadAdmissionEvent + ` AND a.bytes_written IS NOT NULL`

const downloadPackageColumns = `p.package_id,p.garden_id,p.label,p.grant_quota,p.download_limit,p.account_download_limit,p.grants_issued,p.revoked,p.expires_at,
	p.content_id,p.terms_required,pw.verifier IS NOT NULL,p.public_version_id,NOT ` + downloadPublicationCurrent + `,
	(SELECT COUNT(*) FROM download_package_files f WHERE NOT f.archived AND f.site_id=p.site_id AND f.package_id=p.package_id),
	(SELECT COUNT(*) FROM download_audit a WHERE a.site_id=p.site_id AND a.package_id=p.package_id AND ` + downloadTransferEvent + `)`

// uuidV7Time returns the creation instant a time-ordered (version 7) ID carries.
// Store IDs are version 7; other IDs, such as fixtures, carry no time.
func uuidV7Time(id uuid.UUID) *time.Time {
	if id.Version() != 7 || id.Variant() != uuid.RFC4122 {
		return nil
	}
	created := time.UnixMilli(int64(binary.BigEndian.Uint64(id[:8]) >> 16)).UTC()
	return &created
}

func validDownloadSearch(text string) bool {
	return len(text) <= 255 && utf8.ValidString(text) && strings.IndexFunc(text, unicode.IsControl) < 0
}

func (s *Store) scanDownloadPackage(row interface{ Scan(...any) error }, extra ...any) (DownloadPackageSummary, error) {
	var item DownloadPackageSummary
	var content uuid.NullUUID
	err := row.Scan(append([]any{&item.PackageID, &item.GardenID, &item.Label, &item.GrantQuota, &item.DownloadLimit, &item.AccountDownloadLimit,
		&item.GrantsIssued, &item.Revoked, &item.ExpiresAt, &content, &item.TermsRequired, &item.PasswordProtected, &item.PublicVersionID, &item.PublicationUnavailable,
		&item.VersionCount, &item.Transfers}, extra...)...)
	if err != nil {
		return DownloadPackageSummary{}, err
	}
	if item.ExpiresAt != nil {
		expires := item.ExpiresAt.UTC()
		item.ExpiresAt = &expires
	}
	if content.Valid {
		item.ContentID = &content.UUID
	}
	item.CreatedAt = uuidV7Time(item.PackageID)
	return item, nil
}

// QueryDownloadPackages pages over the site's packages, including expired and
// revoked ones whose audit is retained, with their files and completed transfers.
func (s *Store) QueryDownloadPackages(ctx context.Context, site uuid.UUID, q DownloadPackageQuery) (DownloadPackagePage, error) {
	if site == uuid.Nil || q.Limit < 1 || q.Limit > 100 || !validDownloadSearch(q.Search) ||
		!slices.Contains([]string{"", DownloadStatusActive, DownloadStatusExpired, DownloadStatusRevoked}, q.Status) {
		return DownloadPackagePage{}, ErrInvalid
	}
	query := `SELECT ` + downloadPackageColumns + ` FROM download_packages p` + downloadPasswordJoin + ` WHERE p.site_id=?`
	args := []any{s.id(site)}
	where, gardens := s.downloadGardens(q.Gardens)
	query += where
	args = append(args, gardens...)
	now := s.now().UTC()
	switch q.Status {
	case DownloadStatusActive:
		query += " AND NOT p.revoked AND (p.expires_at IS NULL OR p.expires_at>?)"
		args = append(args, now)
	case DownloadStatusExpired:
		query += " AND NOT p.revoked AND p.expires_at<=?"
		args = append(args, now)
	case DownloadStatusRevoked:
		query += " AND p.revoked"
	}
	if q.Search != "" {
		// Both engines compare labels by code point (PostgreSQL text, MySQL
		// utf8mb4_bin), so folding both sides keeps the match portable.
		query += " AND LOWER(p.label) LIKE ? ESCAPE '!'"
		args = append(args, "%"+strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(q.Search))+"%")
	}
	order := " ORDER BY p.package_id"
	if q.After != uuid.Nil {
		if q.Newest {
			query += " AND p.package_id<?"
		} else {
			query += " AND p.package_id>?"
		}
		args = append(args, s.id(q.After))
	}
	if q.Newest {
		order += " DESC"
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+order+" LIMIT ?"), append(args, q.Limit+1)...)
	if err != nil {
		return DownloadPackagePage{}, err
	}
	defer rows.Close()
	page := DownloadPackagePage{Items: make([]DownloadPackageSummary, 0, q.Limit+1)}
	for rows.Next() {
		item, err := s.scanDownloadPackage(rows)
		if err != nil {
			return DownloadPackagePage{}, err
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return DownloadPackagePage{}, err
	}
	if len(page.Items) > q.Limit {
		page.Items = page.Items[:q.Limit]
		page.Next = page.Items[q.Limit-1].PackageID.String()
	}
	return page, nil
}

// CountDownloadPackages returns the totals for the list's status views in the
// given gardens; see DownloadGardens.
func (s *Store) CountDownloadPackages(ctx context.Context, site uuid.UUID, gardens []uuid.UUID) (DownloadPackageCounts, error) {
	if site == uuid.Nil {
		return DownloadPackageCounts{}, ErrInvalid
	}
	var counts DownloadPackageCounts
	now := s.now().UTC()
	where, args := s.downloadGardens(gardens)
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*),
		COUNT(CASE WHEN NOT revoked AND (expires_at IS NULL OR expires_at>?) THEN 1 END),
		COUNT(CASE WHEN NOT revoked AND expires_at<=? THEN 1 END),
		COUNT(CASE WHEN revoked THEN 1 END)
		FROM download_packages p WHERE p.site_id=?`+where), append([]any{now, now, s.id(site)}, args...)...).Scan(&counts.All, &counts.Active, &counts.Expired, &counts.Revoked)
	return counts, err
}

// DownloadPackage reads one package with its bound files and their lifetime
// grants and completed transfers.
func (s *Store) DownloadPackage(ctx context.Context, site, packageID uuid.UUID) (DownloadPackageDetail, error) {
	if site == uuid.Nil || packageID == uuid.Nil {
		return DownloadPackageDetail{}, ErrInvalid
	}
	var detail DownloadPackageDetail
	summary, err := s.scanDownloadPackage(s.db.QueryRowContext(ctx, s.bind(`SELECT `+downloadPackageColumns+`,p.revision,p.terms_version,COALESCE(pw.version,0)
		FROM download_packages p`+downloadPasswordJoin+` WHERE p.site_id=? AND p.package_id=?`), s.id(site), s.id(packageID)),
		&detail.Revision, &detail.TermsVersion, &detail.PasswordVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return DownloadPackageDetail{}, ErrNotFound
	}
	if err != nil {
		return DownloadPackageDetail{}, err
	}
	detail.DownloadPackageSummary = summary
	grants, err := s.downloadCountsByVersion(ctx, `SELECT version_id,COUNT(*) FROM download_grants
		WHERE site_id=? AND package_id=? GROUP BY version_id`, site, packageID)
	if err != nil {
		return DownloadPackageDetail{}, err
	}
	transfers, err := s.downloadCountsByVersion(ctx, `SELECT COALESCE(a.public_version_id,g.version_id),COUNT(*) FROM download_audit a
		LEFT JOIN download_grants g ON g.site_id=a.site_id AND g.grant_id=a.grant_id
		WHERE a.site_id=? AND a.package_id=? AND `+downloadTransferEvent+` GROUP BY COALESCE(a.public_version_id,g.version_id)`, site, packageID)
	if err != nil {
		return DownloadPackageDetail{}, err
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT f.version_id,v.file_id,v.display_name,v.byte_length,v.detected_type,v.checksum,v.created_at,
		f.notes,f.notes_revision,NOT EXISTS (SELECT 1 FROM download_grants g WHERE g.site_id=f.site_id AND g.package_id=f.package_id
			AND g.version_id=f.version_id AND NOT g.revoked AND g.expires_at>`+s.databaseClock()+`)
		FROM download_package_files f JOIN private_file_versions v ON v.site_id=f.site_id AND v.version_id=f.version_id
		WHERE NOT f.archived AND f.site_id=? AND f.package_id=? ORDER BY v.created_at DESC,f.version_id DESC`), s.id(site), s.id(packageID))
	if err != nil {
		return DownloadPackageDetail{}, err
	}
	defer rows.Close()
	detail.Versions = make([]DownloadPackageVersion, 0, min(max(int(detail.VersionCount), 0), max(MaxDownloadPackageFiles, s.Limits().MaxDownloadPackageFiles)))
	for rows.Next() {
		var file DownloadPackageVersion
		if err := rows.Scan(&file.VersionID, &file.FileID, &file.Name, &file.Size, &file.ContentType, &file.Checksum, &file.UploadedAt,
			&file.Notes, &file.NotesRevision, &file.Archivable); err != nil {
			return DownloadPackageDetail{}, err
		}
		file.UploadedAt = file.UploadedAt.UTC()
		file.Grants, file.Transfers = grants[file.VersionID], transfers[file.VersionID]
		file.Archivable = file.Archivable && file.Grants > 0
		detail.Versions = append(detail.Versions, file)
	}
	return detail, rows.Err()
}

func (s *Store) downloadCountsByVersion(ctx context.Context, query string, site, packageID uuid.UUID) (map[uuid.UUID]int64, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(query), s.id(site), s.id(packageID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[uuid.UUID]int64{}
	for rows.Next() {
		var version uuid.UUID
		var count int64
		if err := rows.Scan(&version, &count); err != nil {
			return nil, err
		}
		counts[version] = count
	}
	return counts, rows.Err()
}

// AddDownloadPackageFile binds one more immutable version to an open package.
// Existing bindings and grants stay as they are; binding a bound version again
// changes nothing. The version's shared lock orders this write before a media
// delete, which locks the file's versions for update and then sees the binding.
func (s *Store) AddDownloadPackageFile(ctx context.Context, site, packageID, versionID uuid.UUID) error {
	if site == uuid.Nil || packageID == uuid.Nil || versionID == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		policy, err := s.lockDownloadPolicy(ctx, tx, site, packageID)
		if err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		if policy.revoked || (policy.expires.Valid && !policy.expires.Time.After(now)) {
			return ErrDownloadPackageClosed
		}
		share := " FOR SHARE"
		if s.engine != PostgreSQL {
			share = " LOCK IN SHARE MODE"
		}
		var garden uuid.UUID
		var everywhere bool
		var name string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT garden_id,all_gardens,display_name FROM private_file_versions WHERE site_id=? AND version_id=?`+share),
			s.id(site), s.id(versionID)).Scan(&garden, &everywhere, &name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var bound, files int64
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(CASE WHEN version_id=? AND NOT archived THEN 1 END),COUNT(CASE WHEN NOT archived THEN 1 END)
			FROM download_package_files WHERE site_id=? AND package_id=?`), s.id(versionID), s.id(site), s.id(packageID)).Scan(&bound, &files); err != nil {
			return err
		}
		if bound > 0 {
			return nil
		}
		if garden != policy.gardenID && !everywhere {
			return foreignDownloadFile(name)
		}
		if files >= int64(s.Limits().MaxDownloadPackageFiles) {
			return ErrDownloadPackageFull
		}
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE download_package_files SET archived=false
			WHERE site_id=? AND package_id=? AND version_id=? AND archived`), s.id(site), s.id(packageID), s.id(versionID))
		if err != nil {
			return err
		}
		if restored, err := result.RowsAffected(); err != nil || restored > 0 {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO download_package_files(site_id,package_id,version_id) VALUES (?,?,?)`),
			s.id(site), s.id(packageID), s.id(versionID))
		return err
	})
}

// DownloadPackageGrants pages a package's grants, newest first. It returns
// neither token nor request digests nor the bound account, only whether one is bound.
func (s *Store) DownloadPackageGrants(ctx context.Context, site, packageID, before uuid.UUID, limit int) (DownloadGrantPage, error) {
	if site == uuid.Nil || packageID == uuid.Nil || limit < 1 || limit > 100 {
		return DownloadGrantPage{}, ErrInvalid
	}
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT 1 FROM download_packages WHERE site_id=? AND package_id=?`),
		s.id(site), s.id(packageID)).Scan(new(int))
	if errors.Is(err, sql.ErrNoRows) {
		return DownloadGrantPage{}, ErrNotFound
	}
	if err != nil {
		return DownloadGrantPage{}, err
	}
	query := `SELECT g.grant_id,g.version_id,v.display_name,g.expires_at,g.revoked,g.generation=p.generation,g.download_limit,
		g.downloads_used,g.account_id IS NOT NULL,COALESCE((SELECT MAX(t.version) FROM download_terms_acceptances t
			WHERE t.site_id=g.site_id AND t.package_id=g.package_id AND t.grant_id=g.grant_id),0)
		FROM download_grants g JOIN download_packages p ON p.site_id=g.site_id AND p.package_id=g.package_id
		JOIN private_file_versions v ON v.site_id=g.site_id AND v.version_id=g.version_id
		WHERE g.site_id=? AND g.package_id=?`
	args := []any{s.id(site), s.id(packageID)}
	if before != uuid.Nil {
		query += " AND g.grant_id<?"
		args = append(args, s.id(before))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY g.grant_id DESC LIMIT ?"), append(args, limit+1)...)
	if err != nil {
		return DownloadGrantPage{}, err
	}
	defer rows.Close()
	page := DownloadGrantPage{Items: make([]DownloadGrantSummary, 0, limit+1)}
	for rows.Next() {
		var item DownloadGrantSummary
		if err := rows.Scan(&item.GrantID, &item.VersionID, &item.FileName, &item.ExpiresAt, &item.Revoked, &item.Current,
			&item.DownloadLimit, &item.DownloadsUsed, &item.AccountBound, &item.TermsAccepted); err != nil {
			return DownloadGrantPage{}, err
		}
		item.ExpiresAt = item.ExpiresAt.UTC()
		item.IssuedAt = uuidV7Time(item.GrantID)
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return DownloadGrantPage{}, err
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		page.Next = page.Items[limit-1].GrantID.String()
	}
	return page, nil
}

// String encodes the cursor for an address: the entry's microsecond and audit ID.
func (c DownloadLogCursor) String() string {
	return strconv.FormatInt(c.OccurredAt.UnixMicro(), 10) + "_" + c.AuditID.String()
}

// ParseDownloadLogCursor reads a cursor from DownloadLogCursor.String.
func ParseDownloadLogCursor(raw string) (DownloadLogCursor, error) {
	micros, id, ok := strings.Cut(raw, "_")
	at, err := strconv.ParseInt(micros, 10, 64)
	audit, idErr := uuid.Parse(id)
	if !ok || err != nil || idErr != nil || audit == uuid.Nil || strconv.FormatInt(at, 10) != micros || audit.String() != id {
		return DownloadLogCursor{}, ErrInvalid
	}
	return DownloadLogCursor{OccurredAt: time.UnixMicro(at).UTC(), AuditID: audit}, nil
}

func (s *Store) downloadLogQuery(site uuid.UUID, q DownloadLogQuery) (string, []any, error) {
	if site == uuid.Nil || !ValidDownloadStatisticsWindow(q.From, q.Until) || (q.Event != "" && !slices.Contains(DownloadLogEvents, q.Event)) ||
		(q.Before.AuditID == uuid.Nil) != q.Before.OccurredAt.IsZero() {
		return "", nil, ErrInvalid
	}
	query := `SELECT a.audit_id,a.occurred_at,a.package_id,p.label,a.grant_id,COALESCE(a.public_version_id,g.version_id),v.display_name,a.event_name,a.range_requested,a.status_code,a.bytes_written
		FROM download_audit a JOIN download_packages p ON p.site_id=a.site_id AND p.package_id=a.package_id
		LEFT JOIN download_grants g ON g.site_id=a.site_id AND g.grant_id=a.grant_id
		LEFT JOIN private_file_versions v ON v.site_id=a.site_id AND v.version_id=COALESCE(a.public_version_id,g.version_id)
		WHERE a.site_id=? AND a.occurred_at>=? AND a.occurred_at<?`
	args := []any{s.id(site), downloadAuditBoundary(q.From.UTC()), downloadAuditBoundary(q.Until.UTC())}
	where, gardens := s.downloadGardens(q.Gardens)
	query += where
	args = append(args, gardens...)
	if q.PackageID != uuid.Nil {
		query += " AND a.package_id=?"
		args = append(args, s.id(q.PackageID))
	}
	if q.Event != "" {
		query += " AND a.event_name=?"
		args = append(args, q.Event)
	}
	if q.Before.AuditID != uuid.Nil {
		at := q.Before.OccurredAt.UTC()
		query += " AND (a.occurred_at<? OR (a.occurred_at=? AND a.audit_id<?))"
		args = append(args, at, at, s.id(q.Before.AuditID))
	}
	return query + " ORDER BY a.occurred_at DESC,a.audit_id DESC", args, nil
}

func scanDownloadLogEntry(rows *sql.Rows) (DownloadLogEntry, error) {
	var entry DownloadLogEntry
	var grant, version uuid.NullUUID
	var name sql.NullString
	var status, written sql.NullInt64
	if err := rows.Scan(&entry.auditID, &entry.OccurredAt, &entry.PackageID, &entry.Label, &grant, &version, &name,
		&entry.Event, &entry.RangeRequested, &status, &written); err != nil {
		return DownloadLogEntry{}, err
	}
	entry.OccurredAt = entry.OccurredAt.UTC()
	if grant.Valid {
		entry.GrantID = &grant.UUID
	}
	if version.Valid {
		entry.VersionID = &version.UUID
	}
	entry.FileName = name.String
	if status.Valid {
		entry.StatusCode = &status.Int64
	}
	if written.Valid {
		entry.BytesWritten = &written.Int64
	}
	return entry, nil
}

// DownloadLog pages the site's download audit in a window of at most 31 days, newest first.
func (s *Store) DownloadLog(ctx context.Context, site uuid.UUID, q DownloadLogQuery) (DownloadLogPage, error) {
	if q.Limit < 1 || q.Limit > MaxDownloadLogPage {
		return DownloadLogPage{}, ErrInvalid
	}
	query, args, err := s.downloadLogQuery(site, q)
	if err != nil {
		return DownloadLogPage{}, err
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" LIMIT ?"), append(args, q.Limit+1)...)
	if err != nil {
		return DownloadLogPage{}, err
	}
	defer rows.Close()
	page := DownloadLogPage{From: q.From.UTC(), Until: q.Until.UTC(), Items: make([]DownloadLogEntry, 0, q.Limit+1)}
	for rows.Next() {
		entry, err := scanDownloadLogEntry(rows)
		if err != nil {
			return DownloadLogPage{}, err
		}
		page.Items = append(page.Items, entry)
	}
	if err := rows.Err(); err != nil {
		return DownloadLogPage{}, err
	}
	if len(page.Items) > q.Limit {
		page.Items = page.Items[:q.Limit]
		last := page.Items[q.Limit-1]
		page.Next = DownloadLogCursor{OccurredAt: last.OccurredAt, AuditID: last.auditID}.String()
	}
	return page, nil
}

// VisitDownloadLog calls visit for every entry the query selects, newest first,
// for exports. The window bounds the scan; the limit and cursor are ignored.
func (s *Store) VisitDownloadLog(ctx context.Context, site uuid.UUID, q DownloadLogQuery, visit func(DownloadLogEntry) error) error {
	q.Before = DownloadLogCursor{}
	query, args, err := s.downloadLogQuery(site, q)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		entry, err := scanDownloadLogEntry(rows)
		if err != nil {
			return err
		}
		if err := visit(entry); err != nil {
			return err
		}
	}
	return rows.Err()
}

// DownloadPackageDaily counts completed transfers and their bytes per UTC day
// of [from, until); the first and last day cover only the part in the window.
// One statement with a bucket per day keeps the engines' date functions out.
func (s *Store) DownloadPackageDaily(ctx context.Context, site, packageID uuid.UUID, from, until time.Time) (DownloadDailyStatistics, error) {
	from, until = from.UTC(), until.UTC()
	if site == uuid.Nil || packageID == uuid.Nil || !ValidDownloadStatisticsWindow(from, until) {
		return DownloadDailyStatistics{}, ErrInvalid
	}
	result := DownloadDailyStatistics{PackageID: packageID, From: from, Until: until}
	var columns []string
	var args []any
	for day := from.Truncate(24 * time.Hour); day.Before(until); day = day.Add(24 * time.Hour) {
		start, end := day, day.Add(24*time.Hour)
		if start.Before(from) {
			start = from
		}
		if end.After(until) {
			end = until
		}
		bounds := []any{downloadAuditBoundary(start), downloadAuditBoundary(end)}
		columns = append(columns, `COUNT(CASE WHEN a.occurred_at>=? AND a.occurred_at<? THEN 1 END)`,
			`COALESCE(SUM(CASE WHEN a.occurred_at>=? AND a.occurred_at<? THEN a.bytes_written END),0)`)
		args = append(args, bounds[0], bounds[1], bounds[0], bounds[1])
		result.Days = append(result.Days, DownloadDay{Day: day.Format(time.DateOnly)})
	}
	args = append(args, downloadAuditBoundary(from), downloadAuditBoundary(until), s.id(site), s.id(packageID))
	targets := make([]any, 0, 2*len(result.Days))
	for i := range result.Days {
		targets = append(targets, &result.Days[i].Transfers, &result.Days[i].Bytes)
	}
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT `+strings.Join(columns, ",")+`
		FROM download_packages p LEFT JOIN download_audit a ON a.site_id=p.site_id AND a.package_id=p.package_id
			AND a.occurred_at>=? AND a.occurred_at<? AND `+downloadTransferEvent+`
		WHERE p.site_id=? AND p.package_id=? GROUP BY p.package_id`), args...).Scan(targets...)
	if errors.Is(err, sql.ErrNoRows) {
		return DownloadDailyStatistics{}, ErrNotFound
	}
	if err != nil {
		return DownloadDailyStatistics{}, err
	}
	return result, nil
}
