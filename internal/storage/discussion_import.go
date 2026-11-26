package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

type DiscussionSnapshot struct {
	SiteID        uuid.UUID
	SourceKey     string
	ExternalID    int64
	CommentStatus string
	Comments      []DiscussionSourceComment
}

type DiscussionSourceComment struct {
	ExternalID       int64
	ParentExternalID int64
	Status           DiscussionStatus
	Kind             DiscussionKind
	AuthorName       string
	Body             string
	CreatedAt        time.Time
}

type DiscussionImportResult struct {
	Created   int
	Updated   int
	Unchanged int
	Preserved int
}

type importedDiscussionComment struct {
	fingerprint []byte
	parentID    uuid.UUID
	moderated   bool
}

type discussionChange struct {
	source      DiscussionSourceComment
	id          uuid.UUID
	parentID    uuid.UUID
	fingerprint [32]byte
}

const discussionBatchSize = 100

// MaxDiscussionAuthorBytes is the portable limit for the source display name.
const MaxDiscussionAuthorBytes = 65535

// ValidDiscussionCreatedAt reports whether every supported engine can store the instant.
func ValidDiscussionCreatedAt(value time.Time) bool {
	_, valid := archiveInstant(value)
	return valid
}

func discussionCommentID(contentID uuid.UUID, externalID int64) uuid.UUID {
	return uuid.NewSHA1(contentID, []byte("pressprout:wordpress:comment:"+strconv.FormatInt(externalID, 10)))
}

// ImportDiscussion applies the supplied WordPress comments after the article
// has an import checkpoint. Omissions leave stored comments in place.
func (s *Store) ImportDiscussion(ctx context.Context, snapshot DiscussionSnapshot) (DiscussionImportResult, error) {
	if snapshot.SiteID == uuid.Nil || snapshot.ExternalID < 1 || !wordpressSourceKey.MatchString(snapshot.SourceKey) ||
		(snapshot.CommentStatus != "" && snapshot.CommentStatus != "open" && snapshot.CommentStatus != "closed") {
		return DiscussionImportResult{}, ErrInvalid
	}
	contentID := WordPressContentID(snapshot.SiteID, snapshot.SourceKey, snapshot.ExternalID)
	changes, err := discussionSnapshotChanges(contentID, snapshot.Comments)
	if err != nil {
		return DiscussionImportResult{}, err
	}
	var result DiscussionImportResult
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		var checkpoint uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind(`SELECT content_id FROM wordpress_import_items
			WHERE site_id=? AND source_key=? AND external_id=? FOR UPDATE`),
			s.id(snapshot.SiteID), snapshot.SourceKey, snapshot.ExternalID).Scan(&checkpoint)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if checkpoint != contentID {
			return ErrConflict
		}
		result, err = s.applyDiscussionSnapshot(ctx, tx, snapshot, contentID, changes)
		return err
	})
	if err != nil {
		return DiscussionImportResult{}, err
	}
	return result, nil
}

func discussionSnapshotChanges(contentID uuid.UUID, comments []DiscussionSourceComment) ([]discussionChange, error) {
	changes := make([]discussionChange, 0, len(comments))
	ids := make(map[int64]struct{}, len(comments))
	for _, comment := range comments {
		instant, valid := archiveInstant(comment.CreatedAt)
		if comment.ExternalID < 1 || comment.ParentExternalID < 0 || !comment.Status.valid() || !valid ||
			(comment.Kind != DiscussionCommentKind && comment.Kind != DiscussionPingback && comment.Kind != DiscussionTrackback) ||
			!validDiscussionText(comment.AuthorName) || len(comment.AuthorName) > MaxDiscussionAuthorBytes ||
			!validDiscussionText(comment.Body) || len(comment.Body) > 512<<10 {
			return nil, fmt.Errorf("%w: invalid source comment %d", ErrInvalid, comment.ExternalID)
		}
		if _, duplicate := ids[comment.ExternalID]; duplicate {
			return nil, fmt.Errorf("%w: duplicate source comment %d", ErrInvalid, comment.ExternalID)
		}
		ids[comment.ExternalID] = struct{}{}
		comment.CreatedAt = instant
		encoded, err := json.Marshal(comment)
		if err != nil {
			return nil, err
		}
		change := discussionChange{
			source:      comment,
			id:          discussionCommentID(contentID, comment.ExternalID),
			fingerprint: sha256.Sum256(encoded),
		}
		if comment.ParentExternalID != 0 {
			change.parentID = discussionCommentID(contentID, comment.ParentExternalID)
		}
		changes = append(changes, change)
	}
	return changes, nil
}

