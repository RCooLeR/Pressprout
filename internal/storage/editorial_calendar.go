package storage

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const MaxEditorialCalendarDays = 62

type EditorialCalendarCursor struct {
	DueAt      time.Time
	ScheduleID uuid.UUID
}

type EditorialCalendarQuery struct {
	Scope                   EditorialScope
	OwnerID                 uuid.UUID
	From, Through, Timezone string
	State                   string
	Limit                   int
	After                   *EditorialCalendarCursor
}

type EditorialCalendarItem struct {
	ScheduleID                    uuid.UUID  `json:"schedule_id"`
	ContentID                     uuid.UUID  `json:"content_id"`
	Title                         string     `json:"title"`
	Locale                        string     `json:"locale"`
	Revision                      int64      `json:"revision"`
	DueAt                         time.Time  `json:"due_at"`
	Timezone                      string     `json:"timezone"`
	State                         string     `json:"state"`
	Visibility                    string     `json:"visibility"`
	Action                        string     `json:"action"`
	Projected                     bool       `json:"projected,omitempty"`
	EndAt                         *time.Time `json:"end_at,omitempty"`
	WindowStartedAt               *time.Time `json:"window_started_at,omitempty"`
	ExpectedPublicRevision        int64      `json:"expected_public_revision,omitempty"`
	ExpectedPublicationGeneration int64      `json:"expected_publication_generation,omitempty"`
}

type calendarInterval struct {
	from, until time.Time
}

// Intersect the requested civil dates with each offset segment. Midnight can
// be skipped or repeated, and some zones have skipped an entire civil day.
func calendarIntervals(from, through, timezone string) ([]calendarInterval, error) {
	if len(from) != 10 || len(through) != 10 || timezone == "" || len(timezone) > 64 || timezone == "Local" {
		return nil, ErrInvalid
	}
	first, err := time.Parse(time.DateOnly, from)
	if err != nil || first.Year() < 1001 {
		return nil, ErrInvalid
	}
	last, err := time.Parse(time.DateOnly, through)
	if err != nil || last.Year() > 9998 || last.Before(first) || last.After(first.AddDate(0, 0, MaxEditorialCalendarDays-1)) {
		return nil, ErrInvalid
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, ErrInvalid
	}
	end := last.AddDate(0, 0, 1)
	// Offsets fit within 36 hours of their civil date even across date-line changes.
	cursor, ceiling := first.Add(-36*time.Hour), end.Add(36*time.Hour)
	var intervals []calendarInterval
	for cursor.Before(ceiling) {
		local := cursor.In(location)
		_, offset := local.Zone()
		_, transition := local.ZoneBounds()
		// The time package can return the same boundary near the end of a
		// synthesized leap year because the rule supplies a 365-day bound.
		if !transition.IsZero() && !transition.After(cursor) {
			transition = time.Date(cursor.UTC().Year()+1, time.January, 1, 0, 0, 0, 0, time.UTC)
		}
		if transition.IsZero() || transition.After(ceiling) {
			transition = ceiling
		}
		lower, upper := first.Add(-time.Duration(offset)*time.Second), end.Add(-time.Duration(offset)*time.Second)
		if lower.Before(cursor) {
			lower = cursor
		}
		if upper.After(transition) {
			upper = transition
		}
		if lower.Before(upper) {
			if i := len(intervals) - 1; i >= 0 && intervals[i].until.Equal(lower) {
				intervals[i].until = upper
			} else {
				intervals = append(intervals, calendarInterval{lower, upper})
			}
		}
		cursor = transition
	}
	return intervals, nil
}

