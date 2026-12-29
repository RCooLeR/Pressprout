package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/machineops"
)

// EditorialCredentialKind identifies a concrete implemented credential path.
// Its zero value is never a trusted local operator.
type EditorialCredentialKind uint8

const (
	EditorialSession     EditorialCredentialKind = 1
	EditorialPersonalKey EditorialCredentialKind = 2
	EditorialOAuth       EditorialCredentialKind = 3
)

// EditorialAuthority is server-prepared and must never be decoded from request
// JSON. The live grant is derived under lock; callers cannot supply a role.
type EditorialAuthority struct {
	Kind            EditorialCredentialKind
	SiteID, ActorID uuid.UUID
	SessionDigest   [32]byte
	ExpectedEpoch   uuid.UUID
	KeyID           uuid.UUID
	KeyDigest       [32]byte
	KeyVersion      int64
	Operation       string
	OAuth           RemoteMCPAuthority
}

var ErrEditorialCredentials = errors.New("editorial credential is no longer valid")

func (a EditorialAuthority) valid() bool {
	return a.credentialShapeValid() && (a.Kind == EditorialSession || a.Operation == PersonalKeyArticle || a.Operation == PersonalKeySave || a.Operation == PersonalKeyHistory)
}
func (a EditorialAuthority) credentialShapeValid() bool {
	if a.SiteID == uuid.Nil {
		return false
	}
	switch a.Kind {
	case EditorialSession:
		return a.ActorID != uuid.Nil && a.OAuth == (RemoteMCPAuthority{}) && a.SessionDigest != [32]byte{} && a.KeyID == uuid.Nil && a.KeyDigest == [32]byte{} && a.KeyVersion == 0 && a.Operation == ""
	case EditorialPersonalKey:
		_, known := machineops.Lookup(a.Operation)
		return a.ActorID != uuid.Nil && a.OAuth == (RemoteMCPAuthority{}) && a.SessionDigest == [32]byte{} && a.KeyID != uuid.Nil && a.KeyDigest != [32]byte{} && a.KeyVersion > 0 && a.KeyVersion <= PersonalKeyMaxVersion && known
	case EditorialOAuth:
		_, known := machineops.Lookup(a.Operation)
		return a.ActorID == uuid.Nil && a.SessionDigest == [32]byte{} && a.KeyID == uuid.Nil && a.KeyDigest == [32]byte{} && a.KeyVersion == 0 && a.OAuth.SiteID == a.SiteID && a.OAuth.valid() && known
	default:
		return false
	}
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
	store          *Store
	authority      EditorialAuthority
	access         Access
	key            personalKeyProof
	oauth          remoteMCPEditorialProof
	keyCorrelation uuid.UUID
	content, typ   uuid.UUID
	locale         string
	schemaVersion  int64
	readVersion    int64
}

type EditorialDraftResult struct {
	CanEdit        bool
	Status         ContentStatus
	Snapshot       Snapshot
	Fields         []FieldDefinition
	RetainedFields []FieldDefinition
	ActiveFields   []FieldDefinition
	Release        EditorialRelease
}

