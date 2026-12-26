package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

// AnnouncementDay keeps additive actions only. The browser estimates in
// announcement_statistics apply to the entire life of an announcement.
type AnnouncementDay struct {
	Date       string `json:"date"`
	Views      int64  `json:"views"`
	Clicks     int64  `json:"clicks"`
	Dismissals int64  `json:"dismissals"`
}

type AnnouncementHistory struct {
	ID    uuid.UUID         `json:"id"`
	Label string            `json:"label"`
	Days  []AnnouncementDay `json:"days"`
}

// AnalyticsAnnouncements is a Desk report. Hold the session, grant, module
// and restore locks through the read. No extra machine permission is implied.
func (s *Store) AnalyticsAnnouncements(ctx context.Context, a EditorialAuthority, from, to int64) ([]AnnouncementHistory, error) {
	args, err := s.analyticsRangeArgs(a.SiteID, from, to)
	if err != nil {
		return nil, err
	}
	var result []AnnouncementHistory
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockDeskSession(ctx, tx, a)
		if err != nil {
			return err
		}
		if !grant.Access().Place(CapAnalytics, WholeSite) {
			return ErrForbidden
		}
		for _, module := range []string{builtinmodules.Analytics, builtinmodules.Announcements} {
			if on, err := s.moduleOnTx(ctx, tx, module); err != nil {
				return err
			} else if !on {
				return ErrModuleDisabled
			}
		}
		recovery, err := s.lockRuntimeRecovery(ctx, tx)
		if err != nil {
			return err
		}
		if recovery.epoch != a.ExpectedEpoch {
			return ErrRestoreMaintenance
		}
		list, err := s.readAnnouncements(ctx, tx, a.SiteID, s.shareLock())
		if err != nil {
			return err
		}
		// Keep previously measured items selectable even for an empty range.
		query := `SELECT a.announcement_id,d.utc_day,COALESCE(d.views,0),COALESCE(d.clicks,0),COALESCE(d.dismissals,0)
			FROM announcement_statistics a LEFT JOIN analytics_announcement_days d
			ON d.site_id=a.site_id AND d.announcement_id=a.announcement_id AND d.utc_day BETWEEN ? AND ?
			WHERE a.site_id=? ORDER BY a.announcement_id,d.utc_day`
		rows, err := tx.QueryContext(ctx, s.bind(query), args[1], args[2], args[0])
		if err != nil {
			return err
		}
		defer rows.Close()
		history := make(map[uuid.UUID][]AnnouncementDay, len(list.Items))
		for rows.Next() {
			var id uuid.UUID
			var day sql.NullInt64
			var row AnnouncementDay
			if err := rows.Scan(&id, &day, &row.Views, &row.Clicks, &row.Dismissals); err != nil {
				return err
			}
			if day.Valid {
				row.Date = time.Unix(day.Int64*86400, 0).UTC().Format(time.DateOnly)
				history[id] = append(history[id], row)
			} else {
				history[id] = []AnnouncementDay{}
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		now := s.now()
		if !now.Before(expiry) {
			return ErrEditorialCredentials
		}
		result = make([]AnnouncementHistory, 0, len(list.Items))
		for _, item := range list.Items {
			days, measured := history[item.ID]
			showLabel := grant.Access().Site(CapSettings) || item.active(now)
			if !showLabel && !measured {
				continue
			}
			series := AnnouncementHistory{ID: item.ID, Days: days}
			if series.Days == nil {
				series.Days = []AnnouncementDay{}
			}
			if showLabel {
				series.Label = item.Title
				if series.Label == "" {
					runes := []rune(item.Message)
					series.Label = string(runes[:min(len(runes), 70)])
				}
			}
			result = append(result, series)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
