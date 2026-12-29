package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// TranslationCreationRelease pins both identities and the current private-field
// projection. Source revision is a commit-time fact, not a permission to read history.
type TranslationCreationRelease struct {
	operation                       OperationRelease
	source, typ, destination, group uuid.UUID
	sourceLocale, destinationLocale string
	schema, revision, version       int64
}

// TypeID returns the content type of the prepared source article.
func (r TranslationCreationRelease) TypeID() uuid.UUID { return r.typ }

type TranslationCreationResult struct {
	Status   ContentStatus
	Snapshot Snapshot
	Release  TranslationCreationRelease
}

// lockTranslationCreation checks both ends without taking an item lock. Reference
// discovery must complete before source and reference locks enter UUID order.
func (s *Store) lockTranslationCreation(ctx context.Context, tx *sql.Tx, a OperationAuthority, source uuid.UUID, locale string) (TranslationCreationRelease, ContentStatus, time.Time, error) {
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, "createTranslation")
	if err != nil {
		return TranslationCreationRelease{}, ContentStatus{}, time.Time{}, err
	}
	acc := grant
	// A translation reads one language and writes another: it needs a key without a language
	// and a grant that allows translating into another language.
	if !allowsOperationAccess(grant, "createTranslation") || key.id != uuid.Nil && key.policy.locale != "" {
		return TranslationCreationRelease{}, ContentStatus{}, time.Time{}, ErrForbidden
	}
	status, err := s.contentStatus(ctx, tx, a.SiteID, source)
	if err != nil {
		return TranslationCreationRelease{}, ContentStatus{}, time.Time{}, err
	}
	if status.Trashed || !acc.Item(CapReadDraft, status.Target()) || key.id != uuid.Nil && !key.policy.covers(status) {
		return TranslationCreationRelease{}, ContentStatus{}, time.Time{}, ErrNotFound
	}
	if locale == "" {
		if !acc.canTranslateIn(status.GardenID, status.TypeID, status.Locale) {
			return TranslationCreationRelease{}, ContentStatus{}, time.Time{}, ErrForbidden
		}
	} else {
		dstTarget := TargetFor(status.GardenID, locale, status.TypeID, acc.UserID())
		if !acc.Item(CapContent, dstTarget) || !acc.Item(CapReadDraft, dstTarget) {
			return TranslationCreationRelease{}, ContentStatus{}, time.Time{}, ErrForbidden
		}
	}
	if err = s.lockActiveDraftType(ctx, tx, a.SiteID, status.TypeID); err != nil {
		return TranslationCreationRelease{}, ContentStatus{}, time.Time{}, err
	}
	var schema int64
	if err = tx.QueryRowContext(ctx, s.bind("SELECT active_schema_version FROM content_types WHERE site_id=? AND type_id=?"), s.id(a.SiteID), s.id(status.TypeID)).Scan(&schema); err != nil {
		return TranslationCreationRelease{}, ContentStatus{}, time.Time{}, err
	}
	release := TranslationCreationRelease{operation: OperationRelease{store: s, authority: a, operation: "createTranslation", access: acc, key: key, oauth: oauth, content: source, typ: status.TypeID, locale: status.Locale}, source: source, typ: status.TypeID, sourceLocale: status.Locale, destinationLocale: locale, schema: schema, version: status.Version}
	return release, status, expiry, nil
}

func (s *Store) PrepareTranslationCreation(ctx context.Context, a OperationAuthority, source uuid.UUID) (TranslationCreationRelease, error) {
	var release TranslationCreationRelease
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		current, _, expiry, err := s.lockTranslationCreation(ctx, tx, a, source, "")
		if err != nil {
			return err
		}
		if err = s.lockEditorialItem(ctx, tx, a.SiteID, source); err != nil {
			return err
		}
		status, err := s.contentStatus(ctx, tx, a.SiteID, source)
		if err != nil {
			return err
		}
		if status.Trashed || status.TypeID != current.typ || status.Locale != current.sourceLocale {
			return ErrNotFound
		}
		current.version = status.Version
		release = current
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	return release, err
}

