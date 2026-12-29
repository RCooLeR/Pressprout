package storage

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	NotFoundRetentionDays = 30
	notFoundDailyPaths    = 2048
	notFoundBatchSize     = 512
	notFoundPruneDays     = 16
	notFoundReportLimit   = 100
	// Saturating daily counts keep 30-day sums within a signed 64-bit integer.
	notFoundDailyHits = math.MaxInt64 / NotFoundRetentionDays
)

// NotFoundHit records a normalized article path, a hit count, and its latest observation time.
type NotFoundHit struct {
	Path     string    `json:"path"`
	Hits     int64     `json:"hits"`
	LastSeen time.Time `json:"last_seen"`
}

// RecordNotFound records up to 512 entries. Each entry represents hits within
// the site day (the day in the site time zone) of LastSeen. The report covers
// today and the preceding 29 site days.
// Each site/host/day admits 2,048 paths. Existing paths still count at capacity.
// Within a batch, paths with more hits claim any remaining slots first, with ties
// broken by path. New paths that do not fit are dropped for that batch.
func (s *Store) RecordNotFound(ctx context.Context, siteID, hostID uuid.UUID, hits []NotFoundHit) error {
	if siteID == uuid.Nil || hostID == uuid.Nil || len(hits) > notFoundBatchSize {
		return ErrInvalid
	}
	location, err := s.SiteLocation(ctx, siteID)
	if err != nil {
		return err
	}
	retention := int64(s.Limits().NotFoundRetentionDays)
	dailyHits := math.MaxInt64 / retention
	now := s.now().UTC().Truncate(time.Microsecond)
	day := SiteDay(now, location)
	byDay := make(map[int64]map[string]NotFoundHit)
	for _, hit := range hits {
		path, err := NormalizeArticleRedirectPath(hit.Path)
		if err != nil || path != hit.Path || path == "/" || hit.Hits < 1 || hit.LastSeen.IsZero() {
			return ErrInvalid
		}
		hit.LastSeen = hit.LastSeen.UTC().Truncate(time.Microsecond)
		// A wall-clock step back can leave queued observations ahead of the
		// writer. Keep their counts without assigning them to a future day.
		if hit.LastSeen.After(now) {
			hit.LastSeen = now
		}
		observed := SiteDay(hit.LastSeen, location)
		if observed <= day-retention {
			continue
		}
		if byDay[observed] == nil {
			byDay[observed] = make(map[string]NotFoundHit)
		}
		byDay[observed][path] = mergeNotFoundHitsCap(hit, byDay[observed][path], dailyHits)
	}
	days := make([]int64, 0, len(byDay))
	for observed := range byDay {
		days = append(days, observed)
	}
	slices.Sort(days)
	if len(days) == 0 {
		return nil
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		for _, observed := range days {
			if err := s.recordNotFoundDay(ctx, tx, []any{s.id(siteID), s.id(hostID), observed}, byDay[observed], dailyHits); err != nil {
				return err
			}
		}
		return nil
	})
}

func mergeNotFoundHits(incoming, current NotFoundHit) NotFoundHit {
	return mergeNotFoundHitsCap(incoming, current, notFoundDailyHits)
}

func mergeNotFoundHitsCap(incoming, current NotFoundHit, dailyCap int64) NotFoundHit {
	incoming.Hits = min(incoming.Hits, dailyCap-current.Hits) + current.Hits
	if current.LastSeen.After(incoming.LastSeen) {
		incoming.LastSeen = current.LastSeen
	}
	return incoming
}

