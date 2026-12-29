package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/language"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// Snapshot is immutable persisted content. Version is useful only on the result
// of a successful mutation; use that version as the next save's precondition.
type Snapshot struct {
	ContentID, TypeID, EditorID uuid.UUID
	TranslationGroupID          uuid.UUID
	GardenID                    uuid.UUID
	SharedEditionID             uuid.UUID
	FeaturedImageVersionID      *uuid.UUID
	Revision, SchemaVersion     int64
	// Version is the mutable concurrency version at a successful create/save.
	// Historical reads return zero; a revision never captures current editor state.
	Version         int64
	Title, Slug     string
	LayoutKey       string
	Body            json.RawMessage
	Values          []FieldValue
	ModuleOverrides map[string]int64 `json:"module_overrides,omitempty"`
	TermIDs         []uuid.UUID
	CreatedAt       time.Time
	Attribution     WordPressAttribution
	// AgentName names the agent that saved the revision for EditorID, as in
	// "Claude, on behalf of Olena". It is empty for a revision a person saved.
	AgentName string `json:"agent_name,omitempty"`
	// DroppedTermIDs lists terms a restored revision named that no longer
	// have a localization in the article's language; the restore leaves
	// them out instead of failing.
	DroppedTermIDs []uuid.UUID `json:"dropped_term_ids,omitempty"`
	// DroppedFieldIDs lists deleted fields whose values the save left out.
	DroppedFieldIDs []uuid.UUID `json:"dropped_field_ids,omitempty"`
}
type CreateDraftInput struct {
	SiteID                 uuid.UUID         `json:"site_id"`
	GardenID               uuid.UUID         `json:"garden_id,omitempty"`
	TypeID                 uuid.UUID         `json:"type_id"`
	ContentID              uuid.UUID         `json:"content_id"`
	TranslationGroupID     uuid.UUID         `json:"translation_group_id"`
	OwnerID                uuid.UUID         `json:"owner_id"`
	EditorID               uuid.UUID         `json:"editor_id"`
	Locale                 string            `json:"locale"`
	Title                  string            `json:"title"`
	Slug                   string            `json:"slug"`
	LayoutKey              string            `json:"layout_key,omitempty"`
	FeaturedImageVersionID *uuid.UUID        `json:"featured_image_version_id,omitempty"`
	Body                   json.RawMessage   `json:"body"`
	Values                 []FieldValue      `json:"values"`
	TermIDs                []uuid.UUID       `json:"term_ids"`
	ModuleOverrides        map[string]*int64 `json:"module_overrides,omitempty"`
	ReferenceScope         *EditorialScope   `json:"-"`
	CanSelectPrivateMedia  bool              `json:"-"`
	Access                 *Access           `json:"-"`
	// AgentName is set only by agent authority, never from request JSON.
	AgentName   string `json:"-"`
	attribution WordPressAttribution
}
type SaveDraftInput struct {
	ContentID       uuid.UUID `json:"content_id"`
	TypeID          uuid.UUID `json:"type_id"`
	EditorID        uuid.UUID `json:"editor_id"`
	ExpectedVersion int64     `json:"expected_version"`
	Title           string    `json:"title"`
	Slug            string    `json:"slug"`
	// A nil key keeps the current draft layout. An explicit empty key resets it.
	LayoutKey *string `json:"layout_key,omitempty"`
	// A nil ID keeps the current selection. The zero UUID clears it.
	FeaturedImageVersionID *uuid.UUID      `json:"featured_image_version_id,omitempty"`
	Body                   json.RawMessage `json:"body"`
	Values                 []FieldValue    `json:"values"`
	// A nil list preserves current assignments. An empty non-nil list clears them.
	TermIDs               []uuid.UUID     `json:"term_ids"`
	ReferenceScope        *EditorialScope `json:"-"`
	CanSelectPrivateMedia bool            `json:"-"`
	Access                *Access         `json:"-"`
	// AgentName is set only by agent authority, never from request JSON.
	AgentName string `json:"-"`
	// Missing keys preserve the current draft override. Null values clear individual keys.
	ModuleOverrides         map[string]*int64 `json:"module_overrides,omitempty"`
	restoredModuleOverrides map[string]int64
	attribution             *WordPressAttribution
}

