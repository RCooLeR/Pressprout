package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const contentPackageFormat = "pressprout.content"
const contentPackageVersion = 2

const (
	MaxContentPackageItems = 32
	MaxContentPackageBytes = 16 << 20
)

var ErrPromotionForbidden = errors.New("content promotion is forbidden")
var ErrPromotionConflict = errors.New("content promotion has unresolved changes or dependencies")
var ErrPromotionPrecondition = errors.New("content promotion preview changed")

type ContentPackage struct {
	Format       string                `json:"format"`
	Version      int                   `json:"version"`
	SourceSiteID uuid.UUID             `json:"source_site_id,omitzero"`
	Source       *ContentPackageSource `json:"source,omitempty"`
	Entries      []ContentPackageEntry `json:"entries"`
}

type ContentPackageSelection struct {
	ContentID    uuid.UUID `json:"content_id"`
	Revision     int64     `json:"revision"`
	BaseRevision int64     `json:"base_revision,omitempty"`
}

type ContentPackageEntry struct {
	ContentPackageSelection
	Namespace    string                    `json:"namespace"`
	TypeKey      string                    `json:"type_key"`
	Locale       string                    `json:"locale"`
	SchemaDigest string                    `json:"schema_digest"`
	Document     ContentPromotionDocument  `json:"document"`
	Base         *ContentPromotionDocument `json:"base,omitempty"`
	Dependencies []string                  `json:"dependencies,omitempty"`
}

type ContentPromotionDocument struct {
	Title       string                       `json:"title"`
	Slug        string                       `json:"slug"`
	Body        json.RawMessage              `json:"body"`
	Values      []FieldValue                 `json:"values,omitempty"`
	Assignments *ContentPromotionAssignments `json:"assignments,omitempty"`
}

type ContentPromotionAssignments struct {
	FeaturedImage *uuid.UUID             `json:"featured_image_version_id,omitempty"`
	Terms         []ContentPromotionTerm `json:"terms,omitempty"`
}

type ContentPromotionTerm struct {
	ID   uuid.UUID `json:"term_id"`
	Kind string    `json:"kind"`
}

// ContentPromotionTranslationSource pins an existing destination article.
// Its native group is resolved locally, never copied from a source site.
type ContentPromotionTranslationSource struct {
	ContentID uuid.UUID `json:"content_id"`
	Revision  int64     `json:"revision"`
	Version   int64     `json:"version"`
}

// ContentPromotionTranslation contains identity and policy only, not source
// values or their hashes. Every application rechecks native authority.
type ContentPromotionTranslation struct {
	ContentPromotionTranslationSource
	TranslationGroupID     uuid.UUID   `json:"translation_group_id"`
	SchemaVersion          int64       `json:"schema_version,omitempty"`
	SeedFieldIDs           []uuid.UUID `json:"seed_field_ids,omitempty"`
	ProvenanceAction       string      `json:"provenance_action,omitempty"`
	PolicyVersion          int64       `json:"policy_version,omitempty"`
	RecordedSourceRevision int64       `json:"recorded_source_revision,omitempty"`
}

type ContentPromotionTarget struct {
	SourceContentID   uuid.UUID                          `json:"source_content_id"`
	ContentID         uuid.UUID                          `json:"content_id,omitempty"`
	TypeID            uuid.UUID                          `json:"type_id"`
	Locale            string                             `json:"locale"`
	Path              string                             `json:"path,omitempty"`
	Choices           map[string]string                  `json:"choices,omitempty"`
	Mappings          ContentPromotionMappings           `json:"mappings,omitzero"`
	TranslationSource *ContentPromotionTranslationSource `json:"translation_source,omitempty"`
}

type ContentPromotionMappings struct {
	Articles map[uuid.UUID]uuid.UUID       `json:"articles,omitempty"`
	Media    map[uuid.UUID]uuid.UUID       `json:"media,omitempty"`
	Terms    map[uuid.UUID]uuid.UUID       `json:"terms,omitempty"`
	Sections map[string]content.SectionPin `json:"sections,omitempty"`
}

type ContentPromotionInput struct {
	SiteID, ActorID, HostID uuid.UUID
	Package                 ContentPackage
	Targets                 []ContentPromotionTarget
	signed                  bool
}

type ContentPromotionPlan struct {
	Fingerprint string                 `json:"fingerprint"`
	Entries     []ContentPromotionItem `json:"entries"`
}

