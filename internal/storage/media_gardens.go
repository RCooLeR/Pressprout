package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// resolveMediaGardenTx resolves a garden ID for media or form creation:
// uuid.Nil defaults to the site's main garden (ensuring it exists for bare fixtures);
// a nonzero ID must exist in gardens for this site.
func (s *Store) resolveMediaGardenTx(ctx context.Context, tx *sql.Tx, siteID, gardenID uuid.UUID) (uuid.UUID, error) {
	if gardenID == uuid.Nil {
		return s.ensureMainGardenTx(ctx, tx, siteID, uuid.Nil)
	}
	var exists int
	err := tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM gardens WHERE site_id=? AND garden_id=?`),
		s.id(siteID), s.id(gardenID)).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("%w: garden not found", ErrNotFound)
	}
	if err != nil {
		return uuid.Nil, err
	}
	return gardenID, nil
}

// MediaFileGarden returns the owning garden and sharing flag of a logical media file.
func (s *Store) MediaFileGarden(ctx context.Context, siteID, fileID uuid.UUID) (uuid.UUID, bool, error) {
	if siteID == uuid.Nil || fileID == uuid.Nil {
		return uuid.Nil, false, ErrInvalid
	}
	var gardenID uuid.UUID
	var allGardens bool
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT garden_id,all_gardens FROM private_file_versions v
		WHERE site_id=? AND file_id=?`+newestMediaVersion), s.id(siteID), s.id(fileID)).
		Scan(&gardenID, &allGardens)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, false, ErrNotFound
	}
	return gardenID, allGardens, err
}

// MediaVersionGarden returns the owning garden and sharing flag of a specific media version.
func (s *Store) MediaVersionGarden(ctx context.Context, siteID, versionID uuid.UUID) (uuid.UUID, bool, error) {
	if siteID == uuid.Nil || versionID == uuid.Nil {
		return uuid.Nil, false, ErrInvalid
	}
	var gardenID uuid.UUID
	var allGardens bool
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT garden_id,all_gardens FROM private_file_versions
		WHERE site_id=? AND version_id=?`), s.id(siteID), s.id(versionID)).
		Scan(&gardenID, &allGardens)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, false, ErrNotFound
	}
	return gardenID, allGardens, err
}

// SetMediaFileGardenSharing sets whether all versions of a logical media file are
// shared across every garden on the site.
func (s *Store) SetMediaFileGardenSharing(ctx context.Context, siteID, fileID uuid.UUID, allGardens bool) (uuid.UUID, bool, error) {
	if siteID == uuid.Nil || fileID == uuid.Nil {
		return uuid.Nil, false, ErrInvalid
	}
	var gardenID uuid.UUID
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM private_file_versions v
			WHERE site_id=? AND file_id=?`+newestMediaVersion+` FOR UPDATE`), s.id(siteID), s.id(fileID)).Scan(&gardenID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE private_file_versions SET all_gardens=?
			WHERE site_id=? AND file_id=?`), allGardens, s.id(siteID), s.id(fileID))
		return err
	})
	if err != nil {
		return uuid.Nil, false, err
	}
	return gardenID, allGardens, nil
}

// MoveMediaFileToGarden transfers ownership of all versions of a logical media file
// to another garden on the same site.
func (s *Store) MoveMediaFileToGarden(ctx context.Context, siteID, fileID, targetGardenID uuid.UUID) error {
	if siteID == uuid.Nil || fileID == uuid.Nil || targetGardenID == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if _, err := s.resolveMediaGardenTx(ctx, tx, siteID, targetGardenID); err != nil {
			return err
		}
		var current uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM private_file_versions v
			WHERE site_id=? AND file_id=?`+newestMediaVersion+` FOR UPDATE`), s.id(siteID), s.id(fileID)).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current == targetGardenID {
			return nil
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE private_file_versions SET garden_id=?
			WHERE site_id=? AND file_id=?`), s.id(targetGardenID), s.id(siteID), s.id(fileID))
		return err
	})
}
