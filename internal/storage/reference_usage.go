package storage

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

var ErrReferenceUsageRebuilding = errors.New("reference usage needs a site rebuild")

type ReferenceUsageCursor struct {
	ContentID uuid.UUID
	Revision  int64
	Ordinal   int
}

type ReferenceUsageQuery struct {
	Scope       EditorialScope
	Kind, Stage string
	TargetID    uuid.UUID
	After       *ReferenceUsageCursor
	Limit       int
}

type ReferenceUse struct {
	ContentID      uuid.UUID               `json:"content_id"`
	Revision       int64                   `json:"revision"`
	Ordinal        int                     `json:"ordinal"`
	Title          string                  `json:"title"`
	Locale         string                  `json:"locale"`
	Location       string                  `json:"location"`
	FieldKey       string                  `json:"field_key,omitempty"`
	Route          string                  `json:"route,omitempty"`
	Action         string                  `json:"action,omitempty"`
	DueAt          *time.Time              `json:"due_at,omitempty"`
	TargetRevision int64                   `json:"target_revision,omitempty"`
	Section        *ReferenceSectionOrigin `json:"section,omitempty"`
}

// ReferenceSectionOrigin identifies the immutable section revision that owns
// a transitive occurrence, independently of the article where it renders.
type ReferenceSectionOrigin struct {
	ContentID uuid.UUID `json:"content_id"`
	Revision  int64     `json:"revision"`
	BlockID   uuid.UUID `json:"block_id"`
}

func referenceSectionOrigin(path string) *ReferenceSectionOrigin {
	if !strings.HasPrefix(path, "sections/") {
		return nil
	}
	parts := strings.Split(path, "/")
	n := len(parts)
	if n < 6 || parts[n-2] != "blocks" || parts[n-6] != "sections" {
		return nil
	}
	id, idErr := uuid.Parse(parts[n-4])
	block, blockErr := uuid.Parse(parts[n-1])
	revision, revErr := strconv.ParseInt(parts[n-3], 10, 64)
	if idErr != nil || blockErr != nil || revErr != nil || revision < 1 {
		return nil
	}
	return &ReferenceSectionOrigin{ContentID: id, Revision: revision, BlockID: block}
}

// referenceUsageRevision selects the current revision for the content_items i row.
func referenceUsageRevision(stage string) string {
	switch stage {
	case "draft":
		return "i.draft_revision"
	case "public":
		return `(SELECT p.revision FROM published_items p JOIN routes r
			ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
			AND r.normalized_path=p.canonical_path AND r.kind='canonical'
			WHERE p.site_id=i.site_id AND p.content_id=i.content_id AND p.visibility='public')`
	case "scheduled":
		return `(SELECT s.revision FROM publication_schedules s WHERE s.site_id=i.site_id
			AND s.content_id=i.content_id AND s.state='pending')`
	default:
		return ""
	}
}

func referenceUsageSelection(stage string) string {
	if revision := referenceUsageRevision(stage); revision != "" {
		return " AND u.revision=" + revision
	}
	return ""
}

const referenceUsageActiveItem = `content_items i JOIN content_types t
	ON t.site_id=i.site_id AND t.type_id=i.type_id AND t.provisioning_state='active'`

func (s *Store) referenceUsageVisibility(scope EditorialScope, selected, fields string, fieldArgs []any) (string, []any) {
	var filter string
	var args []any
	if scope.ContentID != uuid.Nil {
		// A grant for an individual article does not open its section drafts.
		filter = " AND u.content_id=? AND u.occurrence_path NOT LIKE 'sections/%'"
		args = append(args, s.id(scope.ContentID))
	}
	filter += " AND (SELECT 1 FROM " + referenceUsageActiveItem + `
		WHERE i.site_id=u.site_id AND i.content_id=u.content_id AND i.trashed=FALSE`
	itemFilter, itemArgs := referenceUsageItemScope(scope)
	return filter + itemFilter + selected + fields + ") IS NOT NULL", append(append(args, itemArgs...), fieldArgs...)
}

func referenceUsageItemScope(scope EditorialScope) (string, []any) {
	var filter string
	var args []any
	if scope.Locale != "" {
		filter += " AND i.locale=?"
		args = append(args, scope.Locale)
	}
	if scope.TypeKey != "" {
		filter += " AND t.api_key=?"
		args = append(args, scope.TypeKey)
	}
	return filter, args
}

