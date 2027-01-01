package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

const republishSchemaBatchSize = 32

// RepublishSchemaInput selects the content type whose outdated live publications
// should be re-saved and republished under the active schema version.
type RepublishSchemaInput struct {
	SiteID  uuid.UUID `json:"site_id"`
	TypeID  uuid.UUID `json:"type_id"`
	ActorID uuid.UUID `json:"actor_id"`
	DryRun  bool      `json:"dry_run,omitempty"`
	// PreserveUpdatedAt keeps each item's existing published updated_at
	// timestamp instead of stamping the current time on schema-only republishes.
	PreserveUpdatedAt bool `json:"preserve_updated_at,omitempty"`
	// Limit optionally caps the number of outdated published items inspected (0 = all).
	Limit int `json:"limit,omitempty"`
}

// RepublishSchemaFailure records an eligible item that could not be republished
// without aborting the rest of the bulk operation.
type RepublishSchemaFailure struct {
	ContentID uuid.UUID `json:"content_id"`
	Reason    string    `json:"reason"`
}

// RepublishSchemaResult summarizes a dry-run or applied bulk schema republish.
type RepublishSchemaResult struct {
	ActiveSchemaVersion       int64                    `json:"active_schema_version"`
	OutdatedCount             int                      `json:"outdated_count"`
	EligibleCount             int                      `json:"eligible_count"`
	RepublishedCount          int                      `json:"republished_count"`
	SkippedUnpublishedChanges int                      `json:"skipped_unpublished_changes"`
	SkippedFailed             int                      `json:"skipped_failed,omitempty"`
	RepublishedIDs            []uuid.UUID              `json:"republished_ids,omitempty"`
	Failures                  []RepublishSchemaFailure `json:"failures,omitempty"`
}

var (
	errSkipUnpublishedChanges = errors.New("item has unpublished draft changes")
	errSkipNotOutdated        = errors.New("item is no longer outdated or published")
)

type outdatedPublishedCandidate struct {
	contentID         uuid.UUID
	publishedRevision int64
	draftRevision     int64
	trashed           bool
}

// RepublishOutdatedSchema finds live published items of (SiteID, TypeID) whose
// published revision uses an older schema version than the active schema.
//
// Items with unpublished draft changes (draft_revision != published_revision)
// are ALWAYS skipped so work in progress is never published accidentally.
// When DryRun is false, each eligible item is atomically re-saved onto the
// active schema and republished at its exact existing host, canonical path, and
// visibility.
func (s *Store) RepublishOutdatedSchema(ctx context.Context, in RepublishSchemaInput) (RepublishSchemaResult, error) {
	if in.SiteID == uuid.Nil || in.TypeID == uuid.Nil || in.Limit < 0 {
		return RepublishSchemaResult{}, ErrInvalid
	}
	if !in.DryRun && in.ActorID == uuid.Nil {
		return RepublishSchemaResult{}, ErrInvalid
	}
	if err := s.CheckSchema(ctx); err != nil {
		return RepublishSchemaResult{}, err
	}
	status, err := s.TypeSchemaStatus(ctx, in.SiteID, in.TypeID)
	if err != nil {
		return RepublishSchemaResult{}, err
	}
	if status.Update != nil {
		return RepublishSchemaResult{}, fmt.Errorf("%w: schema update is in progress", ErrConflict)
	}
	result := RepublishSchemaResult{ActiveSchemaVersion: status.Version}

	var cursor uuid.NullUUID
	remaining := in.Limit
	for {
		batchLimit := republishSchemaBatchSize
		if in.Limit > 0 {
			if remaining <= 0 {
				break
			}
			if remaining < batchLimit {
				batchLimit = remaining
			}
		}
		candidates, err := s.outdatedPublishedBatch(ctx, in.SiteID, in.TypeID, status.Version, cursor, batchLimit)
		if err != nil {
			return result, err
		}
		if len(candidates) == 0 {
			break
		}
		cursor = uuid.NullUUID{UUID: candidates[len(candidates)-1].contentID, Valid: true}
		if in.Limit > 0 {
			remaining -= len(candidates)
		}
		for _, item := range candidates {
			if item.trashed {
				continue
			}
			result.OutdatedCount++
			if item.draftRevision != item.publishedRevision {
				result.SkippedUnpublishedChanges++
				continue
			}
			if in.DryRun {
				result.EligibleCount++
				continue
			}
			err := s.republishOutdatedItem(ctx, in.SiteID, in.TypeID, in.ActorID, item.contentID, in.PreserveUpdatedAt)
			switch {
			case err == nil:
				result.EligibleCount++
				result.RepublishedCount++
				result.RepublishedIDs = append(result.RepublishedIDs, item.contentID)
			case errors.Is(err, errSkipUnpublishedChanges):
				result.SkippedUnpublishedChanges++
			case errors.Is(err, errSkipNotOutdated):
				result.OutdatedCount--
			case errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict) || errors.Is(err, ErrForbidden) || errors.Is(err, ErrReviewRequired) || errors.Is(err, ErrReservedPath):
				result.EligibleCount++
				result.SkippedFailed++
				result.Failures = append(result.Failures, RepublishSchemaFailure{
					ContentID: item.contentID,
					Reason:    err.Error(),
				})
			default:
				return result, err
			}
		}
		if len(candidates) < batchLimit {
			break
		}
	}
	return result, nil
}

