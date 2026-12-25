package storage

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"math"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"time"
)

// lockDiscussionOperation resolves a real current target. General OAuth grants
// never synthesize a selected-article authority or inherit article scopes.
func (s *Store) lockDiscussionOperation(ctx context.Context, tx *sql.Tx, a OperationAuthority, operation string, content uuid.UUID, write bool) (OperationRelease, time.Time, error) {
	definition, ok := machineops.Lookup(operation)
	if !ok || definition.Domain != "discussion" || definition.BindingKind != "per_call" || definition.ScopeKind != "article" || content == uuid.Nil {
		return OperationRelease{}, time.Time{}, ErrEditorialCredentials
	}
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, operation)
	if err != nil {
		return OperationRelease{}, expiry, err
	}
	target, err := s.contentStatus(ctx, tx, a.SiteID, content)
	if err != nil {
		return OperationRelease{}, expiry, err
	}
	// Moderators address an article's discussion without reading its draft.
	if target.Trashed || !grant.Access().Item(CapReadDraft, Target{Locale: target.Locale}) && !grant.Access().Item(CapDiscussion, Target{Locale: target.Locale}) ||
		key.id != uuid.Nil && !key.policy.covers(target) {
		return OperationRelease{}, expiry, ErrNotFound
	}
	if !grant.Access().Item(CapDiscussion, Target{Locale: target.Locale}) {
		return OperationRelease{}, expiry, ErrForbidden
	}
	if write {
		_, err = s.lockDiscussionContent(ctx, tx, a.SiteID, content)
	} else {
		err = s.lockEditorialItem(ctx, tx, a.SiteID, content)
	}
	if err != nil {
		return OperationRelease{}, expiry, err
	}
	current, err := s.contentStatus(ctx, tx, a.SiteID, content)
	if err != nil {
		return OperationRelease{}, expiry, err
	}
	if current.Trashed || current.Locale != target.Locale || current.TypeID != target.TypeID {
		return OperationRelease{}, expiry, ErrNotFound
	}
	return OperationRelease{store: s, authority: a, operation: operation, access: grant.Access(), key: key, oauth: oauth, correlation: uuid.New(), content: content, typ: target.TypeID, locale: target.Locale}, expiry, nil
}

func (s *Store) PrepareDiscussionOperation(ctx context.Context, a OperationAuthority, operation string, content uuid.UUID) (OperationRelease, error) {
	var release OperationRelease
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var expiry time.Time
		var err error
		if operation == "getDiscussionSettings" || operation == "setDiscussionSettings" {
			var grant UserGrant
			var key personalKeyProof
			var oauth remoteMCPSiteProof
			grant, expiry, key, oauth, err = s.lockSiteOperation(ctx, tx, a, operation)
			release = OperationRelease{store: s, authority: a, operation: operation, access: grant.Access(), key: key, oauth: oauth, correlation: uuid.New()}
		} else {
			release, expiry, err = s.lockDiscussionOperation(ctx, tx, a, operation, content, false)
		}
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return OperationRelease{}, err
	}
	return release, nil
}

type OperationDiscussionChange struct {
	ContentID, CommentID   uuid.UUID
	ExpectedVersion        int64
	Status                 DiscussionStatus
	CommentsOpen           bool
	ClientLimit, SiteLimit int
}
type OperationDiscussionResult struct {
	Comment  DiscussionComment
	Policy   DiscussionPolicy
	Settings DiscussionRatePolicy
	Version  int64
	Conflict bool
	Release  OperationRelease
}

// WriteOperationDiscussion keeps issuing authority and the native target locks
// through the native CAS mutation, native audit and final commit-time expiry.
func (s *Store) WriteOperationDiscussion(ctx context.Context, a OperationAuthority, operation string, in OperationDiscussionChange) (OperationDiscussionResult, error) {
	if in.ExpectedVersion < 0 || in.ExpectedVersion == math.MaxInt64 {
		return OperationDiscussionResult{}, ErrInvalid
	}
	switch operation {
	case "moderateDiscussion":
		if in.CommentID == uuid.Nil || in.ExpectedVersion < 1 || !in.Status.valid() || in.Status == DiscussionPostTrashed {
			return OperationDiscussionResult{}, ErrInvalid
		}
	case "setDiscussionPolicy":
	case "setDiscussionSettings":
		if in.ClientLimit < 1 || in.ClientLimit > 255 || in.SiteLimit < in.ClientLimit || in.SiteLimit > 100000 {
			return OperationDiscussionResult{}, ErrInvalid
		}
	default:
		return OperationDiscussionResult{}, ErrInvalid
	}
	var result OperationDiscussionResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		result = OperationDiscussionResult{}
		var expiry time.Time
		var err error
		if operation == "setDiscussionSettings" {
			var grant UserGrant
			var key personalKeyProof
			var oauth remoteMCPSiteProof
			grant, expiry, key, oauth, err = s.lockSiteOperation(ctx, tx, a, operation)
			result.Release = OperationRelease{store: s, authority: a, operation: operation, access: grant.Access(), key: key, oauth: oauth, correlation: uuid.New()}
		} else {
			result.Release, expiry, err = s.lockDiscussionOperation(ctx, tx, a, operation, in.ContentID, true)
		}
		if err != nil {
			return err
		}
		actor := a.ActorID
		if a.Kind == EditorialOAuth {
			actor = result.Release.oauth.grant.actor
		}
		switch operation {
		case "moderateDiscussion":
			result.Comment, err = s.moderateDiscussionTx(ctx, tx, DiscussionModeration{SiteID: a.SiteID, ContentID: in.ContentID, ID: in.CommentID, ActorID: actor, Status: in.Status, ExpectedVersion: in.ExpectedVersion})
			if errors.Is(err, ErrConflict) {
				result.Comment, err = s.getDiscussionComment(ctx, tx, a.SiteID, in.ContentID, in.CommentID, "")
				result.Conflict = true
			}
			result.Version = result.Comment.Version
		case "setDiscussionPolicy":
			result.Policy, err = s.setDiscussionPolicyTx(ctx, tx, DiscussionPolicyChange{SiteID: a.SiteID, ContentID: in.ContentID, ActorID: actor, CommentsOpen: in.CommentsOpen, ExpectedVersion: in.ExpectedVersion})
			if errors.Is(err, ErrConflict) {
				result.Policy, _, err = s.readDiscussionPolicy(ctx, tx, a.SiteID, in.ContentID)
				result.Conflict = true
			}
			result.Version = result.Policy.Version
		case "setDiscussionSettings":
			result.Settings, err = s.setDiscussionRatePolicyTx(ctx, tx, a.SiteID, in.ExpectedVersion, in.ClientLimit, in.SiteLimit)
			if errors.Is(err, ErrConflict) {
				var limits discussionSubmissionLimits
				limits, err = s.lockDiscussionSubmissionLimits(ctx, tx, a.SiteID)
				result.Settings = limits.policy
				result.Conflict = true
			}
			result.Version = result.Settings.Version
		}
		if err != nil {
			return err
		}
		if !result.Conflict {
			result.Release.committed = true
			if err = s.siteOperationEvent(ctx, tx, result.Release, "operation_committed", "committed"); err != nil {
				return err
			}
		}
		if err = s.provisionPoint("discussion-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return OperationDiscussionResult{}, err
	}
	return result, nil
}