// Check readiness in the same snapshot as the usage query.
func (s *Store) checkReferenceUsageReady(ctx context.Context, tx *sql.Tx, site uuid.UUID) error {
	var pending bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS(SELECT 1 FROM reference_usage_rebuilds WHERE site_id=?)`),
		s.id(site)).Scan(&pending); err != nil {
		return err
	}
	if pending {
		return ErrReferenceUsageRebuilding
	}
	return nil
}

// ReferenceUsage finds occurrences on the requested revision selection. Read
// grants apply before the limit, and the target-prefixed index drives the scan.
func (s *Store) ReferenceUsage(ctx context.Context, q ReferenceUsageQuery) ([]ReferenceUse, error) {
	selected := referenceUsageSelection(q.Stage)
	if selected == "" || q.Scope.SiteID == uuid.Nil || q.TargetID == uuid.Nil || q.Limit < 1 || q.Limit > 101 ||
		(q.Kind != "media" && q.Kind != "article") {
		return nil, ErrInvalid
	}
	var detailJoin string
	route, action, due := "''", "''", "NULL"
	switch q.Stage {
	case "public":
		detailJoin = " JOIN published_items p ON p.site_id=page.site_id AND p.content_id=page.content_id"
		route = "p.canonical_path"
	case "scheduled":
		detailJoin = " JOIN publication_schedules s ON s.site_id=page.site_id AND s.content_id=page.content_id"
		action, due = "s.action", "s.due_at"
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := s.checkReferenceUsageReady(ctx, tx, q.Scope.SiteID); err != nil {
		return nil, err
	}
	page := `SELECT u.site_id,u.content_id,u.revision,u.ordinal,u.occurrence_path,u.field_key,u.target_revision
		FROM revision_reference_uses u WHERE u.site_id=? AND u.target_kind=? AND u.target_id=?`
	args := []any{s.id(q.Scope.SiteID), q.Kind, s.id(q.TargetID)}
	if after := q.After; after != nil {
		if after.ContentID == uuid.Nil || after.Revision < 1 || after.Ordinal < 0 || after.Ordinal > MaxFieldValues+2001 {
			return nil, ErrInvalid
		}
		id := s.id(after.ContentID)
		if s.engine == PostgreSQL {
			page += " AND (u.content_id,u.revision,u.ordinal)>(?,?,?)"
			args = append(args, id, after.Revision, after.Ordinal)
		} else {
			page += " AND (u.content_id>? OR (u.content_id=? AND (u.revision>? OR (u.revision=? AND u.ordinal>?))))"
			args = append(args, id, id, after.Revision, after.Revision, after.Ordinal)
		}
	}
	fields, fieldArgs, err := s.referenceFieldVisibility(ctx, tx, q.Scope)
	if err != nil {
		return nil, err
	}
	visible, scopeArgs := s.referenceUsageVisibility(q.Scope, selected, fields, fieldArgs)
	page += visible + " ORDER BY u.content_id,u.revision,u.ordinal LIMIT ?"
	args = append(args, scopeArgs...)
	args = append(args, q.Limit)
	query := `SELECT page.content_id,page.revision,page.ordinal,a.title,i.locale,page.occurrence_path,page.field_key,page.target_revision,` +
		route + "," + action + "," + due + " FROM (" + page + `) page
		JOIN content_items i ON i.site_id=page.site_id AND i.content_id=page.content_id
		JOIN article_revisions a ON a.content_id=page.content_id AND a.revision=page.revision` +
		detailJoin + " ORDER BY page.content_id,page.revision,page.ordinal"
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ReferenceUse, 0, q.Limit)
	for rows.Next() {
		var use ReferenceUse
		var scheduled sql.NullTime
		if err := rows.Scan(&use.ContentID, &use.Revision, &use.Ordinal, &use.Title, &use.Locale,
			&use.Location, &use.FieldKey, &use.TargetRevision, &use.Route, &use.Action, &scheduled); err != nil {
			return nil, err
		}
		if scheduled.Valid {
			due := scheduled.Time.UTC()
			use.DueAt = &due
		}
		use.Section = referenceSectionOrigin(use.Location)
		result = append(result, use)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, tx.Commit()
}
