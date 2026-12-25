package storage

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
)

type ReviewCommentAccess struct {
	Target   ReviewAccess
	review   uuid.UUID
	revision int64
	comments []EditorialReviewComment
}
type ReviewCommentResult struct {
	Access  ReviewCommentAccess
	Items   []EditorialReviewComment
	Comment EditorialReviewComment
}

func (s *Store) lockReviewComment(ctx context.Context, tx *sql.Tx, a OperationAuthority, op string, id uuid.UUID, revision int64) (ReviewCommentAccess, time.Time, error) {
	return s.lockReviewCommentMode(ctx, tx, a, op, id, revision, false)
}
func (s *Store) lockReviewCommentMode(ctx context.Context, tx *sql.Tx, a OperationAuthority, op string, id uuid.UUID, revision int64, exclusive bool) (ReviewCommentAccess, time.Time, error) {
	if op != "listEditorialReviewComments" && op != "appendEditorialReviewComment" || revision < 1 {
		return ReviewCommentAccess{}, time.Time{}, ErrInvalid
	}
	target, expiry, err := s.lockReviewAccessMode(ctx, tx, a, op, id, nil, exclusive)
	if err != nil {
		return ReviewCommentAccess{}, expiry, err
	}
	review, err := s.scopedEditorialReview(ctx, tx, a.SiteID, id, revision, target.Release.access)
	if err != nil {
		return ReviewCommentAccess{}, expiry, err
	}
	if op == "appendEditorialReviewComment" && !review.canComment(target.actor, target.Release.access) {
		return ReviewCommentAccess{}, expiry, ErrReviewForbidden
	}
	return ReviewCommentAccess{Target: target, review: review.ID, revision: revision}, expiry, nil
}
func (s *Store) PrepareReviewComment(ctx context.Context, a OperationAuthority, op string, id uuid.UUID, revision int64) (ReviewCommentAccess, error) {
	var access ReviewCommentAccess
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var expiry time.Time
		var err error
		access, expiry, err = s.lockReviewComment(ctx, tx, a, op, id, revision)
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, access.Target.Release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	return access, err
}
func (s *Store) ReadReviewCommentsOperation(ctx context.Context, a OperationAuthority, id uuid.UUID, revision int64, after uuid.UUID, limit int) (ReviewCommentResult, error) {
	if limit < 1 || limit > 101 {
		return ReviewCommentResult{}, ErrInvalid
	}
	var result ReviewCommentResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		access, expiry, err := s.lockReviewComment(ctx, tx, a, "listEditorialReviewComments", id, revision)
		if err != nil {
			return err
		}
		result = ReviewCommentResult{Access: access}
		if err = s.editorialReviewCommentsTx(ctx, tx, EditorialReviewCommentQuery{SiteID: a.SiteID, ContentID: id, ActorID: access.Target.actor, Revision: revision, After: after, Limit: limit}, &result.Items); err != nil {
			return err
		}
		result.Access.comments = append([]EditorialReviewComment{}, result.Items...)
		if err = s.siteOperationEvent(ctx, tx, access.Target.Release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	return result, err
}
func (s *Store) WriteReviewCommentOperation(ctx context.Context, a OperationAuthority, id uuid.UUID, revision int64, request uuid.UUID, body string) (ReviewCommentResult, error) {
	if request == uuid.Nil || strings.TrimSpace(body) == "" || !validEditorialReviewNote(body) {
		return ReviewCommentResult{}, ErrInvalid
	}
	var result ReviewCommentResult
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		result = ReviewCommentResult{}
		access, expiry, err := s.lockReviewCommentMode(ctx, tx, a, "appendEditorialReviewComment", id, revision, true)
		if err != nil {
			return err
		}
		if err = s.appendEditorialReviewCommentTx(ctx, tx, EditorialReviewCommentInput{SiteID: a.SiteID, ContentID: id, ActorID: access.Target.actor, Revision: revision, RequestID: request, Body: body}, &result.Comment); err != nil {
			return err
		}
		access.Target.Release.committed = true
		access.comments = []EditorialReviewComment{result.Comment}
		result.Access = access
		if err = s.siteOperationEvent(ctx, tx, access.Target.Release, "operation_committed", "committed"); err != nil {
			return err
		}
		if err = s.provisionPoint("review-comment-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return ReviewCommentResult{}, err
	}
	return result, nil
}
func (s *Store) FenceReviewCommentRelease(ctx context.Context, old ReviewCommentAccess) error {
	if old.Target.Release.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		a := old.Target.Release.authority
		current, expiry, err := s.lockReviewComment(ctx, tx, a, old.Target.Release.operation, old.Target.Release.content, old.revision)
		if err != nil {
			return err
		}
		x, y := current.Target, old.Target
		if !x.Release.access.Equal(y.Release.access) || x.Release.key != y.Release.key || x.Release.oauth != y.Release.oauth || x.Release.typ != y.Release.typ || x.Release.locale != y.Release.locale || x.owner != y.owner || x.actor != y.actor || current.review != old.review {
			return ErrEditorialCredentials
		}
		if len(old.comments) > 101 {
			return ErrInvalid
		}
		for _, prior := range old.comments {
			comment, err := readEditorialComment(tx.QueryRowContext(ctx, s.bind(editorialCommentSelect+" AND c.comment_id=?"), s.id(a.SiteID), s.id(old.review), s.id(prior.ID)))
			if err != nil {
				return err
			}
			if !comment.CreatedAt.Equal(prior.CreatedAt) {
				return ErrConflict
			}
			comment.CreatedAt, prior.CreatedAt = time.Time{}, time.Time{}
			if !reflect.DeepEqual(comment, prior) {
				return ErrConflict
			}
		}
		if err = s.siteOperationEvent(ctx, tx, y.Release, "release_authorized", "authorized"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}