// EditorialCalendar selects an authorized page before hydrating its titles.
// One state lets the existing site/state/due index seek a bounded range.
func (s *Store) EditorialCalendar(ctx context.Context, q EditorialCalendarQuery) ([]EditorialCalendarItem, error) {
	if q.Scope.SiteID == uuid.Nil || q.Limit < 1 || q.Limit > 101 ||
		!slices.Contains([]string{"pending", "completed", "canceled", "failed"}, q.State) {
		return nil, ErrInvalid
	}
	intervals, err := calendarIntervals(q.From, q.Through, q.Timezone)
	if err != nil {
		return nil, err
	}
	if q.After != nil {
		dueAt, valid := archiveInstant(q.After.DueAt)
		if !valid || q.After.ScheduleID == uuid.Nil || !slices.ContainsFunc(intervals, func(span calendarInterval) bool {
			return !dueAt.Before(span.from) && dueAt.Before(span.until)
		}) {
			return nil, ErrInvalid
		}
	}
	items := make([]EditorialCalendarItem, 0, q.Limit)
	reach := q.Scope.effectiveReach()
	if len(intervals) == 0 || reach.Empty() {
		return items, nil
	}
	page := "SELECT s.schedule_id,s.due_at AS event_at,0 AS projected FROM publication_schedules s WHERE s.site_id=? AND s.state=? AND ("
	args := []any{s.id(q.Scope.SiteID), q.State}
	var ranges []string
	for _, span := range intervals {
		ranges = append(ranges, "(s.due_at>=? AND s.due_at<?)")
		args = append(args, span.from.UTC(), span.until.UTC())
	}
	page += strings.Join(ranges, " OR ") + ")"
	if q.Scope.ContentID != uuid.Nil {
		page += " AND s.content_id=?"
		args = append(args, s.id(q.Scope.ContentID))
	}
	if q.After != nil {
		dueAt, _ := archiveInstant(q.After.DueAt)
		if s.engine == PostgreSQL {
			page += " AND (s.due_at,s.schedule_id)>(?,?)"
			args = append(args, dueAt, s.id(q.After.ScheduleID))
		} else {
			page += " AND (s.due_at>? OR (s.due_at=? AND s.schedule_id>?))"
			args = append(args, dueAt, dueAt, s.id(q.After.ScheduleID))
		}
	}
	page += ` AND (SELECT 1 FROM content_items i
		JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id AND t.provisioning_state='active'
		JOIN article_revisions a ON a.content_id=i.content_id AND a.type_id=i.type_id AND a.revision=s.revision
		WHERE i.site_id=s.site_id AND i.content_id=s.content_id AND i.locale=s.locale AND i.trashed=FALSE`
	if clause, reachArgs := s.reachWhere(reach, "i"); clause != "" {
		page += " AND " + clause
		args = append(args, reachArgs...)
	}
	if q.OwnerID != uuid.Nil {
		page += " AND i.owner_id=?"
		args = append(args, s.id(q.OwnerID))
	}
	page += ") IS NOT NULL"
	if q.State == "pending" {
		// A window ends strictly after its launch. Event time and schedule ID
		// therefore uniquely identify each occurrence, including across pages.
		ends := strings.ReplaceAll(page, "s.due_at", "s.end_at")
		ends = strings.Replace(ends, "0 AS projected", "1 AS projected", 1)
		page += " UNION ALL " + ends + " AND s.action<>'withdraw'"
		args = append(args, args...)
	}
	page += " ORDER BY event_at,schedule_id LIMIT ?"
	args = append(args, q.Limit)
	query := `SELECT s.schedule_id,s.content_id,a.title,s.locale,s.revision,selected.event_at,s.display_timezone,s.state,s.visibility,
		s.action,selected.projected,s.end_at,s.window_started_at,s.expected_public_revision,s.expected_publication_generation
		FROM (` + page + `) selected
		JOIN publication_schedules s ON s.schedule_id=selected.schedule_id
		JOIN article_revisions a ON a.content_id=s.content_id AND a.revision=s.revision
		ORDER BY selected.event_at,selected.schedule_id`
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item EditorialCalendarItem
		var end, started sql.NullTime
		if err := rows.Scan(&item.ScheduleID, &item.ContentID, &item.Title, &item.Locale, &item.Revision,
			&item.DueAt, &item.Timezone, &item.State, &item.Visibility, &item.Action, &item.Projected, &end, &started,
			&item.ExpectedPublicRevision, &item.ExpectedPublicationGeneration); err != nil {
			return nil, err
		}
		item.DueAt = item.DueAt.UTC()
		if item.Projected {
			item.Action = "withdraw"
		} else if end.Valid {
			instant := end.Time.UTC()
			item.EndAt = &instant
		}
		if started.Valid {
			instant := started.Time.UTC()
			item.WindowStartedAt = &instant
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
