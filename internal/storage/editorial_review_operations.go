package storage

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ReviewAccess binds a receipt to the issuing credential and the real actor.
// Private proof members are captured by storage, never accepted from callers.
type ReviewAccess struct {
	Release           OperationRelease
	Status            ContentStatus
	owner, actor      uuid.UUID
	reviews           []EditorialReview
	reviewers         []EditorialReviewer
	reviewerPage      bool
	after             uuid.UUID
	limit             int
	requestedReviewer uuid.UUID
}
type ReviewOperationResult struct {
	Access    ReviewAccess
	Reviews   []EditorialReview
	Reviewers []EditorialReviewer
	Review    EditorialReview
}

func (s *Store) lockReviewAccess(ctx context.Context, tx *sql.Tx, a OperationAuthority, op string, id uuid.UUID, candidates []uuid.UUID) (ReviewAccess, time.Time, error) {
	return s.lockReviewAccessMode(ctx, tx, a, op, id, candidates, false)
}
func (s *Store) lockReviewAccessMode(ctx context.Context, tx *sql.Tx, a OperationAuthority, op string, id uuid.UUID, candidates []uuid.UUID, exclusive bool) (ReviewAccess, time.Time, error) {
	if op != "listArticleEditorialReviews" && op != "listEligibleEditorialReviewers" && op != "requestEditorialReview" && op != "decideEditorialReview" && op != "listEditorialReviewComments" && op != "appendEditorialReviewComment" {
		return ReviewAccess{}, time.Time{}, ErrEditorialCredentials
	}
	if id == uuid.Nil {
		return ReviewAccess{}, time.Time{}, ErrNotFound
	}
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, op)
	if err != nil {
		return ReviewAccess{}, expiry, err
	}
	if !grant.Anywhere(CapReadDraft) || (len(candidates) > 0 && !allowsOperationAccess(grant, op)) {
		return ReviewAccess{}, expiry, ErrReviewForbidden
	}
	actor := a.ActorID
	if a.Kind == EditorialOAuth {
		actor = oauth.grant.actor
	}
	// Candidate account locks precede type and item locks, matching submission.
	for _, candidate := range candidates {
		if _, err = s.editorialReviewGrant(ctx, tx, a.SiteID, candidate); err != nil {
			return ReviewAccess{}, expiry, err
		}
	}
	status, err := s.contentStatus(ctx, tx, a.SiteID, id)
	if err != nil {
		return ReviewAccess{}, expiry, err
	}
	if status.Trashed || !grant.Item(CapReadDraft, status.Target()) || key.id != uuid.Nil && !key.policy.covers(status) {
		return ReviewAccess{}, expiry, ErrNotFound
	}
	if !allowsOperationAccess(grant, op) || (op == "requestEditorialReview" || op == "listEligibleEditorialReviewers") && !grant.Item(CapContent, status.Target()) || op == "decideEditorialReview" && !grant.Item(CapReview, status.Target()) || op == "appendEditorialReviewComment" && !grant.Item(CapComment, status.Target()) {
		return ReviewAccess{}, expiry, ErrReviewForbidden
	}
	if err = s.lockActiveDraftType(ctx, tx, a.SiteID, status.TypeID); err != nil {
		return ReviewAccess{}, expiry, err
	}
	if exclusive {
		// Mutations must never acquire SHARE then upgrade to UPDATE: two independent
		// commenters would otherwise be able to deadlock while upgrading the item.
		if err = s.provisionPoint("review-comment-operation:before-item-lock"); err != nil {
			return ReviewAccess{}, expiry, err
		}
		var found uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind("SELECT content_id FROM content_items WHERE site_id=? AND content_id=? AND trashed=FALSE FOR UPDATE"), s.id(a.SiteID), s.id(id)).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
	} else {
		err = s.lockEditorialItem(ctx, tx, a.SiteID, id)
	}
	if err != nil {
		return ReviewAccess{}, expiry, err
	}
	initial := status
	status, err = s.contentStatus(ctx, tx, a.SiteID, id)
	if err != nil {
		return ReviewAccess{}, expiry, err
	}
	if status.Trashed || status.TypeID != initial.TypeID || status.Locale != initial.Locale || status.GardenID != initial.GardenID || status.OwnerID != initial.OwnerID {
		return ReviewAccess{}, expiry, ErrNotFound
	}
	owner, err := s.editorialReviewOwner(ctx, tx, a.SiteID, id)
	if err != nil {
		return ReviewAccess{}, expiry, err
	}
	release := OperationRelease{store: s, authority: a, operation: op, access: grant, key: key, oauth: oauth, correlation: uuid.New(), content: id, typ: status.TypeID, locale: status.Locale}
	return ReviewAccess{Release: release, Status: status, owner: owner, actor: actor}, expiry, nil
}
func (s *Store) PrepareReviewOperation(ctx context.Context, a OperationAuthority, op string, id uuid.UUID) (ReviewAccess, error) {
	var result ReviewAccess
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var expiry time.Time
		var err error
		result, expiry, err = s.lockReviewAccess(ctx, tx, a, op, id, nil)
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
	return result, err
}
func (s *Store) ReadReviewOperation(ctx context.Context, a OperationAuthority, op string, id, after uuid.UUID, limit int) (ReviewOperationResult, error) {
	if limit < 1 || limit > 101 || op != "listArticleEditorialReviews" && op != "listEligibleEditorialReviewers" {
		return ReviewOperationResult{}, ErrInvalid
	}
	var result ReviewOperationResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		access, expiry, err := s.lockReviewAccess(ctx, tx, a, op, id, nil)
		if err != nil {
			return err
		}
		result = ReviewOperationResult{Access: access}
		if op == "listArticleEditorialReviews" {
			err = s.editorialReviewsTx(ctx, tx, EditorialReviewQuery{SiteID: a.SiteID, ActorID: access.actor, ContentID: id, After: after, Limit: limit}, &result.Reviews)
			// The query knows the account only; a key or an agent may hold less.
			for i := range result.Reviews {
				result.Reviews[i].setAbilities(access.actor, access.Release.access)
			}
			result.Access.reviews = slices.Clone(result.Reviews)
		} else {
			err = s.editorialReviewersTx(ctx, tx, a.SiteID, access.actor, id, after, limit, &result.Reviewers)
			result.Access.reviewerPage = true
			result.Access.reviewers = slices.Clone(result.Reviewers)
			result.Access.after = after
			result.Access.limit = limit
		}
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, access.Release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	return result, err
}

