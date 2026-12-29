package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// RevisionSummary is bounded editorial history metadata without content bodies.
type RevisionSummary struct {
	Revision               int64      `json:"revision"`
	SchemaVersion          int64      `json:"schema_version"`
	Title                  string     `json:"title"`
	CreatedAt              time.Time  `json:"created_at"`
	SharedEditionID        *uuid.UUID `json:"shared_edition_id,omitempty"`
	FeaturedImageVersionID *uuid.UUID `json:"featured_image_version_id,omitempty"`
	// Editor is the account that saved the revision, empty once erased.
	// AgentName names the agent that saved it for Editor, if any: the desk
	// shows "Claude, on behalf of Olena".
	Editor    string `json:"editor,omitempty"`
	AgentName string `json:"agent_name,omitempty"`
}

func (s *Store) revisionScope(scope EditorialScope, id uuid.UUID) (string, []any, error) {
	if scope.SiteID == uuid.Nil || id == uuid.Nil {
		return "", nil, ErrInvalid
	}
	if scope.ContentID != uuid.Nil && scope.ContentID != id {
		return "", nil, ErrNotFound
	}
	reach := scope.effectiveReach()
	if reach.Empty() {
		return "", nil, ErrNotFound
	}
	predicate := "i.site_id=? AND i.content_id=? AND i.trashed=FALSE"
	args := []any{s.id(scope.SiteID), s.id(id)}
	if clause, reachArgs := s.reachWhere(reach, "i"); clause != "" {
		predicate += " AND " + clause
		args = append(args, reachArgs...)
	}
	return predicate, args, nil
}

// EditorialRevisions returns the most recent revisions first, exclusively
// before the given number. Zero starts at the newest retained revision.
func (s *Store) EditorialRevisions(ctx context.Context, scope EditorialScope, id uuid.UUID, before int64, limit int) ([]RevisionSummary, error) {
	return s.editorialRevisions(ctx, s.db, scope, id, before, limit)
}

func (s *Store) editorialRevisions(ctx context.Context, reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, scope EditorialScope, id uuid.UUID, before int64, limit int) ([]RevisionSummary, error) {
	if before < 0 || limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	where, args, err := s.revisionScope(scope, id)
	if err != nil {
		return nil, err
	}
	if before != 0 {
		where += " AND a.revision<?"
		args = append(args, before)
	}
	rows, err := reader.QueryContext(ctx, s.bind(`SELECT a.revision,a.schema_version,a.title,a.created_at,e.edition_id,a.featured_image_version_id,u.username,a.agent_name
		FROM content_items i JOIN article_revisions a ON a.content_id=i.content_id AND a.type_id=i.type_id
		LEFT JOIN revision_shared_editions e ON e.content_id=a.content_id AND e.revision=a.revision
		LEFT JOIN site_users u ON u.site_id=i.site_id AND u.user_id=a.editor_id
		WHERE `+where+" ORDER BY a.revision DESC LIMIT ?"), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]RevisionSummary, 0, limit)
	for rows.Next() {
		var item RevisionSummary
		var edition, featuredImage uuid.NullUUID
		var editor, agent sql.NullString
		if err = rows.Scan(&item.Revision, &item.SchemaVersion, &item.Title, &item.CreatedAt, &edition, &featuredImage, &editor, &agent); err != nil {
			return nil, err
		}
		item.Editor, item.AgentName = editor.String, agent.String
		item.CreatedAt, item.SharedEditionID = item.CreatedAt.UTC(), uuidPointer(edition)
		item.FeaturedImageVersionID = uuidPointer(featuredImage)
		items = append(items, item)
	}
	return items, rows.Err()
}

// EditorialRevision reads the specified retained snapshot after checking scope.
func (s *Store) EditorialRevision(ctx context.Context, scope EditorialScope, id uuid.UUID, revision int64) (Snapshot, error) {
	if revision < 1 {
		return Snapshot{}, ErrInvalid
	}
	typeID, _, err := s.editorialRevisionTarget(ctx, s.db, scope, id, "")
	if err != nil {
		return Snapshot{}, err
	}
	return s.readRevision(ctx, s.db, id, typeID, revision)
}

