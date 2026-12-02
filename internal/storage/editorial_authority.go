package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// EditorialCredentialKind identifies a concrete implemented credential path.
// Its zero value is never a trusted local operator.
type EditorialCredentialKind uint8

const EditorialSession EditorialCredentialKind = 1

// EditorialAuthority is server-prepared and must never be decoded from request
// JSON. The live grant is derived under lock; callers cannot supply a role.
type EditorialAuthority struct {
	Kind            EditorialCredentialKind
	SiteID, ActorID uuid.UUID
	SessionDigest   [32]byte
	ExpectedEpoch   uuid.UUID
}

var ErrEditorialCredentials = errors.New("editorial session is no longer valid")

func (a EditorialAuthority) valid() bool {
	return a.Kind == EditorialSession && a.SiteID != uuid.Nil && a.ActorID != uuid.Nil && a.SessionDigest != [32]byte{}
}

// EditorialDraftChange contains native editable data, with no authority fields.
type EditorialDraftChange struct {
	ContentID              uuid.UUID
	ExpectedVersion        int64
	Title, Slug            string
	LayoutKey              *string
	Body                   json.RawMessage
	Values                 []FieldValue
	TermIDs                []uuid.UUID
	FeaturedImageVersionID *uuid.UUID
	ModuleOverrides        map[string]*int64
}

// EditorialRelease is an opaque request-local fence, not a reusable credential.
// Its complete live grant and active schema pin the projection already prepared.
type EditorialRelease struct {
	store         *Store
	authority     EditorialAuthority
	grant         UserGrant
	content, typ  uuid.UUID
	locale        string
	schemaVersion int64
	readVersion   int64
}

type EditorialDraftResult struct {
	CanEdit  bool
	Status   ContentStatus
	Snapshot Snapshot
	Release  EditorialRelease
}

func (s *Store) lockEditorialAuthority(ctx context.Context, tx *sql.Tx, a EditorialAuthority) (UserGrant, time.Time, error) {
	if !a.valid() {
		return UserGrant{}, time.Time{}, ErrEditorialCredentials
	}
	grant, expiry, err := s.lockSessionGrant(ctx, tx, a.SiteID, a.ActorID, a.SessionDigest)
	if errors.Is(err, ErrNotFound) {
		return UserGrant{}, time.Time{}, ErrEditorialCredentials
	}
	if err != nil {
		return UserGrant{}, time.Time{}, err
	}
	recovery, err := s.lockRuntimeRecovery(ctx, tx)
	if err != nil {
		return UserGrant{}, time.Time{}, err
	}
	// The recovery guard names the installation, which can retain several
	// explicitly served sites. Site authority is enforced by session/target SQL.
	if recovery.epoch != a.ExpectedEpoch {
		return UserGrant{}, time.Time{}, ErrRestoreMaintenance
	}
	if err := s.provisionPoint("editorial:authority-locked"); err != nil {
		return UserGrant{}, time.Time{}, err
	}
	return grant, expiry, nil
}

// A nonlocking identity read precedes the type lock. Native reference writes
// must still acquire their source and referenced item locks in UUID order.
func (s *Store) editorialTarget(ctx context.Context, tx *sql.Tx, a EditorialAuthority, id uuid.UUID, grant UserGrant, edit bool) (ContentStatus, int64, error) {
	status, err := s.contentStatus(ctx, tx, a.SiteID, id)
	if err != nil {
		return ContentStatus{}, 0, err
	}
	if status.Trashed || !grant.Allows("content.read_draft", status.Locale, id) {
		return ContentStatus{}, 0, ErrNotFound
	}
	if edit && !grant.Allows("content.edit", status.Locale, id) {
		return ContentStatus{}, 0, ErrForbidden
	}
	if err := s.lockActiveDraftType(ctx, tx, a.SiteID, status.TypeID); err != nil {
		return ContentStatus{}, 0, err
	}
	var schema int64
	err = tx.QueryRowContext(ctx, s.bind("SELECT active_schema_version FROM content_types WHERE site_id=? AND type_id=?"), s.id(a.SiteID), s.id(status.TypeID)).Scan(&schema)
	return status, schema, err
}

func (s *Store) lockEditorialItem(ctx context.Context, tx *sql.Tx, site, id uuid.UUID) error {
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	var found uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind("SELECT content_id FROM content_items WHERE site_id=? AND content_id=? AND trashed=FALSE"+lock), s.id(site), s.id(id)).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Store) editorialResult(ctx context.Context, tx *sql.Tx, a EditorialAuthority, grant UserGrant, expiry time.Time, initial ContentStatus, schema int64, snap Snapshot, read bool) (EditorialDraftResult, error) {
	status, err := s.contentStatus(ctx, tx, a.SiteID, initial.ContentID)
	if err != nil {
		return EditorialDraftResult{}, err
	}
	if status.Trashed || status.TypeID != initial.TypeID || status.Locale != initial.Locale || !grant.Allows("content.read_draft", status.Locale, status.ContentID) {
		return EditorialDraftResult{}, ErrNotFound
	}
	values, err := s.visibleEditorialValues(ctx, tx, a.SiteID, status.TypeID, grant.Role, snap.Values)
	if err != nil {
		return EditorialDraftResult{}, err
	}
	snap.Values = values
	if err := s.provisionPoint("editorial:before-commit"); err != nil {
		return EditorialDraftResult{}, err
	}
	if !s.now().Before(expiry) {
		return EditorialDraftResult{}, ErrEditorialCredentials
	}
	release := EditorialRelease{store: s, authority: a, grant: grant, content: status.ContentID, typ: status.TypeID, locale: status.Locale, schemaVersion: schema}
	if read {
		release.readVersion = status.Version
	}
	return EditorialDraftResult{CanEdit: grant.Allows("content.edit", status.Locale, status.ContentID), Status: status, Snapshot: snap, Release: release}, nil
}