func validDiscussionText(value string) bool {
	return utf8.ValidString(value) && strings.IndexByte(value, 0) < 0
}

func (s *Store) applyDiscussionSnapshot(ctx context.Context, tx *sql.Tx, snapshot DiscussionSnapshot, contentID uuid.UUID, changes []discussionChange) (DiscussionImportResult, error) {
	var result DiscussionImportResult
	if snapshot.CommentStatus == "" && len(changes) == 0 {
		return result, nil
	}
	if _, err := s.lockDiscussionContent(ctx, tx, snapshot.SiteID, contentID); err != nil {
		return result, err
	}
	if snapshot.CommentStatus != "" {
		if err := s.importDiscussionPolicy(ctx, tx, snapshot.SiteID, contentID, snapshot.CommentStatus == "open"); err != nil {
			return result, err
		}
	}
	if len(changes) == 0 {
		return result, nil
	}
	existing, err := s.lockDiscussionSnapshot(ctx, tx, snapshot.SiteID, contentID)
	if err != nil {
		return result, err
	}
	parents := make(map[uuid.UUID]uuid.UUID, len(existing)+len(changes))
	for id, comment := range existing {
		parents[id] = comment.parentID
	}
	for _, change := range changes {
		parents[change.id] = change.parentID
	}
	if err := validateDiscussionParents(parents); err != nil {
		return result, err
	}
	var inserts, replies, updates []discussionChange
	for _, change := range changes {
		stored, exists := existing[change.id]
		switch {
		case !exists:
			result.Created++
			inserts = append(inserts, change)
			if change.parentID != uuid.Nil {
				replies = append(replies, change)
			}
		case bytes.Equal(stored.fingerprint, change.fingerprint[:]):
			result.Unchanged++
			continue
		case stored.moderated:
			result.Preserved++
			parents[change.id] = stored.parentID
			continue
		default:
			result.Updated++
			updates = append(updates, change)
		}
	}
	if result.Preserved > 0 {
		if err := validateDiscussionParents(parents); err != nil {
			return result, err
		}
	}
	// Insert the new vertices before applying their parent relationships so
	// a snapshot may list a child ahead of its parent.
	if err := s.insertDiscussionComments(ctx, tx, snapshot, contentID, inserts); err != nil {
		return result, err
	}
	for batch := range slices.Chunk(replies, discussionBatchSize) {
		if err := s.linkNewDiscussionReplies(ctx, tx, snapshot.SiteID, contentID, batch); err != nil {
			return result, err
		}
	}
	for _, change := range updates {
		if err := s.updateDiscussionComment(ctx, tx, snapshot.SiteID, contentID, change); err != nil {
			return result, err
		}
	}
	return result, nil
}

