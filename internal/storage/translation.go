package storage

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
)

const (
	TranslationTranslated = "translated"
	TranslationCopyOnce   = "copy_once"
	TranslationExcluded   = "excluded"
	TranslationShared     = "shared"
)

// ErrSharedFieldsForbidden means saving changed values for fields shared across
// all languages requires content access in every language of the article.
var ErrSharedFieldsForbidden = fmt.Errorf("%w: editing fields shared across all languages requires content access in every language of this article", ErrForbidden)

// TranslationDraftInput pins a readable source revision and its item
// concurrency token. Localized fields, title, slug and body are supplied by
// the editor. Source content is never used as a public language fallback.
type TranslationDraftInput struct {
	SiteID, SourceContentID, OwnerID, EditorID uuid.UUID
	AgentName                                  string
	SourceRevision, ExpectedSourceVersion      int64
	Locale, Title, Slug                        string
	Body                                       json.RawMessage
	Values                                     []FieldValue
	TermIDs                                    []uuid.UUID
	FeaturedImageVersionID                     *uuid.UUID
	ModuleOverrides                            map[string]*int64 `json:"module_overrides,omitempty"`
	ReferenceScope                             *EditorialScope   `json:"-"`
	CanSelectPrivateMedia                      bool              `json:"-"`
	Access                                     *Access           `json:"-"`
}

// SharedAdoptionInput adopts one edition into the current localized draft.
type SharedAdoptionInput struct {
	SiteID, ContentID, EditorID, EditionID uuid.UUID
	ExpectedVersion                        int64
}

// SharedEdition is editorial metadata without values or actor information.
type SharedEdition struct {
	ID            uuid.UUID `json:"edition_id"`
	SchemaVersion int64     `json:"schema_version"`
	CreatedAt     time.Time `json:"created_at"`
}

type translationTarget struct {
	siteID, groupID, typeID uuid.UUID
}

func validateTranslationPolicies(fields []FieldDefinition, byID map[uuid.UUID]FieldDefinition) error {
	for _, f := range fields {
		switch f.TranslationPolicy {
		case "", TranslationTranslated, TranslationCopyOnce, TranslationShared, TranslationExcluded:
		default:
			return fmt.Errorf("%w: unknown field translation policy", ErrInvalid)
		}
		root := f
		for root.ParentID != uuid.Nil {
			root = byID[root.ParentID]
		}
		if root.TranslationPolicy == TranslationExcluded && (root.Required || root.RequiredToPublish || root.MinRows > 0) {
			return fmt.Errorf("%w: source-only fields must be optional", ErrInvalid)
		}
		if f.ParentID != uuid.Nil && f.TranslationPolicy != "" && f.TranslationPolicy != rootPolicy(root) {
			return fmt.Errorf("%w: nested field translation policy must match its root", ErrInvalid)
		}
	}
	return nil
}

func rootPolicy(field FieldDefinition) string {
	if field.TranslationPolicy == "" {
		return TranslationTranslated
	}
	return field.TranslationPolicy
}

func translationPolicies(fields []FieldDefinition) map[uuid.UUID]string {
	byID := make(map[uuid.UUID]FieldDefinition, len(fields))
	for _, field := range fields {
		byID[field.ID] = field
	}
	result := make(map[uuid.UUID]string, len(fields))
	for _, field := range fields {
		root := field
		for root.ParentID != uuid.Nil {
			root = byID[root.ParentID]
		}
		result[field.ID] = rootPolicy(root)
	}
	return result
}