type ContentPromotionItem struct {
	SourceContentID    uuid.UUID                    `json:"source_content_id"`
	ContentID          uuid.UUID                    `json:"content_id"`
	Action             string                       `json:"action"`
	CurrentRevision    int64                        `json:"current_revision,omitempty"`
	CurrentVersion     int64                        `json:"current_version,omitempty"`
	SchemaVersion      int64                        `json:"schema_version,omitempty"`
	SourceRevision     int64                        `json:"source_revision,omitempty"`
	BaseRevision       int64                        `json:"base_revision,omitempty"`
	Dependencies       []ContentPromotionDependency `json:"dependencies,omitempty"`
	Conflicts          []string                     `json:"conflicts,omitempty"`
	Changes            []ContentPromotionChange     `json:"changes,omitempty"`
	LocalOverridePaths []string                     `json:"local_override_paths,omitempty"`
	TranslationSource  *ContentPromotionTranslation `json:"translation_source,omitempty"`
}

type ContentPromotionChange struct {
	Path            string `json:"path"`
	SourceChanged   bool   `json:"source_changed"`
	LocalChanged    bool   `json:"local_changed"`
	Resolution      string `json:"resolution"`
	LocalExcerpt    string `json:"local_excerpt,omitempty"`
	IncomingExcerpt string `json:"incoming_excerpt,omitempty"`
}

type ContentPromotionReceipt struct {
	Fingerprint string                  `json:"fingerprint"`
	Entries     []ContentPromotionDraft `json:"entries"`
}

type ContentPromotionDraft struct {
	SourceContentID uuid.UUID `json:"source_content_id"`
	ContentID       uuid.UUID `json:"content_id"`
	Revision        int64     `json:"revision"`
	Version         int64     `json:"version"`
}

func promotionDocument(s Snapshot) ContentPromotionDocument {
	return ContentPromotionDocument{Title: s.Title, Slug: s.Slug, Body: s.Body, Values: s.Values}
}

