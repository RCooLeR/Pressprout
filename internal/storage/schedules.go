package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"
	_ "time/tzdata" // Operator-selected zones must work in the minimal runtime image.

	"github.com/google/uuid"
)

// ErrScheduleForbidden indicates the actor lacks publication authority.
var ErrScheduleForbidden = errors.New("publication schedule is forbidden")

// ScheduleInput pins a publish operation and its intended instant and display zone.
// ExpectedGeneration is zero only when this item has never had a schedule.
type ScheduleInput struct {
	PublishInput
	DueAt                         time.Time  `json:"due_at"`
	EndAt                         *time.Time `json:"end_at,omitempty"`
	Timezone                      string     `json:"timezone"`
	Action                        string     `json:"action,omitempty"`
	ExpectedGeneration            int64      `json:"expected_generation"`
	ExpectedPublicRevision        int64      `json:"expected_public_revision,omitempty"`
	ExpectedPublicationGeneration int64      `json:"expected_publication_generation,omitempty"`
	campaignLaunch                bool
	implicitAction                bool
}

// PublicationSchedule is an item's current scheduled intent or recorded outcome.
type PublicationSchedule struct {
	ID                            uuid.UUID  `json:"schedule_id"`
	SiteID                        uuid.UUID  `json:"site_id"`
	ContentID                     uuid.UUID  `json:"content_id"`
	ActorID                       uuid.UUID  `json:"actor_id"`
	HostID                        uuid.UUID  `json:"host_id"`
	Locale                        string     `json:"locale"`
	Revision                      int64      `json:"revision"`
	Path                          string     `json:"path"`
	Visibility                    string     `json:"visibility"`
	DueAt                         time.Time  `json:"due_at"`
	Timezone                      string     `json:"timezone"`
	Generation                    int64      `json:"generation"`
	State                         string     `json:"state"`
	FailureReason                 string     `json:"failure_reason,omitempty"`
	PublicationGeneration         int64      `json:"publication_generation,omitempty"`
	PublicationEventID            *uuid.UUID `json:"publication_event_id,omitempty"`
	Action                        string     `json:"action"`
	ExpectedPublicRevision        int64      `json:"expected_public_revision,omitempty"`
	ExpectedPublicationGeneration int64      `json:"expected_publication_generation,omitempty"`
	EndAt                         *time.Time `json:"end_at,omitempty"`
	WindowStartedAt               *time.Time `json:"window_started_at,omitempty"`
	WindowPublicationEventID      *uuid.UUID `json:"window_publication_event_id,omitempty"`
	campaignLaunch                bool
	// Warnings name problems found when the schedule was saved, such as
	// ScheduleCoverNotPrepared and SchedulePicturesNotPrepared. They are not stored.
	Warnings []string `json:"warnings,omitempty"`
}

const scheduleColumns = `schedule_id,site_id,content_id,actor_id,host_id,locale,revision,normalized_path,
	visibility,due_at,display_timezone,generation,state,failure_reason,publication_generation,
	action,expected_public_revision,expected_publication_generation,end_at,window_started_at,withdrawal_event_id,campaign_launch`

func readSchedule(row *sql.Row) (PublicationSchedule, error) {
	var p PublicationSchedule
	var endAt, windowStartedAt sql.NullTime
	var withdrawalEvent uuid.NullUUID
	err := row.Scan(&p.ID, &p.SiteID, &p.ContentID, &p.ActorID, &p.HostID, &p.Locale, &p.Revision, &p.Path,
		&p.Visibility, &p.DueAt, &p.Timezone, &p.Generation, &p.State, &p.FailureReason, &p.PublicationGeneration,
		&p.Action, &p.ExpectedPublicRevision, &p.ExpectedPublicationGeneration, &endAt, &windowStartedAt, &withdrawalEvent, &p.campaignLaunch)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicationSchedule{}, ErrNotFound
	}
	p.DueAt = p.DueAt.UTC()
	if endAt.Valid {
		end := endAt.Time.UTC()
		p.EndAt = &end
	}
	if windowStartedAt.Valid {
		started := windowStartedAt.Time.UTC()
		p.WindowStartedAt = &started
	}
	if withdrawalEvent.Valid {
		p.PublicationEventID = &withdrawalEvent.UUID
	}
	return p, err
}

