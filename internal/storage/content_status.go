package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

// ContentStatus describes the current draft and publication pointers for an editor.
type ContentStatus struct {
	ContentID         uuid.UUID `json:"content_id"`
	TypeID            uuid.UUID `json:"type_id"`
	GardenID          uuid.UUID `json:"garden_id,omitempty"`
	OwnerID           uuid.UUID `json:"-"`
	Locale            string    `json:"locale"`
	Version           int64     `json:"version"`
	DraftRevision     int64     `json:"draft_revision"`
	Generation        int64     `json:"generation"`
	Trashed           bool      `json:"trashed"`
	PublishedRevision *int64    `json:"published_revision,omitempty"`
	Visibility        *string   `json:"visibility,omitempty"`
	Path              *string   `json:"path,omitempty"`
	PublicURL         string    `json:"public_url,omitempty"`
	LastPath          string    `json:"last_path,omitempty"`
	LastPathTaken     bool      `json:"last_path_taken,omitempty"`
}

// Target returns the article identity fields used by Access.Item checks.
func (s ContentStatus) Target() Target {
	return TargetFor(s.GardenID, s.Locale, s.TypeID, s.OwnerID)
}

// ContentStatus reads version and publication state in one site-scoped statement.
func (s *Store) ContentStatus(ctx context.Context, siteID, contentID uuid.UUID) (ContentStatus, error) {
	if siteID == uuid.Nil || contentID == uuid.Nil {
		return ContentStatus{}, ErrInvalid
	}
	return s.contentStatus(ctx, s.db, siteID, contentID)
}

func (s *Store) contentStatus(ctx context.Context, q rowQueryer, siteID, contentID uuid.UUID) (ContentStatus, error) {
	const query = `SELECT i.content_id,i.type_id,i.garden_id,i.owner_id,i.locale,i.concurrency_version,i.draft_revision,i.publication_generation,i.trashed,
		p.revision,p.visibility,p.canonical_path,rr.normalized_path,
		CASE WHEN rr.normalized_path IS NOT NULL AND EXISTS (
			SELECT 1 FROM routes r WHERE r.site_id=rr.site_id AND r.host_id=rr.host_id AND r.normalized_path=rr.normalized_path
		) THEN 1 ELSE 0 END
		FROM content_items i
		LEFT JOIN published_items p ON p.content_id=i.content_id AND p.site_id=i.site_id
		LEFT JOIN retained_article_routes rr ON p.content_id IS NULL AND rr.content_id=i.content_id AND rr.site_id=i.site_id AND rr.kind='canonical'
		WHERE i.site_id=? AND i.content_id=?`
	var result ContentStatus
	var lastPath sql.NullString
	var taken int
	err := q.QueryRowContext(ctx, s.bind(query), s.id(siteID), s.id(contentID)).
		Scan(&result.ContentID, &result.TypeID, &result.GardenID, &result.OwnerID, &result.Locale, &result.Version, &result.DraftRevision, &result.Generation, &result.Trashed,
			&result.PublishedRevision, &result.Visibility, &result.Path, &lastPath, &taken)
	if errors.Is(err, sql.ErrNoRows) {
		return ContentStatus{}, ErrNotFound
	}
	if err != nil {
		return ContentStatus{}, err
	}
	result.LastPath = lastPath.String
	result.LastPathTaken = taken != 0
	if result.LastPath != "" && !result.LastPathTaken {
		claimed, err := s.archiveClaimsPathForHost(ctx, q, siteID, result.GardenID, result.LastPath)
		if err != nil {
			return ContentStatus{}, err
		}
		result.LastPathTaken = claimed
	}
	return result, nil
}
