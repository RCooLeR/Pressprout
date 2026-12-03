package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

var ErrReviewResponseTooLarge = errors.New("editorial review response exceeds its bound")

type reviewQueueTarget struct {
	review EditorialReview
	typ    uuid.UUID
}
type ReviewQueueAccess struct {
	Release OperationRelease
	scope   EditorialScope
	actor   uuid.UUID
	empty   bool
	query   EditorialReviewQuery
	targets []reviewQueueTarget
}
type ReviewQueueResult struct {
	Access ReviewQueueAccess
	Items  []EditorialReview
}

func (s *Store) lockReviewQueue(ctx context.Context, tx *sql.Tx, a OperationAuthority, in EditorialReviewQuery) (ReviewQueueAccess, time.Time, error) {
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, "listEditorialReviews")
	if err != nil {
		return ReviewQueueAccess{}, expiry, err
	}
	if !AllowsPerCallOperation(grant, "listEditorialReviews") || in.Locale != "" && grant.Locale != "" && in.Locale != grant.Locale {
		return ReviewQueueAccess{}, expiry, ErrReviewForbidden
	}
	result := ReviewQueueAccess{scope: EditorialScope{SiteID: a.SiteID, Locale: grant.Locale, ContentID: grant.ObjectID}, actor: a.ActorID, query: in}
	if a.Kind == EditorialOAuth {
		result.actor = oauth.grant.actor
	}
	if key.id != uuid.Nil {
		result.scope.TypeID = key.policy.typ
		if key.policy.locale != "" {
			if result.scope.Locale != "" && result.scope.Locale != key.policy.locale {
				result.empty = true
			}
			result.scope.Locale = key.policy.locale
		}
		if key.policy.content != uuid.Nil {
			if result.scope.ContentID != uuid.Nil && result.scope.ContentID != key.policy.content {
				result.empty = true
			}
			result.scope.ContentID = key.policy.content
		}
	}
	if in.Locale != "" {
		if result.scope.Locale != "" && result.scope.Locale != in.Locale {
			result.empty = true
		}
		result.scope.Locale = in.Locale
	}
	result.query.SiteID = a.SiteID
	result.query.ActorID = result.actor
	result.query.ContentID = uuid.Nil
	result.Release = OperationRelease{store: s, authority: a, operation: "listEditorialReviews", grant: grant, key: key, oauth: oauth, correlation: uuid.New()}
	return result, expiry, nil
}
func (s *Store) PrepareReviewQueue(ctx context.Context, a OperationAuthority) (ReviewQueueAccess, error) {
	var result ReviewQueueAccess
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var expiry time.Time
		var err error
		result, expiry, err = s.lockReviewQueue(ctx, tx, a, EditorialReviewQuery{})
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
func (s *Store) ReadReviewQueue(ctx context.Context, a OperationAuthority, in EditorialReviewQuery) (ReviewQueueResult, error) {
	if in.Limit < 1 || in.Limit > 101 || in.ContentID != uuid.Nil {
		return ReviewQueueResult{}, ErrInvalid
	}
	if in.Locale != "" {
		locale, err := CanonicalLocale(in.Locale)
		if err != nil {
			return ReviewQueueResult{}, err
		}
		in.Locale = locale
	}
	var result ReviewQueueResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		access, expiry, err := s.lockReviewQueue(ctx, tx, a, in)
		if err != nil {
			return err
		}
		result = ReviewQueueResult{Access: access, Items: []EditorialReview{}}
		if !access.empty {
			query, args := s.editorialReviewScopedPage(access.query, access.scope.Locale, access.scope.ContentID, access.scope.TypeID)
			rows, err := tx.QueryContext(ctx, s.bind(query), args...)
			if err != nil {
				return err
			}
			budget := 2<<20 - 1024
			for rows.Next() {
				v, e := scanEditorialReview(rows)
				if e != nil {
					rows.Close()
					return e
				}
				v.CanDecide = v.canDecide(access.actor, access.Release.grant)
				v.CanComment = v.canComment(access.actor, access.Release.grant)
				encoded, e := json.Marshal(v)
				if e != nil {
					rows.Close()
					return e
				}
				if len(encoded) > budget {
					rows.Close()
					return ErrReviewResponseTooLarge
				}
				budget -= len(encoded) + 1
				result.Items = append(result.Items, v)
			}
			err = rows.Err()
			closeErr := rows.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
			// The bounded cursor is closed before target hydration and locking.
			for _, v := range result.Items {
				status, err := s.contentStatus(ctx, tx, a.SiteID, v.ContentID)
				if err != nil {
					return err
				}
				result.Access.targets = append(result.Access.targets, reviewQueueTarget{v, status.TypeID})
			}
			if err = s.checkReviewQueueTargets(ctx, tx, result.Access); err != nil {
				return err
			}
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
func (s *Store) checkReviewQueueTargets(ctx context.Context, tx *sql.Tx, a ReviewQueueAccess) error {
	if len(a.targets) > 101 {
		return ErrInvalid
	}
	types := []uuid.UUID{}
	items := []uuid.UUID{}
	for _, p := range a.targets {
		types = append(types, p.typ)
		items = append(items, p.review.ContentID)
	}
	compare := func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) }
	slices.SortFunc(types, compare)
	slices.SortFunc(items, compare)
	// All type locks precede all item locks; both bounded sets have stable order.
	for _, typ := range slices.Compact(types) {
		if err := s.lockActiveDraftType(ctx, tx, a.scope.SiteID, typ); err != nil {
			return err
		}
	}
	if err := s.provisionPoint("review-queue:types-locked"); err != nil {
		return err
	}
	for _, id := range slices.Compact(items) {
		if err := s.lockEditorialItem(ctx, tx, a.scope.SiteID, id); err != nil {
			return err
		}
	}
	for _, p := range a.targets {
		status, err := s.contentStatus(ctx, tx, a.scope.SiteID, p.review.ContentID)
		if err != nil {
			return err
		}
		if status.Trashed || status.TypeID != p.typ || status.Locale != p.review.Locale || !a.Release.grant.Allows("content.read_draft", status.Locale, status.ContentID) || a.Release.key.id != uuid.Nil && !a.Release.key.policy.covers(status) {
			return ErrEditorialCredentials
		}
		current, err := s.editorialReview(ctx, tx, a.scope.SiteID, p.review.ContentID, p.review.Revision)
		if err != nil {
			return err
		}
		current.CanDecide = current.canDecide(a.actor, a.Release.grant)
		current.CanComment = current.canComment(a.actor, a.Release.grant)
		if !sameEditorialReviewProof(p.review, current) || a.query.PendingOnly && (current.State != "pending" || current.Revision != current.CurrentRevision) || a.query.AssignedToMe && (current.ReviewerID == nil || *current.ReviewerID != a.actor) {
			return ErrConflict
		}
	}
	return nil
}
func (s *Store) FenceReviewQueueRelease(ctx context.Context, old ReviewQueueAccess) error {
	if old.Release.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		current, expiry, err := s.lockReviewQueue(ctx, tx, old.Release.authority, old.query)
		if err != nil {
			return err
		}
		if current.Release.grant != old.Release.grant || current.Release.key != old.Release.key || current.Release.oauth != old.Release.oauth || current.scope != old.scope || current.actor != old.actor || current.empty != old.empty {
			return ErrEditorialCredentials
		}
		if err = s.checkReviewQueueTargets(ctx, tx, old); err != nil {
			return err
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