func (s *Store) recordNotFoundDay(ctx context.Context, tx *sql.Tx, key []any, hits map[string]NotFoundHit, dailyCap int64) error {
	insert := "INSERT INTO not_found_days(site_id,host_id,utc_day) VALUES (?,?,?)"
	if s.engine == PostgreSQL {
		insert += " ON CONFLICT(site_id,utc_day,host_id) DO NOTHING"
	} else {
		insert += " ON DUPLICATE KEY UPDATE utc_day=utc_day"
	}
	if _, err := tx.ExecContext(ctx, s.bind(insert), key...); err != nil {
		return err
	}
	// The day row serializes admission while the child rows remain the source
	// of truth for capacity, including after rolling back the child migration.
	var lockedDay int64
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT utc_day FROM not_found_days
		WHERE site_id=? AND host_id=? AND utc_day=? FOR UPDATE`), key...).Scan(&lockedDay); err != nil {
		return err
	}
	existing, err := s.existingNotFoundHits(ctx, tx, key, hits)
	if err != nil {
		return err
	}
	updates := make([]NotFoundHit, 0, len(hits))
	candidates := make([]NotFoundHit, 0, len(hits)-len(existing))
	for path, hit := range hits {
		if current, exists := existing[path]; exists {
			updates = append(updates, mergeNotFoundHitsCap(hit, current, dailyCap))
		} else {
			candidates = append(candidates, hit)
		}
	}
	if len(candidates) > 0 {
		var pathCount int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM not_found_hits
			WHERE site_id=? AND host_id=? AND utc_day=?`), key...).Scan(&pathCount); err != nil {
			return err
		}
		admitted := min(notFoundDailyPaths-pathCount, len(candidates))
		if admitted > 0 {
			slices.SortFunc(candidates, func(left, right NotFoundHit) int {
				if left.Hits == right.Hits {
					return strings.Compare(left.Path, right.Path)
				}
				return cmp.Compare(right.Hits, left.Hits)
			})
			updates = append(updates, candidates[:admitted]...)
		}
	}
	if len(updates) == 0 {
		return nil
	}
	return s.writeNotFoundHits(ctx, tx, key, updates)
}

