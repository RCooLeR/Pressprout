package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const MaxCampaignMembers = 200

type CampaignAction struct {
	ContentID                     uuid.UUID  `json:"content_id"`
	ExpectedVersion               int64      `json:"expected_version"`
	Revision                      int64      `json:"revision"`
	Path                          string     `json:"path,omitempty"`
	Visibility                    string     `json:"visibility,omitempty"`
	DueAt                         time.Time  `json:"due_at"`
	EndAt                         *time.Time `json:"end_at,omitempty"`
	Timezone                      string     `json:"timezone"`
	Action                        string     `json:"action"`
	ExpectedGeneration            int64      `json:"expected_generation"`
	ExpectedPublicRevision        int64      `json:"expected_public_revision,omitempty"`
	ExpectedPublicationGeneration int64      `json:"expected_publication_generation,omitempty"`
}

func (action CampaignAction) schedule(site, host, actor uuid.UUID) ScheduleInput {
	return ScheduleInput{
		PublishInput: PublishInput{
			PublicationChange: PublicationChange{SiteID: site, ContentID: action.ContentID, ActorID: actor, ExpectedVersion: action.ExpectedVersion},
			HostID:            host, Revision: action.Revision, Path: action.Path, Visibility: action.Visibility,
		},
		DueAt: action.DueAt, EndAt: action.EndAt, Timezone: action.Timezone, Action: action.Action,
		ExpectedGeneration: action.ExpectedGeneration, ExpectedPublicRevision: action.ExpectedPublicRevision,
		ExpectedPublicationGeneration: action.ExpectedPublicationGeneration,
		campaignLaunch:                action.Action == "" || action.Action == "publish",
	}
}

type CampaignProposal struct {
	ID      uuid.UUID        `json:"campaign_id"`
	Title   string           `json:"title"`
	Actions []CampaignAction `json:"actions"`
}

type CampaignSummary struct {
	ID           uuid.UUID  `json:"campaign_id"`
	Title        string     `json:"title"`
	ProposerID   uuid.UUID  `json:"proposer_id"`
	ProposedAt   time.Time  `json:"proposed_at"`
	PublisherID  *uuid.UUID `json:"publisher_id,omitempty"`
	AuthorizedAt *time.Time `json:"authorized_at,omitempty"`
}

type CampaignPathConflict struct {
	First, Second, Path string
}

func (e *CampaignPathConflict) Error() string {
	return fmt.Sprintf("“%s” and “%s” overlap at %s. Choose a different publication path or time.", e.First, e.Second, e.Path)
}

func (e *CampaignPathConflict) Unwrap() error { return ErrConflict }

// CampaignMemberError identifies a specific readable campaign member that blocked
// proposing, authorizing, launching, or withdrawing a campaign while unwrapping
// to the underlying sentinel error.
type CampaignMemberError struct {
	ContentID uuid.UUID
	Title     string
	Reason    string
	Err       error
}

func (e *CampaignMemberError) Error() string {
	label := strings.TrimSpace(e.Title)
	if label == "" {
		label = e.ContentID.String()
	}
	if e.Reason != "" {
		return fmt.Sprintf("“%s”: %s", label, e.Reason)
	}
	if e.Err != nil {
		return fmt.Sprintf("“%s”: %s", label, e.Err.Error())
	}
	return fmt.Sprintf("“%s” cannot be included in this campaign.", label)
}

func (e *CampaignMemberError) Unwrap() error { return e.Err }

func wrapCampaignMemberError(contentID uuid.UUID, title string, err error) error {
	if err == nil {
		return nil
	}
	var existing *CampaignMemberError
	if errors.As(err, &existing) {
		return err
	}
	var pathConflict *CampaignPathConflict
	if errors.As(err, &pathConflict) {
		return err
	}
	reason := ""
	switch {
	case errors.Is(err, ErrReservedPath):
		reason = ReservedPathMessage
	case errors.Is(err, ErrReviewRequired):
		reason = "this revision needs an approved editorial review before publication"
	case errors.Is(err, ErrScheduleForbidden):
		reason = "this account cannot publish this page in its garden"
	default:
		if fv, ok := errors.AsType[*FieldValidationError](err); ok {
			if fv.FieldKey != "" {
				reason = "field " + fv.FieldKey + ": " + fv.Reason
			} else {
				reason = fv.Reason
			}
		} else if errors.Is(err, ErrConflict) {
			reason = "publication path or article version conflicts with current state"
		} else if errors.Is(err, ErrInvalid) {
			reason = "invalid publication settings or required fields"
		}
	}
	return &CampaignMemberError{ContentID: contentID, Title: title, Reason: reason, Err: err}
}

