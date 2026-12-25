package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

type DiscussionStatus string

const (
	DiscussionApproved    DiscussionStatus = "approved"
	DiscussionPending     DiscussionStatus = "pending"
	DiscussionTrash       DiscussionStatus = "trash"
	DiscussionSpam        DiscussionStatus = "spam"
	DiscussionPostTrashed DiscussionStatus = "post_trashed"
)

func (status DiscussionStatus) valid() bool {
	switch status {
	case DiscussionApproved, DiscussionPending, DiscussionTrash, DiscussionSpam, DiscussionPostTrashed:
		return true
	default:
		return false
	}
}

type DiscussionKind string

const (
	DiscussionCommentKind DiscussionKind = "comment"
	DiscussionPingback    DiscussionKind = "pingback"
	DiscussionTrackback   DiscussionKind = "trackback"
)

type DiscussionComment struct {
	ID               uuid.UUID
	ParentID         uuid.UUID
	SiteID           uuid.UUID
	ContentID        uuid.UUID
	ArticleTitle     string
	Status           DiscussionStatus
	Kind             DiscussionKind
	AuthorName       string
	ParentAuthorName string
	Body             string
	CreatedAt        time.Time
	Version          int64
}

type DiscussionCursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

// Page limits count source bytes as well as entries. This leaves room for
// HTML escaping or JSON encoding when a thread contains unusually long posts.
const maxDiscussionPageTextBytes = 1 << 20

type DiscussionQuery struct {
	SiteID    uuid.UUID
	ContentID uuid.UUID
	Status    DiscussionStatus
	Limit     int
	After     *DiscussionCursor
}

type DiscussionPage struct {
	Comments []DiscussionComment
	Next     *DiscussionCursor
}

type DiscussionModeration struct {
	SiteID          uuid.UUID
	ContentID       uuid.UUID
	ID              uuid.UUID
	ActorID         uuid.UUID
	Status          DiscussionStatus
	ExpectedVersion int64
}

const discussionColumns = "d.comment_id,d.parent_id,d.status,d.kind,d.author_name,d.body,d.created_at,d.version"

func scanDiscussion(row interface{ Scan(...any) error }, siteID uuid.UUID) (DiscussionComment, error) {
	comment := DiscussionComment{SiteID: siteID}
	err := row.Scan(&comment.ID, &comment.ParentID, &comment.Status, &comment.Kind, &comment.AuthorName,
		&comment.Body, &comment.CreatedAt, &comment.Version, &comment.ParentAuthorName, &comment.ContentID, &comment.ArticleTitle)
	comment.CreatedAt = comment.CreatedAt.UTC()
	return comment, err
}

// ListDiscussion returns newest comments first, scoped to one article edition.
func (s *Store) ListDiscussion(ctx context.Context, in DiscussionQuery) (DiscussionPage, error) {
	return s.listDiscussion(ctx, in, nil)
}

// PendingDiscussion is a Desk session collection. Machine credentials retain
// their per-article binding. Pin the session grant through response release.
func (s *Store) PendingDiscussion(ctx context.Context, a OperationAuthority, in DiscussionQuery) (DiscussionPage, OperationRelease, error) {
	if a.Kind != EditorialSession {
		return DiscussionPage{}, OperationRelease{}, ErrEditorialCredentials
	}
	release, err := s.PrepareSiteOperation(ctx, a, "listDiscussion")
	if err != nil {
		return DiscussionPage{}, OperationRelease{}, err
	}
	in.SiteID, in.ContentID, in.Status = a.SiteID, uuid.Nil, DiscussionPending
	reach := release.access.Reach(CapDiscussion)
	page, err := s.listDiscussion(ctx, in, &reach)
	return page, release, err
}

func (s *Store) listDiscussion(ctx context.Context, in DiscussionQuery, queue *Reach) (DiscussionPage, error) {
	if in.Limit == 0 {
		in.Limit = 20
	}
	if in.SiteID == uuid.Nil || (queue == nil && in.ContentID == uuid.Nil) || in.Limit < 1 || in.Limit > 100 ||
		(in.Status != "" && !in.Status.valid()) {
		return DiscussionPage{}, ErrInvalid
	}
	projection, joins := "''", ""
	if queue != nil {
		projection = "COALESCE(pub.title,'')"
		joins = ` JOIN content_items i ON i.site_id=d.site_id AND i.content_id=d.content_id AND i.trashed=FALSE
			LEFT JOIN published_items pub ON pub.site_id=d.site_id AND pub.content_id=d.content_id AND pub.visibility='public'`
	}
	query := "SELECT " + discussionColumns + ",COALESCE(p.author_name,''),d.content_id," + projection + " FROM discussion_comments d" + joins + `
		LEFT JOIN discussion_comments p ON p.site_id=d.site_id AND p.content_id=d.content_id AND p.comment_id=d.parent_id
		WHERE d.site_id=?`
	args := []any{s.id(in.SiteID)}
	if queue == nil {
		query += " AND d.content_id=?"
		args = append(args, s.id(in.ContentID))
	} else if clause, reachArgs := s.reachWhere(*queue, "i"); clause != "" {
		query += " AND " + clause
		args = append(args, reachArgs...)
	}
	if in.Status != "" {
		query += " AND d.status=?"
		args = append(args, in.Status)
	}
	if in.After != nil {
		instant, valid := archiveInstant(in.After.CreatedAt)
		if !valid || in.After.ID == uuid.Nil {
			return DiscussionPage{}, ErrInvalid
		}
		query += " AND (d.created_at<? OR (d.created_at=? AND d.comment_id<?))"
		args = append(args, instant, instant, s.id(in.After.ID))
	}
	query += " ORDER BY d.created_at DESC,d.comment_id DESC LIMIT ?"
	rows, err := s.db.QueryContext(ctx, s.bind(query), append(args, in.Limit+1)...)
	if err != nil {
		return DiscussionPage{}, err
	}
	defer rows.Close()
	page := DiscussionPage{Comments: make([]DiscussionComment, 0, in.Limit)}
	textBytes := 0
	for rows.Next() {
		comment, err := scanDiscussion(rows, in.SiteID)
		if err != nil {
			return DiscussionPage{}, err
		}
		textBytes += len(comment.Body) + len(comment.AuthorName) + len(comment.ParentAuthorName) + len(comment.ArticleTitle)
		if len(page.Comments) == in.Limit || (len(page.Comments) > 0 && textBytes > maxDiscussionPageTextBytes) {
			last := page.Comments[len(page.Comments)-1]
			page.Next = &DiscussionCursor{CreatedAt: last.CreatedAt, ID: last.ID}
			break
		}
		page.Comments = append(page.Comments, comment)
	}
	return page, rows.Err()
}