func (s *Store) existingNotFoundHits(ctx context.Context, tx *sql.Tx, key []any, hits map[string]NotFoundHit) (map[string]NotFoundHit, error) {
	args := slices.Clone(key)
	for path := range hits {
		args = append(args, path)
	}
	in := strings.Repeat("?,", len(hits)-1) + "?"
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT normalized_path,hits,last_seen FROM not_found_hits
		WHERE site_id=? AND host_id=? AND utc_day=? AND normalized_path IN (`+in+")"), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	existing := make(map[string]NotFoundHit)
	for rows.Next() {
		var hit NotFoundHit
		if err := rows.Scan(&hit.Path, &hit.Hits, &hit.LastSeen); err != nil {
			return nil, err
		}
		existing[hit.Path] = hit
	}
	return existing, rows.Err()
}

func (s *Store) writeNotFoundHits(ctx context.Context, tx *sql.Tx, key []any, hits []NotFoundHit) error {
	values := strings.Repeat("(?,?,?,?,?,?),", len(hits)-1) + "(?,?,?,?,?,?)"
	query := "INSERT INTO not_found_hits(site_id,host_id,utc_day,normalized_path,hits,last_seen) VALUES " + values
	if s.engine == PostgreSQL {
		query += " ON CONFLICT(site_id,host_id,utc_day,normalized_path) DO UPDATE SET hits=excluded.hits,last_seen=excluded.last_seen"
	} else {
		query += " ON DUPLICATE KEY UPDATE hits=VALUES(hits),last_seen=VALUES(last_seen)"
	}
	args := make([]any, 0, len(hits)*6)
	for _, hit := range hits {
		args = append(args, key[0], key[1], key[2], hit.Path, hit.Hits, hit.LastSeen)
	}
	_, err := tx.ExecContext(ctx, s.bind(query), args...)
	return err
}

// NotFoundReport ranks up to 100 paths in the retained site days by total hits, then by path.
func (s *Store) NotFoundReport(ctx context.Context, siteID, hostID uuid.UUID, limit int) ([]NotFoundHit, error) {
	return s.NotFoundReportPage(ctx, siteID, hostID, limit, 0)
}
func (s *Store) NotFoundReportPage(ctx context.Context, siteID, hostID uuid.UUID, limit, offset int) ([]NotFoundHit, error) {
	retention := s.Limits().NotFoundRetentionDays
	if limit < 1 || offset < 0 || offset > notFoundDailyPaths*retention {
		return nil, ErrInvalid
	}
	hits := make([]NotFoundHit, 0, min(limit, notFoundReportLimit))
	err := s.visitNotFoundReport(ctx, siteID, hostID, min(limit, notFoundReportLimit), offset, func(hit NotFoundHit) error {
		hits = append(hits, hit)
		return nil
	})
	return hits, err
}

// VisitNotFoundReport visits the full retained report from a single query.
// The visitor runs with the query open and should avoid network I/O.
func (s *Store) VisitNotFoundReport(ctx context.Context, siteID, hostID uuid.UUID, visit func(NotFoundHit) error) error {
	if visit == nil {
		return ErrInvalid
	}
	maxPaths := s.Limits().NotFoundRetentionDays * notFoundDailyPaths
	visited := 0
	return s.visitNotFoundReport(ctx, siteID, hostID, maxPaths+1, 0, func(hit NotFoundHit) error {
		if visited == maxPaths {
			return errors.New("404 report exceeded its retention capacity")
		}
		visited++
		return visit(hit)
	})
}

func (s *Store) visitNotFoundReport(ctx context.Context, siteID, hostID uuid.UUID, limit, offset int, visit func(NotFoundHit) error) error {
	if siteID == uuid.Nil || hostID == uuid.Nil {
		return ErrInvalid
	}
	location, err := s.SiteLocation(ctx, siteID)
	if err != nil {
		return err
	}
	retention := int64(s.Limits().NotFoundRetentionDays)
	today := SiteDay(s.now(), location)
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT normalized_path,SUM(hits) AS total_hits,MAX(last_seen)
		FROM not_found_hits WHERE site_id=? AND host_id=? AND utc_day BETWEEN ? AND ?
		GROUP BY normalized_path ORDER BY total_hits DESC,normalized_path LIMIT ? OFFSET ?`),
		s.id(siteID), s.id(hostID), today-retention+1, today, limit, offset)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var hit NotFoundHit
		if err := rows.Scan(&hit.Path, &hit.Hits, &hit.LastSeen); err != nil {
			return err
		}
		hit.LastSeen = hit.LastSeen.UTC()
		if err := visit(hit); err != nil {
			return err
		}
	}
	return rows.Err()
}

// PruneNotFound removes up to 16 expired day buckets and their paths for a site.
// A full batch signals that another call may find more expired buckets.
func (s *Store) PruneNotFound(ctx context.Context, siteID uuid.UUID) (more bool, err error) {
	if siteID == uuid.Nil {
		return false, ErrInvalid
	}
	location, err := s.SiteLocation(ctx, siteID)
	if err != nil {
		return false, err
	}
	cutoff := SiteDay(s.now(), location) - int64(s.Limits().NotFoundRetentionDays)
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT host_id,utc_day FROM not_found_days WHERE site_id=? AND utc_day<=?
			ORDER BY utc_day,host_id LIMIT ? FOR UPDATE SKIP LOCKED`), s.id(siteID), cutoff, notFoundPruneDays)
		if err != nil {
			return err
		}
		args := []any{s.id(siteID)}
		for rows.Next() {
			var hostID uuid.UUID
			var day int64
			if err := rows.Scan(&hostID, &day); err != nil {
				rows.Close()
				return err
			}
			args = append(args, s.id(hostID), day)
		}
		rows.Close()
		count := (len(args) - 1) / 2
		more = count == notFoundPruneDays
		if err := rows.Err(); err != nil || count == 0 {
			return err
		}
		predicate := strings.Repeat("(host_id=? AND utc_day=?) OR ", count-1) + "(host_id=? AND utc_day=?)"
		_, err = tx.ExecContext(ctx, s.bind("DELETE FROM not_found_days WHERE site_id=? AND ("+predicate+")"), args...)
		return err
	})
	return err == nil && more, err
}