// RestoreRevisionInput identifies the retained source and current draft token.
type RestoreRevisionInput struct {
	Scope               EditorialScope
	Access              *Access
	ContentID, EditorID uuid.UUID
	AgentName           string
	Revision            int64
	ExpectedVersion     int64
}

// RestoreRevision validates the retained payload against the current schema
// and appends it to the item's draft history. Publication is a separate action.
func (s *Store) RestoreRevision(ctx context.Context, in RestoreRevisionInput) (Snapshot, error) {
	if in.Revision < 1 || in.ExpectedVersion < 1 || in.EditorID == uuid.Nil {
		return Snapshot{}, ErrInvalid
	}
	return s.writeDraft(ctx, func(tx *sql.Tx) (Snapshot, error) {
		typeID, current, err := s.editorialRevisionTarget(ctx, tx, in.Scope, in.ContentID, " FOR UPDATE")
		if err != nil {
			return Snapshot{}, err
		}
		if current != in.ExpectedVersion {
			return Snapshot{}, ErrConflict
		}
		return s.restoreRevisionFrom(ctx, tx, in, typeID, current)
	})
}

// restoreRevisionFrom is the shared native replay core. The caller holds the
// item exclusively and has checked its current version and actor authority.
func (s *Store) restoreRevisionFrom(ctx context.Context, tx *sql.Tx, in RestoreRevisionInput, typeID uuid.UUID, current int64) (Snapshot, error) {
	snapshot, err := s.readRevision(ctx, tx, in.ContentID, typeID, in.Revision)
	if err != nil {
		return Snapshot{}, err
	}
	body, err := s.replayRevisionBody(ctx, tx, in.Scope.SiteID, snapshot)
	if err != nil {
		return Snapshot{}, err
	}
	// A term deleted in the article's language since this revision was
	// written is left out, as WordPress forgets a deleted term.
	var locale string
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT locale FROM content_items WHERE site_id=? AND content_id=?`),
		s.id(in.Scope.SiteID), s.id(in.ContentID)).Scan(&locale); err != nil {
		return Snapshot{}, err
	}
	var dropped []uuid.UUID
	snapshot.TermIDs, dropped, err = s.localizedTerms(ctx, tx, in.Scope.SiteID, locale, snapshot.TermIDs)
	if err != nil {
		return Snapshot{}, err
	}
	featuredImage := uuid.Nil
	if snapshot.FeaturedImageVersionID != nil {
		featuredImage = *snapshot.FeaturedImageVersionID
		if err := s.checkDraftMediaTargets(ctx, tx, in.Scope.SiteID, true, map[uuid.UUID]bool{featuredImage: true}); err != nil {
			return Snapshot{}, err
		}
	}
	restored, err := s.saveDraftWithEdition(ctx, tx, SaveDraftInput{ContentID: in.ContentID, TypeID: typeID,
		EditorID: in.EditorID, AgentName: in.AgentName, ExpectedVersion: current, Title: snapshot.Title, Slug: snapshot.Slug,
		LayoutKey: &snapshot.LayoutKey, Values: snapshot.Values, TermIDs: snapshot.TermIDs,
		FeaturedImageVersionID: &featuredImage, attribution: &snapshot.Attribution,
		ReferenceScope:          &in.Scope,
		Access:                  in.Access,
		restoredModuleOverrides: snapshot.ModuleOverrides}, body, snapshot.SharedEditionID, true)
	restored.DroppedTermIDs = dropped
	return restored, err
}

func (s *Store) editorialRevisionTarget(ctx context.Context, q rowQueryer, scope EditorialScope, id uuid.UUID, lock string) (uuid.UUID, int64, error) {
	where, args, err := s.revisionScope(scope, id)
	if err != nil {
		return uuid.Nil, 0, err
	}
	var typ uuid.UUID
	var current int64
	err = q.QueryRowContext(ctx, s.bind("SELECT i.type_id,i.concurrency_version FROM content_items i WHERE "+where+lock), args...).
		Scan(&typ, &current)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return typ, current, err
}