func (s *Store) lockEditorialAuthority(ctx context.Context, tx *sql.Tx, a EditorialAuthority) (Access, time.Time, personalKeyProof, remoteMCPEditorialProof, error) {
	if !a.valid() {
		return Access{}, time.Time{}, personalKeyProof{}, remoteMCPEditorialProof{}, ErrEditorialCredentials
	}
	var acc Access
	var expiry time.Time
	var key personalKeyProof
	var oauth remoteMCPEditorialProof
	var err error
	switch a.Kind {
	case EditorialPersonalKey:
		var grant UserGrant
		grant, expiry, key, err = s.lockPersonalKeyAuthority(ctx, tx, a)
		acc = narrowPersonalKeyAccess(grant, key.policy)
	case EditorialOAuth:
		acc, expiry, oauth, err = s.lockRemoteMCPEditorial(ctx, tx, a)
	default:
		var grant UserGrant
		grant, expiry, err = s.lockSessionGrant(ctx, tx, a.SiteID, a.ActorID, a.SessionDigest)
		if errors.Is(err, ErrNotFound) {
			err = ErrEditorialCredentials
		}
		acc = grant.Access()
	}
	if err != nil {
		return Access{}, time.Time{}, personalKeyProof{}, remoteMCPEditorialProof{}, err
	}
	recovery, err := s.lockRuntimeRecovery(ctx, tx)
	if err != nil {
		return Access{}, time.Time{}, personalKeyProof{}, remoteMCPEditorialProof{}, err
	}
	if recovery.epoch != a.ExpectedEpoch {
		return Access{}, time.Time{}, personalKeyProof{}, remoteMCPEditorialProof{}, ErrRestoreMaintenance
	}
	if err := s.provisionPoint("editorial:authority-locked"); err != nil {
		return Access{}, time.Time{}, personalKeyProof{}, remoteMCPEditorialProof{}, err
	}
	return acc, expiry, key, oauth, nil
}

