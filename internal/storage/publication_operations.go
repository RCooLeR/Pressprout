package storage

import (
	"context"
	"database/sql"
	"math"
	"time"

	"github.com/RCooLeR/Pressprout/internal/password"
	"github.com/google/uuid"
)

type PublicationAccess struct {
	Release OperationRelease
	Status  ContentStatus
	Schema  int64
}
type PublicationOperationResult struct {
	Access         PublicationAccess
	Snapshot       Snapshot
	RetainedFields []FieldDefinition
	ActiveFields   []FieldDefinition
	EventID        uuid.UUID
	Revision       int64
	Outcome        string
	// Unprepared lists the pictures that the published page does not show.
	Unprepared []UnpreparedPicture
}
type WithdrawalSchedule struct {
	DraftScheduleGeneration *int64 `json:"draft_schedule_generation"`
	ExpectedGeneration      int64  `json:"expected_generation"`
	Cancel                  *bool  `json:"cancel_schedule"`
}

type PublicationOperationInput struct {
	Schedule         *WithdrawalSchedule
	ContentID        uuid.UUID
	ExpectedVersion  int64
	HostID           uuid.UUID
	Revision         int64
	Path, Visibility string
	FirstPublishedAt *time.Time
	PasswordVerifier string
}

func (s *Store) lockPublicationAccess(ctx context.Context, tx *sql.Tx, a OperationAuthority, op string, id uuid.UUID, lockItem bool) (PublicationAccess, time.Time, error) {
	if op != "publish" && op != "unpublish" && op != "getSchedule" && op != "schedule" && op != "cancelSchedule" || id == uuid.Nil {
		return PublicationAccess{}, time.Time{}, ErrEditorialCredentials
	}
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, op)
	if err != nil {
		return PublicationAccess{}, time.Time{}, err
	}
	status, err := s.contentStatus(ctx, tx, a.SiteID, id)
	if err != nil {
		return PublicationAccess{}, time.Time{}, err
	}
	if status.Trashed || !grant.Item(CapReadDraft, status.Target()) || key.id != uuid.Nil && !key.policy.covers(status) {
		return PublicationAccess{}, time.Time{}, ErrNotFound
	}
	if !grant.Item(CapPublish, status.Target()) {
		return PublicationAccess{}, time.Time{}, ErrForbidden
	}
	if err = s.lockActiveDraftType(ctx, tx, a.SiteID, status.TypeID); err != nil {
		return PublicationAccess{}, time.Time{}, err
	}
	if lockItem {
		if err = s.lockEditorialItem(ctx, tx, a.SiteID, id); err != nil {
			return PublicationAccess{}, time.Time{}, err
		}
		current, e := s.contentStatus(ctx, tx, a.SiteID, id)
		if e != nil {
			return PublicationAccess{}, time.Time{}, e
		}
		if current.TypeID != status.TypeID || current.Locale != status.Locale || current.GardenID != status.GardenID || current.OwnerID != status.OwnerID || current.Trashed {
			return PublicationAccess{}, time.Time{}, ErrNotFound
		}
		status = current
	}
	var schema int64
	err = tx.QueryRowContext(ctx, s.bind("SELECT active_schema_version FROM content_types WHERE site_id=? AND type_id=?"), s.id(a.SiteID), s.id(status.TypeID)).Scan(&schema)
	if err != nil {
		return PublicationAccess{}, time.Time{}, err
	}
	release := OperationRelease{store: s, authority: a, operation: op, access: grant, key: key, oauth: oauth, correlation: uuid.New(), content: id, typ: status.TypeID, locale: status.Locale}
	return PublicationAccess{Release: release, Status: status, Schema: schema}, expiry, nil
}
func (s *Store) PreparePublicationOperation(ctx context.Context, a OperationAuthority, op string, id uuid.UUID) (PublicationAccess, error) {
	var result PublicationAccess
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var expiry time.Time
		var err error
		result, expiry, err = s.lockPublicationAccess(ctx, tx, a, op, id, true)
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, result.Release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return PublicationAccess{}, err
	}
	return result, nil
}
func (s *Store) FencePublicationRelease(ctx context.Context, old PublicationAccess) error {
	if old.Release.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		current, expiry, err := s.lockPublicationAccess(ctx, tx, old.Release.authority, old.Release.operation, old.Release.content, true)
		if err != nil {
			return err
		}
		if !current.Release.access.Equal(old.Release.access) || current.Release.key != old.Release.key || current.Release.oauth != old.Release.oauth || current.Release.typ != old.Release.typ || current.Release.locale != old.Release.locale || current.Schema != old.Schema {
			return ErrEditorialCredentials
		}
		if err = s.siteOperationEvent(ctx, tx, old.Release, "release_authorized", "authorized"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}
func (s *Store) WritePublicationOperation(ctx context.Context, a OperationAuthority, op string, in PublicationOperationInput) (PublicationOperationResult, error) {
	if in.ContentID == uuid.Nil || in.ExpectedVersion < 1 {
		return PublicationOperationResult{}, ErrInvalid
	}
	var path string
	var err error
	if op == "publish" {
		if in.PasswordVerifier != "" && (in.Visibility != "private" || !password.ValidVerifier(in.PasswordVerifier)) {
			return PublicationOperationResult{}, ErrInvalid
		}
		path, err = normalizedPublishPath(PublishInput{PublicationChange: PublicationChange{SiteID: a.SiteID, ContentID: in.ContentID, ExpectedVersion: in.ExpectedVersion}, HostID: in.HostID, Revision: in.Revision, Path: in.Path, Visibility: in.Visibility})
		if err != nil {
			return PublicationOperationResult{}, err
		}
	} else if op != "unpublish" {
		return PublicationOperationResult{}, ErrInvalid
	}
	var result PublicationOperationResult
	err = s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		result = PublicationOperationResult{}
		var pending PublicationSchedule
		if in.Schedule != nil {
			if op != "unpublish" || a.Kind != EditorialSession {
				return ErrInvalid
			}
			if draft := in.Schedule.DraftScheduleGeneration; draft != nil {
				if *draft < 0 || in.Schedule.Cancel != nil || in.Schedule.ExpectedGeneration != 0 {
					return ErrInvalid
				}
			} else if in.Schedule.ExpectedGeneration < 1 || in.Schedule.Cancel == nil {
				return ErrInvalid
			}
			pending, err = s.scheduleBase(ctx, tx, a.SiteID, in.ContentID)
			if err != nil {
				return err
			}
		}
		access, expiry, err := s.lockPublicationAccess(ctx, tx, a, op, in.ContentID, false)
		if err != nil {
			return err
		}
		actor := a.ActorID
		if a.Kind == EditorialOAuth {
			actor = access.Release.oauth.grant.actor
		}
		change := PublicationChange{SiteID: a.SiteID, ContentID: in.ContentID, ActorID: actor, ExpectedVersion: in.ExpectedVersion}
		transition, err := s.lockPublication(ctx, tx, change)
		if err != nil {
			return err
		}
		if transition.typeID != access.Status.TypeID || transition.locale != access.Status.Locale || transition.schemaVersion != access.Schema {
			return ErrConflict
		}
		snap, retained, err := s.readRevisionWithSchema(ctx, tx, in.ContentID, transition.typeID, transition.draftRevision)
		if err != nil {
			return err
		}
		active := retained
		if snap.SchemaVersion != transition.schemaVersion {
			active, err = s.retainedSchema(ctx, tx, transition.typeID, transition.schemaVersion)
			if err != nil {
				return err
			}
		}
		current, err := s.contentStatus(ctx, tx, a.SiteID, in.ContentID)
		if err != nil {
			return err
		}
		var event uuid.UUID
		var revision int64
		var unprepared []UnpreparedPicture
		outcome := "content.published"
		if op == "publish" {
			publish := PublishInput{PublicationChange: change, HostID: in.HostID, Revision: in.Revision, Path: in.Path, Visibility: in.Visibility}
			if in.FirstPublishedAt != nil {
				if !access.Release.access.Site(CapSettings) {
					return &CapabilityError{CapSettings, "Setting the date of first publication"}
				}
				if transition.originalPublishedAt.Valid {
					return ErrConflict
				}
				publish.PublishedAt = in.FirstPublishedAt.UTC()
			}
			var item PublishedItem
			var preloaded *preloadedRevision
			if in.Revision == transition.draftRevision {
				preloaded = &preloadedRevision{revision: transition.draftRevision, snap: snap, retained: retained, active: active}
			}
			if err = s.publishLockedWithPreload(ctx, tx, publish, path, transition, preloaded, &item, &event); err != nil {
				return err
			}
			if in.PasswordVerifier != "" {
				if _, gen, err := s.replaceArticlePassword(ctx, tx, change, in.PasswordVerifier); err != nil {
					return err
				} else if gen > 0 {
					pwTarget := transition
					pwTarget.generation = gen
					if err = s.recordPublicationAudit(ctx, tx, pwTarget, item.Revision, "content.article_password_set", s.now().UTC()); err != nil {
						return err
					}
				}
			}
			if err = s.notifyPublishedTx(ctx, tx, item, actor, false); err != nil {
				return err
			}
			if unprepared, err = s.unpreparedPicturesForActor(ctx, tx, a.SiteID, in.ContentID, actor, in.Revision, access.Release.access); err != nil {
				return err
			}
			current.PublishedRevision, current.Path, current.Visibility = &item.Revision, &item.Path, &in.Visibility
			current.LastPath, current.LastPathTaken = "", false
			current.Generation = item.Generation
			revision = item.Revision
			current.Version++
		} else {
			if choice := in.Schedule; choice != nil && choice.DraftScheduleGeneration != nil {
				if err = s.cancelDraftSchedule(ctx, tx, change, pending, *choice.DraftScheduleGeneration); err != nil {
					return err
				}
			} else if current.PublishedRevision == nil {
				return ErrNotFound
			} else if choice := in.Schedule; choice != nil {
				if pending.State != "pending" || pending.Action != "publish" || pending.Generation != choice.ExpectedGeneration {
					return ErrConflict
				}
				if *choice.Cancel {
					if _, err := s.cancelScheduleLocked(ctx, tx, pending, choice.ExpectedGeneration); err != nil {
						return err
					}
				} else {
					if pending.Generation >= math.MaxInt64-2 || !pending.DueAt.After(s.now()) {
						return ErrConflict
					}
					pending.Generation++
					pending.ExpectedPublicationGeneration = transition.generation
					if err := s.recordScheduleOutcome(ctx, tx, pending); err != nil {
						return err
					}
				}
			}
			if current.PublishedRevision != nil {
				revision = *current.PublishedRevision
				event, err = s.unpublishLocked(ctx, tx, transition, revision)
				if err != nil {
					return err
				}
				current, err = s.contentStatus(ctx, tx, a.SiteID, in.ContentID)
				if err != nil {
					return err
				}
			}
			outcome = "content.unpublished"
		}
		access.Status = current
		access.Release.committed = true
		if err = s.siteOperationEvent(ctx, tx, access.Release, "operation_committed", "committed"); err != nil {
			return err
		}
		if err = s.provisionPoint("publication-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		result = PublicationOperationResult{Access: access, Snapshot: snap, RetainedFields: retained, ActiveFields: active, EventID: event, Revision: revision, Outcome: outcome, Unprepared: unprepared}
		return nil
	})
	if err != nil {
		return PublicationOperationResult{}, err
	}
	return result, nil
}

// cancelDraftSchedule runs under the item lock after the schedule lock attempt.
// A first schedule can win the item lock after a miss. Recheck without taking
// a schedule lock in reverse order.
func (s *Store) cancelDraftSchedule(ctx context.Context, tx *sql.Tx, change PublicationChange, pending PublicationSchedule, expected int64) error {
	if expected > 0 {
		_, err := s.cancelScheduleLocked(ctx, tx, pending, expected)
		return err
	}
	if pending.State == "pending" {
		return ErrConflict
	}
	if pending.ID == uuid.Nil {
		var exists bool
		err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM publication_schedules WHERE site_id=? AND content_id=? AND state='pending')"),
			s.id(change.SiteID), s.id(change.ContentID)).Scan(&exists)
		if err != nil {
			return err
		}
		if exists {
			return ErrConflict
		}
	}
	return nil
}