// CreateTranslationDraft seeds a new locale from the exact source revision.
// Authorization of source and destination is the responsibility of the caller.
func (s *Store) CreateTranslationDraft(ctx context.Context, in TranslationDraftInput) (Snapshot, error) {
	if in.SiteID == uuid.Nil || in.SourceContentID == uuid.Nil || in.OwnerID == uuid.Nil || in.EditorID == uuid.Nil ||
		in.SourceRevision < 1 || in.ExpectedSourceVersion < 1 {
		return Snapshot{}, ErrInvalid
	}
	locale, err := normalizeLocale(in.Locale)
	if err != nil {
		return Snapshot{}, err
	}
	body, err := s.prepareRevisionBody(in.Body)
	if err != nil {
		return Snapshot{}, err
	}
	in.Locale = locale
	return s.writeDraft(ctx, func(tx *sql.Tx) (Snapshot, error) {
		if err := s.prepareDraftReferences(ctx, tx, draftReferenceWrite{site: in.SiteID, source: in.SourceContentID,
			expectedVersion: in.ExpectedSourceVersion, scope: in.ReferenceScope, allowPrivateMedia: in.CanSelectPrivateMedia,
			values: in.Values, featuredImage: in.FeaturedImageVersionID, inlineImages: body.images}); err != nil {
			return Snapshot{}, err
		}
		var typeID uuid.UUID
		var current int64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT type_id,concurrency_version FROM content_items
			WHERE site_id=? AND content_id=? AND trashed=FALSE FOR UPDATE`), s.id(in.SiteID), s.id(in.SourceContentID)).
			Scan(&typeID, &current)
		if errors.Is(err, sql.ErrNoRows) {
			return Snapshot{}, ErrNotFound
		}
		if err != nil {
			return Snapshot{}, err
		}
		if current != in.ExpectedSourceVersion {
			return Snapshot{}, ErrConflict
		}
		source, err := s.readRevision(ctx, tx, in.SourceContentID, typeID, in.SourceRevision)
		if err != nil {
			return Snapshot{}, err
		}
		return s.createTranslationDraftFrom(ctx, tx, in, body, source)
	})
}

func (s *Store) translationSeed(ctx context.Context, tx *sql.Tx, in CreateDraftInput, source Snapshot, policies map[uuid.UUID]string) ([]FieldValue, uuid.UUID, error) {
	for _, value := range in.Values {
		if policies[value.FieldID] != TranslationTranslated {
			return nil, uuid.Nil, ErrInvalid
		}
	}
	copied := filterTranslationValues(source.Values, policies, TranslationCopyOnce, true)
	if err := s.cloneTranslationRows(copied); err != nil {
		return nil, uuid.Nil, err
	}
	values := append(slices.Clone(in.Values), copied...)
	var edition uuid.UUID
	if source.SharedEditionID != uuid.Nil && hasTranslationPolicy(policies, TranslationShared) {
		retained, err := s.retainedSchema(ctx, tx, in.TypeID, source.SchemaVersion)
		if err != nil {
			return nil, uuid.Nil, err
		}
		// A translation may copy only what its readable source snapshot saw.
		// The underlying edition can contain fields that source policy omitted.
		shared := filterTranslationValues(source.Values, translationPolicies(retained), TranslationShared, true)
		values = append(values, filterTranslationValues(shared, policies, TranslationShared, true)...)
		edition = source.SharedEditionID
	}
	return rebaseOrdinals(values), edition, nil
}

// SharedEditions lists recent immutable editions scoped to an item's group.
func (s *Store) SharedEditions(ctx context.Context, siteID, contentID uuid.UUID) ([]SharedEdition, error) {
	if siteID == uuid.Nil || contentID == uuid.Nil {
		return nil, ErrInvalid
	}
	var target translationTarget
	target.siteID = siteID
	err := s.db.QueryRowContext(ctx, s.bind("SELECT translation_group_id,type_id FROM content_items WHERE site_id=? AND content_id=? AND trashed=FALSE"),
		s.id(siteID), s.id(contentID)).Scan(&target.groupID, &target.typeID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT edition_id,schema_version,created_at FROM shared_field_editions
		WHERE translation_group_id=? AND site_id=? AND type_id=? ORDER BY created_at DESC,edition_id DESC LIMIT 50`),
		s.id(target.groupID), s.id(siteID), s.id(target.typeID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []SharedEdition{}
	for rows.Next() {
		var edition SharedEdition
		if err = rows.Scan(&edition.ID, &edition.SchemaVersion, &edition.CreatedAt); err != nil {
			return nil, err
		}
		edition.CreatedAt = edition.CreatedAt.UTC()
		list = append(list, edition)
	}
	return list, rows.Err()
}

// AdoptSharedEdition snapshots one shared edition in this locale. All other
// locales and currently public revisions retain their previous snapshots.
func (s *Store) AdoptSharedEdition(ctx context.Context, in SharedAdoptionInput) (Snapshot, error) {
	if in.SiteID == uuid.Nil || in.ContentID == uuid.Nil || in.EditorID == uuid.Nil ||
		in.EditionID == uuid.Nil || in.ExpectedVersion < 1 {
		return Snapshot{}, ErrInvalid
	}
	return s.writeDraft(ctx, func(tx *sql.Tx) (Snapshot, error) {
		var typeID uuid.UUID
		var revision, current int64
		err := tx.QueryRowContext(ctx, s.bind(`SELECT type_id,draft_revision,concurrency_version FROM content_items
			WHERE site_id=? AND content_id=? AND trashed=FALSE FOR UPDATE`), s.id(in.SiteID), s.id(in.ContentID)).Scan(&typeID, &revision, &current)
		if errors.Is(err, sql.ErrNoRows) {
			return Snapshot{}, ErrNotFound
		}
		if err != nil {
			return Snapshot{}, err
		}
		if current != in.ExpectedVersion {
			return Snapshot{}, ErrConflict
		}
		draft, err := s.readRevision(ctx, tx, in.ContentID, typeID, revision)
		if err != nil {
			return Snapshot{}, err
		}
		body, err := s.replayRevisionBody(ctx, tx, in.SiteID, draft)
		if err != nil {
			return Snapshot{}, err
		}
		return s.saveDraftWithEdition(ctx, tx, SaveDraftInput{ContentID: in.ContentID, TypeID: typeID,
			EditorID: in.EditorID, ExpectedVersion: in.ExpectedVersion, Title: draft.Title, Slug: draft.Slug,
			Values: draft.Values}, body, in.EditionID, false)
	})
}

func (s *Store) readSharedValues(ctx context.Context, tx *sql.Tx, target translationTarget, edition uuid.UUID) ([]FieldValue, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, s.bind(`SELECT fields FROM shared_field_editions
		WHERE translation_group_id=? AND site_id=? AND type_id=? AND edition_id=?`),
		s.id(target.groupID), s.id(target.siteID), s.id(target.typeID), s.id(edition)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return decodeFieldValues(raw)
}

func (s *Store) requireSharedFieldAccess(ctx context.Context, tx *sql.Tx, target translationTarget, gardenID uuid.UUID, access *Access) error {
	if access == nil {
		return nil
	}
	rows, qErr := tx.QueryContext(ctx, s.bind(`SELECT locale,owner_id FROM content_items
		WHERE site_id=? AND translation_group_id=? AND trashed=FALSE`),
		s.id(target.siteID), s.id(target.groupID))
	if qErr != nil {
		return qErr
	}
	type groupMember struct {
		locale  string
		ownerID uuid.UUID
	}
	var members []groupMember
	for rows.Next() {
		var m groupMember
		if scanErr := rows.Scan(&m.locale, &m.ownerID); scanErr != nil {
			rows.Close()
			return scanErr
		}
		members = append(members, m)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, m := range members {
		if !access.Item(CapContent, TargetFor(gardenID, m.locale, target.typeID, m.ownerID)) {
			return ErrSharedFieldsForbidden
		}
	}
	return nil
}

func (s *Store) persistSharedEdition(ctx context.Context, tx *sql.Tx, snap *Snapshot, target translationTarget,
	gardenID, ownerID uuid.UUID, access *Access, fields []FieldDefinition, policies map[uuid.UUID]string, priorRevision int64, edition uuid.UUID) error {
	sharedDefs := sharedDefinitions(fields, policies)
	if len(sharedDefs) == 0 {
		return nil
	}
	// The snapshot keeps its complete validated values for historical reads and
	// indexing. The link preserves the immutable shared edition's identity.
	if edition == uuid.Nil {
		var err error
		edition, err = s.writeSharedEdition(ctx, tx, snap, target, gardenID, ownerID, access, sharedDefs, policies, priorRevision)
		if err != nil {
			return err
		}
	} else if access != nil && priorRevision > 0 {
		// Reusing an earlier shared edition (e.g., via revision restore) that
		// differs from the current draft's shared edition modifies shared fields.
		var prior uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind(`SELECT edition_id FROM revision_shared_editions
			WHERE content_id=? AND revision=?`), s.id(snap.ContentID), priorRevision).Scan(&prior)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if errors.Is(err, sql.ErrNoRows) || prior != edition {
			if err := s.requireSharedFieldAccess(ctx, tx, target, gardenID, access); err != nil {
				return err
			}
		}
	}
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO revision_shared_editions(content_id,revision,edition_id) VALUES (?,?,?)`),
		s.id(snap.ContentID), snap.Revision, s.id(edition))
	if err == nil {
		snap.SharedEditionID = edition
	}
	return err
}

func sharedDefinitions(fields []FieldDefinition, policies map[uuid.UUID]string) []FieldDefinition {
	var shared []FieldDefinition
	for _, field := range fields {
		if policies[field.ID] == TranslationShared {
			// Only the full localized snapshot can enforce visibility-dependent
			// requirements. A hidden ancestor also waives its children's minima.
			// Keep structural maxima and the one-layout-per-row invariant.
			field.Conditions, field.Required, field.RequiredToPublish = "", false, false
			field.MinRows, field.LayoutMinRows = 0, 0
			field.ConditionalDefaults = "" // An edition holds saved values, not editor insertion rules.
			shared = append(shared, field)
		}
	}
	return shared
}

func (s *Store) selectDraftEdition(ctx context.Context, tx *sql.Tx, target translationTarget, fields []FieldDefinition,
	policies map[uuid.UUID]string, values []FieldValue, edition uuid.UUID, restore bool) ([]FieldValue, uuid.UUID, error) {
	sharedDefs := sharedDefinitions(fields, policies)
	if len(sharedDefs) == 0 {
		if restore {
			return values, uuid.Nil, nil
		}
		return nil, uuid.Nil, ErrInvalid
	}
	shared, err := s.readSharedValues(ctx, tx, target, edition)
	if err != nil {
		return nil, uuid.Nil, err
	}
	shared = filterTranslationValues(shared, policies, TranslationShared, true)
	if !restore {
		return rebaseOrdinals(append(filterTranslationValues(values, policies, TranslationShared, false), shared...)), edition, nil
	}
	// Restore copies the exact retained snapshot. A newer policy may make that
	// projection differ from the underlying edition, so only reuse its link
	// when it still describes the values being restored.
	retained, err := encodeFieldValues(sharedDefs, rebaseOrdinals(filterTranslationValues(values, policies, TranslationShared, true)))
	if err != nil {
		return nil, uuid.Nil, err
	}
	existing, err := encodeFieldValues(sharedDefs, rebaseOrdinals(shared))
	if err != nil || !bytes.Equal(retained, existing) {
		edition = uuid.Nil
	}
	return values, edition, nil
}

func (s *Store) writeSharedEdition(ctx context.Context, tx *sql.Tx, snap *Snapshot, target translationTarget,
	gardenID, ownerID uuid.UUID, access *Access, sharedDefs []FieldDefinition, policies map[uuid.UUID]string, priorRevision int64) (uuid.UUID, error) {
	values := filterTranslationValues(snap.Values, policies, TranslationShared, true)
	encoded, err := encodeFieldValues(sharedDefs, rebaseOrdinals(values))
	if err != nil {
		return uuid.Nil, err
	}
	hadPrior := false
	if priorRevision > 0 {
		var prior uuid.UUID
		var raw []byte
		err = tx.QueryRowContext(ctx, s.bind(`SELECT e.edition_id,e.fields FROM revision_shared_editions l
			JOIN shared_field_editions e ON e.edition_id=l.edition_id WHERE l.content_id=? AND l.revision=?`),
			s.id(snap.ContentID), priorRevision).Scan(&prior, &raw)
		if err == nil {
			hadPrior = true
			previous, decodeErr := decodeFieldValues(raw)
			if decodeErr != nil {
				return uuid.Nil, decodeErr
			}
			// A field deleted since then, or no longer shared, is not a change by the editor.
			previous = rebaseOrdinals(filterTranslationValues(previous, policies, TranslationShared, true))
			// Reencode to remove SQL engines' differences in JSON formatting.
			if previousJSON, err := encodeFieldValues(sharedDefs, previous); err == nil && bytes.Equal(encoded, previousJSON) {
				return prior, nil
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return uuid.Nil, err
		}
	}
	// Owner Decision Q3: modifying shared-field values requires content rights
	// in every active language of the translation group, enforced immediately on
	// all sites. Leaving shared values unchanged (or empty when no prior shared
	// edition existed after schema evolution) does not require EveryLanguage.
	if access != nil && (hadPrior || len(values) > 0) {
		if err := s.requireSharedFieldAccess(ctx, tx, target, gardenID, access); err != nil {
			return uuid.Nil, err
		}
	}
	id, err := s.newID()
	if err != nil {
		return uuid.Nil, err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO shared_field_editions
		(edition_id,site_id,translation_group_id,type_id,schema_version,fields,created_at) VALUES (?,?,?,?,?,?,?)`),
		s.id(id), s.id(target.siteID), s.id(target.groupID), s.id(target.typeID), snap.SchemaVersion, string(encoded), snap.CreatedAt)
	return id, err
}