// readCurrentTranslationSeed selects only bounded native seed material, never a
// source body, title, cover, terms or module overrides. The source CAS is checked
// again after ordered reference locks have been acquired.
func (s *Store) readCurrentTranslationSeed(ctx context.Context, tx *sql.Tx, site uuid.UUID, status ContentStatus, revision int64) (Snapshot, error) {
	snap := Snapshot{ContentID: status.ContentID, TypeID: status.TypeID, Revision: revision}
	var raw []byte
	var length int64
	var edition uuid.NullUUID
	lengthSQL := "OCTET_LENGTH(a.fields)"
	if s.engine == PostgreSQL {
		lengthSQL = "OCTET_LENGTH(a.fields::text)"
	}
	err := tx.QueryRowContext(ctx, s.bind("SELECT a.schema_version,"+lengthSQL+",CASE WHEN "+lengthSQL+"<=? THEN a.fields ELSE NULL END,COALESCE(a.layout_key,''),i.translation_group_id,e.edition_id FROM article_revisions a JOIN content_items i ON i.content_id=a.content_id AND i.type_id=a.type_id LEFT JOIN revision_shared_editions e ON e.content_id=a.content_id AND e.revision=a.revision WHERE i.site_id=? AND a.content_id=? AND a.type_id=? AND a.revision=?"), MaxFieldsDocumentBytes*retainedJSONExpansion, s.id(site), s.id(status.ContentID), s.id(status.TypeID), revision).Scan(&snap.SchemaVersion, &length, &raw, &snap.LayoutKey, &snap.TranslationGroupID, &edition)
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{}, ErrNotFound
	}
	if err != nil {
		return Snapshot{}, err
	}
	if length < 0 || length > MaxFieldsDocumentBytes*retainedJSONExpansion || length > 0 && raw == nil {
		return Snapshot{}, ErrInvalid
	}
	snap.Values, err = s.decodeRevisionFields(ctx, tx, status.TypeID, snap.SchemaVersion, raw)
	if err != nil {
		return Snapshot{}, err
	}
	if edition.Valid {
		snap.SharedEditionID = edition.UUID
	}
	return snap, nil
}

// CreateEditorialTranslation is deliberately current-draft-only. Native Desk and
// CLI callers retain CreateTranslationDraft's arbitrary retained-source behavior.
func (s *Store) CreateEditorialTranslation(ctx context.Context, a OperationAuthority, in TranslationDraftInput) (TranslationCreationResult, error) {
	locale, err := CanonicalLocale(in.Locale)
	if err != nil || in.SourceContentID == uuid.Nil || in.SourceRevision < 1 || in.ExpectedSourceVersion < 1 {
		return TranslationCreationResult{}, ErrInvalid
	}
	body, err := s.prepareRevisionBody(in.Body)
	if err != nil {
		return TranslationCreationResult{}, err
	}
	var result TranslationCreationResult
	err = s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		release, status, expiry, err := s.lockTranslationCreation(ctx, tx, a, in.SourceContentID, locale)
		if err != nil {
			return err
		}
		if status.Version != in.ExpectedSourceVersion {
			return ErrConflict
		}
		if status.DraftRevision != in.SourceRevision {
			return ErrInvalid
		}
		seed, err := s.readCurrentTranslationSeed(ctx, tx, a.SiteID, status, in.SourceRevision)
		if err != nil {
			return err
		}
		schema, fields, _, err := s.draftSchema(ctx, tx, status.TypeID, uuid.Nil, 0)
		if err != nil {
			return err
		}
		if schema != release.schema {
			return ErrConflict
		}
		policies := translationPolicies(fields)
		values, _, err := s.translationSeed(ctx, tx, CreateDraftInput{TypeID: status.TypeID, Values: in.Values}, seed, policies)
		if err != nil {
			return err
		}
		references := EditorialScope{SiteID: a.SiteID, Reach: EverythingReach()}
		// A new identity has no retained selections: copied picker/media values are
		// validated alongside supplied values. Source is EX initially, never upgraded.
		if err = s.provisionPoint("translation-creation:seed-discovered"); err != nil {
			return err
		}
		if err = s.prepareTranslationReferences(ctx, tx, references, in.SourceContentID, locale, body, fields, values, in.FeaturedImageVersionID); err != nil {
			return err
		}
		var current ContentStatus
		var group uuid.UUID
		if err = tx.QueryRowContext(ctx, s.bind("SELECT type_id,locale,concurrency_version,draft_revision,trashed,translation_group_id FROM content_items WHERE site_id=? AND content_id=? FOR UPDATE"), s.id(a.SiteID), s.id(in.SourceContentID)).Scan(&current.TypeID, &current.Locale, &current.Version, &current.DraftRevision, &current.Trashed, &group); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if current.Trashed || current.TypeID != status.TypeID || current.Locale != status.Locale {
			return ErrNotFound
		}
		if current.Version != in.ExpectedSourceVersion || current.DraftRevision != in.SourceRevision || group != seed.TranslationGroupID {
			return ErrConflict
		}
		actor := a.ActorID
		if release.operation.oauth.grant.id != uuid.Nil {
			actor = release.operation.oauth.grant.actor
		}
		// Never consume caller-provided identity, ownership or authorization data.
		acc := release.operation.access
		native := TranslationDraftInput{SiteID: a.SiteID, SourceContentID: in.SourceContentID, SourceRevision: in.SourceRevision, ExpectedSourceVersion: in.ExpectedSourceVersion, OwnerID: actor, EditorID: actor, AgentName: release.operation.oauth.grant.client, Locale: locale, Title: in.Title, Slug: in.Slug, Body: body.json, Values: in.Values, TermIDs: in.TermIDs, FeaturedImageVersionID: in.FeaturedImageVersionID, ModuleOverrides: in.ModuleOverrides, ReferenceScope: &references, Access: &acc}
		snap, err := s.createTranslationDraftFrom(ctx, tx, native, body, seed)
		if err != nil {
			return err
		}
		release.destination, release.revision = snap.ContentID, in.SourceRevision
		release.group = group
		release.operation.content, release.operation.committed = snap.ContentID, true
		release.operation.correlation, err = s.newID()
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, release.operation, "operation_committed", "committed"); err != nil {
			return err
		}
		if err = s.provisionPoint("translation-creation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		result = TranslationCreationResult{Status: ContentStatus{ContentID: snap.ContentID, GardenID: snap.GardenID, TypeID: snap.TypeID, OwnerID: actor, Locale: locale, Version: snap.Version, DraftRevision: snap.Revision}, Snapshot: snap, Release: release}
		return nil
	})
	if err != nil {
		return TranslationCreationResult{}, err
	}
	return result, nil
}

