package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
)

type PublicationAccess struct {
	Release OperationRelease
	Status  ContentStatus
	Schema  int64
}
type PublicationOperationResult struct {
	Access   PublicationAccess
	Snapshot Snapshot
	EventID  uuid.UUID
	Revision int64
	Outcome  string
}
type WithdrawalSchedule struct {
	ExpectedGeneration int64 `json:"expected_generation"`
	Cancel             *bool `json:"cancel_schedule"`
}

type PublicationOperationInput struct {
	Schedule         *WithdrawalSchedule
	ContentID        uuid.UUID
	ExpectedVersion  int64
	HostID           uuid.UUID
	Revision         int64
	Path, Visibility string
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
	if status.Trashed || !grant.Allows("content.read_draft", status.Locale) || key.id != uuid.Nil && !key.policy.covers(status) {
		return PublicationAccess{}, time.Time{}, ErrNotFound
	}
	if !grant.Allows("publish", status.Locale) {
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
		if current.TypeID != status.TypeID || current.Locale != status.Locale || current.Trashed {
			return PublicationAccess{}, time.Time{}, ErrNotFound
		}
		status = current
	}
	var schema int64
	err = tx.QueryRowContext(ctx, s.bind("SELECT active_schema_version FROM content_types WHERE site_id=? AND type_id=?"), s.id(a.SiteID), s.id(status.TypeID)).Scan(&schema)
	if err != nil {
		return PublicationAccess{}, time.Time{}, err
	}
	release := OperationRelease{store: s, authority: a, operation: op, grant: grant, key: key, oauth: oauth, correlation: uuid.New(), content: id, typ: status.TypeID, locale: status.Locale}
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
		if current.Release.grant != old.Release.grant || current.Release.key != old.Release.key || current.Release.oauth != old.Release.oauth || current.Release.typ != old.Release.typ || current.Release.locale != old.Release.locale || current.Schema != old.Schema {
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
			if op != "unpublish" || a.Kind != EditorialSession || in.Schedule.ExpectedGeneration < 1 || in.Schedule.Cancel == nil {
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
		snap, err := s.readRevision(ctx, tx, in.ContentID, transition.typeID, transition.draftRevision)
		if err != nil {
			return err
		}
		current, err := s.contentStatus(ctx, tx, a.SiteID, in.ContentID)
		if err != nil {
			return err
		}
		var event uuid.UUID
		var revision int64
		outcome := "content.published"
		if op == "publish" {
			publish := PublishInput{PublicationChange: change, HostID: in.HostID, Revision: in.Revision, Path: in.Path, Visibility: in.Visibility}
			var item PublishedItem
			if err = s.publishLocked(ctx, tx, publish, path, transition, &item, &event); err != nil {
				return err
			}
			if err = s.notifyPublishedTx(ctx, tx, item, actor, false); err != nil {
				return err
			}
			current.PublishedRevision, current.Path, current.Visibility = &item.Revision, &item.Path, &in.Visibility
			current.Generation = item.Generation
			revision = item.Revision
		} else {
			err = tx.QueryRowContext(ctx, s.bind("SELECT revision FROM published_items WHERE site_id=? AND content_id=?"), s.id(a.SiteID), s.id(in.ContentID)).Scan(&revision)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if choice := in.Schedule; choice != nil {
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
			event, err = s.unpublishLocked(ctx, tx, transition, revision)
			if err != nil {
				return err
			}
			outcome = "content.unpublished"
			current.PublishedRevision, current.Path, current.Visibility = nil, nil, nil
			current.Generation++
		}
		current.Version++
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
		result = PublicationOperationResult{Access: access, Snapshot: snap, EventID: event, Revision: revision, Outcome: outcome}
		return nil
	})
	if err != nil {
		return PublicationOperationResult{}, err
	}
	return result, nil
}