// PublicationSchedule looks up an item's schedule within its site.
func (s *Store) PublicationSchedule(ctx context.Context, siteID, contentID uuid.UUID) (PublicationSchedule, error) {
	p, err := readSchedule(s.db.QueryRowContext(ctx, s.bind("SELECT "+scheduleColumns+
		" FROM publication_schedules WHERE site_id=? AND content_id=?"), s.id(siteID), s.id(contentID)))
	if err != nil {
		return p, err
	}
	if p.State == "completed" {
		if p.Action == "withdraw" {
			p.PublicationEventID, err = s.scheduleWithdrawalEventID(ctx, p)
		} else {
			p.PublicationEventID, err = s.scheduleEventID(ctx, p, p.PublicationGeneration)
		}
		if err != nil {
			return PublicationSchedule{}, err
		}
	}
	if p.WindowStartedAt != nil {
		p.WindowPublicationEventID, err = s.scheduleEventID(ctx, p, p.ExpectedPublicationGeneration)
	}
	return p, err
}

func (s *Store) scheduleEventID(ctx context.Context, p PublicationSchedule, generation int64) (*uuid.UUID, error) {
	// A publication generation identifies the transition even after newer
	// revisions or publications replace the live snapshot.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT event_id FROM outbox
		WHERE site_id=? AND content_id=? AND publication_generation=? AND revision=?
		AND event_name='content.published' AND event_version=1 LIMIT 2`), s.id(p.SiteID), s.id(p.ContentID), generation, p.Revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var eventID uuid.UUID
	if err := rows.Scan(&eventID); err != nil {
		return nil, err
	}
	// Omit the link if retained history has more than one exact match.
	if !rows.Next() && rows.Err() == nil {
		return &eventID, nil
	}
	return nil, rows.Err()
}

func (s *Store) scheduleWithdrawalEventID(ctx context.Context, p PublicationSchedule) (*uuid.UUID, error) {
	if p.PublicationEventID == nil {
		return nil, nil
	}
	var id uuid.UUID
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT event_id FROM outbox WHERE event_id=? AND site_id=? AND content_id=?
		AND event_name='content.unpublished' AND event_version=1 AND revision=? AND publication_generation=?`),
		s.id(*p.PublicationEventID), s.id(p.SiteID), s.id(p.ContentID), p.Revision, p.PublicationGeneration).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &id, err
}

func (s *Store) lockSchedule(ctx context.Context, tx *sql.Tx, siteID, contentID uuid.UUID) (PublicationSchedule, error) {
	return readSchedule(tx.QueryRowContext(ctx, s.bind("SELECT "+scheduleColumns+
		" FROM publication_schedules WHERE site_id=? AND content_id=? FOR UPDATE"), s.id(siteID), s.id(contentID)))
}

func (s *Store) PublicationScheduleGeneration(ctx context.Context, site, item uuid.UUID) (int64, error) {
	var generation int64
	err := s.db.QueryRowContext(ctx, s.bind("SELECT generation FROM publication_schedules WHERE site_id=? AND content_id=?"),
		s.id(site), s.id(item)).Scan(&generation)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return generation, err
}

// ScheduleCoverNotPrepared warns that the scheduled revision's cover has no
// prepared public rendition, so the article would publish without it.
const ScheduleCoverNotPrepared = "cover-not-prepared"

// SchedulePicturesNotPrepared warns the same about a picture in the text, in a
// gallery or in a reusable section.
const SchedulePicturesNotPrepared = "content-pictures-not-prepared"

