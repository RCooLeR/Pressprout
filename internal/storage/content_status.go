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
	Locale            string    `json:"locale"`
	Version           int64     `json:"version"`
	DraftRevision     int64     `json:"draft_revision"`
	Generation        int64     `json:"generation"`
	Trashed           bool      `json:"trashed"`
	PublishedRevision *int64    `json:"published_revision,omitempty"`
	Visibility        *string   `json:"visibility,omitempty"`
	Path              *string   `json:"path,omitempty"`
}

// ContentStatus reads version and publication state in one site-scoped statement.
func (s *Store) ContentStatus(ctx context.Context, siteID, contentID uuid.UUID) (ContentStatus, error) {
	if siteID == uuid.Nil || contentID == uuid.Nil {
		return ContentStatus{}, ErrInvalid
	}
	return s.contentStatus(ctx, s.db, siteID, contentID)
}

func (s *Store) contentStatus(ctx context.Context, q rowQueryer, siteID, contentID uuid.UUID) (ContentStatus, error) {
	const query = `SELECT i.content_id,i.type_id,i.locale,i.concurrency_version,i.draft_revision,i.publication_generation,i.trashed,
		p.revision,p.visibility,p.canonical_path
		FROM content_items i LEFT JOIN published_items p ON p.content_id=i.content_id AND p.site_id=i.site_id
		WHERE i.site_id=? AND i.content_id=?`
	var result ContentStatus
	err := q.QueryRowContext(ctx, s.bind(query), s.id(siteID), s.id(contentID)).
		Scan(&result.ContentID, &result.TypeID, &result.Locale, &result.Version, &result.DraftRevision, &result.Generation, &result.Trashed,
			&result.PublishedRevision, &result.Visibility, &result.Path)
	if errors.Is(err, sql.ErrNoRows) {
		return ContentStatus{}, ErrNotFound
	}
	if err != nil {
		return ContentStatus{}, err
	}
	return result, nil
}