func (s *Store) GetDiscussionComment(ctx context.Context, siteID, contentID, id uuid.UUID) (DiscussionComment, error) {
	if siteID == uuid.Nil || contentID == uuid.Nil || id == uuid.Nil {
		return DiscussionComment{}, ErrInvalid
	}
	return s.getDiscussionComment(ctx, s.db, siteID, contentID, id, "")
}

func (s *Store) getDiscussionComment(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, siteID, contentID, id uuid.UUID, lock string) (DiscussionComment, error) {
	// A scalar lookup returns the same parent label as the editorial list.
	// The moderation lock covers only the selected comment on all three engines.
	query := "SELECT " + discussionColumns + `,COALESCE((SELECT p.author_name FROM discussion_comments p
		WHERE p.site_id=d.site_id AND p.content_id=d.content_id AND p.comment_id=d.parent_id),''),d.content_id,''
		FROM discussion_comments d WHERE d.site_id=? AND d.content_id=? AND d.comment_id=?` + lock
	comment, err := scanDiscussion(db.QueryRowContext(ctx, s.bind(query), s.id(siteID), s.id(contentID), s.id(id)), siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return DiscussionComment{}, ErrNotFound
	}
	return comment, err
}

// DiscussionOpen reads the imported edition's discussion policy. A new
// edition defaults to closed until it has an explicit policy.
func (s *Store) DiscussionOpen(ctx context.Context, siteID, contentID uuid.UUID) (bool, error) {
	if siteID == uuid.Nil || contentID == uuid.Nil {
		return false, ErrInvalid
	}
	var open bool
	err := s.db.QueryRowContext(ctx, s.bind("SELECT comments_open FROM discussion_policies WHERE site_id=? AND content_id=?"),
		s.id(siteID), s.id(contentID)).Scan(&open)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return open, err
}

// ModerateDiscussion records a local decision and protects the reviewed
// comment from subsequent source changes. Even a confirmation of the existing
// status records that the editor has reviewed this version.
func (s *Store) ModerateDiscussion(ctx context.Context, in DiscussionModeration) (DiscussionComment, error) {
	if in.SiteID == uuid.Nil || in.ContentID == uuid.Nil || in.ID == uuid.Nil || in.ActorID == uuid.Nil ||
		in.ExpectedVersion < 1 || !in.Status.valid() || in.Status == DiscussionPostTrashed {
		return DiscussionComment{}, ErrInvalid
	}
	var comment DiscussionComment
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		comment, err = s.moderateDiscussionTx(ctx, tx, in)
		return err
	})
	if err != nil {
		return DiscussionComment{}, err
	}
	return comment, nil
}

func (s *Store) moderateDiscussionTx(ctx context.Context, tx *sql.Tx, in DiscussionModeration) (DiscussionComment, error) {
	var comment DiscussionComment

	current, err := s.getDiscussionComment(ctx, tx, in.SiteID, in.ContentID, in.ID, " FOR UPDATE")
	if err != nil {
		return DiscussionComment{}, err
	}
	if current.Version != in.ExpectedVersion {
		return DiscussionComment{}, ErrConflict
	}
	_, err = tx.ExecContext(ctx, s.bind(`UPDATE discussion_comments SET status=?,locally_moderated=true,version=version+1
			WHERE site_id=? AND content_id=? AND comment_id=?`), in.Status, s.id(in.SiteID), s.id(in.ContentID), s.id(in.ID))
	if err != nil {
		return DiscussionComment{}, err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO discussion_moderation_audit
			(site_id,content_id,comment_id,version,actor_id,previous_status,status,created_at) VALUES (?,?,?,?,?,?,?,?)`),
		s.id(in.SiteID), s.id(in.ContentID), s.id(in.ID), current.Version+1, s.id(in.ActorID),
		current.Status, in.Status, s.now().UTC())
	if err != nil {
		return DiscussionComment{}, err
	}
	current.Status = in.Status
	current.Version++
	comment = current
	return comment, nil
}
