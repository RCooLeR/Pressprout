package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// WordPressAttribution records explicitly mapped editorial authorship and
// original publication chronology on one immutable article revision.
type WordPressAttribution struct {
	AuthorID    uuid.UUID `json:"author_id,omitzero"`
	PublishedAt time.Time `json:"published_at,omitzero"`
}

// IsZero reports that neither attribution field exists on the revision.
func (a WordPressAttribution) IsZero() bool {
	return a.AuthorID == uuid.Nil && a.PublishedAt.IsZero()
}

// withWordPressAttribution retains individually omitted import values.
func (a WordPressAttribution) withWordPressAttribution(in WordPressAttribution) WordPressAttribution {
	if in.AuthorID != uuid.Nil {
		a.AuthorID = in.AuthorID
	}
	if !in.PublishedAt.IsZero() {
		a.PublishedAt = in.PublishedAt
	}
	return a
}

func storedWordPressAttribution(author uuid.NullUUID, published sql.NullTime) WordPressAttribution {
	return WordPressAttribution{AuthorID: author.UUID, PublishedAt: published.Time.UTC()}
}

func (s *Store) readWordPressAttribution(ctx context.Context, tx *sql.Tx, id uuid.UUID, revision int64) (WordPressAttribution, error) {
	var author uuid.NullUUID
	var published sql.NullTime
	err := tx.QueryRowContext(ctx, s.bind(`SELECT author_id,source_published_at FROM wordpress_revision_attribution
		WHERE content_id=? AND revision=?`), s.id(id), revision).Scan(&author, &published)
	if errors.Is(err, sql.ErrNoRows) {
		return WordPressAttribution{}, nil
	}
	return storedWordPressAttribution(author, published), err
}

func (s *Store) insertWordPressAttribution(ctx context.Context, tx *sql.Tx, snap *Snapshot) error {
	if snap.Attribution.IsZero() {
		return nil
	}
	var author, published any
	if snap.Attribution.AuthorID != uuid.Nil {
		author = s.id(snap.Attribution.AuthorID)
	}
	if !snap.Attribution.PublishedAt.IsZero() {
		published = snap.Attribution.PublishedAt
	}
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO wordpress_revision_attribution
		(content_id,revision,author_id,source_published_at) VALUES (?,?,?,?)`),
		s.id(snap.ContentID), snap.Revision, author, published)
	return err
}

func (s *Store) verifyWordPressAuthor(ctx context.Context, tx *sql.Tx, site, id uuid.UUID) error {
	if id == uuid.Nil {
		return nil
	}
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	var found int
	err := tx.QueryRowContext(ctx, s.bind("SELECT 1 FROM site_users WHERE site_id=? AND user_id=? AND username IS NOT NULL"+lock), s.id(site), s.id(id)).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalid
	}
	return err
}