// SchedulePublication registers or replaces the exact revision and parameters.
// It checks the requester's current durable grant inside the write transaction.
func (s *Store) SchedulePublication(ctx context.Context, in ScheduleInput) (PublicationSchedule, error) {
	var scheduled PublicationSchedule
	if err := s.normalizeSchedule(&in); err != nil {
		return scheduled, err
	}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		// Match worker lock order: schedule, current actor grant, type, content.
		prior, err := s.scheduleBase(ctx, tx, in.SiteID, in.ContentID)
		if err != nil {
			return err
		}
		grant, err := s.lockScheduleGrant(ctx, tx, in.SiteID, in.ActorID)
		if err != nil {
			return err
		}
		scheduled, err = s.schedulePublication(ctx, tx, in, prior, grant.Access())
		return err
	})
	if err != nil {
		return PublicationSchedule{}, err
	}
	return scheduled, nil
}

func (s *Store) normalizeSchedule(in *ScheduleInput) error {
	path, err := validateScheduleAction(in)
	if err != nil {
		return err
	}
	in.Path = path
	in.DueAt = in.DueAt.UTC().Truncate(time.Microsecond)
	if in.SiteID == uuid.Nil || in.ContentID == uuid.Nil || in.ActorID == uuid.Nil ||
		in.ExpectedVersion < 1 || in.ExpectedGeneration < 0 || in.ExpectedGeneration == math.MaxInt64 ||
		!in.DueAt.After(s.now()) || in.DueAt.Year() < 1000 || in.DueAt.Year() > 9999 {
		return ErrInvalid
	}
	if in.EndAt != nil {
		end := in.EndAt.UTC().Truncate(time.Microsecond)
		if !end.After(in.DueAt) || end.Year() > 9999 || in.ExpectedGeneration >= math.MaxInt64-2 {
			return ErrInvalid
		}
		in.EndAt = &end
	}
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	if len(in.Timezone) > 64 || in.Timezone == "Local" {
		return ErrInvalid
	}
	if _, err = time.LoadLocation(in.Timezone); err != nil {
		return ErrInvalid
	}
	return nil
}

func (s *Store) scheduleBase(ctx context.Context, tx *sql.Tx, site, item uuid.UUID) (PublicationSchedule, error) {
	prior, err := s.lockSchedule(ctx, tx, site, item)
	if errors.Is(err, ErrNotFound) {
		return PublicationSchedule{}, nil
	}
	return prior, err
}