// campaignMemberHost resolves the publication host for a campaign member.
// On sites with registered gardens each member publishes in its own garden;
// bare unit fixtures that pass a synthetic host UUID not present in gardens
// keep fallbackHost for main-garden items.
func (s *Store) campaignMemberHost(ctx context.Context, q rowQueryer, site, fallbackHost, memberGardenID uuid.UUID) (uuid.UUID, error) {
	if memberGardenID == uuid.Nil {
		return fallbackHost, nil
	}
	var mainSlot sql.NullInt64
	err := q.QueryRowContext(ctx, s.bind(`SELECT main_slot FROM gardens WHERE site_id=? AND garden_id=?`),
		s.id(site), s.id(memberGardenID)).Scan(&mainSlot)
	if errors.Is(err, sql.ErrNoRows) {
		return fallbackHost, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	if mainSlot.Valid && mainSlot.Int64 == 1 && fallbackHost != uuid.Nil && fallbackHost != memberGardenID {
		var exists int
		err := q.QueryRowContext(ctx, s.bind(`SELECT 1 FROM gardens WHERE site_id=? AND garden_id=?`),
			s.id(site), s.id(fallbackHost)).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return fallbackHost, nil
		}
		if err != nil {
			return uuid.Nil, err
		}
	}
	return memberGardenID, nil
}

func checkCampaignPaths(members []CampaignMember) error {
	for i, first := range members {
		if first.Action == "withdraw" || first.Visibility != "public" {
			continue
		}
		for _, second := range members[i+1:] {
			if second.Action == "withdraw" || second.Visibility != "public" ||
				first.gardenID != second.gardenID || first.Path != second.Path {
				continue
			}
			if (first.EndAt == nil || first.EndAt.After(second.DueAt)) && (second.EndAt == nil || second.EndAt.After(first.DueAt)) {
				return &CampaignPathConflict{first.Title, second.Title, first.Path}
			}
		}
	}
	return nil
}

type CampaignMember struct {
	ChangedGeneration *int64               `json:"changed_generation,omitempty"`
	Outcome           string               `json:"outcome,omitempty"`
	FailureReason     string               `json:"failure_reason,omitempty"`
	Pending           *PublicationSchedule `json:"pending_schedule,omitempty"`
	CampaignAction
	Locale   string `json:"locale"`
	Title    string `json:"title"`
	gardenID uuid.UUID
	typeID   uuid.UUID
	ownerID  uuid.UUID
}

type CampaignSchedule struct {
	ContentID  uuid.UUID `json:"content_id"`
	ScheduleID uuid.UUID `json:"schedule_id"`
	Generation int64     `json:"generation"`
}

type EditorialCampaign struct {
	CampaignSummary
	hostID  uuid.UUID
	Members []CampaignMember   `json:"members"`
	Receipt []CampaignSchedule `json:"receipt,omitempty"`
}

