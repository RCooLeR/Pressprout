package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

// EditorialDraftCreation contains native editable data and target type/locale,
// never a caller-chosen identity, owner, translation group or authority.
type EditorialDraftCreation struct {
	GardenID uuid.UUID
	TypeID   uuid.UUID
	Locale   string
	EditorialDraftChange
}

// DraftCreationRelease fences the new identity and its current field projection.
// An empty identity is a prepared authority check, not a creation receipt.
type DraftCreationRelease struct {
	operation            OperationRelease
	content, typ, garden uuid.UUID
	locale               string
	schema               int64
}
type DraftCreationResult struct {
	Status         ContentStatus
	Snapshot       Snapshot
	RetainedFields []FieldDefinition
	ActiveFields   []FieldDefinition
	Release        DraftCreationRelease
}

// CheckDraftCreationAuthority authenticates before a transport reads a native-size
// document. Actual locale/type and references are still resolved under commit locks.
func (s *Store) CheckDraftCreationAuthority(ctx context.Context, a OperationAuthority) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, _, _, err := s.lockOperationCredential(ctx, tx, a, "createDraft")
		if err != nil {
			return err
		}
		if !allowsOperationAccess(grant, "createDraft") {
			return ErrForbidden
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}

func (s *Store) lockDraftCreation(ctx context.Context, tx *sql.Tx, a OperationAuthority, gardenID, typ uuid.UUID, locale string) (DraftCreationRelease, time.Time, error) {
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, "createDraft")
	if err != nil {
		return DraftCreationRelease{}, time.Time{}, err
	}
	if key.id != uuid.Nil && key.policy.locale != "" && key.policy.locale != locale {
		return DraftCreationRelease{}, time.Time{}, ErrForbidden
	}
	resolvedGarden, err := s.resolveWriteGardenTx(ctx, tx, a.SiteID, gardenID, typ)
	if err != nil {
		return DraftCreationRelease{}, time.Time{}, err
	}
	target := Target{GardenID: resolvedGarden, Locale: locale, TypeID: typ, OwnerID: grant.UserID()}
	if !grant.Item(CapContent, target) || !grant.Item(CapReadDraft, target) {
		return DraftCreationRelease{}, time.Time{}, ErrForbidden
	}
	if err = s.lockActiveDraftType(ctx, tx, a.SiteID, typ); err != nil {
		return DraftCreationRelease{}, time.Time{}, err
	}
	var schema int64
	err = tx.QueryRowContext(ctx, s.bind("SELECT active_schema_version FROM content_types WHERE site_id=? AND type_id=?"), s.id(a.SiteID), s.id(typ)).Scan(&schema)
	if err != nil {
		return DraftCreationRelease{}, time.Time{}, err
	}
	release := DraftCreationRelease{operation: OperationRelease{store: s, authority: a, operation: "createDraft", access: grant, key: key, oauth: oauth}, typ: typ, garden: resolvedGarden, locale: locale, schema: schema}
	return release, expiry, nil
}

func (s *Store) PrepareDraftCreation(ctx context.Context, a OperationAuthority, typ uuid.UUID, locale string) (DraftCreationRelease, error) {
	return s.PrepareDraftCreationInGarden(ctx, a, uuid.Nil, typ, locale)
}

func (s *Store) PrepareDraftCreationInGarden(ctx context.Context, a OperationAuthority, gardenID, typ uuid.UUID, locale string) (DraftCreationRelease, error) {
	var release DraftCreationRelease
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var expiry time.Time
		var err error
		release, expiry, err = s.lockDraftCreation(ctx, tx, a, gardenID, typ, locale)
		if err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	return release, err
}

