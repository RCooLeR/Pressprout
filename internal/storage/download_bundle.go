package storage

import (
	"context"
	"strings"

	"github.com/google/uuid"
)

// DownloadBundleFiles resolves the whole selection in one site-scoped query.
// A missing member fails the operation before a caller opens any private blob.
func (s *Store) DownloadBundleFiles(ctx context.Context, site uuid.UUID, ids []uuid.UUID) ([]PrivateFileVersion, error) {
	if site == uuid.Nil || len(ids) < 2 || len(ids) > s.Limits().MaxDownloadPackageFiles {
		return nil, ErrInvalid
	}
	positions := make(map[uuid.UUID]int, len(ids))
	args := []any{s.id(site)}
	for i, id := range ids {
		if _, duplicate := positions[id]; duplicate || id == uuid.Nil {
			return nil, ErrInvalid
		}
		positions[id] = i
		args = append(args, s.id(id))
	}
	query := `SELECT version_id,display_name,checksum,byte_length FROM private_file_versions
		WHERE site_id=? AND version_id IN (` + strings.Repeat("?,", len(ids)-1) + "?)"
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]PrivateFileVersion, len(ids))
	found := 0
	for rows.Next() {
		var file PrivateFileVersion
		if err := rows.Scan(&file.ID, &file.Name, &file.Checksum, &file.Size); err != nil {
			return nil, err
		}
		result[positions[file.ID]] = file
		found++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if found != len(ids) {
		return nil, ErrNotFound
	}
	return result, nil
}