// validatedJSON validates and canonicalizes in one parse. Object keys are sorted
// by encoding/json; numeric lexemes are retained exactly. Strings must be valid
// Unicode without NUL, including escaped string values and object keys.
func validatedJSON(raw []byte) ([]byte, error) {
	return validatedJSONWithLimit(raw, MaxJSONBytes)
}

func validatedJSONWithLimit(raw []byte, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = MaxJSONBytes
	}
	if len(raw) == 0 || len(raw) > maxBytes || !utf8.Valid(raw) || !validUnicodeEscapes(raw) {
		return nil, fmt.Errorf("%w: invalid JSON size or Unicode", ErrInvalid)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var read func(int) (any, error)
	read = func(depth int) (any, error) {
		if depth > MaxNestingDepth {
			return nil, fmt.Errorf("JSON depth exceeded")
		}
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch value := token.(type) {
		case string:
			if !portableText(value) {
				return nil, fmt.Errorf("invalid JSON string")
			}
			return value, nil
		case json.Delim:
			switch value {
			case '{':
				object := make(map[string]any)
				for d.More() {
					key, err := d.Token()
					if err != nil {
						return nil, err
					}
					name, ok := key.(string)
					if !ok || !portableText(name) {
						return nil, fmt.Errorf("invalid JSON key")
					}
					if _, exists := object[name]; exists {
						return nil, fmt.Errorf("duplicate JSON key")
					}
					child, err := read(depth + 1)
					if err != nil {
						return nil, err
					}
					object[name] = child
				}
				_, err = d.Token()
				return object, err
			case '[':
				array := make([]any, 0)
				for d.More() {
					child, err := read(depth + 1)
					if err != nil {
						return nil, err
					}
					array = append(array, child)
				}
				_, err = d.Token()
				return array, err
			default:
				return nil, fmt.Errorf("invalid delimiter")
			}
		default:
			return token, nil
		}
	}
	value, err := read(0)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid JSON: %v", ErrInvalid, err)
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, fmt.Errorf("%w: trailing JSON", ErrInvalid)
	}
	encoded, err := json.Marshal(value)
	if err != nil || len(encoded) > maxBytes {
		return nil, fmt.Errorf("%w: canonical JSON exceeds limit", ErrInvalid)
	}
	return encoded, nil
}

func (s *Store) maxArticleBodyBytes() int {
	return s.Limits().MaxArticleBodyBytes()
}

func (s *Store) maxSnapshotBytes() int {
	return max(MaxSnapshotBytes, s.Limits().MaxArticleBodyBytes()+(6<<20))
}

func validJSON(raw []byte) bool { _, err := validatedJSON(raw); return err == nil }

// encoding/json accepts unpaired surrogate escapes by replacing them. Reject
// those inputs so every engine stores the same string without lossy repair.
func validUnicodeEscapes(raw []byte) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw) {
			return false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		value, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if value >= 0xdc00 && value <= 0xdfff {
			return false
		}
		if value >= 0xd800 && value <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}

// Locales use canonical BCP 47 language tags (for example en-US). Invalid tags,
// whitespace and underscores are rejected instead of silently repaired.
func normalizeLocale(raw string) (string, error) {
	if raw == "" || len(raw) > 35 || !portableText(raw) || strings.ContainsAny(raw, "_ \t\r\n") {
		return "", ErrInvalid
	}
	tag, err := language.Parse(raw)
	if err != nil {
		return "", ErrInvalid
	}
	canonical := tag.String()
	if len(canonical) > 35 {
		return "", ErrInvalid
	}
	return canonical, nil
}

// CanonicalLocale resolves the editorial locale before a grant comparison.
// Storage uses the same spelling for group uniqueness and list predicates.
func CanonicalLocale(raw string) (string, error) { return normalizeLocale(raw) }

