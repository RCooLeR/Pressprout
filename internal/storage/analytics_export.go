package storage

import (
	"context"
	"github.com/google/uuid"
)

// VisitAnalyticsSearchesBounded preserves the native search export's threshold
// and ordering without materializing an unbounded term slice.
func (s *Store) VisitAnalyticsSearchesBounded(ctx context.Context, site uuid.UUID, from, to int64, limit int, visit func(AnalyticsSearchCount) error) error {
	args, err := s.analyticsRangeArgs(site, from, to)
	if err != nil || visit == nil || limit < 1 || limit > AnalyticsExportMaxRows+1 {
		return ErrInvalid
	}
	args = append(args, AnalyticsTermThreshold, limit)
	rows, err := s.db.QueryContext(ctx, s.bind("SELECT locale,term,SUM(searches) AS total_searches,SUM(empty_searches) AS total_empty FROM analytics_search_days WHERE site_id=? AND utc_day BETWEEN ? AND ? GROUP BY locale,term HAVING SUM(searches)>=? ORDER BY total_searches DESC,total_empty DESC,locale,term LIMIT ?"), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row AnalyticsSearchCount
		if err := rows.Scan(&row.Locale, &row.Term, &row.Searches, &row.Empty); err != nil {
			return err
		}
		if err := visit(row); err != nil {
			return err
		}
	}
	return rows.Err()
}