func (s *Store) requireSourceForExcluded(ctx context.Context, tx *sql.Tx, target translationTarget,
	contentID uuid.UUID, values []FieldValue, policies map[uuid.UUID]string) error {
	if len(filterTranslationValues(values, policies, TranslationExcluded, true)) == 0 {
		return nil
	}
	var source uuid.NullUUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT source_content_id FROM translation_groups
		WHERE translation_group_id=? AND site_id=? AND type_id=? FOR UPDATE`),
		s.id(target.groupID), s.id(target.siteID), s.id(target.typeID)).Scan(&source)
	if err != nil {
		return err
	}
	if !source.Valid {
		// Legacy groups predate a source pointer. Pin the earliest retained
		// first revision once, under the group lock.
		err = tx.QueryRowContext(ctx, s.bind(`SELECT i.content_id FROM content_items i JOIN article_revisions a
			ON a.content_id=i.content_id AND a.revision=1 WHERE i.site_id=? AND i.translation_group_id=? AND i.type_id=?
			ORDER BY a.created_at,i.content_id LIMIT 1`), s.id(target.siteID), s.id(target.groupID), s.id(target.typeID)).Scan(&source)
		if errors.Is(err, sql.ErrNoRows) {
			source.UUID, err = contentID, nil
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind("UPDATE translation_groups SET source_content_id=? WHERE translation_group_id=?"),
			s.id(source.UUID), s.id(target.groupID))
		if err != nil {
			return err
		}
	}
	if source.UUID != contentID {
		return fmt.Errorf("%w: field is restricted to the source locale", ErrInvalid)
	}
	return nil
}

func filterTranslationValues(values []FieldValue, policies map[uuid.UUID]string, policy string, keep bool) []FieldValue {
	var result []FieldValue
	for _, value := range values {
		if (policies[value.FieldID] == policy) == keep {
			result = append(result, value)
		}
	}
	return result
}

func hasTranslationPolicy(policies map[uuid.UUID]string, policy string) bool {
	for _, current := range policies {
		if current == policy {
			return true
		}
	}
	return false
}

func (s *Store) cloneTranslationRows(values []FieldValue) error {
	ids := make(map[uuid.UUID]uuid.UUID, len(values))
	for i := range values {
		id, err := s.newID()
		if err != nil {
			return err
		}
		ids[values[i].ID] = id
		values[i].ID = id
		if values[i].RowID != nil {
			row, err := s.newID()
			if err != nil {
				return err
			}
			values[i].RowID = &row
		}
	}
	for i := range values {
		if values[i].ParentID != nil {
			parent := ids[*values[i].ParentID]
			values[i].ParentID = &parent
		}
	}
	return nil
}

func rebaseOrdinals(values []FieldValue) []FieldValue {
	slices.SortStableFunc(values, func(a, b FieldValue) int { return cmp.Compare(a.Ordinal, b.Ordinal) })
	next := make(map[uuid.UUID]int64)
	for i := range values {
		parent := uuid.Nil
		if values[i].ParentID != nil {
			parent = *values[i].ParentID
		}
		values[i].Ordinal = next[parent]
		next[parent]++
	}
	return values
}

// insertTranslationSource records exactly the source revision used at creation.
func (s *Store) insertTranslationSource(ctx context.Context, tx *sql.Tx, site, content, source uuid.UUID, revision int64) error {
	_, err := tx.ExecContext(ctx, s.bind("INSERT INTO article_quality_policies(site_id,content_id,version,source_content_id,source_revision) VALUES (?,?,1,?,?)"), s.id(site), s.id(content), s.id(source), revision)
	return err
}

// createTranslationDraftFrom is the shared native materialization core. The caller
// validates references and locks the authorized source before invoking it.
func (s *Store) createTranslationDraftFrom(ctx context.Context, tx *sql.Tx, in TranslationDraftInput, body revisionBody, source Snapshot) (Snapshot, error) {
	typeID := source.TypeID
	draft, err := s.createDraftFrom(ctx, tx, CreateDraftInput{SiteID: in.SiteID, TypeID: typeID,
		TranslationGroupID: source.TranslationGroupID, OwnerID: in.OwnerID, EditorID: in.EditorID, AgentName: in.AgentName,
		Locale: in.Locale, Title: in.Title, Slug: in.Slug, LayoutKey: source.LayoutKey,
		Values: in.Values, TermIDs: in.TermIDs, FeaturedImageVersionID: in.FeaturedImageVersionID,
		ModuleOverrides: in.ModuleOverrides, ReferenceScope: in.ReferenceScope, Access: in.Access}, body, &source)
	if err != nil {
		return Snapshot{}, err
	}
	// The source may gain new revisions immediately after commit. Retain
	// exactly what the translator saw in the same transaction as the draft.
	return draft, s.insertTranslationSource(ctx, tx, in.SiteID, draft.ContentID, in.SourceContentID, in.SourceRevision)
}