func (s *Store) promotionDocumentWithAssignments(ctx context.Context, tx *sql.Tx, site uuid.UUID, snap Snapshot) (ContentPromotionDocument, error) {
	doc := promotionDocument(snap)
	doc.Assignments = &ContentPromotionAssignments{FeaturedImage: snap.FeaturedImageVersionID}
	if len(snap.TermIDs) == 0 {
		return doc, nil
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT a.term_id,t.kind FROM term_assignments a
		JOIN taxonomy_terms t ON t.site_id=a.site_id AND t.term_id=a.term_id
		WHERE a.site_id=? AND a.content_id=? AND a.revision=? ORDER BY a.term_id`), s.id(site), s.id(snap.ContentID), snap.Revision)
	if err != nil {
		return doc, err
	}
	defer rows.Close()
	for rows.Next() {
		var term ContentPromotionTerm
		if err := rows.Scan(&term.ID, &term.Kind); err != nil {
			return doc, err
		}
		doc.Assignments.Terms = append(doc.Assignments.Terms, term)
	}
	return doc, rows.Err()
}

func promotionDigest(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", ErrInvalid
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func promotionHash(s string) bool {
	raw, err := hex.DecodeString(s)
	return err == nil && len(raw) == sha256.Size && strings.ToLower(s) == s
}

func (s *Store) promotionGrant(ctx context.Context, tx *sql.Tx, site, actor uuid.UUID) (UserGrant, error) {
	grant, err := s.lockSiteUserGrant(ctx, tx, site, actor)
	if errors.Is(err, ErrNotFound) {
		return UserGrant{}, ErrPromotionForbidden
	}
	return grant, err
}

func (s *Store) contentPackageLimits() (maxItems, maxBytes int) {
	maxItems = s.Limits().MaxContentPackageItems
	if maxItems < 1 {
		maxItems = MaxContentPackageItems
	}
	maxBytes = max(MaxContentPackageBytes, min(maxItems*(512<<10), 128<<20))
	return maxItems, maxBytes
}

// ExportContentPackage reads only explicitly selected immutable revisions.
// Destination-scoped dependencies are declared separately from the portable
// title, slug, body and field values.
func (s *Store) ExportContentPackage(ctx context.Context, site, actor uuid.UUID, selections []ContentPackageSelection) (ContentPackage, error) {
	maxItems, maxBytes := s.contentPackageLimits()
	if site == uuid.Nil || actor == uuid.Nil || len(selections) == 0 || len(selections) > maxItems {
		return ContentPackage{}, ErrInvalid
	}
	var artifact ContentPackage
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.promotionGrant(ctx, tx, site, actor)
		if err != nil {
			return err
		}
		artifact = ContentPackage{Format: contentPackageFormat, Version: contentPackageVersion, SourceSiteID: site, Entries: []ContentPackageEntry{}}
		header, err := json.Marshal(artifact)
		if err != nil {
			return err
		}
		// The empty array already accounts for its brackets. Reserve commas
		// between entries before reading any revision.
		budget := packageExportBudget(maxBytes - len(header) - (len(selections) - 1))
		seen := make(map[uuid.UUID]bool, len(selections))
		for _, selection := range selections {
			if budget <= 0 || selection.ContentID == uuid.Nil || selection.Revision < 1 || selection.BaseRevision < 0 ||
				selection.BaseRevision >= selection.Revision || seen[selection.ContentID] {
				return ErrInvalid
			}
			seen[selection.ContentID] = true
			entry, err := s.exportContentPackageEntry(ctx, tx, site, grant, selection, &budget)
			if err != nil {
				return err
			}
			artifact.Entries = append(artifact.Entries, entry)
		}
		return validateContentPackageMetadataWithMax(artifact, maxItems)
	})
	if err != nil {
		return ContentPackage{}, err
	}
	return artifact, nil
}

type packageExportBudget int

// Charge the selected entry before fetching the optional base revision.
// The empty base pointer omits its JSON key, so reserve it separately.
func (remaining *packageExportBudget) chargeEntry(entry ContentPackageEntry) error {
	if err := remaining.charge(entry); err != nil {
		return err
	}
	if entry.BaseRevision > 0 {
		*remaining -= packageExportBudget(len(",\"base\":"))
		if *remaining <= 0 {
			return ErrInvalid
		}
	}
	return nil
}

func (remaining *packageExportBudget) charge(value any) error {
	encoded, err := json.Marshal(value)
	if err != nil || len(encoded) > int(*remaining) {
		return ErrInvalid
	}
	*remaining -= packageExportBudget(len(encoded))
	return nil
}

func (s *Store) exportContentPackageEntry(ctx context.Context, tx *sql.Tx, site uuid.UUID, grant UserGrant, selection ContentPackageSelection, budget *packageExportBudget) (ContentPackageEntry, error) {
	entry := ContentPackageEntry{ContentPackageSelection: selection}
	var gardenID, typeID, ownerID uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT c.garden_id,c.type_id,c.owner_id,c.locale,t.namespace,t.api_key
		FROM content_items c JOIN content_types t ON t.type_id=c.type_id AND t.site_id=c.site_id
		WHERE c.site_id=? AND c.content_id=? AND c.trashed=FALSE AND t.provisioning_state='active'`),
		s.id(site), s.id(selection.ContentID)).Scan(&gardenID, &typeID, &ownerID, &entry.Locale, &entry.Namespace, &entry.TypeKey)
	if errors.Is(err, sql.ErrNoRows) {
		return ContentPackageEntry{}, ErrNotFound
	}
	if err != nil {
		return ContentPackageEntry{}, err
	}
	if !grant.Access().Item(CapReadDraft, TargetFor(gardenID, entry.Locale, typeID, ownerID)) {
		return ContentPackageEntry{}, ErrPromotionForbidden
	}
	snapshot, err := s.readRevision(ctx, tx, selection.ContentID, typeID, selection.Revision)
	if err != nil {
		return ContentPackageEntry{}, err
	}
	fields, err := s.retainedSchema(ctx, tx, typeID, snapshot.SchemaVersion)
	if err != nil {
		return ContentPackageEntry{}, err
	}
	entry.SchemaDigest, err = promotionDigest(fields)
	if err != nil {
		return ContentPackageEntry{}, err
	}
	entry.Document, err = s.promotionDocumentWithAssignments(ctx, tx, site, snapshot)
	if err != nil {
		return ContentPackageEntry{}, err
	}
	entry.Dependencies = promotionDependencies(entry.Document)
	if snapshot.LayoutKey != "" {
		entry.Dependencies = append(entry.Dependencies, "layout:"+snapshot.LayoutKey)
	}
	if len(snapshot.ModuleOverrides) != 0 {
		entry.Dependencies = append(entry.Dependencies, "module_overrides")
	}
	slices.Sort(entry.Dependencies)
	entry.Dependencies = slices.Compact(entry.Dependencies)
	if err := budget.chargeEntry(entry); err != nil {
		return ContentPackageEntry{}, err
	}
	if selection.BaseRevision > 0 {
		base, err := s.readRevision(ctx, tx, selection.ContentID, typeID, selection.BaseRevision)
		if err != nil {
			return ContentPackageEntry{}, err
		}
		if base.SchemaVersion != snapshot.SchemaVersion {
			return ContentPackageEntry{}, ErrInvalid
		}
		document, err := s.promotionDocumentWithAssignments(ctx, tx, site, base)
		if err != nil {
			return ContentPackageEntry{}, err
		}
		if err := budget.charge(document); err != nil {
			return ContentPackageEntry{}, err
		}
		entry.Base = &document
	}
	return entry, nil
}