func (s *Store) schedulePublication(ctx context.Context, tx *sql.Tx, in ScheduleInput, prior PublicationSchedule, acc Access) (PublicationSchedule, error) {
	var scheduled PublicationSchedule
	t, err := s.lockPublicationVersion(ctx, tx, in.PublicationChange, true)
	if err != nil {
		return scheduled, err
	}
	if !acc.Item(CapPublish, t.target()) {
		return scheduled, ErrScheduleForbidden
	}
	if prior.Generation != in.ExpectedGeneration || t.ExpectedVersion != in.ExpectedVersion || t.trashed {
		return scheduled, ErrConflict
	}
	if in.Action != "withdraw" {
		if err := s.checkReservedPath(ctx, tx, in.SiteID, in.HostID, in.ContentID, in.Path); err != nil {
			return scheduled, err
		}
		if err := s.checkGardenAddressClaimTx(ctx, tx, in.SiteID, in.HostID, in.Path); err != nil {
			return scheduled, err
		}
		if err := s.checkLanguagePath(ctx, tx, in.SiteID, in.HostID, in.ContentID, t.locale, in.Path); err != nil {
			return scheduled, err
		}
	}
	scheduled = PublicationSchedule{ID: prior.ID, SiteID: in.SiteID, ContentID: in.ContentID, ActorID: in.ActorID,
		HostID: in.HostID, Locale: t.locale, Revision: in.Revision, Path: in.Path, Visibility: in.Visibility,
		DueAt: in.DueAt, Timezone: in.Timezone, Generation: prior.Generation + 1, State: "pending",
		Action: in.Action, EndAt: in.EndAt, ExpectedPublicRevision: in.ExpectedPublicRevision,
		ExpectedPublicationGeneration: in.ExpectedPublicationGeneration, campaignLaunch: in.campaignLaunch}
	// Campaigns pin the edition at proposal time. Ordinary launches pin it
	// here so a manual publish followed by withdrawal invalidates them too.
	if scheduled.Action == "publish" && !in.campaignLaunch {
		scheduled.ExpectedPublicationGeneration = t.generation - 1
	}
	if err := s.checkScheduledEdition(ctx, tx, t.generation-1, &scheduled, in.implicitAction); err != nil {
		return PublicationSchedule{}, err
	}
	if in.Action != "withdraw" {
		if err := s.checkScheduleRevision(ctx, tx, t, in.Revision); err != nil {
			return PublicationSchedule{}, err
		}
		pictures, err := s.unpreparedPictures(ctx, tx, in.SiteID, in.ContentID, in.Revision, Access{})
		if err != nil {
			return PublicationSchedule{}, err
		}
		scheduled.Warnings = scheduleWarnings(pictures)
	}
	if err := s.writeSchedule(ctx, tx, &scheduled); err != nil {
		return PublicationSchedule{}, err
	}
	return scheduled, nil
}
func (s *Store) writeSchedule(ctx context.Context, tx *sql.Tx, p *PublicationSchedule) error {
	if p.ID == uuid.Nil {
		id, err := s.newID()
		if err != nil {
			return err
		}
		p.ID = id
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO publication_schedules("+scheduleColumns+
			") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,'pending','',0,?,?,?,?,NULL,NULL,?)"), s.id(p.ID), s.id(p.SiteID), s.id(p.ContentID),
			s.id(p.ActorID), s.id(p.HostID), p.Locale, p.Revision, p.Path, p.Visibility, p.DueAt, p.Timezone, p.Generation,
			p.Action, p.ExpectedPublicRevision, p.ExpectedPublicationGeneration, p.EndAt, p.campaignLaunch)
		if uniqueViolation(err) {
			return ErrConflict
		}
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE publication_schedules SET actor_id=?,host_id=?,locale=?,revision=?,
		normalized_path=?,visibility=?,due_at=?,display_timezone=?,generation=?,state='pending',failure_reason='',publication_generation=0,
		action=?,expected_public_revision=?,expected_publication_generation=?,end_at=?,window_started_at=NULL,withdrawal_event_id=NULL,campaign_launch=?
		WHERE schedule_id=?`), s.id(p.ActorID), s.id(p.HostID), p.Locale, p.Revision, p.Path, p.Visibility,
		p.DueAt, p.Timezone, p.Generation, p.Action, p.ExpectedPublicRevision, p.ExpectedPublicationGeneration, p.EndAt, p.campaignLaunch, s.id(p.ID))
	return err
}

// CancelSchedule updates a pending schedule only if its generation has not changed.
func (s *Store) CancelSchedule(ctx context.Context, siteID, contentID, actorID uuid.UUID, expectedGeneration int64) (PublicationSchedule, error) {
	var canceled PublicationSchedule
	if expectedGeneration < 1 || expectedGeneration == math.MaxInt64 {
		return canceled, ErrInvalid
	}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		p, err := s.lockSchedule(ctx, tx, siteID, contentID)
		if err != nil {
			return err
		}
		grant, err := s.lockScheduleGrant(ctx, tx, siteID, actorID)
		if err != nil {
			return err
		}
		var gardenID, typeID, ownerID uuid.UUID
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT garden_id,type_id,owner_id FROM content_items WHERE site_id=? AND content_id=?`),
			s.id(siteID), s.id(contentID)).Scan(&gardenID, &typeID, &ownerID); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !grant.Access().Item(CapPublish, TargetFor(gardenID, p.Locale, typeID, ownerID)) {
			return ErrScheduleForbidden
		}
		canceled, err = s.cancelScheduleLocked(ctx, tx, p, expectedGeneration)
		return err
	})
	if err != nil {
		return PublicationSchedule{}, err
	}
	return canceled, nil
}

