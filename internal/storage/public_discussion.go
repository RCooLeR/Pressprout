package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// A closed discussion with approved entries remains readable. The same
// indexed predicate controls the article link and the public discussion URL.
// Both callers bind p to the current publication on the requested host.
const publicDiscussionEligible = `(EXISTS (
	SELECT 1 FROM discussion_policies pol WHERE pol.site_id=p.site_id AND pol.content_id=p.content_id AND pol.comments_open
) OR EXISTS (
	SELECT 1 FROM discussion_comments dc WHERE dc.site_id=p.site_id AND dc.content_id=p.content_id AND dc.status='approved'
))`

// The publication must have a canonical route and an active content type.
const publicDiscussionPublicationJoins = `JOIN routes r ON r.site_id=p.site_id AND r.host_id=p.host_id AND r.content_id=p.content_id
	AND r.kind='canonical' AND r.normalized_path=p.canonical_path
	JOIN content_types t ON t.site_id=p.site_id AND t.type_id=p.type_id AND t.provisioning_state='active'`

const publicDiscussionPublicationScope = `p.site_id=? AND p.host_id=? AND p.visibility='public'`

type PublicDiscussionPage struct {
	Title, Locale, Path string
	Open                bool
	Comments            []PublicDiscussionComment
	Next                *DiscussionCursor
}

// PublicDiscussion is one approved comment with its article and reply context.
type PublicDiscussion struct {
	Title, Locale, Path string
	Open                bool
	Comment             PublicDiscussionComment
}

// PublicDiscussionComment contains only reader-visible values. A reply to a
// hidden comment has a zero ParentID and an empty ParentAuthor.
type PublicDiscussionComment struct {
	ID, ParentID                   uuid.UUID
	ParentAuthor, AuthorName, Body string
	Kind                           DiscussionKind
	CreatedAt                      time.Time
}

const publicDiscussionCommentQuery = `SELECT d.comment_id,parent.comment_id,COALESCE(parent.author_name,''),d.author_name,d.body,d.kind,d.created_at
	FROM discussion_comments d LEFT JOIN discussion_comments parent
	ON parent.site_id=d.site_id AND parent.content_id=d.content_id AND parent.comment_id=d.parent_id AND parent.status='approved'
	WHERE d.site_id=? AND d.content_id=? AND d.status='approved'`

func scanPublicDiscussionComment(row interface{ Scan(...any) error }) (PublicDiscussionComment, error) {
	var c PublicDiscussionComment
	var visibleParent uuid.NullUUID
	err := row.Scan(&c.ID, &visibleParent, &c.ParentAuthor, &c.AuthorName, &c.Body, &c.Kind, &c.CreatedAt)
	c.ParentID, c.CreatedAt = visibleParent.UUID, c.CreatedAt.UTC()
	return c, err
}

func (s *Store) readPublicDiscussionPublication(ctx context.Context, tx *sql.Tx, siteID, hostID, contentID uuid.UUID) (PublicDiscussion, error) {
	var discussion PublicDiscussion
	err := tx.QueryRowContext(ctx, s.bind(`SELECT p.title,p.locale,p.canonical_path,COALESCE(pol.comments_open,false)
		FROM published_items p `+publicDiscussionPublicationJoins+`
		LEFT JOIN discussion_policies pol ON pol.site_id=p.site_id AND pol.content_id=p.content_id
		WHERE `+publicDiscussionPublicationScope+` AND p.content_id=? AND `+publicDiscussionEligible),
		s.id(siteID), s.id(hostID), s.id(contentID)).Scan(&discussion.Title, &discussion.Locale, &discussion.Path, &discussion.Open)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return discussion, err
}

// ReadPublicDiscussionComment resolves a permalink by comment ID on the
// canonical public edition. The comment need not be on the first page.
func (s *Store) ReadPublicDiscussionComment(ctx context.Context, siteID, hostID, contentID, commentID uuid.UUID) (PublicDiscussion, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || contentID == uuid.Nil || commentID == uuid.Nil {
		return PublicDiscussion{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PublicDiscussion{}, err
	}
	defer tx.Rollback()
	discussion, err := s.readPublicDiscussionPublication(ctx, tx, siteID, hostID, contentID)
	if err != nil {
		return PublicDiscussion{}, err
	}
	discussion.Comment, err = scanPublicDiscussionComment(tx.QueryRowContext(ctx,
		s.bind(publicDiscussionCommentQuery+" AND d.comment_id=?"), s.id(siteID), s.id(contentID), s.id(commentID)))
	if errors.Is(err, sql.ErrNoRows) {
		return PublicDiscussion{}, ErrNotFound
	}
	if err != nil {
		return PublicDiscussion{}, err
	}
	return discussion, tx.Commit()
}

// ReadPublicDiscussion resolves the publication and a bounded page in one
// snapshot so a moderation or unpublish operation cannot mix their states.
func (s *Store) ReadPublicDiscussion(ctx context.Context, siteID, hostID, id uuid.UUID, after *DiscussionCursor, limit int) (PublicDiscussionPage, error) {
	if siteID == uuid.Nil || hostID == uuid.Nil || id == uuid.Nil || limit < 1 || limit > 100 {
		return PublicDiscussionPage{}, ErrInvalid
	}
	query := publicDiscussionCommentQuery
	args := []any{s.id(siteID), s.id(id)}
	if after != nil {
		instant, valid := archiveInstant(after.CreatedAt)
		if !valid || after.ID == uuid.Nil {
			return PublicDiscussionPage{}, ErrInvalid
		}
		query += " AND (d.created_at<? OR (d.created_at=? AND d.comment_id<?))"
		args = append(args, instant, instant, s.id(after.ID))
	}
	query += " ORDER BY d.created_at DESC,d.comment_id DESC LIMIT ?"
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return PublicDiscussionPage{}, err
	}
	defer tx.Rollback()
	discussion, err := s.readPublicDiscussionPublication(ctx, tx, siteID, hostID, id)
	if err != nil {
		return PublicDiscussionPage{}, err
	}
	page := PublicDiscussionPage{Title: discussion.Title, Locale: discussion.Locale, Path: discussion.Path, Open: discussion.Open}
	rows, err := tx.QueryContext(ctx, s.bind(query), append(args, limit+1)...)
	if err != nil {
		return PublicDiscussionPage{}, err
	}
	defer rows.Close()
	textBytes := 0
	for rows.Next() {
		c, err := scanPublicDiscussionComment(rows)
		if err != nil {
			return PublicDiscussionPage{}, err
		}
		textBytes += len(c.Body) + len(c.AuthorName) + len(c.ParentAuthor)
		if len(page.Comments) == limit || (len(page.Comments) > 0 && textBytes > maxDiscussionPageTextBytes) {
			last := page.Comments[len(page.Comments)-1]
			page.Next = &DiscussionCursor{CreatedAt: last.CreatedAt, ID: last.ID}
			break
		}
		page.Comments = append(page.Comments, c)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return PublicDiscussionPage{}, err
	}
	return page, tx.Commit()
}
