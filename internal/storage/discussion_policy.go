package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

type DiscussionPolicy struct {
	CommentsOpen bool  `json:"comments_open"`
	Version      int64 `json:"version"`
}

type DiscussionPolicyChange struct {
	SiteID, ContentID, ActorID uuid.UUID
	CommentsOpen               bool
	ExpectedVersion            int64
}

// GetDiscussionPolicy returns a closed, version-zero policy for an edition
// with no stored policy.
func (s *Store) GetDiscussionPolicy(ctx context.Context, siteID, contentID uuid.UUID) (DiscussionPolicy, error) {
	if siteID == uuid.Nil || contentID == uuid.Nil {
		return DiscussionPolicy{}, ErrInvalid
	}
	var policy DiscussionPolicy
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT COALESCE(p.comments_open,false),COALESCE(p.version,0)
		FROM content_items i LEFT JOIN discussion_policies p ON p.site_id=i.site_id AND p.content_id=i.content_id
		WHERE i.site_id=? AND i.content_id=? AND i.trashed=FALSE`), s.id(siteID), s.id(contentID)).
		Scan(&policy.CommentsOpen, &policy.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return DiscussionPolicy{}, ErrNotFound
	}
	return policy, err
}

// SetDiscussionPolicy records an editor decision independently of article
// revisions. Even saving the existing value protects it from future imports.
func (s *Store) SetDiscussionPolicy(ctx context.Context, in DiscussionPolicyChange) (DiscussionPolicy, error) {
	if in.SiteID == uuid.Nil || in.ContentID == uuid.Nil || in.ActorID == uuid.Nil || in.ExpectedVersion < 0 {
		return DiscussionPolicy{}, ErrInvalid
	}
	var updated DiscussionPolicy
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		updated, err = s.setDiscussionPolicyTx(ctx, tx, in)
		return err
	})
	if err != nil {
		return DiscussionPolicy{}, err
	}
	return updated, nil
}

// Lock the edition before its policy and any discussion entries. An edition
// exists even when it has no policy row, so first writes serialize too.
func (s *Store) lockDiscussionContent(ctx context.Context, tx *sql.Tx, siteID, contentID uuid.UUID) (bool, error) {
	var trashed bool
	err := tx.QueryRowContext(ctx, s.bind(`SELECT trashed FROM content_items
		WHERE site_id=? AND content_id=? FOR UPDATE`), s.id(siteID), s.id(contentID)).Scan(&trashed)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return trashed, err
}

func (s *Store) readDiscussionPolicy(ctx context.Context, tx *sql.Tx, siteID, contentID uuid.UUID) (DiscussionPolicy, bool, error) {
	var policy DiscussionPolicy
	var editorial bool
	err := tx.QueryRowContext(ctx, s.bind(`SELECT comments_open,version,editorial_override FROM discussion_policies
		WHERE site_id=? AND content_id=?`), s.id(siteID), s.id(contentID)).Scan(&policy.CommentsOpen, &policy.Version, &editorial)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return policy, editorial, err
}

func (s *Store) writeDiscussionPolicy(ctx context.Context, tx *sql.Tx, siteID, contentID uuid.UUID, policy DiscussionPolicy, editorial bool) error {
	if policy.Version == 1 {
		_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO discussion_policies
			(site_id,content_id,comments_open,version,editorial_override) VALUES (?,?,?,?,?)`),
			s.id(siteID), s.id(contentID), policy.CommentsOpen, policy.Version, editorial)
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE discussion_policies SET comments_open=?,version=?,editorial_override=?
		WHERE site_id=? AND content_id=?`), policy.CommentsOpen, policy.Version, editorial, s.id(siteID), s.id(contentID))
	return err
}

func (s *Store) importDiscussionPolicy(ctx context.Context, tx *sql.Tx, siteID, contentID uuid.UUID, open bool) error {
	current, editorial, err := s.readDiscussionPolicy(ctx, tx, siteID, contentID)
	if err != nil || editorial || (current.Version > 0 && current.CommentsOpen == open) {
		return err
	}
	return s.writeDiscussionPolicy(ctx, tx, siteID, contentID,
		DiscussionPolicy{CommentsOpen: open, Version: current.Version + 1}, false)
}

func (s *Store) setDiscussionPolicyTx(ctx context.Context, tx *sql.Tx, in DiscussionPolicyChange) (DiscussionPolicy, error) {
	var updated DiscussionPolicy

	trashed, err := s.lockDiscussionContent(ctx, tx, in.SiteID, in.ContentID)
	if err != nil {
		return DiscussionPolicy{}, err
	}
	if trashed {
		return DiscussionPolicy{}, ErrNotFound
	}
	current, _, err := s.readDiscussionPolicy(ctx, tx, in.SiteID, in.ContentID)
	if err != nil {
		return DiscussionPolicy{}, err
	}
	if current.Version != in.ExpectedVersion {
		return DiscussionPolicy{}, ErrConflict
	}
	updated = DiscussionPolicy{CommentsOpen: in.CommentsOpen, Version: current.Version + 1}
	if err := s.writeDiscussionPolicy(ctx, tx, in.SiteID, in.ContentID, updated, true); err != nil {
		return DiscussionPolicy{}, err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO discussion_policy_audit
			(site_id,content_id,version,actor_id,previous_comments_open,comments_open,created_at) VALUES (?,?,?,?,?,?,?)`),
		s.id(in.SiteID), s.id(in.ContentID), updated.Version, s.id(in.ActorID), current.CommentsOpen, updated.CommentsOpen, s.now().UTC())
	return updated, err
}
