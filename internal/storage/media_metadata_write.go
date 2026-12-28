package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/google/uuid"
)

type OperationMediaMetadataWriteResult struct {
	Texts       MediaTexts
	Description ImageDescription
	Rights      MediaRights
	VersionID   uuid.UUID
	Revision    int64
	Conflict    bool
	Release     OperationRelease
}

// writeMediaMetadata pins current issuing authority and recovery through the native
// parent-version CAS. Only confirmed rollbacks can be retried.
func (s *Store) writeMediaMetadata(ctx context.Context, a OperationAuthority, operation string, version uuid.UUID, textLocale string, apply func(*sql.Tx, uuid.UUID) (OperationMediaMetadataWriteResult, error)) (OperationMediaMetadataWriteResult, error) {
	var result OperationMediaMetadataWriteResult
	var release OperationRelease
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		result = OperationMediaMetadataWriteResult{}
		release = OperationRelease{}
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, operation)
		if err != nil {
			return err
		}
		actor := a.ActorID
		if oauth.grant.id != uuid.Nil {
			actor = oauth.grant.actor
		}
		switch operation {
		case "setMediaTexts":
			canonLocale, lErr := normalizeLocale(textLocale)
			if lErr != nil {
				return ErrInvalid
			}
			var fileGarden uuid.UUID
			err = tx.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM private_file_versions WHERE site_id=? AND version_id=? FOR UPDATE`),
				s.id(a.SiteID), s.id(version)).Scan(&fileGarden)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if !grant.MediaTextsIn(fileGarden, canonLocale) {
				return ErrForbidden
			}
		case "setImageDescription":
			if err := s.authorizeMediaVersionChangeTx(ctx, tx, a.SiteID, version, actor, grant); err != nil {
				return err
			}
		default:
			var fileGarden uuid.UUID
			err = tx.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM private_file_versions WHERE site_id=? AND version_id=? FOR UPDATE`),
				s.id(a.SiteID), s.id(version)).Scan(&fileGarden)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if !grant.Place(CapMedia, PlaceIn(fileGarden)) {
				return ErrForbidden
			}
		}
		release = OperationRelease{store: s, authority: a, operation: operation, access: grant, key: key, oauth: oauth, correlation: uuid.New()}
		result, err = apply(tx, actor)
		if errors.Is(err, ErrConflict) {
			result.Conflict = true
			err = nil
		}
		if err != nil {
			return err
		}
		result.VersionID = version
		if !result.Conflict {
			release.committed = true
			audit := release
			audit.content = version // Audit target only; this site operation is not an article fence.
			if err = s.siteOperationEvent(ctx, tx, audit, "operation_committed", "committed"); err != nil {
				return err
			}
		}
		result.Release = release
		if err = s.provisionPoint("media-metadata:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrWriteOutcomeUnknown) {
			return OperationMediaMetadataWriteResult{}, err
		}
		if release.store == s {
			if fence := s.FenceOperationRelease(ctx, release); fence != nil {
				return OperationMediaMetadataWriteResult{}, fence
			}
		}
		return OperationMediaMetadataWriteResult{}, err
	}
	if result.Release.Committed() {
		if err = s.provisionPoint("media-metadata:committed"); err != nil {
			return OperationMediaMetadataWriteResult{}, fmt.Errorf("%w: %w", ErrWriteOutcomeUnknown, err)
		}
	}
	return result, nil
}

func (s *Store) WriteOperationImageDescription(ctx context.Context, a OperationAuthority, version uuid.UUID, expected int64, description string) (OperationMediaMetadataWriteResult, error) {
	return s.writeMediaMetadata(ctx, a, "setImageDescription", version, "", func(tx *sql.Tx, _ uuid.UUID) (OperationMediaMetadataWriteResult, error) {
		data, err := s.setImageDescriptionTx(ctx, tx, a.SiteID, version, expected, description)
		return OperationMediaMetadataWriteResult{Description: data, Revision: data.Revision}, err
	})
}
func (s *Store) WriteOperationMediaRights(ctx context.Context, a OperationAuthority, version uuid.UUID, expected int64, territory string, terms MediaRightsTerms) (OperationMediaMetadataWriteResult, error) {
	return s.writeMediaMetadata(ctx, a, "saveMediaRights", version, "", func(tx *sql.Tx, actor uuid.UUID) (OperationMediaMetadataWriteResult, error) {
		data, err := s.saveMediaVersionRightsTx(ctx, tx, SaveMediaRightsInput{SiteID: a.SiteID, VersionID: version, ActorID: actor, ExpectedRevision: expected, Territory: territory, MediaRightsTerms: terms})
		return OperationMediaMetadataWriteResult{Rights: data, Revision: data.Revision}, err
	})
}