// ReadEditorialDraft takes shared user/session, type and item locks. The user
// lock is shared, so independent readers and saves may proceed together; grant
// mutation/revocation is ordered against them. No exclusive item lock is needed.
func (s *Store) ReadEditorialDraft(ctx context.Context, a EditorialAuthority, id uuid.UUID) (EditorialDraftResult, error) {
	if !a.valid() {
		return EditorialDraftResult{}, ErrEditorialCredentials
	}
	if id == uuid.Nil {
		return EditorialDraftResult{}, ErrNotFound
	}
	var result EditorialDraftResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockEditorialAuthority(ctx, tx, a)
		if err != nil {
			return err
		}
		status, schema, err := s.editorialTarget(ctx, tx, a, id, grant, false)
		if err != nil {
			return err
		}
		if err := s.lockEditorialItem(ctx, tx, a.SiteID, id); err != nil {
			return err
		}
		// The pointer can advance before its shared lock is obtained.
		current, err := s.contentStatus(ctx, tx, a.SiteID, id)
		if err != nil {
			return err
		}
		if current.TypeID != status.TypeID || current.Locale != status.Locale {
			return ErrNotFound
		}
		snap, err := s.readRevision(ctx, tx, id, current.TypeID, current.DraftRevision)
		if err != nil {
			return err
		}
		result, err = s.editorialResult(ctx, tx, a, grant, expiry, current, schema, snap, true)
		return err
	})
	if err != nil {
		return EditorialDraftResult{}, err
	}
	return result, nil
}

// SaveEditorialDraft retains native immutable revisions, field merging and CAS.
// Only rolled-back SQL conflicts retry; an unknown commit outcome is returned.
func (s *Store) SaveEditorialDraft(ctx context.Context, a EditorialAuthority, change EditorialDraftChange) (EditorialDraftResult, error) {
	if !a.valid() {
		return EditorialDraftResult{}, ErrEditorialCredentials
	}
	if change.ContentID == uuid.Nil || change.ExpectedVersion < 1 {
		return EditorialDraftResult{}, ErrInvalid
	}
	data, err := validatedJSON(change.Body)
	if err != nil {
		return EditorialDraftResult{}, err
	}
	var result EditorialDraftResult
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockEditorialAuthority(ctx, tx, a)
		if err != nil {
			return err
		}
		status, schema, err := s.editorialTarget(ctx, tx, a, change.ContentID, grant, true)
		if err != nil {
			return err
		}
		references := EditorialScope{SiteID: a.SiteID, ContentID: grant.ObjectID, Locale: grant.Locale, FieldRole: grant.Role}
		in := SaveDraftInput{ContentID: change.ContentID, TypeID: status.TypeID, EditorID: a.ActorID, ExpectedVersion: change.ExpectedVersion,
			Title: change.Title, Slug: change.Slug, LayoutKey: change.LayoutKey, Body: data, Values: change.Values, TermIDs: change.TermIDs,
			FeaturedImageVersionID: change.FeaturedImageVersionID, ModuleOverrides: change.ModuleOverrides,
			ReferenceScope: &references, FieldEditRole: grant.Role, CanSelectPrivateMedia: grant.Allows("site.operate", "", uuid.Nil)}
		snap, err := s.saveCurrentDraft(ctx, tx, in, data)
		if err != nil {
			return err
		}
		result, err = s.editorialResult(ctx, tx, a, grant, expiry, status, schema, snap, false)
		return err
	})
	if err != nil {
		return EditorialDraftResult{}, err
	}
	return result, nil
}

// FenceEditorialDraftRelease rechecks immediately before buffered private output.
// It cannot retract bytes after response writing starts. A committed save can
// lose authority before its receipt is released; that does not undo the save.
func (s *Store) FenceEditorialDraftRelease(ctx context.Context, token EditorialRelease) error {
	if token.store != s || !token.authority.valid() || token.content == uuid.Nil || token.schemaVersion < 1 {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, err := s.lockEditorialAuthority(ctx, tx, token.authority)
		if err != nil {
			return err
		}
		if grant != token.grant {
			return ErrEditorialCredentials
		}
		status, schema, err := s.editorialTarget(ctx, tx, token.authority, token.content, grant, false)
		if err != nil {
			return err
		}
		if schema != token.schemaVersion || status.TypeID != token.typ || status.Locale != token.locale {
			return ErrConflict
		}
		if err := s.lockEditorialItem(ctx, tx, token.authority.SiteID, token.content); err != nil {
			return err
		}
		current, err := s.contentStatus(ctx, tx, token.authority.SiteID, token.content)
		if err != nil {
			return err
		}
		if current.TypeID != token.typ || current.Locale != token.locale || token.readVersion != 0 && current.Version != token.readVersion {
			return ErrConflict
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}