func (s *Store) lockDiscussionSnapshot(ctx context.Context, tx *sql.Tx, siteID, contentID uuid.UUID) (map[uuid.UUID]importedDiscussionComment, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT comment_id,parent_id,source_fingerprint,locally_moderated
		FROM discussion_comments WHERE site_id=? AND content_id=? ORDER BY comment_id FOR UPDATE`),
		s.id(siteID), s.id(contentID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	existing := make(map[uuid.UUID]importedDiscussionComment)
	for rows.Next() {
		var id uuid.UUID
		var comment importedDiscussionComment
		if err := rows.Scan(&id, &comment.parentID, &comment.fingerprint, &comment.moderated); err != nil {
			return nil, err
		}
		existing[id] = comment
	}
	return existing, rows.Err()
}

func validateDiscussionParents(parents map[uuid.UUID]uuid.UUID) error {
	visited := make(map[uuid.UUID]bool, len(parents))
	var path []uuid.UUID
	for id := range parents {
		path = path[:0]
		for current := id; current != uuid.Nil; {
			if done, seen := visited[current]; seen {
				if !done {
					return fmt.Errorf("%w: discussion parent cycle", ErrInvalid)
				}
				break
			}
			parent, exists := parents[current]
			if !exists {
				return fmt.Errorf("%w: missing discussion parent", ErrInvalid)
			}
			visited[current] = false
			path = append(path, current)
			current = parent
		}
		for _, current := range path {
			visited[current] = true
		}
	}
	return nil
}

func (s *Store) insertDiscussionComments(ctx context.Context, tx *sql.Tx, snapshot DiscussionSnapshot, contentID uuid.UUID, changes []discussionChange) error {
	const maxBatchBytes = 512 * 1024
	const prefix = `INSERT INTO discussion_comments
		(site_id,content_id,comment_id,status,kind,author_name,body,created_at,version,source_key,source_post_id,source_comment_id,source_fingerprint)
		VALUES `
	const tuple = "(?,?,?,?,?,?,?,?,1,?,?,?,?)"
	site := s.id(snapshot.SiteID)
	content := s.id(contentID)
	for len(changes) > 0 {
		var size, count int
		args := make([]any, 0, min(discussionBatchSize, len(changes))*12)
		for _, change := range changes[:min(discussionBatchSize, len(changes))] {
			comment := change.source
			// Reserve room for IDs, timestamps, source keys, and SQL framing.
			size += len(comment.AuthorName) + len(comment.Body) + 512
			if count > 0 && size > maxBatchBytes {
				break
			}
			count++
			args = append(args, site, content, s.id(change.id), comment.Status, comment.Kind, comment.AuthorName, comment.Body,
				comment.CreatedAt, snapshot.SourceKey, snapshot.ExternalID, comment.ExternalID, change.fingerprint[:])
		}
		query := prefix + tuple + strings.Repeat(","+tuple, count-1)
		_, err := tx.ExecContext(ctx, s.bind(query), args...)
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		changes = changes[count:]
	}
	return nil
}

func (s *Store) linkNewDiscussionReplies(ctx context.Context, tx *sql.Tx, siteID, contentID uuid.UUID, replies []discussionChange) error {
	assignment := " WHEN ? THEN ?"
	if s.engine == PostgreSQL {
		assignment = " WHEN ? THEN CAST(? AS UUID)"
	}
	query := "UPDATE discussion_comments SET parent_id=CASE comment_id" + strings.Repeat(assignment, len(replies)) +
		" END WHERE site_id=? AND content_id=? AND comment_id IN (?" + strings.Repeat(",?", len(replies)-1) + ")"
	args := make([]any, 0, 3*len(replies)+2)
	for _, reply := range replies {
		args = append(args, s.id(reply.id), s.id(reply.parentID))
	}
	args = append(args, s.id(siteID), s.id(contentID))
	for _, reply := range replies {
		args = append(args, s.id(reply.id))
	}
	_, err := tx.ExecContext(ctx, s.bind(query), args...)
	return err
}

func (s *Store) updateDiscussionComment(ctx context.Context, tx *sql.Tx, siteID, contentID uuid.UUID, change discussionChange) error {
	comment := change.source
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE discussion_comments
		SET parent_id=?,status=?,kind=?,author_name=?,body=?,created_at=?,version=version+1,source_fingerprint=?
		WHERE site_id=? AND content_id=? AND comment_id=?`),
		s.nullableID(change.parentID), comment.Status, comment.Kind, comment.AuthorName, comment.Body, comment.CreatedAt,
		change.fingerprint[:], s.id(siteID), s.id(contentID), s.id(change.id))
	return err
}