func (s *Store) ProposeCampaign(ctx context.Context, site, host, actor uuid.UUID, proposal CampaignProposal) (EditorialCampaign, error) {
	proposal.Title = strings.TrimSpace(proposal.Title)
	if site == uuid.Nil || host == uuid.Nil || actor == uuid.Nil || proposal.ID == uuid.Nil ||
		proposal.Title == "" || !utf8.ValidString(proposal.Title) || utf8.RuneCountInString(proposal.Title) > 255 ||
		strings.IndexFunc(proposal.Title, unicode.IsControl) >= 0 || len(proposal.Actions) < 2 || len(proposal.Actions) > s.Limits().MaxCampaignMembers {
		return EditorialCampaign{}, ErrInvalid
	}
	proposal.Actions = slices.Clone(proposal.Actions)
	slices.SortFunc(proposal.Actions, func(a, b CampaignAction) int { return bytes.Compare(a.ContentID[:], b.ContentID[:]) })
	for i := 1; i < len(proposal.Actions); i++ {
		if proposal.Actions[i-1].ContentID == proposal.Actions[i].ContentID {
			return EditorialCampaign{}, ErrInvalid
		}
	}
	raw, err := json.Marshal(proposal)
	if err != nil {
		return EditorialCampaign{}, ErrInvalid
	}
	digest := sha256.Sum256(append(host[:], raw...))
	fingerprint := hex.EncodeToString(digest[:])
	var result EditorialCampaign
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.lockSiteUserGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		result, err = s.campaignProposalReplay(ctx, tx, site, actor, proposal.ID, fingerprint, grant)
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		result = EditorialCampaign{hostID: host, CampaignSummary: CampaignSummary{ID: proposal.ID, Title: proposal.Title,
			ProposerID: actor, ProposedAt: s.now().UTC().Truncate(time.Microsecond)}}
		if _, err = tx.ExecContext(ctx, s.bind(`INSERT INTO editorial_campaigns
			(site_id,campaign_id,host_id,proposer_id,title,fingerprint,proposed_at) VALUES (?,?,?,?,?,?,?)`),
			s.id(site), s.id(proposal.ID), s.id(host), s.id(actor), proposal.Title, fingerprint, result.ProposedAt); err != nil {
			return err
		}
		for _, action := range proposal.Actions {
			member, err := s.campaignMember(ctx, tx, site, host, actor, grant, action)
			if err != nil {
				return err
			}
			raw, err := json.Marshal(member.CampaignAction)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO editorial_campaign_members
				(site_id,campaign_id,content_id,locale,title,intent) VALUES (?,?,?,?,?,?)`),
				s.id(site), s.id(proposal.ID), s.id(action.ContentID), member.Locale, member.Title, string(raw)); err != nil {
				return err
			}
			result.Members = append(result.Members, member)
		}
		if err := checkCampaignPaths(result.Members); err != nil {
			return err
		}
		return s.campaignPending(ctx, tx, site, result.Members)
	})
	if uniqueViolation(err) {
		err = s.runWrite(ctx, func(tx *sql.Tx) error {
			grant, err := s.lockSiteUserGrant(ctx, tx, site, actor)
			if err == nil {
				result, err = s.campaignProposalReplay(ctx, tx, site, actor, proposal.ID, fingerprint, grant)
			}
			return err
		})
	}
	if err != nil {
		return EditorialCampaign{}, err
	}
	return result, nil
}

func (s *Store) campaignMember(ctx context.Context, tx *sql.Tx, site, host, actor uuid.UUID, grant UserGrant, action CampaignAction) (CampaignMember, error) {
	member := CampaignMember{CampaignAction: action}
	input := action.schedule(site, host, actor)
	if err := s.normalizeSchedule(&input); err != nil {
		return member, err
	}
	var gardenID, typeID, ownerID uuid.UUID
	var activeSchemaVersion, schemaVersion, version int64
	var rawValues []byte
	err := tx.QueryRowContext(ctx, s.bind(`SELECT i.garden_id,i.type_id,i.owner_id,t.active_schema_version,i.locale,a.title,a.schema_version,a.fields,i.concurrency_version FROM content_items i
		JOIN content_types t ON t.site_id=i.site_id AND t.type_id=i.type_id AND t.provisioning_state='active'
		JOIN article_revisions a ON a.content_id=i.content_id AND a.type_id=i.type_id AND a.revision=?
		WHERE i.site_id=? AND i.content_id=? AND i.type_id<>? AND i.trashed=FALSE`+s.shareLock()),
		input.Revision, s.id(site), s.id(action.ContentID), s.id(SectionTypeID(site))).
		Scan(&gardenID, &typeID, &ownerID, &activeSchemaVersion, &member.Locale, &member.Title, &schemaVersion, &rawValues, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return member, ErrNotFound
	}
	if err != nil {
		return member, err
	}
	member.gardenID, member.typeID, member.ownerID = gardenID, typeID, ownerID
	if !grant.Access().Item(CapContent, TargetFor(gardenID, member.Locale, typeID, ownerID)) {
		return member, ErrNotFound
	}
	if input.ExpectedVersion != version {
		return member, &CampaignMemberError{
			ContentID: action.ContentID, Title: member.Title,
			Reason: "article changed before the campaign was proposed", Err: ErrConflict,
		}
	}
	memberHost, err := s.campaignMemberHost(ctx, tx, site, host, gardenID)
	if err != nil {
		return CampaignMember{}, err
	}
	if input.Action != "withdraw" {
		if err := s.checkReservedPath(ctx, tx, site, memberHost, action.ContentID, input.Path); err != nil {
			return CampaignMember{}, wrapCampaignMemberError(action.ContentID, member.Title, err)
		}
		if err := s.checkGardenAddressClaimTx(ctx, tx, site, memberHost, input.Path); err != nil {
			return CampaignMember{}, &CampaignMemberError{
				ContentID: action.ContentID, Title: member.Title,
				Reason: "path conflicts with a garden address", Err: err,
			}
		}
		if err := s.checkLanguagePath(ctx, tx, site, memberHost, action.ContentID, member.Locale, input.Path); err != nil {
			return member, &CampaignMemberError{
				ContentID: action.ContentID, Title: member.Title,
				Reason: fmt.Sprintf("path %s does not match language %s in this garden", input.Path, member.Locale), Err: err,
			}
		}
		if strings.TrimSpace(member.Title) == "" {
			return CampaignMember{}, &CampaignMemberError{
				ContentID: action.ContentID, Title: member.Title,
				Reason: "title is required before publishing", Err: ErrInvalid,
			}
		}
		activeFields, err := s.retainedSchema(ctx, tx, typeID, activeSchemaVersion)
		if err != nil {
			return CampaignMember{}, err
		}
		if checksPublication(activeFields) {
			fields := activeFields
			if schemaVersion != activeSchemaVersion {
				fields, err = s.retainedSchema(ctx, tx, typeID, schemaVersion)
				if err != nil {
					return CampaignMember{}, err
				}
			}
			values, err := decodeFieldValues(rawValues)
			if err != nil {
				return CampaignMember{}, err
			}
			if err = validatePublicationValues(fields, values); err != nil {
				return CampaignMember{}, wrapCampaignMemberError(action.ContentID, member.Title, err)
			}
		}
	}
	member.DueAt, member.EndAt, member.Timezone = input.DueAt, input.EndAt, input.Timezone
	member.Revision, member.Path, member.Action = input.Revision, input.Path, input.Action
	return member, nil
}

func (s *Store) campaignProposalReplay(ctx context.Context, tx *sql.Tx, site, actor, campaign uuid.UUID, fingerprint string, grant UserGrant) (EditorialCampaign, error) {
	if !grant.Access().Anywhere(CapContent) {
		return EditorialCampaign{}, ErrScheduleForbidden
	}
	var proposer uuid.UUID
	var saved string
	scope := EditorialScope{SiteID: site, Reach: grant.Access().Reach(CapContent)}
	where, args := s.campaignVisibility(scope)
	err := tx.QueryRowContext(ctx, s.bind("SELECT c.proposer_id,c.fingerprint FROM editorial_campaigns c WHERE "+where+" AND c.campaign_id=?"),
		append(args, s.id(campaign))...).Scan(&proposer, &saved)
	if errors.Is(err, sql.ErrNoRows) {
		return EditorialCampaign{}, ErrNotFound
	}
	if err != nil {
		return EditorialCampaign{}, err
	}
	if proposer != actor || saved != fingerprint {
		return EditorialCampaign{}, ErrConflict
	}
	return s.readCampaign(ctx, tx, scope, campaign, "")
}

// AuthorizeCampaign records the same schedule receipt on every successful retry.
// All schedule rows and the receipt commit together.
func (s *Store) AuthorizeCampaign(ctx context.Context, scope EditorialScope, host, actor, campaign uuid.UUID) (EditorialCampaign, error) {
	return s.AuthorizeCampaignReplacing(ctx, scope, host, actor, campaign, nil)
}

func (s *Store) AuthorizeCampaignReplacing(ctx context.Context, scope EditorialScope, host, actor, campaign uuid.UUID, replace map[uuid.UUID]int64) (EditorialCampaign, error) {
	if scope.SiteID == uuid.Nil || host == uuid.Nil || actor == uuid.Nil || campaign == uuid.Nil {
		return EditorialCampaign{}, ErrInvalid
	}
	var out EditorialCampaign
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		result, err := s.readCampaign(ctx, tx, scope, campaign, " FOR UPDATE")
		if err != nil {
			return err
		}
		if result.hostID != host {
			return ErrNotFound
		}
		prior := make([]PublicationSchedule, len(result.Members))
		if result.AuthorizedAt == nil {
			for i, member := range result.Members {
				prior[i], err = s.scheduleBase(ctx, tx, scope.SiteID, member.ContentID)
				if err != nil {
					return err
				}
			}
		}
		grant, err := s.lockScheduleGrant(ctx, tx, scope.SiteID, actor)
		if err != nil {
			return err
		}
		for _, member := range result.Members {
			if !grant.Access().Item(CapPublish, TargetFor(member.gardenID, member.Locale, member.typeID, member.ownerID)) {
				return &CampaignMemberError{
					ContentID: member.ContentID, Title: member.Title,
					Reason: "this account cannot publish this page in its garden", Err: ErrScheduleForbidden,
				}
			}
		}
		if result.AuthorizedAt != nil {
			out = result
			return nil
		}
		if err := checkCampaignPaths(result.Members); err != nil {
			return err
		}
		for i, member := range result.Members {
			if prior[i].State == "pending" && replace[member.ContentID] != prior[i].Generation {
				return &CampaignMemberError{
					ContentID: member.ContentID, Title: member.Title,
					Reason: "existing pending schedule must be confirmed before replacement", Err: ErrConflict,
				}
			}
			memberHost, err := s.campaignMemberHost(ctx, tx, scope.SiteID, host, member.gardenID)
			if err != nil {
				return err
			}
			in := member.schedule(scope.SiteID, memberHost, actor)
			if err := s.normalizeSchedule(&in); err != nil {
				return wrapCampaignMemberError(member.ContentID, member.Title, err)
			}
			pending, err := s.schedulePublication(ctx, tx, in, prior[i], grant.Access())
			if err != nil {
				return wrapCampaignMemberError(member.ContentID, member.Title, err)
			}
			result.Receipt = append(result.Receipt, CampaignSchedule{ContentID: member.ContentID, ScheduleID: pending.ID, Generation: pending.Generation})
		}
		raw, err := json.Marshal(result.Receipt)
		if err != nil {
			return err
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE editorial_campaigns SET publisher_id=?,authorized_at=?,receipt=?
			WHERE site_id=? AND campaign_id=?`), s.id(actor), now, string(raw), s.id(scope.SiteID), s.id(campaign)); err != nil {
			return err
		}
		result.PublisherID, result.AuthorizedAt = &actor, &now
		out = result
		return nil
	})
	if err != nil {
		return EditorialCampaign{}, err
	}
	return out, nil
}

