package storage

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
)

type OperationFormPromotion struct {
	ContentID uuid.UUID
	Created   bool
	Release   FormReviewRelease
}

func (s *Store) PromoteOperationFormSubmission(ctx context.Context, a OperationAuthority, key string, id uuid.UUID, in PromoteFormSubmissionInput) (OperationFormPromotion, error) {
	if !formKeyPattern.MatchString(key) || id == uuid.Nil {
		return OperationFormPromotion{}, ErrInvalid
	}
	if in.Locale != "" {
		locale, err := CanonicalLocale(in.Locale)
		if err != nil {
			return OperationFormPromotion{}, err
		}
		in.Locale = locale
	}
	var result OperationFormPromotion
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		access, expiry, err := s.lockFormReviewOperation(ctx, tx, a, "createDraftFromFormSubmission")
		if err != nil {
			return err
		}
		result = OperationFormPromotion{Release: FormReviewRelease{OperationRelease: access.release}}
		result.Release.correlation = uuid.New()
		if access.empty {
			return ErrNotFound
		}
		actor := a.ActorID
		if a.Kind == EditorialOAuth {
			actor = access.release.oauth.grant.actor
		}
		if actor == uuid.Nil {
			return ErrEditorialCredentials
		}
		grant := access.release.grant
		grant.Locale = access.locale
		if err = s.promoteFormSubmissionTx(ctx, tx, a.SiteID, actor, key, id, in, grant, access.typ, &result.ContentID, &result.Created); err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, s.bind("SELECT type_id,locale FROM content_items WHERE site_id=? AND content_id=?"), s.id(a.SiteID), s.id(result.ContentID)).Scan(&result.Release.typ, &result.Release.locale); err != nil {
			return err
		}
		result.Release.schema, err = s.formReviewSchema(ctx, tx, a.SiteID, result.Release.typ)
		if err != nil {
			return err
		}
		result.Release.content = result.ContentID
		result.Release.OperationRelease.typ = result.Release.typ
		if err = s.siteOperationEvent(ctx, tx, result.Release.OperationRelease, "operation_committed", "committed"); err != nil {
			return err
		}
		if err = s.provisionPoint("form-promotion:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrWriteOutcomeUnknown) {
			return OperationFormPromotion{}, err
		}
		if result.Release.store == s {
			// The transaction rolled back. Only the issuing authority is fenced;
			// a draft created by this attempt no longer exists.
			result.Release.content, result.Release.typ = uuid.Nil, uuid.Nil
			result.Release.OperationRelease.typ = uuid.Nil
			if fence := s.fenceFormReviewRelease(ctx, result.Release, false); fence != nil {
				return OperationFormPromotion{}, fence
			}
		}
		return OperationFormPromotion{}, err
	}
	result.Release.committed = true
	if err = s.provisionPoint("form-promotion:committed"); err != nil {
		return OperationFormPromotion{}, ErrWriteOutcomeUnknown
	}
	return result, nil
}