func (s *Store) outdatedPublishedBatch(ctx context.Context, siteID, typeID uuid.UUID, activeVersion int64, cursor uuid.NullUUID, limit int) ([]outdatedPublishedCandidate, error) {
	query := `SELECT p.content_id, p.revision, i.draft_revision, i.trashed
		FROM published_items p
		JOIN content_items i ON i.site_id=p.site_id AND i.content_id=p.content_id
		JOIN article_revisions a ON a.content_id=p.content_id AND a.revision=p.revision
		WHERE p.site_id=? AND p.type_id=? AND a.schema_version<?`
	args := []any{s.id(siteID), s.id(typeID), activeVersion}
	if cursor.Valid {
		query += " AND p.content_id>?"
		args = append(args, s.id(cursor.UUID))
	}
	query += " ORDER BY p.content_id LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]outdatedPublishedCandidate, 0, limit)
	for rows.Next() {
		var c outdatedPublishedCandidate
		if err := rows.Scan(&c.contentID, &c.publishedRevision, &c.draftRevision, &c.trashed); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) republishOutdatedItem(ctx context.Context, siteID, typeID, actorID, contentID uuid.UUID, preserveUpdatedAt bool) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		t, err := s.lockPublicationVersion(ctx, tx, PublicationChange{
			SiteID:    siteID,
			ContentID: contentID,
			ActorID:   actorID,
		}, true)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return errSkipNotOutdated
			}
			return err
		}
		if t.trashed || t.typeID != typeID {
			return errSkipNotOutdated
		}
		var pubRevision, pubSchemaVersion int64
		var hostID uuid.UUID
		var canonicalPath, visibility string
		var pubUpdatedAt time.Time
		err = tx.QueryRowContext(ctx, s.bind(`SELECT p.revision, p.host_id, p.canonical_path, p.visibility, a.schema_version, COALESCE(p.updated_at, p.published_at)
			FROM published_items p
			JOIN article_revisions a ON a.content_id=p.content_id AND a.revision=p.revision
			WHERE p.site_id=? AND p.content_id=?`), s.id(siteID), s.id(contentID)).
			Scan(&pubRevision, &hostID, &canonicalPath, &visibility, &pubSchemaVersion, &pubUpdatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return errSkipNotOutdated
		}
		if err != nil {
			return err
		}
		if pubSchemaVersion >= t.schemaVersion {
			return errSkipNotOutdated
		}
		// Never publish over an item that has unpublished draft edits.
		if t.draftRevision != pubRevision {
			return errSkipUnpublishedChanges
		}

		snapshot, err := s.readRevision(ctx, tx, contentID, typeID, pubRevision)
		if err != nil {
			return err
		}
		body, err := s.replayRevisionBody(ctx, tx, siteID, snapshot)
		if err != nil {
			return err
		}
		snapshot.TermIDs, _, err = s.localizedTerms(ctx, tx, siteID, t.locale, snapshot.TermIDs)
		if err != nil {
			return err
		}
		if snapshot.TermIDs == nil {
			snapshot.TermIDs = []uuid.UUID{}
		}
		featuredImage := uuid.Nil
		if snapshot.FeaturedImageVersionID != nil {
			featuredImage = *snapshot.FeaturedImageVersionID
			if err := s.checkDraftMediaTargets(ctx, tx, siteID, true, map[uuid.UUID]bool{featuredImage: true}); err != nil {
				return err
			}
		}
		snap, err := s.saveDraftWithEdition(ctx, tx, SaveDraftInput{
			ContentID:               contentID,
			TypeID:                  typeID,
			EditorID:                actorID,
			ExpectedVersion:         t.ExpectedVersion,
			Title:                   snapshot.Title,
			Slug:                    snapshot.Slug,
			LayoutKey:               &snapshot.LayoutKey,
			Values:                  snapshot.Values,
			TermIDs:                 snapshot.TermIDs,
			FeaturedImageVersionID:  &featuredImage,
			attribution:             &snapshot.Attribution,
			restoredModuleOverrides: snapshot.ModuleOverrides,
		}, body, snapshot.SharedEditionID, true)
		if err != nil {
			return err
		}
		pubIn := PublishInput{
			PublicationChange: PublicationChange{
				SiteID:          siteID,
				ContentID:       contentID,
				ActorID:         actorID,
				ExpectedVersion: snap.Version,
			},
			HostID:     hostID,
			Revision:   snap.Revision,
			Path:       canonicalPath,
			Visibility: visibility,
		}
		if preserveUpdatedAt {
			pubIn.UpdatedAt = pubUpdatedAt.UTC()
			t.preserveUpdatedAt = true
		}
		t.PublicationChange = pubIn.PublicationChange
		t.draftRevision = snap.Revision
		var published PublishedItem
		var eventID uuid.UUID
		if err := s.publishLocked(ctx, tx, pubIn, canonicalPath, t, &published, &eventID); err != nil {
			return err
		}
		return s.notifyPublishedTx(ctx, tx, published, actorID, false)
	})
}