// LaunchCampaignNow executes every member action in a proposed campaign
// atomically within one database transaction. If any member fails validation,
// review approval, version preconditions, or route checks, the entire campaign
// rolls back with zero partial publications.
func (s *Store) LaunchCampaignNow(ctx context.Context, scope EditorialScope, host, actor, campaign uuid.UUID) (EditorialCampaign, error) {
	if scope.SiteID == uuid.Nil || host == uuid.Nil || actor == uuid.Nil || campaign == uuid.Nil {
		return EditorialCampaign{}, ErrInvalid
	}
	var out EditorialCampaign
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		result, err := s.readCampaign(ctx, tx, scope, campaign, " FOR UPDATE")
		if err != nil {
			return err
		}
		if result.hostID != host {
			return ErrNotFound
		}
		grant, err := s.lockScheduleGrant(ctx, tx, scope.SiteID, actor)
		if err != nil {
			return err
		}
		for _, member := range result.Members {
			if !grant.Access().Item(CapPublish, TargetFor(member.gardenID, member.Locale, member.typeID, member.ownerID)) {
				return &CampaignMemberError{
					ContentID: member.ContentID, Title: member.Title,
					Reason: "this account cannot publish this page in its garden", Err: ErrScheduleForbidden,
				}
			}
		}
		if result.AuthorizedAt != nil {
			if len(result.Receipt) > 0 && result.Receipt[0].ScheduleID == uuid.Nil {
				out = result
				return nil
			}
			return ErrConflict
		}
		if err := checkCampaignPaths(result.Members); err != nil {
			return err
		}
		// Lock every member in deterministic ContentID order first to avoid
		// deadlocks while allowing withdrawals to free paths for launches.
		locked := make([]transition, len(result.Members))
		for i, member := range result.Members {
			t, err := s.lockPublication(ctx, tx, PublicationChange{
				SiteID:          scope.SiteID,
				ContentID:       member.ContentID,
				ActorID:         actor,
				ExpectedVersion: member.ExpectedVersion,
			})
			if err != nil {
				return wrapCampaignMemberError(member.ContentID, member.Title, err)
			}
			locked[i] = t
		}
		receipts := make([]CampaignSchedule, len(result.Members))
		for i, member := range result.Members {
			if member.Action != "withdraw" {
				continue
			}
			var liveRev int64
			err := tx.QueryRowContext(ctx, s.bind("SELECT revision FROM published_items WHERE site_id=? AND content_id=?"),
				s.id(scope.SiteID), s.id(member.ContentID)).Scan(&liveRev)
			if errors.Is(err, sql.ErrNoRows) {
				return &CampaignMemberError{
					ContentID: member.ContentID, Title: member.Title,
					Reason: "article is not currently published", Err: ErrConflict,
				}
			}
			if err != nil {
				return err
			}
			if member.ExpectedPublicRevision > 0 && liveRev != member.ExpectedPublicRevision {
				return &CampaignMemberError{
					ContentID: member.ContentID, Title: member.Title,
					Reason: "published revision changed before withdrawal", Err: ErrConflict,
				}
			}
			if _, err := s.unpublishLocked(ctx, tx, locked[i], liveRev); err != nil {
				return wrapCampaignMemberError(member.ContentID, member.Title, err)
			}
			receipts[i] = CampaignSchedule{ContentID: member.ContentID, Generation: locked[i].generation}
		}
		for i, member := range result.Members {
			if member.Action == "withdraw" {
				continue
			}
			memberHost, err := s.campaignMemberHost(ctx, tx, scope.SiteID, host, member.gardenID)
			if err != nil {
				return err
			}
			in := PublishInput{
				PublicationChange: locked[i].PublicationChange,
				HostID:            memberHost,
				Revision:          member.Revision,
				Path:              member.Path,
				Visibility:        member.Visibility,
			}
			path, err := normalizedPublishPath(in)
			if err != nil {
				return wrapCampaignMemberError(member.ContentID, member.Title, err)
			}
			var pub PublishedItem
			if err := s.publishLocked(ctx, tx, in, path, locked[i], &pub, nil); err != nil {
				return wrapCampaignMemberError(member.ContentID, member.Title, err)
			}
			if err := s.notifyPublishedTx(ctx, tx, pub, actor, false); err != nil {
				return err
			}
			receipts[i] = CampaignSchedule{ContentID: member.ContentID, Generation: pub.Generation}
		}
		raw, err := json.Marshal(receipts)
		if err != nil {
			return err
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE editorial_campaigns SET publisher_id=?,authorized_at=?,receipt=?
			WHERE site_id=? AND campaign_id=?`), s.id(actor), now, string(raw), s.id(scope.SiteID), s.id(campaign)); err != nil {
			return err
		}
		result.PublisherID, result.AuthorizedAt, result.Receipt = &actor, &now, receipts
		out = result
		return nil
	})
	if err != nil {
		return EditorialCampaign{}, err
	}
	return out, nil
}

// WithdrawCampaign atomically unpublishes every currently published member of a
// campaign within one transaction so an operator can roll back a launch cleanly.
func (s *Store) WithdrawCampaign(ctx context.Context, scope EditorialScope, host, actor, campaign uuid.UUID) (EditorialCampaign, error) {
	if scope.SiteID == uuid.Nil || host == uuid.Nil || actor == uuid.Nil || campaign == uuid.Nil {
		return EditorialCampaign{}, ErrInvalid
	}
	var out EditorialCampaign
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		result, err := s.readCampaign(ctx, tx, scope, campaign, " FOR UPDATE")
		if err != nil {
			return err
		}
		if result.hostID != host {
			return ErrNotFound
		}
		grant, err := s.lockScheduleGrant(ctx, tx, scope.SiteID, actor)
		if err != nil {
			return err
		}
		for _, member := range result.Members {
			if !grant.Access().Item(CapPublish, TargetFor(member.gardenID, member.Locale, member.typeID, member.ownerID)) {
				return &CampaignMemberError{
					ContentID: member.ContentID, Title: member.Title,
					Reason: "this account cannot publish this page in its garden", Err: ErrScheduleForbidden,
				}
			}
		}
		for _, member := range result.Members {
			t, err := s.lockPublicationVersion(ctx, tx, PublicationChange{
				SiteID:    scope.SiteID,
				ContentID: member.ContentID,
				ActorID:   actor,
			}, true)
			if err != nil {
				return err
			}
			var liveRev int64
			err = tx.QueryRowContext(ctx, s.bind("SELECT revision FROM published_items WHERE site_id=? AND content_id=?"),
				s.id(scope.SiteID), s.id(member.ContentID)).Scan(&liveRev)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if _, err := s.unpublishLocked(ctx, tx, t, liveRev); err != nil {
				return err
			}
		}
		out = result
		return nil
	})
	if err != nil {
		return EditorialCampaign{}, err
	}
	return out, nil
}
