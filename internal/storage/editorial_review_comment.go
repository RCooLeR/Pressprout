package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

type EditorialReviewComment struct {
	ID             uuid.UUID `json:"id"`
	AuthorID       uuid.UUID `json:"author_id"`
	AuthorUsername string    `json:"author_username,omitempty"`
	Body           string    `json:"body"`
	CreatedAt      time.Time `json:"created_at"`
}

type EditorialReviewCommentInput struct {
	SiteID, ContentID, ActorID, RequestID uuid.UUID
	Revision                              int64
	Body                                  string
}

type EditorialReviewCommentQuery struct {
	SiteID, ContentID, ActorID, After uuid.UUID
	Revision                          int64
	Limit                             int
}

func (s *Store) scopedEditorialReview(ctx context.Context, tx *sql.Tx, site, content uuid.UUID, revision int64, acc Access) (EditorialReview, error) {
	review, err := s.editorialReview(ctx, tx, site, content, revision)
	if err != nil {
		return EditorialReview{}, err
	}
	if review.trashed {
		return EditorialReview{}, ErrNotFound
	}
	if !acc.Item(CapReadDraft, Target{Locale: review.Locale, OwnerID: review.ownerID}) {
		return EditorialReview{}, ErrReviewForbidden
	}
	return review, nil
}

const editorialCommentSelect = `SELECT c.comment_id,c.author_id,COALESCE(u.username,'Erased account'),c.body,c.created_at
	FROM editorial_review_comments c JOIN site_users u ON u.site_id=c.site_id AND u.user_id=c.author_id
	WHERE c.site_id=? AND c.review_id=?`

func readEditorialComment(row editorialReviewScanner) (EditorialReviewComment, error) {
	var comment EditorialReviewComment
	err := row.Scan(&comment.ID, &comment.AuthorID, &comment.AuthorUsername, &comment.Body, &comment.CreatedAt)
	return comment, err
}

// AppendEditorialReviewComment retains independent notes without changing the
// edit or review version. The item lock orders idempotent appends and decisions.
func (s *Store) AppendEditorialReviewComment(ctx context.Context, in EditorialReviewCommentInput) (EditorialReviewComment, error) {
	if in.SiteID == uuid.Nil || in.ContentID == uuid.Nil || in.ActorID == uuid.Nil || in.RequestID == uuid.Nil ||
		in.Revision < 1 || strings.TrimSpace(in.Body) == "" || !validEditorialReviewNote(in.Body) {
		return EditorialReviewComment{}, ErrInvalid
	}
	var result EditorialReviewComment
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		return s.appendEditorialReviewCommentTx(ctx, tx, in, &result)
	})
	if err != nil {
		return EditorialReviewComment{}, err
	}
	return result, nil
}

func (s *Store) appendEditorialReviewCommentTx(ctx context.Context, tx *sql.Tx, in EditorialReviewCommentInput, result *EditorialReviewComment) error {
	grant, err := s.editorialReviewGrant(ctx, tx, in.SiteID, in.ActorID)
	if err != nil {
		return err
	}
	_, err = s.lockPublicationVersion(ctx, tx, PublicationChange{SiteID: in.SiteID, ContentID: in.ContentID, ActorID: in.ActorID}, true)
	if err != nil {
		return err
	}
	acc := grant.Access()
	review, err := s.scopedEditorialReview(ctx, tx, in.SiteID, in.ContentID, in.Revision, acc)
	if err != nil {
		return err
	}
	if !review.canComment(in.ActorID, acc) {
		return ErrReviewForbidden
	}
	query := s.bind(editorialCommentSelect + " AND c.request_id=?")
	args := []any{s.id(in.SiteID), s.id(review.ID), s.id(in.RequestID)}
	prior, err := readEditorialComment(tx.QueryRowContext(ctx, query, args...))
	if err == nil {
		if prior.AuthorID != in.ActorID || prior.Body != in.Body {
			return ErrConflict
		}
		*result = prior
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	commentID, err := uuid.NewV7()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO editorial_review_comments
		(comment_id,site_id,review_id,request_id,author_id,body,created_at) VALUES (?,?,?,?,?,?,?)`),
		s.id(commentID), s.id(in.SiteID), s.id(review.ID), s.id(in.RequestID), s.id(in.ActorID), in.Body, s.now().UTC().Truncate(time.Microsecond))
	if uniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	*result, err = readEditorialComment(tx.QueryRowContext(ctx, query, args...))
	return err
}

// EditorialReviewComments lists immutable notes for an exact review revision.
func (s *Store) EditorialReviewComments(ctx context.Context, in EditorialReviewCommentQuery) ([]EditorialReviewComment, error) {
	if in.SiteID == uuid.Nil || in.ContentID == uuid.Nil || in.ActorID == uuid.Nil || in.Revision < 1 || in.Limit < 1 || in.Limit > 101 {
		return nil, ErrInvalid
	}
	var result []EditorialReviewComment
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		return s.editorialReviewCommentsTx(ctx, tx, in, &result)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) editorialReviewCommentsTx(ctx context.Context, tx *sql.Tx, in EditorialReviewCommentQuery, result *[]EditorialReviewComment) error {
	grant, err := s.editorialReviewGrant(ctx, tx, in.SiteID, in.ActorID)
	if err != nil {
		return err
	}
	review, err := s.scopedEditorialReview(ctx, tx, in.SiteID, in.ContentID, in.Revision, grant.Access())
	if err != nil {
		return err
	}
	query := editorialCommentSelect
	args := []any{s.id(in.SiteID), s.id(review.ID)}
	if in.After != uuid.Nil {
		query += " AND c.comment_id>?"
		args = append(args, s.id(in.After))
	}
	rows, err := tx.QueryContext(ctx, s.bind(query+" ORDER BY c.comment_id LIMIT ?"), append(args, in.Limit)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	*result = make([]EditorialReviewComment, 0, in.Limit)
	for rows.Next() {
		comment, err := readEditorialComment(rows)
		if err != nil {
			return err
		}
		*result = append(*result, comment)
	}
	return rows.Err()
}
