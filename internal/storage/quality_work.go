package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

const qualityWorkLease = 2 * time.Minute

// QualityWork is a leased check of the most recent saved revision. The item
// version captures route changes that may affect relative links during a check.
type QualityWork struct {
	Item         EditorialItem
	SiteID       uuid.UUID
	ActorID      uuid.UUID
	Token        uuid.UUID
	SavedVersion int64
	Attempts     int
}

func (s *Store) enqueueContentQuality(ctx context.Context, tx *sql.Tx, site, content uuid.UUID, revision, version int64) error {
	query := `INSERT INTO content_quality_pending
		(site_id,content_id,saved_revision,saved_version,available_at,attempts)
		VALUES (?,?,?,?,CURRENT_TIMESTAMP(6),0)`
	if s.engine == PostgreSQL {
		query += " ON CONFLICT (site_id,content_id) DO UPDATE SET "
	} else {
		query += " ON DUPLICATE KEY UPDATE "
	}
	query += `saved_revision=?,saved_version=?,available_at=CURRENT_TIMESTAMP(6),attempts=0,lease_token=NULL,lease_actor=NULL`
	_, err := tx.ExecContext(ctx, s.bind(query),
		s.id(site), s.id(content), revision, version, revision, version)
	return err
}

type QualityWorkStatus struct {
	Revision int64  `json:"revision"`
	State    string `json:"state"`
}

// ContentQualityWorkStatus exposes only the queue state of an accessible draft.
func (s *Store) ContentQualityWorkStatus(ctx context.Context, site, actor, content uuid.UUID) (*QualityWorkStatus, error) {
	var status QualityWorkStatus
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.qualityGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		query := `SELECT i.garden_id,i.type_id,i.owner_id,i.locale,q.saved_revision,
			CASE WHEN q.attempts = 0 OR q.available_at <= CURRENT_TIMESTAMP(6) THEN 'queued'
				WHEN q.lease_token IS NOT NULL THEN 'checking' ELSE 'retry' END
			FROM content_items i JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id
			LEFT JOIN content_quality_pending q ON q.site_id=i.site_id AND q.content_id=i.content_id AND q.saved_revision=i.draft_revision
			WHERE i.site_id=? AND i.content_id=? AND i.trashed=FALSE AND t.provisioning_state='active'`
		var gardenID, typeID, ownerID uuid.UUID
		var locale string
		var revision sql.NullInt64
		err = tx.QueryRowContext(ctx, s.bind(query), s.id(site), s.id(content)).Scan(&gardenID, &typeID, &ownerID, &locale, &revision, &status.State)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !grant.Access().Item(CapReadDraft, TargetFor(gardenID, locale, typeID, ownerID)) {
			return ErrQualityForbidden
		}
		status.Revision = revision.Int64
		return nil
	})
	if err != nil || status.Revision == 0 {
		return nil, err
	}
	return &status, nil
}

