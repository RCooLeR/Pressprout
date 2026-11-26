package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// MaxDownloadStatisticsWindow bounds interactive scans of the delivery audit.
const MaxDownloadStatisticsWindow = 31 * 24 * time.Hour

// ValidDownloadStatisticsWindow reports whether both UTC bounds are portable
// to the audit timestamp types and fit the interactive scan window.
func ValidDownloadStatisticsWindow(from, until time.Time) bool {
	from, until = from.UTC(), until.UTC()
	return from.Year() >= 1000 && until.Year() <= 9999 && from.Before(until) && until.Sub(from) <= MaxDownloadStatisticsWindow &&
		downloadAuditBoundary(until).Year() <= 9999
}

// DownloadPackageSummary contains the package label and current quota state.
type DownloadPackageSummary struct {
	PackageID            uuid.UUID  `json:"package_id"`
	Label                string     `json:"label"`
	GrantQuota           int64      `json:"grant_quota"`
	DownloadLimit        int64      `json:"download_limit,omitempty"`
	AccountDownloadLimit int64      `json:"account_download_limit,omitempty"`
	GrantsIssued         int64      `json:"grants_issued"`
	Revoked              bool       `json:"revoked"`
	ExpiresAt            *time.Time `json:"expires_at,omitempty"`
}

type DownloadPackagePage struct {
	Items []DownloadPackageSummary `json:"items"`
	Next  string                   `json:"next,omitempty"`
}

type DownloadStatistics struct {
	PackageID          uuid.UUID `json:"package_id"`
	From               time.Time `json:"from"`
	Until              time.Time `json:"until"`
	GrantsIssued       int64     `json:"grants_issued"`
	GetRequests        int64     `json:"get_requests"`
	HeadRequests       int64     `json:"head_requests"`
	RangeRequests      int64     `json:"range_requests"`
	FullResponses      int64     `json:"full_responses"`
	PartialResponses   int64     `json:"partial_responses"`
	NotModified        int64     `json:"not_modified"`
	FailedResponses    int64     `json:"failed_responses"`
	UnfinishedRequests int64     `json:"unfinished_requests"`
	BytesWritten       int64     `json:"bytes_written"`
}

// ListDownloadPackages pages over the site's package primary key, including
// expired and revoked packages whose historical audit is still available.
func (s *Store) ListDownloadPackages(ctx context.Context, site, after uuid.UUID, limit int) (DownloadPackagePage, error) {
	if site == uuid.Nil || limit < 1 || limit > 100 {
		return DownloadPackagePage{}, ErrInvalid
	}
	query := `SELECT package_id,label,grant_quota,download_limit,account_download_limit,grants_issued,revoked,expires_at FROM download_packages WHERE site_id=?`
	args := []any{s.id(site)}
	if after != uuid.Nil {
		query += " AND package_id>?"
		args = append(args, s.id(after))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY package_id LIMIT ?"), append(args, limit+1)...)
	if err != nil {
		return DownloadPackagePage{}, err
	}
	defer rows.Close()
	page := DownloadPackagePage{Items: make([]DownloadPackageSummary, 0, limit+1)}
	for rows.Next() {
		var item DownloadPackageSummary
		if err := rows.Scan(&item.PackageID, &item.Label, &item.GrantQuota, &item.DownloadLimit, &item.AccountDownloadLimit,
			&item.GrantsIssued, &item.Revoked, &item.ExpiresAt); err != nil {
			return DownloadPackagePage{}, err
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return DownloadPackagePage{}, err
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		page.Next = page.Items[limit-1].PackageID.String()
	}
	return page, nil
}

// DownloadPackageStatistics summarizes authorized request attempts and actual
// recorded response bytes in [from, until). It observes package membership and
// audit rows in one SQL snapshot. A package with no audit rows returns zeros.
func (s *Store) DownloadPackageStatistics(ctx context.Context, site, packageID uuid.UUID, from, until time.Time) (DownloadStatistics, error) {
	from, until = from.UTC(), until.UTC()
	if site == uuid.Nil || packageID == uuid.Nil || !ValidDownloadStatisticsWindow(from, until) {
		return DownloadStatistics{}, ErrInvalid
	}
	const query = `SELECT
		COUNT(CASE WHEN a.event_name='grant_issued' THEN 1 END),
		COUNT(CASE WHEN a.event_name='get' THEN 1 END),
		COUNT(CASE WHEN a.event_name='head' THEN 1 END),
		COUNT(CASE WHEN a.event_name IN ('get','head') AND a.range_requested THEN 1 END),
		COUNT(CASE WHEN a.event_name='get' AND a.status_code=200 AND a.bytes_written IS NOT NULL THEN 1 END),
		COUNT(CASE WHEN a.event_name='get' AND a.status_code=206 AND a.bytes_written IS NOT NULL THEN 1 END),
		COUNT(CASE WHEN a.event_name IN ('get','head') AND a.status_code=304 THEN 1 END),
		COUNT(CASE WHEN a.event_name IN ('get','head') AND a.status_code>=400 THEN 1 END),
		COUNT(CASE WHEN a.event_name IN ('get','head') AND a.bytes_written IS NULL THEN 1 END),
		COALESCE(SUM(CASE WHEN a.event_name IN ('get','head') THEN a.bytes_written END),0)
		FROM download_packages p LEFT JOIN download_audit a
		ON a.site_id=p.site_id AND a.package_id=p.package_id AND a.occurred_at>=? AND a.occurred_at<?
		WHERE p.site_id=? AND p.package_id=? GROUP BY p.package_id`
	result := DownloadStatistics{PackageID: packageID, From: from, Until: until}
	// PostgreSQL TIMESTAMPTZ and MySQL-family DATETIME(6) store microseconds.
	// Round both bounds up to keep the same half-open window on both engines.
	start, end := downloadAuditBoundary(from), downloadAuditBoundary(until)
	err := s.db.QueryRowContext(ctx, s.bind(query), start, end, s.id(site), s.id(packageID)).Scan(
		&result.GrantsIssued, &result.GetRequests, &result.HeadRequests, &result.RangeRequests,
		&result.FullResponses, &result.PartialResponses, &result.NotModified, &result.FailedResponses,
		&result.UnfinishedRequests, &result.BytesWritten,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return DownloadStatistics{}, ErrNotFound
	}
	if err != nil {
		return DownloadStatistics{}, err
	}
	return result, nil
}

func downloadAuditBoundary(value time.Time) time.Time {
	if truncated := value.Truncate(time.Microsecond); truncated.Before(value) {
		return truncated.Add(time.Microsecond)
	}
	return value
}