func promotionDependencies(doc ContentPromotionDocument) []string {
	var deps []string
	if assignments := doc.Assignments; assignments != nil {
		if assignments.FeaturedImage != nil {
			deps = append(deps, "featured_image:"+assignments.FeaturedImage.String())
		}
		for _, term := range assignments.Terms {
			deps = append(deps, "taxonomy_term:"+term.ID.String())
		}
	}
	for _, value := range doc.Values {
		if value.Reference != nil {
			deps = append(deps, "field_reference:"+value.Reference.String())
		}
	}
	body, err := prepareRevisionBodyCeiling(doc.Body)
	if err != nil {
		return append(deps, "invalid_body")
	}
	for image := range body.images {
		deps = append(deps, "inline_image:"+image.String())
	}
	pins, err := content.SectionPinBlocks(body.json)
	if err == nil {
		for _, pin := range pins {
			deps = append(deps, "section:"+promotionSectionKey(pin))
		}
	}
	var document struct {
		Blocks []struct {
			Type string `json:"type"`
		} `json:"blocks"`
	}
	if json.Unmarshal(body.json, &document) == nil {
		for _, block := range document.Blocks {
			switch block.Type {
			case "core.paragraph", "core.heading", "core.rich-text", "core.list", "core.section":
			case "core.image":
				// An opaque image still requires a destination media decision.
				if len(body.images) == 0 {
					deps = append(deps, "inline_image")
				}
			default:
				deps = append(deps, "block:"+block.Type)
			}
		}
	}
	slices.Sort(deps)
	return slices.Compact(deps)
}

func validateContentPackage(artifact ContentPackage) error {
	return validateContentPackageWithLimits(artifact, MaxContentPackageItems, MaxContentPackageBytes)
}

func validateContentPackageWithLimits(artifact ContentPackage, maxItems, maxBytes int) error {
	if err := validateContentPackageMetadataWithMax(artifact, maxItems); err != nil {
		return err
	}
	_, err := artifact.encodeWithMax(maxBytes)
	return err
}

// Encode returns the exact compact bytes accepted by the package reader.
func (artifact ContentPackage) Encode() ([]byte, error) {
	return artifact.encodeWithMax(MaxContentPackageBytes)
}

func (artifact ContentPackage) encodeWithMax(maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = MaxContentPackageBytes
	}
	raw, err := json.Marshal(artifact)
	if err != nil || len(raw) > maxBytes {
		return nil, ErrInvalid
	}
	return raw, nil
}

func validateContentPackageMetadata(artifact ContentPackage) error {
	return validateContentPackageMetadataWithMax(artifact, MaxContentPackageItems)
}

func validateContentPackageMetadataWithMax(artifact ContentPackage, maxItems int) error {
	if maxItems <= 0 {
		maxItems = MaxContentPackageItems
	}
	if artifact.Format != contentPackageFormat || !artifact.validSource() ||
		len(artifact.Entries) == 0 || len(artifact.Entries) > maxItems {
		return ErrInvalid
	}
	seen := make(map[uuid.UUID]bool, len(artifact.Entries))
	for _, entry := range artifact.Entries {
		if entry.ContentID == uuid.Nil || entry.Revision < 1 || entry.BaseRevision < 0 || entry.BaseRevision >= entry.Revision ||
			(entry.BaseRevision > 0) != (entry.Base != nil) || seen[entry.ContentID] || !promotionHash(entry.SchemaDigest) ||
			ValidateEditorialTypeKey(entry.Namespace) != nil || ValidateEditorialTypeKey(entry.TypeKey) != nil {
			return ErrInvalid
		}
		assignments := artifact.Version >= contentPackageVersion
		if (entry.Document.Assignments != nil) != assignments || (entry.Base != nil && (entry.Base.Assignments != nil) != assignments) {
			return ErrInvalid
		}
		if locale, err := normalizeLocale(entry.Locale); err != nil || locale != entry.Locale {
			return ErrInvalid
		}
		seen[entry.ContentID] = true
	}
	return nil
}
