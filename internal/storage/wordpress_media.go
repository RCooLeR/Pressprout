package storage

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/google/uuid"
)

// WordPressAttachment finds the recorded private version for an attachment.
// An attachment with no registered version returns ErrNotFound.
func (s *Store) WordPressAttachment(ctx context.Context, siteID uuid.UUID, sourceKey string, externalID int64) (PrivateFileVersion, error) {
	if siteID == uuid.Nil || !wordpressSourceKey.MatchString(sourceKey) || externalID < 1 {
		return PrivateFileVersion{}, ErrInvalid
	}
	fileID, versionID := wordpressAttachmentIDs(siteID, sourceKey, externalID)
	return s.wordpressAttachment(ctx, siteID, fileID, versionID)
}

func wordpressAttachmentIDs(siteID uuid.UUID, sourceKey string, externalID int64) (uuid.UUID, uuid.UUID) {
	fileID := uuid.NewSHA1(siteID, []byte("pressprout:wordpress-attachment:"+sourceKey+":"+strconv.FormatInt(externalID, 10)))
	return fileID, uuid.NewSHA1(fileID, []byte("pressprout:wordpress-attachment-version"))
}

// RegisterWordPressAttachment binds a completed private blob to an attachment
// identity. The boolean reports whether this call created the version.
func (s *Store) RegisterWordPressAttachment(ctx context.Context, siteID uuid.UUID, sourceKey string, externalID int64, file PrivateFileVersion) (PrivateFileVersion, bool, error) {
	if !wordpressSourceKey.MatchString(sourceKey) || externalID < 1 || file.FileID != uuid.Nil || !validPrivateFileVersion(siteID, file) {
		return PrivateFileVersion{}, false, ErrInvalid
	}
	file.FileID, file.ID = wordpressAttachmentIDs(siteID, sourceKey, externalID)
	gardenID, err := s.insertPrivateFileVersion(ctx, siteID, file)
	if err == nil {
		file.GardenID = gardenID
		return file, true, nil
	}
	if !uniqueViolation(err) {
		return PrivateFileVersion{}, false, err
	}

	// The unique key arbitrates concurrent inserts. Compare the committed
	// immutable metadata in Go to avoid database collation differences.
	existing, err := s.wordpressAttachment(ctx, siteID, file.FileID, file.ID)
	if errors.Is(err, ErrNotFound) {
		return PrivateFileVersion{}, false, ErrConflict
	}
	if err != nil {
		return PrivateFileVersion{}, false, err
	}
	if existing.FileID != file.FileID || existing.Checksum != file.Checksum || existing.Size != file.Size ||
		existing.ContentType != file.ContentType || existing.Name != file.Name ||
		(file.GardenID != uuid.Nil && existing.GardenID != file.GardenID) {
		return PrivateFileVersion{}, false, ErrConflict
	}
	return existing, false, nil
}

func (s *Store) wordpressAttachment(ctx context.Context, siteID, fileID, versionID uuid.UUID) (PrivateFileVersion, error) {
	existing := PrivateFileVersion{ID: versionID}
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT file_id,checksum,byte_length,detected_type,display_name,garden_id,all_gardens
		FROM private_file_versions WHERE site_id=? AND version_id=?`), s.id(siteID), s.id(versionID)).
		Scan(&existing.FileID, &existing.Checksum, &existing.Size, &existing.ContentType, &existing.Name, &existing.GardenID, &existing.AllGardens)
	if errors.Is(err, sql.ErrNoRows) {
		return PrivateFileVersion{}, ErrNotFound
	}
	if err != nil {
		return PrivateFileVersion{}, err
	}
	if existing.FileID != fileID {
		return PrivateFileVersion{}, ErrConflict
	}
	return existing, nil
}