// CurrentReviewDecision prepares only the eligible review version. It does not
// imply a separate review-read permission or expose its notes through errors.
func (s *Store) CurrentReviewDecision(ctx context.Context, a OperationAuthority, id uuid.UUID, revision int64) (ReviewOperationResult, error) {
	var result ReviewOperationResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		access, expiry, err := s.lockReviewAccess(ctx, tx, a, "decideEditorialReview", id, nil)
		if err != nil {
			return err
		}
		review, err := s.editorialReview(ctx, tx, a.SiteID, id, revision)
		if err != nil {
			return err
		}
		if !review.canReview(access.actor, access.Release.access) {
			return ErrReviewForbidden
		}
		review.setAbilities(access.actor, access.Release.access)
		access.reviews = []EditorialReview{review}
		result = ReviewOperationResult{Access: access, Review: review}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	return result, err
}
func (s *Store) WriteReviewOperation(ctx context.Context, a OperationAuthority, op string, id uuid.UUID, revision, expected int64, reviewer uuid.UUID, decision, note string) (ReviewOperationResult, error) {
	return s.writeReviewOperation(ctx, a, op, id, revision, expected, reviewer, decision, note, false)
}

// ReassignEditorialReview uses the requester's session grant and the review version.
func (s *Store) ReassignEditorialReview(ctx context.Context, a OperationAuthority, id uuid.UUID, revision, expected int64, reviewer uuid.UUID) (ReviewOperationResult, error) {
	if a.Kind != EditorialSession {
		return ReviewOperationResult{}, ErrEditorialCredentials
	}
	return s.writeReviewOperation(ctx, a, "requestEditorialReview", id, revision, expected, reviewer, "", "", true)
}