// ClaimContentQualityWork applies durable draft scopes before selecting a
// ready row. A second process can reclaim expired work after a crash.
func (s *Store) ClaimContentQualityWork(ctx context.Context, site, actor uuid.UUID) (QualityWork, error) {
	if site == uuid.Nil || actor == uuid.Nil {
		return QualityWork{}, ErrInvalid
	}
	var work QualityWork
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.qualityGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		reach := grant.Access().Reach(CapContent)
		if reach.Empty() {
			return ErrQualityForbidden
		}
		if err := s.requireBuiltinModule(ctx, tx, builtinmodules.Quality); err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		query := `SELECT q.content_id,q.saved_version,q.attempts FROM content_quality_pending q
			WHERE q.site_id=? AND q.available_at<=? AND EXISTS (
				SELECT 1 FROM content_items i JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id
				WHERE i.site_id=q.site_id AND i.content_id=q.content_id AND i.draft_revision=q.saved_revision
					AND i.trashed=FALSE AND t.provisioning_state='active'`
		args := []any{s.id(site), now}
		if clause, reachArgs := s.reachWhere(reach, "i"); clause != "" {
			query += " AND " + clause
			args = append(args, reachArgs...)
		}
		query += ") ORDER BY q.available_at,q.content_id LIMIT 1 FOR UPDATE SKIP LOCKED"
		work = QualityWork{SiteID: site, ActorID: actor}
		var id uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind(query), args...).Scan(&id, &work.SavedVersion, &work.Attempts)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var lastPath sql.NullString
		var lastPathTaken int
		err = tx.QueryRowContext(ctx, s.bind(editorialSummarySQL+" WHERE i.site_id=? AND i.content_id=? AND i.trashed=FALSE"),
			s.id(site), s.id(id)).Scan(&work.Item.ContentID, &work.Item.TypeID, &work.Item.GardenID, &work.Item.OwnerID, &work.Item.Locale, &work.Item.Version,
			&work.Item.DraftRevision, &work.Item.Generation, &work.Item.Trashed, &work.Item.PublishedRevision,
			&work.Item.Visibility, &work.Item.Path, &lastPath, &lastPathTaken, &work.Item.TypeKey, &work.Item.Title)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		work.Item.LastPath = lastPath.String
		work.Item.LastPathTaken = lastPathTaken != 0
		if !canEditQuality(grant, TargetFor(work.Item.GardenID, work.Item.Locale, work.Item.TypeID, work.Item.OwnerID)) {
			return ErrQualityForbidden
		}
		work.Token, err = s.newID()
		if err != nil {
			return err
		}
		work.Attempts = min(work.Attempts+1, 16)
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE content_quality_pending SET available_at=?,attempts=?,lease_token=?,lease_actor=?
			WHERE site_id=? AND content_id=?`), now.Add(qualityWorkLease), work.Attempts, s.id(work.Token), s.id(actor), s.id(site), s.id(id))
		return err
	})
	if err != nil {
		return QualityWork{}, err
	}
	return work, nil
}

func qualityRetryDelay(attempts int) time.Duration {
	return min(time.Hour, time.Minute*time.Duration(1<<min(attempts-1, 6)))
}

func (work QualityWork) valid() bool {
	return work.SiteID != uuid.Nil && work.ActorID != uuid.Nil && work.Token != uuid.Nil && work.Item.ContentID != uuid.Nil &&
		work.Item.DraftRevision > 0 && work.Item.Version >= work.SavedVersion && work.SavedVersion > 0 &&
		work.Attempts >= 1 && work.Attempts <= 16
}

// ReconcileContentQualityWork commits the findings and completes or defers the
// live lease together. A result from a superseded lease cannot affect findings.
func (s *Store) ReconcileContentQualityWork(ctx context.Context, work QualityWork, completeRules []string, findings []QualityCandidate, clearedLinks []string, unchecked map[string]bool, retry bool) error {
	if !work.valid() {
		return ErrInvalid
	}
	_, err := s.reconcileContentQuality(ctx, QualityCheck{
		SiteID: work.SiteID, ActorID: work.ActorID, ContentID: work.Item.ContentID, Revision: work.Item.DraftRevision,
		ExpectedVersion: work.Item.Version, CompleteRules: completeRules, Findings: findings, ClearedLinks: clearedLinks, UncheckedOccurrences: unchecked,
	}, &work, retry)
	return err
}

// RetryContentQualityWork defers a check that failed before reconciliation. It
// also returns work whose module was switched off during the check.
func (s *Store) RetryContentQualityWork(ctx context.Context, work QualityWork) error {
	if !work.valid() {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.qualityGrant(ctx, tx, work.SiteID, work.ActorID)
		if err != nil {
			return err
		}
		if !canEditQuality(grant, TargetFor(work.Item.GardenID, work.Item.Locale, work.Item.TypeID, work.Item.OwnerID)) {
			return ErrQualityForbidden
		}
		return s.finishQualityWork(ctx, tx, work, true)
	})
}

func (s *Store) finishQualityWork(ctx context.Context, tx *sql.Tx, work QualityWork, retry bool) error {
	now, err := s.outboxNow(ctx, tx)
	if err != nil {
		return err
	}
	const scope = ` WHERE site_id=? AND content_id=? AND saved_revision=? AND saved_version=?
		AND lease_token=? AND lease_actor=? AND available_at>?`
	query := "DELETE FROM content_quality_pending" + scope
	args := []any{s.id(work.SiteID), s.id(work.Item.ContentID), work.Item.DraftRevision, work.SavedVersion,
		s.id(work.Token), s.id(work.ActorID), now}
	if retry {
		query = "UPDATE content_quality_pending SET available_at=?,lease_token=NULL,lease_actor=NULL" + scope
		args = append([]any{now.Add(qualityRetryDelay(work.Attempts))}, args...)
	}
	result, err := tx.ExecContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	matched, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if matched != 1 {
		return ErrConflict
	}
	return nil
}