// cancelScheduleLocked applies the shared native generation and state guard.
func (s *Store) cancelScheduleLocked(ctx context.Context, tx *sql.Tx, p PublicationSchedule, expectedGeneration int64) (PublicationSchedule, error) {
	if expectedGeneration < 1 || expectedGeneration == math.MaxInt64 {
		return PublicationSchedule{}, ErrInvalid
	}
	if p.Generation != expectedGeneration || p.State != "pending" {
		return PublicationSchedule{}, ErrConflict
	}
	p.Generation++
	p.State = "canceled"
	if err := s.recordScheduleOutcome(ctx, tx, p); err != nil {
		return PublicationSchedule{}, err
	}
	return p, nil
}

func (s *Store) lockScheduleGrant(ctx context.Context, tx *sql.Tx, siteID, actorID uuid.UUID) (UserGrant, error) {
	grant, err := s.lockSiteUserGrant(ctx, tx, siteID, actorID)
	if errors.Is(err, ErrNotFound) {
		return UserGrant{}, ErrScheduleForbidden
	}
	return grant, err
}

func (s *Store) lockSiteUserGrant(ctx context.Context, tx *sql.Tx, siteID, actorID uuid.UUID) (UserGrant, error) {
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	var found uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT user_id FROM site_users WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL`+lock),
		s.id(siteID), s.id(actorID)).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return UserGrant{}, ErrNotFound
	}
	if err != nil {
		return UserGrant{}, err
	}
	grants, nextExp, err := s.loadUserGrants(ctx, tx, siteID, actorID, true, s.now().UTC())
	if err != nil {
		return UserGrant{}, err
	}
	return buildUserGrant(actorID, grants, nextExp), nil
}

// RunSchedule processes one due publication. Claim, grant checks, publication
// and outcome share a transaction because this operation performs no external I/O.
// ErrNotFound indicates that no unlocked due work was available.
func (s *Store) RunSchedule(ctx context.Context, siteID uuid.UUID) (PublicationSchedule, error) {
	if siteID == uuid.Nil {
		return PublicationSchedule{}, ErrInvalid
	}
	var completed PublicationSchedule
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		p, err := readSchedule(tx.QueryRowContext(ctx, s.bind("SELECT "+scheduleColumns+
			` FROM publication_schedules WHERE site_id=? AND state='pending' AND due_at<=?
			ORDER BY due_at,schedule_id LIMIT 1 FOR UPDATE SKIP LOCKED`), s.id(siteID), s.now().UTC().Truncate(time.Microsecond)))
		if err != nil {
			return err
		}
		if err = s.executeSchedule(ctx, tx, &p); err != nil {
			return err
		}
		if err = s.recordScheduleOutcome(ctx, tx, p); err != nil {
			return err
		}
		completed = p
		return nil
	})
	if err != nil {
		return PublicationSchedule{}, err
	}
	return completed, nil
}

func (s *Store) executeSchedule(ctx context.Context, tx *sql.Tx, p *PublicationSchedule) error {
	// Hold the current grant through commit so privilege changes and publication
	// are ordered by the database.
	grant, err := s.lockScheduleGrant(ctx, tx, p.SiteID, p.ActorID)
	if errors.Is(err, ErrScheduleForbidden) {
		p.State, p.FailureReason = "failed", "grant_revoked"
		return nil
	}
	if err != nil {
		return err
	}
	change := PublicationChange{SiteID: p.SiteID, ContentID: p.ContentID, ActorID: p.ActorID}
	t, err := s.lockPublicationVersion(ctx, tx, change, true)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) || (err == nil && (t.locale != p.Locale || t.trashed)) {
		p.State, p.FailureReason = "failed", "content_unavailable"
		return nil
	}
	if err != nil {
		return err
	}
	if !grant.Access().Item(CapPublish, t.target()) {
		p.State, p.FailureReason = "failed", "grant_revoked"
		return nil
	}
	if p.EndAt != nil && !s.now().Before(*p.EndAt) {
		p.State, p.FailureReason = "failed", "window_elapsed"
		return nil
	}
	if err = s.checkScheduledEdition(ctx, tx, t.generation-1, p, false); err != nil {
		if errors.Is(err, ErrConflict) {
			p.State, p.FailureReason = "failed", "edition_changed"
			return nil
		}
		return err
	}
	if p.Action == "withdraw" {
		eventID, err := s.unpublishLocked(ctx, tx, t, p.Revision)
		if err != nil {
			return err
		}
		p.State, p.PublicationGeneration, p.PublicationEventID = "completed", t.generation, &eventID
		return nil
	}
	// The publish path may have already changed route ownership before learning
	// of a conflict. Roll back those writes while retaining the schedule claim.
	if _, err = tx.ExecContext(ctx, "SAVEPOINT scheduled_publish"); err != nil {
		return err
	}
	in := PublishInput{PublicationChange: change, HostID: p.HostID, Revision: p.Revision, Visibility: p.Visibility}
	t.existingSchedule = true
	var result PublishedItem
	var eventID uuid.UUID
	err = s.publishLocked(ctx, tx, in, p.Path, t, &result, &eventID)
	if err == nil && p.EndAt != nil && !s.now().Before(*p.EndAt) {
		// A long launch transaction can cross the end before it commits.
		p.State, p.FailureReason = "failed", "window_elapsed"
		_, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT scheduled_publish")
		return err
	}
	switch {
	case err == nil:
		// The owner learns that the scheduled edition went live, even when
		// the owner scheduled it.
		if err = s.notifyPublishedTx(ctx, tx, result, change.ActorID, true); err != nil {
			return err
		}
		if p.EndAt != nil {
			// Arm the exact newly published edition only in the transaction
			// that made it live. Retried or failed launches cannot arm an end.
			p.Action, p.DueAt, p.EndAt = "withdraw", *p.EndAt, nil
			p.Generation++
			p.ExpectedPublicRevision, p.ExpectedPublicationGeneration = result.Revision, result.Generation
			started := result.UpdatedAt
			p.WindowStartedAt, p.WindowPublicationEventID = &started, &eventID
			return nil
		}
		p.State, p.PublicationGeneration = "completed", result.Generation
		p.PublicationEventID = &eventID
		return nil
	case errors.Is(err, ErrNotFound):
		p.FailureReason = "revision_unavailable"
	case errors.Is(err, ErrReviewRequired):
		p.FailureReason = "review_required"
	case errors.Is(err, ErrConflict):
		p.FailureReason = "route_conflict"
	case errors.Is(err, ErrInvalid):
		p.FailureReason = "invalid_publication"
	default:
		return err
	}
	p.State = "failed"
	_, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT scheduled_publish")
	return err
}

func (s *Store) recordScheduleOutcome(ctx context.Context, tx *sql.Tx, p PublicationSchedule) error {
	var withdrawalEvent any
	if p.Action == "withdraw" && p.PublicationEventID != nil {
		withdrawalEvent = s.id(*p.PublicationEventID)
	}
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE publication_schedules
		SET generation=?,state=?,failure_reason=?,publication_generation=?,action=?,due_at=?,end_at=?,window_started_at=?,
			expected_public_revision=?,expected_publication_generation=?,withdrawal_event_id=? WHERE schedule_id=?`),
		p.Generation, p.State, p.FailureReason, p.PublicationGeneration, p.Action, p.DueAt, p.EndAt, p.WindowStartedAt,
		p.ExpectedPublicRevision, p.ExpectedPublicationGeneration, withdrawalEvent, s.id(p.ID))
	return err
}
