package storage

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// MediaVersion contains immutable version metadata without grant material.
type MediaVersion struct {
	PrivateFileVersion
	CreatedAt         time.Time `json:"created_at"`
	Editorial         bool      `json:"editorial"`
	FeaturedRendition bool      `json:"featured_rendition"`
	InlineRendition   bool      `json:"inline_rendition"`
	PublicVideo       bool      `json:"public_video"`
}

// VerifyMediaVersions checks the import's immutable versions in bounded
// indexed queries. Several WordPress attachments may reference the same file.
func (s *Store) VerifyMediaVersions(ctx context.Context, siteID uuid.UUID, versions []uuid.UUID) error {
	if siteID == uuid.Nil {
		return ErrInvalid
	}
	unique := make(map[uuid.UUID]struct{}, len(versions))
	for _, id := range versions {
		if id == uuid.Nil {
			return ErrInvalid
		}
		unique[id] = struct{}{}
	}
	for batch := range slices.Chunk(slices.Collect(maps.Keys(unique)), 256) {
		args := make([]any, 1, len(batch)+1)
		args[0] = s.id(siteID)
		for _, id := range batch {
			args = append(args, s.id(id))
		}
		query := "SELECT COUNT(*) FROM private_file_versions WHERE site_id=? AND version_id IN (" + strings.Repeat("?,", len(batch)-1) + "?)"
		var found int
		if err := s.db.QueryRowContext(ctx, s.bind(query), args...).Scan(&found); err != nil {
			return err
		}
		if found != len(batch) {
			return ErrNotFound
		}
	}
	return nil
}

// MediaFileExists checks a logical file within the explicit site.
func (s *Store) MediaFileExists(ctx context.Context, siteID, fileID uuid.UUID) error {
	if siteID == uuid.Nil || fileID == uuid.Nil {
		return ErrInvalid
	}
	var found int
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT 1 FROM private_file_versions
		WHERE site_id=? AND file_id=? LIMIT 1`), s.id(siteID), s.id(fileID)).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// MediaVersions pages immutable versions in descending ID order. A logical
// file's versions share its file ID. The site filter is always applied in SQL.
func (s *Store) MediaVersions(ctx context.Context, siteID, fileID, before uuid.UUID, limit int) ([]MediaVersion, error) {
	if siteID == uuid.Nil || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	query := `SELECT version_id,file_id,checksum,byte_length,detected_type,display_name,garden_id,all_gardens,uploaded_by,created_at,editorial,
		EXISTS (SELECT 1 FROM public_featured_media f WHERE f.site_id=v.site_id AND f.version_id=v.version_id),
		EXISTS (SELECT 1 FROM public_inline_media f WHERE f.site_id=v.site_id AND f.version_id=v.version_id),
		EXISTS (SELECT 1 FROM public_video_media p WHERE p.site_id=v.site_id AND p.version_id=v.version_id)
		FROM private_file_versions v WHERE site_id=?`
	args := []any{s.id(siteID)}
	if fileID != uuid.Nil {
		query += " AND file_id=?"
		args = append(args, s.id(fileID))
	}
	if before != uuid.Nil {
		query += " AND version_id<?"
		args = append(args, s.id(before))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY version_id DESC LIMIT ?"), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]MediaVersion, 0, limit)
	for rows.Next() {
		var item MediaVersion
		var uploadedBy uuid.NullUUID
		err = rows.Scan(&item.ID, &item.FileID, &item.Checksum, &item.Size, &item.ContentType, &item.Name, &item.GardenID, &item.AllGardens, &uploadedBy, &item.CreatedAt,
			&item.Editorial, &item.FeaturedRendition, &item.InlineRendition, &item.PublicVideo)
		if err != nil {
			return nil, err
		}
		item.UploadedBy = uploadedBy.UUID
		item.CreatedAt = item.CreatedAt.UTC()
		items = append(items, item)
	}
	return items, rows.Err()
}