func (s *Store) draftSchema(ctx context.Context, q rowQueryer, typeID, contentID uuid.UUID, revision int64) (int64, []FieldDefinition, string, error) {
	// The joined read pins one complete active definition. Its version and
	// definition remain available even if activation races with the save.
	var version int64
	var definition []byte
	var layout sql.NullString
	query := "SELECT sv.schema_version, sv.definition"
	var args []any
	dest := []any{&version, &definition}
	if contentID != uuid.Nil {
		// The caller already locked the item and checked its version. Read
		// only that immutable revision without locking rows in either table.
		// COALESCE handles legacy NULL keys, while a missing row stays NULL.
		query += `, (SELECT COALESCE(r.layout_key,'') FROM article_revisions r
			WHERE r.content_id=? AND r.type_id=ct.type_id AND r.revision=?)`
		args = append(args, s.id(contentID), revision)
		dest = append(dest, &layout)
	}
	query += ` FROM content_types ct JOIN schema_versions sv
		ON sv.type_id=ct.type_id AND sv.schema_version=ct.active_schema_version
		WHERE ct.type_id=? AND ct.provisioning_state='active'`
	args = append(args, s.id(typeID))
	err := q.QueryRowContext(ctx, s.bind(query), args...).Scan(dest...)
	if err == sql.ErrNoRows {
		return 0, nil, "", ErrNotFound
	}
	if err != nil {
		return 0, nil, "", err
	}
	fields, err := decodeSchemaDefinition(definition)
	if err != nil {
		return 0, nil, "", err
	}
	if contentID != uuid.Nil && !layout.Valid {
		return 0, nil, "", sql.ErrNoRows
	}
	return version, fields, layout.String, nil
}

// CreateDraft creates one localized identity and revision one atomically. Locale
// is canonicalized as BCP 47. Title and slug permit 1024 and 512 UTF-8 bytes.
// ErrInvalid covers schema, text, JSON and prototype-volume validation failures.
func (s *Store) CreateDraft(ctx context.Context, in CreateDraftInput) (Snapshot, error) {
	if in.SiteID == uuid.Nil || in.TypeID == uuid.Nil || in.OwnerID == uuid.Nil || in.EditorID == uuid.Nil || in.Locale == "" || len(in.Locale) > 35 {
		return Snapshot{}, ErrInvalid
	}
	var err error
	in.Locale, err = normalizeLocale(in.Locale)
	if err != nil {
		return Snapshot{}, err
	}
	body, err := s.prepareRevisionBody(in.Body)
	if err != nil {
		return Snapshot{}, err
	}
	return s.writeDraft(ctx, func(tx *sql.Tx) (Snapshot, error) {
		if err := s.prepareDraftReferences(ctx, tx, draftReferenceWrite{site: in.SiteID, typeID: in.TypeID,
			content: in.ContentID, gardenID: in.GardenID, locale: in.Locale, scope: in.ReferenceScope, allowPrivateMedia: in.CanSelectPrivateMedia,
			values: in.Values, featuredImage: in.FeaturedImageVersionID, inlineImages: body.images}); err != nil {
			return Snapshot{}, err
		}
		return s.createDraftFrom(ctx, tx, in, body, nil)
	})
}

