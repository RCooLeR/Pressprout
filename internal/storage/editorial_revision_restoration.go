package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// RevisionRestorationRelease pins today's authority and projection policy, not
// a later replacement draft. Its source is an immutable retained revision.
type RevisionRestorationRelease struct {
	operation              OperationRelease
	schema, sourceRevision int64
}

type RevisionRestorationResult struct {
	Status   ContentStatus
	Snapshot Snapshot
	Release  RevisionRestorationRelease
}

func (s *Store) lockRevisionRestoration(ctx context.Context, tx *sql.Tx, a OperationAuthority, id uuid.UUID, write bool) (RevisionRestorationResult, time.Time, error) {
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, "restoreRevision")
	if err != nil {
		return RevisionRestorationResult{}, time.Time{}, err
	}
	if !AllowsPerCallOperation(grant, "restoreRevision") {
		return RevisionRestorationResult{}, time.Time{}, ErrForbidden
	}
	status, err := s.contentStatus(ctx, tx, a.SiteID, id)
	if err != nil {
		return RevisionRestorationResult{}, time.Time{}, err
	}
	if status.Trashed || !grant.Allows("content.read_draft", status.Locale, id) || key.id != uuid.Nil && !key.policy.covers(status) {
		return RevisionRestorationResult{}, time.Time{}, ErrNotFound
	}
	if !grant.Allows("content.edit", status.Locale, id) {
		return RevisionRestorationResult{}, time.Time{}, ErrForbidden
	}
	if err = s.lockActiveDraftType(ctx, tx, a.SiteID, status.TypeID); err != nil {
		return RevisionRestorationResult{}, time.Time{}, err
	}
	var schema int64
	if err = tx.QueryRowContext(ctx, s.bind("SELECT active_schema_version FROM content_types WHERE site_id=? AND type_id=?"), s.id(a.SiteID), s.id(status.TypeID)).Scan(&schema); err != nil {
		return RevisionRestorationResult{}, time.Time{}, err
	}
	// Mutations take the exclusive lock initially; a shared-to-exclusive upgrade
	// would deadlock two restores of the same item.
	if write {
		var found uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind("SELECT content_id FROM content_items WHERE site_id=? AND content_id=? AND trashed=FALSE FOR UPDATE"), s.id(a.SiteID), s.id(id)).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
	} else {
		err = s.lockEditorialItem(ctx, tx, a.SiteID, id)
	}
	if err != nil {
		return RevisionRestorationResult{}, time.Time{}, err
	}
	current, err := s.contentStatus(ctx, tx, a.SiteID, id)
	if err != nil {
		return RevisionRestorationResult{}, time.Time{}, err
	}
	if current.Trashed || current.TypeID != status.TypeID || current.Locale != status.Locale {
		return RevisionRestorationResult{}, time.Time{}, ErrNotFound
	}
	release := RevisionRestorationRelease{operation: OperationRelease{store: s, authority: a, operation: "restoreRevision", grant: grant, key: key, oauth: oauth, content: id, typ: status.TypeID, locale: status.Locale}, schema: schema}
	return RevisionRestorationResult{Status: current, Release: release}, expiry, nil
}

func (s *Store) PrepareRevisionRestoration(ctx context.Context, a OperationAuthority, id uuid.UUID) (RevisionRestorationResult, error) {
	var result RevisionRestorationResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		current, expiry, err := s.lockRevisionRestoration(ctx, tx, a, id, false)
		if err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		result = current
		return nil
	})
	return result, err
}

// boundRestorationRevision checks native retained-document limits before the
// shared replay core reads payloads. Only immutable same-item data is replayed.
func (s *Store) boundRestorationRevision(ctx context.Context, tx *sql.Tx, id, typ uuid.UUID, revision int64) error {
	jsonLength := func(column string) string {
		if s.engine == PostgreSQL {
			column += "::text"
		}
		return "COALESCE(OCTET_LENGTH(" + column + "),0)"
	}
	var title, slug, layout, body, fields, overrides, terms int64
	query := "SELECT OCTET_LENGTH(title),OCTET_LENGTH(slug),COALESCE(OCTET_LENGTH(layout_key),0)," + jsonLength("body") + "," + jsonLength("fields") + "," + jsonLength("module_overrides") + ",(SELECT COUNT(*) FROM term_assignments t WHERE t.content_id=a.content_id AND t.revision=a.revision) FROM article_revisions a WHERE content_id=? AND type_id=? AND revision=?"
	err := tx.QueryRowContext(ctx, s.bind(query), s.id(id), s.id(typ), revision).Scan(&title, &slug, &layout, &body, &fields, &overrides, &terms)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if title > 1024 || slug > 512 || layout > 128 || body > retainedJSONExpansion*MaxJSONBytes || fields > retainedJSONExpansion*MaxFieldsDocumentBytes || overrides > retainedJSONExpansion*MaxJSONBytes || terms > MaxTermsPerRevision {
		return ErrInvalid
	}
	return nil
}