func (s *Store) FenceTranslationCreation(ctx context.Context, release TranslationCreationRelease) error {
	if release.operation.store != s || release.source == uuid.Nil || release.typ == uuid.Nil || release.schema < 1 {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		current, _, expiry, err := s.lockTranslationCreation(ctx, tx, release.operation.authority, release.source, release.destinationLocale)
		if err != nil {
			return err
		}
		if !current.operation.access.Equal(release.operation.access) || current.operation.key != release.operation.key || current.operation.oauth != release.operation.oauth {
			return ErrEditorialCredentials
		}
		if current.typ != release.typ || current.sourceLocale != release.sourceLocale {
			return ErrNotFound
		}
		if current.schema != release.schema {
			return ErrConflict
		}
		ids := []uuid.UUID{release.source}
		if release.destination != uuid.Nil {
			ids = append(ids, release.destination)
		}
		slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		for _, id := range ids {
			if err = s.lockEditorialItem(ctx, tx, release.operation.authority.SiteID, id); err != nil {
				return err
			}
			status, e := s.contentStatus(ctx, tx, release.operation.authority.SiteID, id)
			if e != nil {
				return e
			}
			locale := release.sourceLocale
			if id == release.destination {
				locale = release.destinationLocale
			}
			if status.Trashed || status.TypeID != release.typ || status.Locale != locale {
				return ErrNotFound
			}
			if release.group != uuid.Nil {
				var group uuid.UUID
				if err = tx.QueryRowContext(ctx, s.bind("SELECT translation_group_id FROM content_items WHERE site_id=? AND content_id=?"), s.id(release.operation.authority.SiteID), s.id(id)).Scan(&group); err != nil {
					return err
				}
				if group != release.group {
					return ErrNotFound
				}
			}
		}
		if release.destination != uuid.Nil {
			var exists bool
			if err = tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM article_revisions WHERE content_id=? AND type_id=? AND revision=?)"), s.id(release.source), s.id(release.typ), release.revision).Scan(&exists); err != nil {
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

func (s *Store) NoteTranslationCreationRelease(ctx context.Context, release TranslationCreationRelease) error {
	return s.NoteOperationRelease(ctx, release.operation)
}

func (r TranslationCreationRelease) SourceVersion() int64 { return r.version }

// A new linked identity retains no prior selections. Discover all materialized
// picker and nested section targets before taking ordered item locks, followed
// by media locks. Native translation inheritance remains a separate contract.
func (s *Store) prepareTranslationReferences(ctx context.Context, tx *sql.Tx, scope EditorialScope, source uuid.UUID, locale string, body revisionBody, fields []FieldDefinition, values []FieldValue, featured *uuid.UUID) error {
	var sourceGarden uuid.UUID
	if source != uuid.Nil {
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT garden_id FROM content_items WHERE site_id=? AND content_id=?`),
			s.id(scope.SiteID), s.id(source)).Scan(&sourceGarden); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	pickers := make(map[uuid.UUID]string)
	for _, field := range fields {
		pickers[field.ID] = field.ReferenceEditor
	}
	articles, media := changedDraftReferenceTargets(pickers, nil, values)
	_, err := content.ExpandSectionsRetaining(body.json, uuid.Nil, uuid.Nil, nil, func(use content.SectionImageUse) {
		media[use.VersionID] = true
	}, func(pin content.SectionPin, _ bool) (json.RawMessage, error) {
		articles[pin.SectionID] = true
		return s.sectionBody(ctx, tx, sectionRead{site: scope.SiteID, gardenID: sourceGarden, locale: locale, allow: sectionPermission(&scope, scope.SiteID, locale)}, pin)
	})
	if err != nil {
		return sectionEditorialError(err, "invalid, inaccessible, retired, or cyclic reusable section")
	}
	for id := range body.images {
		media[id] = true
	}
	if featured != nil && *featured != uuid.Nil {
		media[*featured] = true
	}
	if err = s.lockArticleTargets(ctx, tx, scope, source, articles); err != nil {
		return err
	}
	if len(media) != 0 {
		return s.checkDraftMediaTargetsForGarden(ctx, tx, scope.SiteID, sourceGarden, false, media)
	}
	return nil
}
