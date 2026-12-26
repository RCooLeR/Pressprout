package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
)

// ReviewOperatorDraftBody gives a conversion access to the retained source
// of exactly one draft revision. Raw WordPress metadata can contain private
// field values, so check the live site-wide grant before reading the body.
// Returning a nil proposal leaves the draft untouched (e.g. a held review).
func (s *Store) ReviewOperatorDraftBody(ctx context.Context, site, actor, id uuid.UUID, expected int64, apply bool,
	review func(json.RawMessage) json.RawMessage) (Snapshot, error) {
	if site == uuid.Nil || actor == uuid.Nil || id == uuid.Nil || expected < 1 || review == nil {
		return Snapshot{}, ErrInvalid
	}
	return s.writeDraft(ctx, func(tx *sql.Tx) (Snapshot, error) {
		grant, err := s.lockSiteUserGrant(ctx, tx, site, actor)
		if errors.Is(err, ErrNotFound) || (err == nil && !grant.Access().Site(CapContent)) {
			return Snapshot{}, ErrForbidden
		}
		if err != nil {
			return Snapshot{}, err
		}
		snap := Snapshot{ContentID: id}
		var gardenID, ownerID uuid.UUID
		var locale string
		// PostgreSQL returns this TEXT as string; the MySQL drivers return
		// bytes. database/sql handles both when the target is a byte slice.
		var body []byte
		err = tx.QueryRowContext(ctx, s.bind(`SELECT i.garden_id,i.owner_id,i.type_id,i.draft_revision,i.concurrency_version,i.locale,a.body
			FROM content_items i JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision
			WHERE i.site_id=? AND i.content_id=? AND NOT i.trashed`), s.id(site), s.id(id)).
			Scan(&gardenID, &ownerID, &snap.TypeID, &snap.Revision, &snap.Version, &locale, &body)
		if errors.Is(err, sql.ErrNoRows) {
			return Snapshot{}, ErrNotFound
		}
		if err != nil {
			return Snapshot{}, err
		}
		if !grant.Access().Item(CapContent, TargetFor(gardenID, locale, snap.TypeID, ownerID)) {
			return Snapshot{}, ErrForbidden
		}
		if snap.Version != expected {
			return Snapshot{}, ErrConflict
		}
		proposal := review(body)
		if !apply || proposal == nil {
			return snap, nil
		}
		data, err := validatedJSON(proposal)
		if err != nil {
			return Snapshot{}, err
		}
		current, err := s.readRevision(ctx, tx, id, snap.TypeID, snap.Revision)
		if err != nil {
			return Snapshot{}, err
		}
		// Only the body comes from the proposal. Preserve current field values
		// on the server, including values a desk client may never receive.
		in := SaveDraftInput{ContentID: id, TypeID: snap.TypeID, EditorID: actor, ExpectedVersion: expected,
			Title: current.Title, Slug: current.Slug, Body: data, Values: current.Values, CanSelectPrivateMedia: true}
		return s.saveCurrentDraft(ctx, tx, in, data)
	})
}