// RestoreEditorialRevision appends a native role-aware replay. Historical media
// and picker IDs remain retained selections, never new delivery permissions.
func (s *Store) RestoreEditorialRevision(ctx context.Context, a OperationAuthority, id uuid.UUID, revision, expected int64) (RevisionRestorationResult, error) {
	if id == uuid.Nil || revision < 1 || expected < 1 {
		return RevisionRestorationResult{}, ErrInvalid
	}
	var result RevisionRestorationResult
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		current, expiry, err := s.lockRevisionRestoration(ctx, tx, a, id, true)
		if err != nil {
			return err
		}
		if current.Status.Version != expected {
			return ErrConflict
		}
		if err = s.boundRestorationRevision(ctx, tx, id, current.Status.TypeID, revision); err != nil {
			return err
		}
		if current.Status.DraftRevision != revision {
			if err = s.boundRestorationRevision(ctx, tx, id, current.Status.TypeID, current.Status.DraftRevision); err != nil {
				return err
			}
		}
		proof := current.Release.operation
		references := EditorialScope{SiteID: a.SiteID, Locale: proof.grant.Locale, ContentID: proof.grant.ObjectID, FieldRole: proof.grant.Role}
		if proof.key.id != uuid.Nil {
			references.TypeID = proof.key.policy.typ
			if proof.key.policy.locale != "" {
				references.Locale = proof.key.policy.locale
			}
			if proof.key.policy.content != uuid.Nil {
				references.ContentID = proof.key.policy.content
			}
		}
		actor := a.ActorID
		if proof.oauth.grant.id != uuid.Nil {
			actor = proof.oauth.grant.actor
		}
		snap, err := s.restoreRevisionFrom(ctx, tx, RestoreRevisionInput{Scope: references, ContentID: id, EditorID: actor, Revision: revision, ExpectedVersion: expected, FieldEditRole: proof.grant.Role}, current.Status.TypeID, expected)
		if err != nil {
			return err
		}
		snap.Values, err = s.visibleEditorialValues(ctx, tx, a.SiteID, snap.TypeID, proof.grant.Role, snap.Values)
		if err != nil {
			return err
		}
		current.Status.Version, current.Status.DraftRevision = snap.Version, snap.Revision
		current.Snapshot = snap
		current.Release.sourceRevision = revision
		current.Release.operation.committed = true
		current.Release.operation.correlation, err = s.newID()
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, current.Release.operation, "operation_committed", "committed"); err != nil {
			return err
		}
		if err = s.provisionPoint("revision-restoration:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		result = current
		return nil
	})
	if err != nil {
		return RevisionRestorationResult{}, err
	}
	if err = s.provisionPoint("revision-restoration:committed"); err != nil {
		return RevisionRestorationResult{}, errors.Join(ErrWriteOutcomeUnknown, err)
	}
	return result, nil
}

func (s *Store) FenceRevisionRestoration(ctx context.Context, release RevisionRestorationRelease) error {
	if release.operation.store != s || release.operation.content == uuid.Nil || release.schema < 1 {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		current, expiry, err := s.lockRevisionRestoration(ctx, tx, release.operation.authority, release.operation.content, false)
		if err != nil {
			return err
		}
		if current.Release.operation.grant != release.operation.grant || current.Release.operation.key != release.operation.key || current.Release.operation.oauth != release.operation.oauth {
			return ErrEditorialCredentials
		}
		if current.Release.schema != release.schema {
			return ErrConflict
		}
		if current.Status.TypeID != release.operation.typ || current.Status.Locale != release.operation.locale {
			return ErrNotFound
		}
		if release.sourceRevision != 0 {
			var exists bool
			if err = tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM article_revisions WHERE content_id=? AND type_id=? AND revision=?)"), s.id(release.operation.content), s.id(release.operation.typ), release.sourceRevision).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrNotFound
			}
		}
		if err = s.siteOperationEvent(ctx, tx, release.operation, "release_authorized", "authorized"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}

func (s *Store) NoteRevisionRestorationRelease(ctx context.Context, release RevisionRestorationRelease) error {
	return s.NoteOperationRelease(ctx, release.operation)
}