// A nonlocking identity read precedes the type lock. Native reference writes
// must still acquire their source and referenced item locks in UUID order.
func (s *Store) editorialTarget(ctx context.Context, tx *sql.Tx, a EditorialAuthority, id uuid.UUID, acc Access, key personalKeyProof, oauth remoteMCPEditorialProof, edit bool) (ContentStatus, int64, error) {
	status, err := s.contentStatus(ctx, tx, a.SiteID, id)
	if err != nil {
		return ContentStatus{}, 0, err
	}
	if status.Trashed || !acc.Item(CapReadDraft, status.Target()) {
		return ContentStatus{}, 0, ErrNotFound
	}
	if (edit || (a.Kind == EditorialPersonalKey || a.Kind == EditorialOAuth) && a.Operation == PersonalKeySave) && !acc.Item(CapContent, status.Target()) {
		return ContentStatus{}, 0, ErrForbidden
	}
	if oauth.grant.id != uuid.Nil && (!oauth.grant.matchesDraft(status) || !remoteScopeAllowsArticle(oauth.grant.scope(), acc, editorialMCPArticle{locale: status.Locale, version: status.Version, revision: status.DraftRevision, trashed: status.Trashed}, id)) {
		return ContentStatus{}, 0, ErrEditorialCredentials
	}
	if key.id != uuid.Nil && !key.policy.covers(status) {
		return ContentStatus{}, 0, ErrNotFound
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

func (s *Store) editorialResult(ctx context.Context, tx *sql.Tx, a EditorialAuthority, acc Access, key personalKeyProof, oauth remoteMCPEditorialProof, expiry time.Time, initial ContentStatus, schema int64, snap Snapshot, read bool) (EditorialDraftResult, error) {
	status, err := s.contentStatus(ctx, tx, a.SiteID, initial.ContentID)
	if err != nil {
		return EditorialDraftResult{}, err
	}
	if status.Trashed || status.TypeID != initial.TypeID || status.Locale != initial.Locale || !acc.Item(CapReadDraft, status.Target()) {
		return EditorialDraftResult{}, ErrNotFound
	}
	if oauth.grant.id != uuid.Nil && !oauth.grant.matchesDraft(status) {
		return EditorialDraftResult{}, ErrEditorialCredentials
	}
	var keyCorrelation uuid.UUID
	if key.id != uuid.Nil {
		keyCorrelation, err = s.newID()
		if err != nil {
			return EditorialDraftResult{}, err
		}
		action, outcome := "save_committed", "committed"
		if read {
			action, outcome = "read_prepared", "prepared"
		}
		event := PersonalKeyEvent{Pool: "request", KeyID: key.id, ActorID: a.ActorID, OwnerID: key.owner, Operation: a.Operation, Action: action, Outcome: outcome, Version: key.version, TargetID: status.ContentID, CorrelationID: keyCorrelation}
		if err := s.writePersonalKeyEvents(ctx, tx, a.SiteID, "request", []PersonalKeyEvent{event}); err != nil {
			return EditorialDraftResult{}, err
		}
	}
	if err := s.provisionPoint("editorial:before-commit"); err != nil {
		return EditorialDraftResult{}, err
	}
	if !s.now().Before(expiry) {
		return EditorialDraftResult{}, ErrEditorialCredentials
	}
	release := EditorialRelease{store: s, authority: a, access: acc, key: key, oauth: oauth, keyCorrelation: keyCorrelation, content: status.ContentID, typ: status.TypeID, locale: status.Locale, schemaVersion: schema}
	if read {
		release.readVersion = status.Version
	}
	return EditorialDraftResult{CanEdit: acc.Item(CapContent, status.Target()) && (key.id == uuid.Nil || key.policy.allows(PersonalKeySave)) && (oauth.grant.id == uuid.Nil || oauth.grant.save), Status: status, Snapshot: snap, Release: release}, nil
}

// ReadEditorialDraft takes shared user/session, type and item locks. The user
// lock is shared, so independent readers and saves may proceed together; grant
// mutation/revocation is ordered against them. No exclusive item lock is needed.
func (s *Store) ReadEditorialDraft(ctx context.Context, a EditorialAuthority, id uuid.UUID) (EditorialDraftResult, error) {
	if !a.valid() || a.Kind != EditorialSession && a.Operation != PersonalKeyArticle && a.Operation != PersonalKeySave {
		return EditorialDraftResult{}, ErrEditorialCredentials
	}
	if id == uuid.Nil {
		return EditorialDraftResult{}, ErrNotFound
	}
	var result EditorialDraftResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, key, oauth, err := s.lockEditorialAuthority(ctx, tx, a)
		if err != nil {
			return err
		}
		status, schema, err := s.editorialTarget(ctx, tx, a, id, grant, key, oauth, false)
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
		if current.TypeID != status.TypeID || current.Locale != status.Locale || current.GardenID != status.GardenID || current.OwnerID != status.OwnerID {
			return ErrNotFound
		}
		if oauth.grant.id != uuid.Nil && !oauth.grant.matchesDraft(current) {
			return ErrEditorialCredentials
		}
		snap, retained, err := s.readRevisionWithSchema(ctx, tx, id, current.TypeID, current.DraftRevision)
		if err != nil {
			return err
		}
		active := retained
		if snap.SchemaVersion != schema {
			active, err = s.retainedSchema(ctx, tx, current.TypeID, schema)
			if err != nil {
				return err
			}
		}
		result, err = s.editorialResult(ctx, tx, a, grant, key, oauth, expiry, current, schema, snap, true)
		if err == nil {
			result.Fields, result.RetainedFields, result.ActiveFields = active, retained, active
		}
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
	if (a.Kind == EditorialPersonalKey || a.Kind == EditorialOAuth) && a.Operation != PersonalKeySave {
		return EditorialDraftResult{}, ErrEditorialCredentials
	}
	if change.ContentID == uuid.Nil || change.ExpectedVersion < 1 {
		return EditorialDraftResult{}, ErrInvalid
	}
	data, err := validatedJSONWithLimit(change.Body, s.maxArticleBodyBytes())
	if err != nil {
		return EditorialDraftResult{}, err
	}
	var result EditorialDraftResult
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, key, oauth, err := s.lockEditorialAuthority(ctx, tx, a)
		if err != nil {
			return err
		}
		status, schema, err := s.editorialTarget(ctx, tx, a, change.ContentID, grant, key, oauth, true)
		if err != nil {
			return err
		}
		// Without seo the body's SEO fields must stay as saved. A stale version is left to the
		// save's own precondition, which reports it as such.
		if !editsSEO(grant, key, status.Target()) && status.Version == change.ExpectedVersion {
			previous, err := s.draftBody(ctx, tx, status)
			if err != nil {
				return err
			}
			if err = requireSEOFields(previous, data); err != nil {
				return err
			}
		}
		reach := grant.Reach(CapReadDraft)
		if key.id != uuid.Nil {
			reach = reach.Narrow(key.policy.locale)
			if reach.Empty() {
				return ErrForbidden
			}
		}
		references := EditorialScope{SiteID: a.SiteID, Reach: reach}
		actor := a.ActorID
		if oauth.grant.id != uuid.Nil {
			actor = oauth.grant.actor
			references.ContentID = oauth.grant.content
			references.Locale = status.Locale
		}
		if oauth.agent.id != uuid.Nil {
			actor = oauth.agent.actor
		}
		in := SaveDraftInput{ContentID: change.ContentID, TypeID: status.TypeID, EditorID: actor, AgentName: oauth.agent.client, ExpectedVersion: change.ExpectedVersion,
			Title: change.Title, Slug: change.Slug, LayoutKey: change.LayoutKey, Body: data, Values: change.Values, TermIDs: change.TermIDs,
			FeaturedImageVersionID: change.FeaturedImageVersionID, ModuleOverrides: change.ModuleOverrides,
			ReferenceScope: &references, CanSelectPrivateMedia: a.Kind == EditorialSession && grant.MediaIn(PlaceIn(status.GardenID)),
			Access: &grant}
		snap, err := s.saveCurrentDraft(ctx, tx, in, data)
		if err != nil {
			return err
		}
		// Editors with the article open see the key or agent that saved it.
		switch {
		case key.id != uuid.Nil:
			var name string
			if err = tx.QueryRowContext(ctx, s.bind("SELECT name FROM site_api_keys WHERE site_id=? AND key_id=?"), s.id(a.SiteID), s.id(key.id)).Scan(&name); err != nil {
				return err
			}
			err = s.recordEditingSave(ctx, tx, a.SiteID, change.ContentID, actor, EditingKey, key.id, name, snap.Revision)
		case oauth.agent.id != uuid.Nil:
			err = s.recordEditingSave(ctx, tx, a.SiteID, change.ContentID, actor, EditingAgent, oauth.agent.id, oauth.agent.client, snap.Revision)
		case oauth.grant.id != uuid.Nil:
			err = s.recordEditingSave(ctx, tx, a.SiteID, change.ContentID, actor, EditingAgent, oauth.grant.id, oauth.grant.client, snap.Revision)
		}
		if err != nil {
			return err
		}
		if oauth.grant.id != uuid.Nil {
			oauth, err = s.advanceRemoteMCPEditorial(ctx, tx, a, oauth, snap)
			if err != nil {
				return err
			}
		}
		active, err := s.retainedSchema(ctx, tx, status.TypeID, schema)
		if err != nil {
			return err
		}
		result, err = s.editorialResult(ctx, tx, a, grant, key, oauth, expiry, status, schema, snap, false)
		if err == nil {
			result.Fields, result.RetainedFields, result.ActiveFields = active, active, active
		}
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
		grant, expiry, key, oauth, err := s.lockEditorialAuthority(ctx, tx, token.authority)
		if err != nil {
			return err
		}
		if !grant.Equal(token.access) || key != token.key || oauth != token.oauth {
			return ErrEditorialCredentials
		}
		status, schema, err := s.editorialTarget(ctx, tx, token.authority, token.content, grant, key, oauth, false)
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
		if oauth.grant.id != uuid.Nil && !oauth.grant.matchesDraft(current) {
			return ErrEditorialCredentials
		}
		if key.id != uuid.Nil {
			event := PersonalKeyEvent{Pool: "request", KeyID: key.id, ActorID: token.authority.ActorID, OwnerID: key.owner, Operation: token.authority.Operation, Action: "release_authorized", Outcome: "authorized", Version: key.version, TargetID: token.content, CorrelationID: token.keyCorrelation}
			if err := s.writePersonalKeyEvents(ctx, tx, token.authority.SiteID, "request", []PersonalKeyEvent{event}); err != nil {
				return err
			}
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}