func (s *Store) createDraftFrom(ctx context.Context, tx *sql.Tx, in CreateDraftInput, body revisionBody, seed *Snapshot) (Snapshot, error) {
	var err error
	if in.ContentID == uuid.Nil {
		in.ContentID, err = s.newID()
		if err != nil {
			return Snapshot{}, err
		}
	}
	newGroup := in.TranslationGroupID == uuid.Nil
	if newGroup {
		in.TranslationGroupID, err = s.newID()
		if err != nil {
			return Snapshot{}, err
		}
	}
	version, fields, _, err := s.draftSchema(ctx, tx, in.TypeID, uuid.Nil, 0)
	if err != nil {
		return Snapshot{}, err
	}
	overrides, err := s.applyModuleOverrides(ctx, tx, in.TypeID, nil, in.ModuleOverrides)
	if err != nil {
		return Snapshot{}, err
	}
	var droppedFields []uuid.UUID
	if in.Values, droppedFields, err = s.dropDeletedValues(ctx, tx, in.TypeID, fields, in.Values); err != nil {
		return Snapshot{}, err
	}
	policies := translationPolicies(fields)
	var edition uuid.UUID
	if seed != nil {
		in.Values, edition, err = s.translationSeed(ctx, tx, in, *seed, policies)
		if err != nil {
			return Snapshot{}, err
		}
	}
	var gardenID uuid.UUID
	if newGroup {
		gardenID, err = s.resolveWriteGardenTx(ctx, tx, in.SiteID, in.GardenID, in.TypeID)
		if err != nil {
			return Snapshot{}, err
		}
		_, err = tx.ExecContext(ctx, s.bind("INSERT INTO translation_groups (translation_group_id,site_id,type_id,source_content_id,garden_id) VALUES (?,?,?,?,?)"),
			s.id(in.TranslationGroupID), s.id(in.SiteID), s.id(in.TypeID), s.id(in.ContentID), s.id(gardenID))
		if uniqueViolation(err) {
			return Snapshot{}, ErrConflict
		}
		if err != nil {
			return Snapshot{}, err
		}
	} else {
		err = tx.QueryRowContext(ctx, s.bind("SELECT garden_id FROM translation_groups WHERE translation_group_id=? AND site_id=?"),
			s.id(in.TranslationGroupID), s.id(in.SiteID)).Scan(&gardenID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Snapshot{}, err
		}
		if errors.Is(err, sql.ErrNoRows) {
			// Let the content_items foreign key report the missing group cleanly.
			gardenID, err = s.ensureMainGardenTx(ctx, tx, in.SiteID, uuid.Nil)
			if err != nil {
				return Snapshot{}, err
			}
		} else if in.GardenID != uuid.Nil && in.GardenID != gardenID {
			return Snapshot{}, fmt.Errorf("%w: translation must share its group's garden", ErrInvalid)
		}
	}
	target := translationTarget{in.SiteID, in.TranslationGroupID, in.TypeID}
	if err = s.requireSourceForExcluded(ctx, tx, target, in.ContentID, in.Values, policies); err != nil {
		return Snapshot{}, err
	}
	_, err = tx.ExecContext(ctx, s.bind("INSERT INTO content_items (content_id,site_id,type_id,locale,translation_group_id,owner_id,draft_revision,concurrency_version,publication_generation,garden_id) VALUES (?,?,?,?,?,?,1,1,0,?)"), s.id(in.ContentID), s.id(in.SiteID), s.id(in.TypeID), in.Locale, s.id(in.TranslationGroupID), s.id(in.OwnerID), s.id(gardenID))
	if uniqueViolation(err) {
		return Snapshot{}, ErrConflict
	}
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{ContentID: in.ContentID, TypeID: in.TypeID, EditorID: in.EditorID, TranslationGroupID: in.TranslationGroupID, GardenID: gardenID, Revision: 1, Version: 1, SchemaVersion: version, Title: in.Title, Slug: in.Slug, LayoutKey: in.LayoutKey, Body: body.json, Values: in.Values, CreatedAt: s.now().UTC().Truncate(time.Microsecond), AgentName: in.AgentName, DroppedFieldIDs: droppedFields}
	snap.Attribution = in.attribution
	snap.ModuleOverrides = overrides
	if in.FeaturedImageVersionID != nil && *in.FeaturedImageVersionID != uuid.Nil {
		snap.FeaturedImageVersionID = in.FeaturedImageVersionID
	}
	snap.TermIDs = in.TermIDs
	sectionImages, err := s.validateDraftSections(ctx, tx, in.SiteID, gardenID, in.ContentID, in.TypeID, in.Locale, 0, snap.Body, in.ReferenceScope)
	if err != nil {
		return Snapshot{}, err
	}
	if err = s.insertSnapshot(ctx, tx, in.SiteID, &snap, fields, body.images, sectionImages); err != nil {
		return Snapshot{}, err
	}
	if err = s.insertRevisionTerms(ctx, tx, &snap, in.SiteID, in.Locale); err != nil {
		return Snapshot{}, err
	}
	if err = s.persistSharedEdition(ctx, tx, &snap, target, gardenID, in.OwnerID, in.Access, fields, policies, 0, edition); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

// SaveDraft is a trusted native primitive for controlled local callers. HTTP
// adapters must use explicit session-fenced SaveEditorialDraft instead; an
// absent session must never select this primitive. SaveDraft appends an immutable snapshot. A stale ExpectedVersion returns
// ErrConflict; invalid values return ErrInvalid, and absent identities return
// ErrNotFound. Failed saves preserve the previous pointer and version.
func (s *Store) SaveDraft(ctx context.Context, in SaveDraftInput) (Snapshot, error) {
	if in.ExpectedVersion < 1 || in.ContentID == uuid.Nil || in.TypeID == uuid.Nil || in.EditorID == uuid.Nil {
		return Snapshot{}, ErrInvalid
	}
	data, err := validatedJSONWithLimit(in.Body, s.maxArticleBodyBytes())
	if err != nil {
		return Snapshot{}, err
	}
	return s.writeDraft(ctx, func(tx *sql.Tx) (Snapshot, error) {
		return s.saveCurrentDraft(ctx, tx, in, data)
	})
}

func (s *Store) saveCurrentDraft(ctx context.Context, tx *sql.Tx, in SaveDraftInput, data json.RawMessage) (Snapshot, error) {
	body, err := s.prepareSavedRevisionBody(ctx, tx, in, data)
	if err != nil {
		return Snapshot{}, err
	}
	if err := s.prepareDraftReferences(ctx, tx, draftReferenceWrite{typeID: in.TypeID, content: in.ContentID,
		source: in.ContentID, expectedVersion: in.ExpectedVersion, scope: in.ReferenceScope, allowPrivateMedia: in.CanSelectPrivateMedia,
		values: in.Values, featuredImage: in.FeaturedImageVersionID, inlineImages: body.images}); err != nil {
		return Snapshot{}, err
	}
	return s.saveDraftWithEdition(ctx, tx, in, body, uuid.Nil, false)
}

func (s *Store) saveDraftWithEdition(ctx context.Context, tx *sql.Tx, in SaveDraftInput, body revisionBody, edition uuid.UUID, restore bool) (Snapshot, error) {
	var revision, current int64
	var gardenID, ownerID uuid.UUID
	var locale string
	var hasTerms bool
	var priorFeaturedImage uuid.NullUUID
	var priorAuthor uuid.NullUUID
	var priorPublished sql.NullTime
	var priorOverrides sql.NullString
	target := translationTarget{typeID: in.TypeID}
	err := tx.QueryRowContext(ctx, s.bind(`SELECT i.draft_revision,i.concurrency_version,i.translation_group_id,i.site_id,i.garden_id,i.owner_id,i.locale,
		EXISTS (SELECT 1 FROM term_assignments a WHERE a.content_id=i.content_id AND a.revision=i.draft_revision),
		(SELECT r.featured_image_version_id FROM article_revisions r WHERE r.content_id=i.content_id AND r.revision=i.draft_revision),
		(SELECT w.author_id FROM wordpress_revision_attribution w WHERE w.content_id=i.content_id AND w.revision=i.draft_revision),
		(SELECT w.source_published_at FROM wordpress_revision_attribution w WHERE w.content_id=i.content_id AND w.revision=i.draft_revision),
		(SELECT r.module_overrides FROM article_revisions r WHERE r.content_id=i.content_id AND r.revision=i.draft_revision)
		FROM content_items i WHERE i.content_id=? AND i.type_id=? AND i.trashed=FALSE FOR UPDATE`),
		s.id(in.ContentID), s.id(in.TypeID)).Scan(&revision, &current, &target.groupID, &target.siteID, &gardenID, &ownerID, &locale, &hasTerms, &priorFeaturedImage, &priorAuthor, &priorPublished, &priorOverrides)
	if err == sql.ErrNoRows {
		return Snapshot{}, ErrNotFound
	}
	if err != nil {
		return Snapshot{}, err
	}
	if current != in.ExpectedVersion {
		return Snapshot{}, ErrConflict
	}
	if err = s.checkExclusiveEditing(ctx, tx, target.siteID, in.ContentID, in.EditorID); err != nil {
		return Snapshot{}, err
	}
	if revision == int64(^uint64(0)>>1) || current == int64(^uint64(0)>>1) {
		return Snapshot{}, ErrInvalid
	}
	var retainLayoutFor uuid.UUID
	if in.LayoutKey == nil {
		retainLayoutFor = in.ContentID
	}
	version, fields, layout, err := s.draftSchema(ctx, tx, in.TypeID, retainLayoutFor, revision)
	if err != nil {
		return Snapshot{}, err
	}
	var droppedFields []uuid.UUID
	if in.Values, droppedFields, err = s.dropDeletedValues(ctx, tx, in.TypeID, fields, in.Values); err != nil {
		return Snapshot{}, err
	}
	policies := translationPolicies(fields)
	if edition != uuid.Nil && !restore {
		in.Values, edition, err = s.selectDraftEdition(ctx, tx, target, fields, policies, in.Values, edition, restore)
		if err != nil {
			return Snapshot{}, err
		}
	}
	if edition != uuid.Nil && restore {
		in.Values, edition, err = s.selectDraftEdition(ctx, tx, target, fields, policies, in.Values, edition, true)
		if err != nil {
			return Snapshot{}, err
		}
	}
	if err = s.requireSourceForExcluded(ctx, tx, target, in.ContentID, in.Values, policies); err != nil {
		return Snapshot{}, err
	}
	if in.LayoutKey != nil {
		layout = *in.LayoutKey
	}
	snap := Snapshot{ContentID: in.ContentID, TypeID: in.TypeID, EditorID: in.EditorID, TranslationGroupID: target.groupID, GardenID: gardenID, Revision: revision + 1, Version: current + 1, SchemaVersion: version, Title: in.Title, Slug: in.Slug, LayoutKey: layout, Body: body.json, Values: in.Values, CreatedAt: s.now().UTC().Truncate(time.Microsecond), AgentName: in.AgentName, DroppedFieldIDs: droppedFields}
	snap.Attribution = storedWordPressAttribution(priorAuthor, priorPublished)
	if restore {
		snap.ModuleOverrides = in.restoredModuleOverrides
	} else {
		snap.ModuleOverrides, err = decodeModuleOverrides(priorOverrides)
		if err != nil {
			return Snapshot{}, err
		}
		snap.ModuleOverrides, err = s.applyModuleOverrides(ctx, tx, in.TypeID, snap.ModuleOverrides, in.ModuleOverrides)
		if err != nil {
			return Snapshot{}, err
		}
	}
	if in.attribution != nil {
		snap.Attribution = *in.attribution
	}
	snap.FeaturedImageVersionID = uuidPointer(priorFeaturedImage)
	if in.FeaturedImageVersionID != nil {
		snap.FeaturedImageVersionID = nil
		if *in.FeaturedImageVersionID != uuid.Nil {
			snap.FeaturedImageVersionID = in.FeaturedImageVersionID
		}
	}
	snap.TermIDs = in.TermIDs
	if snap.TermIDs == nil && hasTerms {
		slot, err := s.archiveGardenSlot(ctx, tx, target.siteID, gardenID)
		if err != nil {
			return Snapshot{}, err
		}
		snap.TermIDs, err = s.readRevisionTermsForGarden(ctx, tx, target.siteID, slot, in.ContentID, revision)
		if err != nil {
			return Snapshot{}, err
		}
	}
	sectionImages, err := s.validateDraftSections(ctx, tx, target.siteID, gardenID, in.ContentID, in.TypeID, locale, revision, snap.Body, in.ReferenceScope)
	if err != nil {
		return Snapshot{}, err
	}
	if err = s.insertSnapshot(ctx, tx, target.siteID, &snap, fields, body.images, sectionImages); err != nil {
		return Snapshot{}, err
	}
	if err = s.insertRevisionTerms(ctx, tx, &snap, target.siteID, locale); err != nil {
		return Snapshot{}, err
	}
	if err = s.persistSharedEdition(ctx, tx, &snap, target, gardenID, ownerID, in.Access, fields, policies, revision, edition); err != nil {
		return Snapshot{}, err
	}
	result, err := tx.ExecContext(ctx, s.bind("UPDATE content_items SET draft_revision=?,concurrency_version=? WHERE content_id=? AND type_id=? AND concurrency_version=?"), snap.Revision, snap.Version, s.id(in.ContentID), s.id(in.TypeID), current)
	if err != nil {
		return Snapshot{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return Snapshot{}, err
	}
	if n != 1 {
		return Snapshot{}, ErrConflict
	}
	return snap, nil
}

func (s *Store) writeDraft(ctx context.Context, write func(*sql.Tx) (Snapshot, error)) (Snapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()
	if hasIssuer(ctx) {
		defer s.clearIssuerProof(tx)
	}
	snap, err := write(tx)
	if err != nil {
		return Snapshot{}, err
	}
	if err = s.proveIssuer(ctx, tx); err != nil {
		return Snapshot{}, err
	}
	if err = tx.Commit(); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

// snapshotPayload checks the complete canonical revision, including values
// and the layout and overrides a promotion retains from the destination.
// Return the encoded overrides so persistence writes exactly what we counted.
func snapshotPayload(snap Snapshot) ([]byte, error) {
	return snapshotPayloadWithLimit(snap, MaxSnapshotBytes)
}

func snapshotPayloadWithLimit(snap Snapshot, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = MaxSnapshotBytes
	}
	var overrides []byte
	if len(snap.ModuleOverrides) != 0 {
		var err error
		overrides, err = json.Marshal(snap.ModuleOverrides)
		if err != nil {
			return nil, err
		}
	}
	size := len(snap.Body) + len(snap.Title) + len(snap.Slug) + len(snap.LayoutKey) + len(overrides)
	for _, value := range snap.Values {
		size += len(value.JSON)
		if value.Text != nil {
			size += len(*value.Text)
		}
	}
	if size > maxBytes {
		return nil, fmt.Errorf("%w: snapshot payload exceeds limit", ErrInvalid)
	}
	return overrides, nil
}

func (s *Store) insertSnapshot(ctx context.Context, tx *sql.Tx, site uuid.UUID, snap *Snapshot, fields []FieldDefinition, inlineImages map[uuid.UUID]bool, sectionImages []content.SectionImageUse) error {
	if _, err := s.postSticky(ctx, tx, site, snap.TypeID, snap.Body); err != nil {
		return err
	}
	if len(snap.Title) > 1024 || len(snap.Slug) > 512 || !portableText(snap.Title) || !portableText(snap.Slug) {
		return ErrInvalid
	}
	if snap.LayoutKey != "" && !content.ValidLayoutKey(snap.LayoutKey) {
		return fmt.Errorf("%w: invalid layout key", ErrInvalid)
	}
	if snap.TypeID == SectionTypeID(site) && (snap.FeaturedImageVersionID != nil || len(snap.Values) != 0 || len(snap.ModuleOverrides) != 0) {
		return fmt.Errorf("%w: reusable sections contain only native fragment blocks", ErrInvalid)
	}
	encodedFields, values, err := encodeFields(fields, snap.Values)
	if err != nil {
		return err
	}
	if err := s.validateVideoFields(ctx, tx, site, fields, values); err != nil {
		return err
	}
	snap.Values = values
	encodedOverrides, err := snapshotPayloadWithLimit(*snap, s.maxSnapshotBytes())
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO article_revisions
		(content_id,revision,type_id,schema_version,title,slug,layout_key,body,fields,editor_id,created_at,featured_image_version_id,has_public_article_links,module_overrides,agent_name)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`), s.id(snap.ContentID), snap.Revision, s.id(snap.TypeID), snap.SchemaVersion, snap.Title, snap.Slug, snap.LayoutKey,
		string(snap.Body), string(encodedFields), s.id(snap.EditorID), snap.CreatedAt, s.nullID(snap.FeaturedImageVersionID), hasPublicArticleLinks(fields, values), nullableJSON(encodedOverrides), nullableText(snap.AgentName))
	if err != nil {
		return err
	}
	if err := s.insertWordPressAttribution(ctx, tx, snap); err != nil {
		return err
	}
	if err := s.insertInlineImages(ctx, tx, site, snap.ContentID, snap.Revision, inlineImageClaims(inlineImages, sectionImages)); err != nil {
		return err
	}
	if err := s.insertRevisionGalleryImages(ctx, tx, site, snap, fields); err != nil {
		return err
	}
	if err := s.recordRevisionReferenceUsage(ctx, tx, site, snap, fields, inlineImages, sectionImages); err != nil {
		return err
	}
	if err := s.enqueueContentQuality(ctx, tx, site, snap.ContentID, snap.Revision, snap.Version); err != nil {
		return err
	}
	return s.writeDraftSearchDocument(ctx, tx, snap.ContentID, snap.Revision, snap.Title, snap.Body, snap.Values)
}

func (s *Store) nullID(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return s.id(*id)
}
func nullableJSON(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}
func normalizeInstant(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Truncate(time.Microsecond)
}