func (s *Store) writeReviewOperation(ctx context.Context, a OperationAuthority, op string, id uuid.UUID, revision, expected int64, reviewer uuid.UUID, decision, note string, reassign bool) (ReviewOperationResult, error) {
	if id == uuid.Nil || revision < 1 || expected < 1 || !validEditorialReviewNote(note) || op != "requestEditorialReview" && op != "decideEditorialReview" || op == "decideEditorialReview" && (decision != "approved" && decision != "changes_requested" || decision == "changes_requested" && strings.TrimSpace(note) == "") {
		return ReviewOperationResult{}, ErrInvalid
	}
	var result ReviewOperationResult
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		result = ReviewOperationResult{}
		// The native primitive obtains reviewer grants before the schema/item locks.
		grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, op)
		if err != nil {
			return err
		}
		if !allowsOperationAccess(grant, op) {
			return ErrReviewForbidden
		}
		actor := a.ActorID
		if a.Kind == EditorialOAuth {
			actor = oauth.grant.actor
		}
		status, err := s.contentStatus(ctx, tx, a.SiteID, id)
		if err != nil {
			return err
		}
		if status.Trashed || !grant.Item(CapReadDraft, status.Target()) || key.id != uuid.Nil && !key.policy.covers(status) {
			return ErrNotFound
		}
		if op == "requestEditorialReview" {
			err = s.submitEditorialReviewTx(ctx, tx, EditorialReviewRequest{SiteID: a.SiteID, ContentID: id, ActorID: actor, ReviewerID: reviewer, Revision: revision, ExpectedVersion: expected, Note: note}, reassign, &result.Review)
		} else {
			err = s.decideEditorialReviewTx(ctx, tx, EditorialReviewDecision{SiteID: a.SiteID, ContentID: id, ActorID: actor, Revision: revision, ExpectedVersion: expected, Decision: decision, Note: note}, &result.Review)
		}
		if err != nil {
			return err
		}
		result.Review.setAbilities(actor, grant)
		current, err := s.contentStatus(ctx, tx, a.SiteID, id)
		if err != nil {
			return err
		}
		if current.TypeID != status.TypeID || current.Locale != status.Locale || current.GardenID != status.GardenID || current.OwnerID != status.OwnerID {
			return ErrConflict
		}
		owner, err := s.editorialReviewOwner(ctx, tx, a.SiteID, id)
		if err != nil {
			return err
		}
		release := OperationRelease{store: s, authority: a, operation: op, access: grant, key: key, oauth: oauth, correlation: uuid.New(), content: id, typ: current.TypeID, locale: current.Locale, committed: true}
		result.Access = ReviewAccess{Release: release, Status: current, owner: owner, actor: actor, reviews: []EditorialReview{result.Review}}
		if op == "requestEditorialReview" {
			result.Access.requestedReviewer = reviewer
		}
		if err = s.siteOperationEvent(ctx, tx, release, "operation_committed", "committed"); err != nil {
			return err
		}
		if err = s.provisionPoint("review-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return ReviewOperationResult{}, err
	}
	return result, nil
}
func (s *Store) FenceReviewRelease(ctx context.Context, old ReviewAccess) error {
	if old.Release.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		candidates := make([]uuid.UUID, 0, len(old.reviewers)+1)
		for _, r := range old.reviewers {
			candidates = append(candidates, r.ID)
		}
		if old.requestedReviewer != uuid.Nil {
			candidates = append(candidates, old.requestedReviewer)
		}
		slices.SortFunc(candidates, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
		current, expiry, err := s.lockReviewAccess(ctx, tx, old.Release.authority, old.Release.operation, old.Release.content, slices.Compact(candidates))
		if err != nil {
			return err
		}
		if !current.Release.access.Equal(old.Release.access) || current.Release.key != old.Release.key || current.Release.oauth != old.Release.oauth || current.Release.typ != old.Release.typ || current.Release.locale != old.Release.locale || current.owner != old.owner || current.actor != old.actor {
			return ErrEditorialCredentials
		}
		if old.requestedReviewer != uuid.Nil {
			g, err := s.editorialReviewGrant(ctx, tx, old.Release.authority.SiteID, old.requestedReviewer)
			if err != nil {
				return err
			}
			if !eligibleEditorialReviewer(old.requestedReviewer, current.actor, current.owner, g.Access(), current.Status.Target()) {
				return ErrReviewForbidden
			}
		}
		for _, prior := range old.reviews {
			review, err := s.editorialReview(ctx, tx, old.Release.authority.SiteID, old.Release.content, prior.Revision)
			if err != nil {
				return err
			}
			review.setAbilities(current.actor, current.Release.access)
			if !sameEditorialReviewProof(prior, review) {
				return ErrConflict
			}
		}
		if old.reviewerPage {
			var reviewers []EditorialReviewer
			if err = s.editorialReviewersTx(ctx, tx, old.Release.authority.SiteID, current.actor, old.Release.content, old.after, old.limit, &reviewers); err != nil {
				return err
			}
			if !reflect.DeepEqual(old.reviewers, reviewers) {
				return ErrConflict
			}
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

// Database drivers can represent the same instant with a different time zone.
// Review proof equality compares instants, not time.Location implementation data.
func sameEditorialReviewProof(a, b EditorialReview) bool {
	if !a.RequestedAt.Equal(b.RequestedAt) || (a.DecidedAt == nil) != (b.DecidedAt == nil) {
		return false
	}
	if a.DecidedAt != nil && !a.DecidedAt.Equal(*b.DecidedAt) {
		return false
	}
	a.RequestedAt, b.RequestedAt = time.Time{}, time.Time{}
	a.DecidedAt, b.DecidedAt = nil, nil
	return reflect.DeepEqual(a, b)
}
