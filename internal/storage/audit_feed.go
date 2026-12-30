package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
)

// RedirectAudit captures the source at edit time. Zero denotes an absent alias.
type RedirectAudit struct {
	HostID    uuid.UUID `json:"host_id"`
	Path      string    `json:"path"`
	OldStatus int       `json:"old_status"`
	NewStatus int       `json:"new_status"`
}

// AuditFeedEntry represents a surviving audit entry or a permanent deletion.
type AuditFeedEntry struct {
	Redirect              *RedirectAudit `json:"redirect,omitempty"`
	PurgedRevisions       *int64         `json:"purged_revisions,omitempty"`
	PurgedAuditEntries    *int64         `json:"purged_audit_entries,omitempty"`
	AuditID               uuid.UUID      `json:"audit_id"`
	ContentID             uuid.UUID      `json:"content_id"`
	ContentTitle          string         `json:"content_title,omitempty"`
	ContentLocale         string         `json:"content_locale,omitempty"`
	ActorID               uuid.UUID      `json:"actor_id"`
	ActorUsername         string         `json:"actor_username,omitempty"`
	Action                string         `json:"action"`
	Revision              int64          `json:"revision"`
	PublicationGeneration int64          `json:"publication_generation"`
	CreatedAt             time.Time      `json:"created_at"`
}

type AuditFilter struct {
	Action     string
	Start, End time.Time
}

func (s *Store) AuditPeriod(ctx context.Context, siteID uuid.UUID, action, start, end string) (AuditFilter, error) {
	from, before, err := s.sitePeriod(ctx, siteID, start, end)
	return AuditFilter{Action: action, Start: from, End: before}, err
}

// sitePeriod reads an inclusive start and an exclusive end as dates in the site time zone.
// An empty date leaves that side open.
func (s *Store) sitePeriod(ctx context.Context, siteID uuid.UUID, start, end string) (from, before time.Time, err error) {
	if start == "" && end == "" {
		return from, before, nil
	}
	loc, err := s.SiteLocation(ctx, siteID)
	if err != nil {
		return from, before, err
	}
	for _, bound := range []struct {
		value  string
		target *time.Time
	}{{start, &from}, {end, &before}} {
		if bound.value == "" {
			continue
		}
		d, err := time.ParseInLocation(time.DateOnly, bound.value, loc)
		if err != nil || d.Year() < 1 {
			return from, before, ErrInvalid
		}
		*bound.target = d.UTC()
	}
	if !from.IsZero() && !before.IsZero() && !from.Before(before) {
		return from, before, ErrInvalid
	}
	return from, before, nil
}

// ListAuditEntries returns newest-first site audit records with optional action filtering.
func (s *Store) ListAuditEntries(ctx context.Context, siteID uuid.UUID, action string, limit int) ([]AuditFeedEntry, error) {
	page, err := s.AuditEntriesPage(ctx, siteID, AuditFilter{Action: action}, "", limit)
	return page.Items, err
}

func (s *Store) AuditEntriesPage(ctx context.Context, siteID uuid.UUID, filter AuditFilter, before string, limit int) (HistoryPage[AuditFeedEntry], error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	page := HistoryPage[AuditFeedEntry]{Items: []AuditFeedEntry{}}
	err := s.visitAuditEntries(ctx, siteID, filter, before, limit+1, func(e AuditFeedEntry) error {
		page.Items = append(page.Items, e)
		return nil
	})
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		last := page.Items[limit-1]
		page.Next = historyCursor(last.CreatedAt, last.AuditID)
	}
	return page, err
}

// VisitAuditEntries streams one snapshot to the CSV export regardless of the desk page size.
func (s *Store) VisitAuditEntries(ctx context.Context, siteID uuid.UUID, filter AuditFilter, visit func(AuditFeedEntry) error) error {
	return s.visitAuditEntries(ctx, siteID, filter, "", 0, visit)
}

func (s *Store) visitAuditEntries(ctx context.Context, siteID uuid.UUID, filter AuditFilter, before string, limit int, visit func(AuditFeedEntry) error) error {
	if siteID == uuid.Nil {
		return ErrInvalid
	}
	action := strings.TrimSpace(filter.Action)
	// Each purge is unique per site and content ID. Use that ID as the
	// deletion event's stable cursor key, without recreating erased entries.
	query := `SELECT a.audit_id,a.content_id,COALESCE(r.title,''),COALESCE(i.locale,''),a.actor_id,COALESCE(u.username,''),a.action,a.revision,a.publication_generation,a.created_at,
			a.redirect_details,a.purged_revisions,a.purged_audit_entries
		FROM (
			SELECT site_id,audit_id,content_id,actor_id,action,revision,publication_generation,created_at,redirect_details,
				NULL AS purged_revisions,NULL AS purged_audit_entries FROM audit_entries WHERE site_id=?
			UNION ALL
			SELECT site_id,content_id,content_id,actor_id,'content.purged',0,publication_generation,purged_at,NULL,revisions,audit_entries
				FROM content_purges WHERE site_id=?
		) a
		LEFT JOIN site_users u ON u.site_id=a.site_id AND u.user_id=a.actor_id
		LEFT JOIN content_items i ON i.site_id=a.site_id AND i.content_id=a.content_id
		LEFT JOIN article_revisions r ON r.content_id=i.content_id AND r.revision=i.draft_revision
		WHERE 1=1`
	args := []any{s.id(siteID), s.id(siteID)}
	if action != "" && action != "all" {
		query += ` AND a.action=?`
		args = append(args, action)
	}
	if !filter.Start.IsZero() {
		query += " AND a.created_at>=?"
		args = append(args, filter.Start)
	}
	if !filter.End.IsZero() {
		query += " AND a.created_at<?"
		args = append(args, filter.End)
	}
	if before != "" {
		at, id, err := parseHistoryCursor(before)
		if err != nil {
			return err
		}
		query += ` AND (a.created_at<? OR (a.created_at=? AND a.audit_id<?))`
		args = append(args, at, at, s.id(id))
	}
	query += ` ORDER BY a.created_at DESC, a.audit_id DESC`
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}

	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e AuditFeedEntry
		var username sql.NullString
		var details []byte
		if err := rows.Scan(&e.AuditID, &e.ContentID, &e.ContentTitle, &e.ContentLocale, &e.ActorID, &username, &e.Action, &e.Revision, &e.PublicationGeneration, &e.CreatedAt, &details, &e.PurgedRevisions, &e.PurgedAuditEntries); err != nil {
			return err
		}
		if len(details) > 0 {
			if err := json.Unmarshal(details, &e.Redirect); err != nil {
				return err
			}
		}
		if username.Valid {
			e.ActorUsername = username.String
		}
		if err := visit(e); err != nil {
			return err
		}
	}
	return rows.Err()
}