// CreateEditorialDraft holds the issuing credential, current grant and schema
// through native reference validation, identity/revision insertion and expiry.
// Only confirmed transaction-body rollbacks may retry; unknown commits escape.
func (s *Store) CreateEditorialDraft(ctx context.Context, a OperationAuthority, in EditorialDraftCreation) (DraftCreationResult, error) {
	locale, err := CanonicalLocale(in.Locale)
	if err != nil {
		return DraftCreationResult{}, err
	}
	if in.ContentID != uuid.Nil || in.ExpectedVersion != 0 {
		return DraftCreationResult{}, ErrInvalid
	}
	body, err := prepareRevisionBody(in.Body)
	if err != nil {
		return DraftCreationResult{}, err
	}
	var result DraftCreationResult
	err = s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		release, expiry, err := s.lockDraftCreation(ctx, tx, a, in.GardenID, in.TypeID, locale)
		if err != nil {
			return err
		}
		proof := release.operation
		// A new draft starts with SEO fields only from an account and key that hold seo.
		if !editsSEO(proof.access, proof.key, Target{GardenID: release.garden, Locale: locale, TypeID: in.TypeID, OwnerID: proof.access.UserID()}) {
			if err = requireSEOFields(nil, body.json); err != nil {
				return err
			}
		}
		reach := proof.access.Reach(CapContent)
		if proof.key.id != uuid.Nil {
			reach = reach.Narrow(proof.key.policy.locale)
		}
		references := EditorialScope{SiteID: a.SiteID, Reach: reach}
		actor := a.ActorID
		if proof.oauth.grant.id != uuid.Nil {
			actor = proof.oauth.grant.actor
		}
		create := CreateDraftInput{SiteID: a.SiteID, GardenID: release.garden, TypeID: in.TypeID, OwnerID: actor, EditorID: actor, AgentName: proof.oauth.grant.client, Locale: locale,
			Title: in.Title, Slug: in.Slug, Body: body.json, Values: in.Values, TermIDs: in.TermIDs,
			FeaturedImageVersionID: in.FeaturedImageVersionID, ModuleOverrides: in.ModuleOverrides,
			ReferenceScope:        &references,
			CanSelectPrivateMedia: a.Kind == EditorialSession && proof.access.Place(CapMedia, Place{GardenID: release.garden})}
		if in.LayoutKey != nil {
			create.LayoutKey = *in.LayoutKey
		}
		if err = s.prepareDraftReferences(ctx, tx, draftReferenceWrite{site: a.SiteID, typeID: in.TypeID, gardenID: release.garden, locale: locale,
			scope: &references, allowPrivateMedia: create.CanSelectPrivateMedia, values: in.Values, featuredImage: in.FeaturedImageVersionID,
			inlineImages: body.images}); err != nil {
			return err
		}
		snap, err := s.createDraftFrom(ctx, tx, create, body, nil)
		if err != nil {
			return err
		}
		release.content = snap.ContentID
		release.operation.content = snap.ContentID
		release.operation.committed = true
		release.operation.correlation, err = s.newID()
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, release.operation, "operation_committed", "committed"); err != nil {
			return err
		}
		if err = s.provisionPoint("draft-creation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		active, err := s.retainedSchema(ctx, tx, snap.TypeID, snap.SchemaVersion)
		if err != nil {
			return err
		}
		status := ContentStatus{ContentID: snap.ContentID, TypeID: snap.TypeID, Locale: locale, Version: snap.Version, DraftRevision: snap.Revision}
		result = DraftCreationResult{Status: status, Snapshot: snap, RetainedFields: active, ActiveFields: active, Release: release}
		return nil
	})
	if err != nil {
		return DraftCreationResult{}, err
	}
	return result, nil
}

func (s *Store) FenceDraftCreationRelease(ctx context.Context, release DraftCreationRelease) error {
	if release.operation.store != s || release.typ == uuid.Nil || release.schema < 1 {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		current, expiry, err := s.lockDraftCreation(ctx, tx, release.operation.authority, release.garden, release.typ, release.locale)
		if err != nil {
			return err
		}
		if !current.operation.access.Equal(release.operation.access) || current.operation.key != release.operation.key || current.operation.oauth != release.operation.oauth {
			return ErrEditorialCredentials
		}
		if current.schema != release.schema {
			return ErrConflict
		}
		if release.content != uuid.Nil {
			if err = s.lockEditorialItem(ctx, tx, release.operation.authority.SiteID, release.content); err != nil {
				return err
			}
			status, err := s.contentStatus(ctx, tx, release.operation.authority.SiteID, release.content)
			if err != nil {
				return err
			}
			if status.Trashed || status.TypeID != release.typ || status.Locale != release.locale {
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

func (s *Store) NoteDraftCreationRelease(ctx context.Context, release DraftCreationRelease) error {
	return s.NoteOperationRelease(ctx, release.operation)
}
