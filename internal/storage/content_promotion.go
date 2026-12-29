package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// Each document contributes at most MaxBlocks distinct IDs. Order and metadata
// replace the single whole-body choice when native blocks can be split.
const (
	maxBodyChoices = 3*content.MaxBlocks + 2
	// MaxDocumentationChoiceBytes includes the title, body paths and the
	// locale object framing for each selected edition.
	MaxDocumentationChoiceBytes = MaxContentPackageItems * (maxBodyChoices + 2) * 64
	maxPromotionChoices         = MaxSchemaFields + maxBodyChoices + 4 // title, slug, cover, terms
	// MaxContentPromotionRequestBytes reserves 64 bytes per compact JSON choice
	// (longest path is body.blocks.<uuid>) plus the existing mappings allowance.
	MaxContentPromotionRequestBytes = MaxContentPackageBytes + (1 << 20) + MaxContentPackageItems*maxPromotionChoices*64
)

type preparedContentPromotion struct {
	item        ContentPromotionItem
	target      ContentPromotionTarget
	entry       ContentPackageEntry
	document    ContentPromotionDocument
	linked      bool
	translation *preparedPromotionTranslation
}

func validateContentPromotion(in ContentPromotionInput) error {
	return validateContentPromotionWithLimits(in, MaxContentPackageItems, MaxContentPackageBytes)
}

func validateContentPromotionWithLimits(in ContentPromotionInput, maxItems, maxBytes int) error {
	if in.SiteID == uuid.Nil || in.ActorID == uuid.Nil || len(in.Targets) != len(in.Package.Entries) {
		return ErrInvalid
	}
	if err := validateContentPackageWithLimits(in.Package, maxItems, maxBytes); err != nil {
		return err
	}
	seen := make(map[uuid.UUID]bool, len(in.Targets))
	for _, entry := range in.Package.Entries {
		seen[entry.ContentID] = true
	}
	for _, target := range in.Targets {
		if target.TypeID == uuid.Nil || !seen[target.SourceContentID] || len(target.Choices) > maxPromotionChoices ||
			(target.Path != "" && in.HostID == uuid.Nil) {
			return ErrInvalid
		}
		delete(seen, target.SourceContentID)
		if source := target.TranslationSource; source != nil && (source.ContentID == uuid.Nil || source.Revision < 1 || source.Version < 1) {
			return ErrInvalid
		}
		if !target.Mappings.valid() {
			return ErrInvalid
		}
		locale, err := normalizeLocale(target.Locale)
		if err != nil || locale != target.Locale {
			return ErrInvalid
		}
		for path, choice := range target.Choices {
			if len(path) == 0 || len(path) > 100 || !portableText(path) || (choice != "local" && choice != "source") {
				return ErrInvalid
			}
		}
	}
	return nil
}

func (s *Store) PlanContentPromotion(ctx context.Context, in ContentPromotionInput) (ContentPromotionPlan, error) {
	maxItems, maxBytes := s.contentPackageLimits()
	if err := validateContentPromotionWithLimits(in, maxItems, maxBytes); err != nil {
		return ContentPromotionPlan{}, err
	}
	var plan ContentPromotionPlan
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.promotionGrant(ctx, tx, in.SiteID, in.ActorID)
		if err != nil {
			return err
		}
		plan, _, err = s.prepareContentPromotion(ctx, tx, in, grant)
		return err
	})
	if err != nil {
		return ContentPromotionPlan{}, err
	}
	return plan, nil
}

func (s *Store) prepareContentPromotion(ctx context.Context, tx *sql.Tx, in ContentPromotionInput, grant UserGrant) (ContentPromotionPlan, []preparedContentPromotion, error) {
	targets := make(map[uuid.UUID]ContentPromotionTarget, len(in.Targets))
	for _, target := range in.Targets {
		targets[target.SourceContentID] = target
	}
	entries := slices.Clone(in.Package.Entries)
	slices.SortFunc(entries, func(a, b ContentPackageEntry) int { return bytes.Compare(a.ContentID[:], b.ContentID[:]) })
	work := make([]preparedContentPromotion, 0, len(entries))
	plan := ContentPromotionPlan{Entries: make([]ContentPromotionItem, 0, len(entries))}
	used := make(map[uuid.UUID]int, len(entries))
	routes := make(map[string]int, len(entries))
	layout, err := s.languageLayout(ctx, tx, in.SiteID, in.HostID)
	if err != nil {
		return ContentPromotionPlan{}, nil, err
	}
	translations, err := s.prepareContentPromotionTranslations(ctx, tx, in, grant)
	if err != nil {
		return ContentPromotionPlan{}, nil, err
	}
	for _, entry := range entries {
		prepared, err := s.prepareContentPromotionItem(ctx, tx, in, grant, entry, targets[entry.ContentID], translations[entry.ContentID])
		if err != nil {
			return ContentPromotionPlan{}, nil, err
		}
		if prior, exists := used[prepared.item.ContentID]; exists {
			work[prior].item.Conflicts = append(work[prior].item.Conflicts, "duplicate_destination")
			prepared.item.Conflicts = append(prepared.item.Conflicts, "duplicate_destination")
		}
		used[prepared.item.ContentID] = len(work)
		if target := prepared.target; target.Path != "" {
			if path, err := normalizePath(target.Path); err == nil && layout.Fits(path, target.Locale) {
				if prior, exists := routes[path]; exists {
					work[prior].item.Conflicts = append(work[prior].item.Conflicts, "duplicate_proposed_route")
					prepared.item.Conflicts = append(prepared.item.Conflicts, "duplicate_proposed_route")
				}
				routes[path] = len(work)
			}
		}
		work = append(work, prepared)
	}
	for _, entry := range work {
		plan.Entries = append(plan.Entries, entry.item)
	}
	digest, err := promotionDigest(struct {
		Input   ContentPromotionInput
		Entries []ContentPromotionItem
	}{in, plan.Entries})
	plan.Fingerprint = digest
	return plan, work, err
}

func (s *Store) promotionDestGarden(ctx context.Context, tx *sql.Tx, siteID, hostID uuid.UUID) (uuid.UUID, error) {
	if hostID != uuid.Nil {
		var exists int
		err := tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM gardens WHERE site_id=? AND garden_id=?`),
			s.id(siteID), s.id(hostID)).Scan(&exists)
		if err == nil {
			return hostID, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return uuid.Nil, err
		}
	}
	return s.ensureMainGardenTx(ctx, tx, siteID, hostID)
}

func (s *Store) prepareContentPromotionItem(ctx context.Context, tx *sql.Tx, in ContentPromotionInput, grant UserGrant, entry ContentPackageEntry, target ContentPromotionTarget, translation *preparedPromotionTranslation) (preparedContentPromotion, error) {
	work := preparedContentPromotion{entry: entry, target: target, translation: translation}
	item := &work.item
	item.SourceContentID, item.SourceRevision = entry.ContentID, entry.Revision
	source := in.Package.sourceIdentity()
	destGarden, err := s.promotionDestGarden(ctx, tx, in.SiteID, in.HostID)
	if err != nil {
		return work, err
	}
	var linkedID uuid.UUID
	var baseline, overrides []byte
	var detached bool
	err = tx.QueryRowContext(ctx, s.bind(`SELECT target_content_id,source_revision,source_document,override_paths,detached FROM content_promotion_links
		WHERE site_id=? AND source_kind=? AND source_site_id=? AND source_content_id=? FOR UPDATE`),
		s.id(in.SiteID), source.Kind, s.id(source.ID), s.id(entry.ContentID)).Scan(&linkedID, &item.BaseRevision, &baseline, &overrides, &detached)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return work, err
	}
	work.linked = err == nil
	item.ContentID = target.ContentID
	if work.linked {
		if target.ContentID != uuid.Nil && target.ContentID != linkedID {
			item.Conflicts = append(item.Conflicts, "different_linked_destination")
		}
		item.ContentID = linkedID
	}
	if item.ContentID == uuid.Nil {
		item.ContentID = in.Package.destinationID(in.SiteID, entry.ContentID)
	}
	itemGarden, itemType, itemOwner := destGarden, target.TypeID, in.ActorID
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT garden_id,type_id,owner_id FROM content_items WHERE site_id=? AND content_id=?`),
		s.id(in.SiteID), s.id(item.ContentID)).Scan(&itemGarden, &itemType, &itemOwner); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return work, err
	}
	itemTarget := TargetFor(itemGarden, target.Locale, itemType, itemOwner)
	if !grant.Access().Item(CapContent, itemTarget) || !grant.Access().Item(CapReadDraft, itemTarget) {
		return work, ErrPromotionForbidden
	}
	if source.Kind == "repository" {
		retired, err := s.repositoryPromotionRetired(ctx, tx, in.SiteID, source, entry.ContentID, item.ContentID)
		if err != nil {
			return work, err
		}
		if retired {
			item.Conflicts = append(item.Conflicts, "repository_source_or_target_purged")
			return work, nil
		}
	}
	if translation != nil {
		item.TranslationSource = translation.report
		item.Conflicts = append(item.Conflicts, translation.conflicts...)
		if len(item.Conflicts) != 0 {
			return work, nil
		}
	}
	if !in.signed && work.linked {
		subscribed, err := s.hasSyndicationSubscription(ctx, tx, in.SiteID, item.ContentID)
		if err != nil {
			return work, err
		}
		if subscribed {
			item.Conflicts = append(item.Conflicts, "signed_syndication_subscription")
			return work, nil
		}
	}
	if detached {
		item.Conflicts = append(item.Conflicts, "destination_link_detached")
	}
	if err := s.lockActiveDraftType(ctx, tx, in.SiteID, target.TypeID); err != nil {
		if errors.Is(err, ErrNotFound) {
			item.Conflicts = append(item.Conflicts, "destination_schema_missing")
			return work, nil
		}
		return work, err
	}
	var namespace, typeKey string
	err = tx.QueryRowContext(ctx, s.bind("SELECT namespace,api_key FROM content_types WHERE site_id=? AND type_id=?"),
		s.id(in.SiteID), s.id(target.TypeID)).Scan(&namespace, &typeKey)
	if err != nil {
		return work, err
	}
	version, fields, _, err := s.draftSchema(ctx, tx, target.TypeID, uuid.Nil, 0)
	if err != nil {
		return work, err
	}
	item.SchemaVersion = version
	if translation != nil {
		translation.report.SchemaVersion = version
	}
	schema, err := promotionDigest(fields)
	if err != nil {
		return work, err
	}
	if namespace != entry.Namespace || typeKey != entry.TypeKey || schema != entry.SchemaDigest {
		item.Conflicts = append(item.Conflicts, "incompatible_destination_schema")
	}
	if translation != nil && !promotionTranslatedInput(fields, entry.Document.Values, entry.Base) {
		item.Conflicts = append(item.Conflicts, "translation_values_must_be_translated")
		return work, nil
	}
	if err = s.checkContentPromotionRoute(ctx, tx, in, target, item); err != nil {
		return work, err
	}
	t, err := s.lockPublicationVersion(ctx, tx, PublicationChange{SiteID: in.SiteID, ContentID: item.ContentID, ActorID: in.ActorID}, true)
	if errors.Is(err, ErrNotFound) {
		// Explicit IDs always refer to existing articles. A source link is
		// never implicitly moved or recreated after its target disappears.
		if target.ContentID != uuid.Nil || work.linked {
			item.Conflicts = append(item.Conflicts, "destination_article_missing")
			return work, nil
		}
		if !grant.Access().Item(CapContent, TargetFor(destGarden, target.Locale, target.TypeID, in.ActorID)) {
			return work, ErrPromotionForbidden
		}
		if err := s.preparePromotionReferences(ctx, tx, in, grant, &work, fields, uuid.Nil); err != nil {
			return work, err
		}
		entry = work.entry
		item.Action, work.document = "create", entry.Document
		if translation != nil {
			translation.report.ProvenanceAction = "create"
			translation.report.RecordedSourceRevision = translation.seed.Revision
		}
		doc, err := normalizePromotionDocument(entry.Document)
		if err != nil {
			item.Conflicts = append(item.Conflicts, "invalid_source_document")
		}
		createValues := entry.Document.Values
		if translation != nil {
			createValues, err = s.preparePromotionTranslationSeed(ctx, tx, in, grant, &work, fields)
			if err != nil {
				return work, err
			}
			if len(item.Conflicts) != 0 {
				return work, nil
			}
		}
		if values, err := validateValues(fields, createValues); err != nil {
			item.Conflicts = append(item.Conflicts, "incompatible_field_values")
		} else if len(item.Conflicts) == 0 {
			item.checkPromotionPayloadWithLimit(doc, values, Snapshot{}, s.maxSnapshotBytes())
		}
		if len(target.Choices) != 0 {
			item.Conflicts = append(item.Conflicts, "choices_require_existing_draft")
		}
		return work, nil
	}
	if err != nil {
		return work, err
	}
	if !grant.Access().Item(CapContent, t.target()) || !grant.Access().Item(CapReadDraft, t.target()) {
		return work, ErrPromotionForbidden
	}
	if translation != nil && t.groupID != translation.seed.TranslationGroupID {
		item.Conflicts = append(item.Conflicts, "destination_translation_group_changed")
		return work, nil
	}
	item.CurrentRevision, item.CurrentVersion = t.draftRevision, t.ExpectedVersion
	item.Action = "update"
	if t.typeID != target.TypeID || t.locale != target.Locale || t.trashed || (target.ContentID == uuid.Nil && !work.linked) {
		item.Conflicts = append(item.Conflicts, "destination_article_identity")
		return work, nil
	}
	if translation != nil {
		if err := s.preparePromotionTranslationProvenance(ctx, tx, in.SiteID, &work); err != nil {
			return work, err
		}
		if len(item.Conflicts) != 0 {
			return work, nil
		}
	}
	var priorSource uuid.UUID
	err = tx.QueryRowContext(ctx, s.bind("SELECT source_content_id FROM content_promotion_links WHERE site_id=? AND target_content_id=?"),
		s.id(in.SiteID), s.id(item.ContentID)).Scan(&priorSource)
	if err == nil && !work.linked {
		item.Conflicts = append(item.Conflicts, "destination_already_linked")
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return work, err
	}
	if err := s.preparePromotionReferences(ctx, tx, in, grant, &work, fields, item.ContentID); err != nil {
		return work, err
	}
	entry = work.entry
	if len(item.Conflicts) > 0 {
		return work, nil
	}
	local, err := s.readRevision(ctx, tx, item.ContentID, t.typeID, t.draftRevision)
	if err != nil {
		return work, err
	}
	incoming, err := normalizePromotionDocument(entry.Document)
	if err != nil {
		item.Conflicts = append(item.Conflicts, "invalid_source_document")
		return work, nil
	}
	base := entry.Base
	if work.linked {
		base = new(ContentPromotionDocument)
		if err = json.Unmarshal(baseline, base); err != nil {
			return work, err
		}
		if incoming.Assignments == nil {
			incoming.Assignments = base.Assignments
			work.entry.Document.Assignments = base.Assignments
		} else if base.Assignments == nil {
			base.Assignments = &ContentPromotionAssignments{}
		}
		if entry.Revision < item.BaseRevision || (entry.Revision == item.BaseRevision &&
			!bytes.Equal(rawPromotionValue(incoming), rawPromotionValue(*base))) {
			item.Conflicts = append(item.Conflicts, "stale_or_changed_source_revision")
			return work, nil
		}
	} else if entry.BaseRevision != 0 {
		item.BaseRevision = entry.BaseRevision
	}
	currentDocument := promotionDocument(local)
	if incoming.Assignments != nil || (base != nil && base.Assignments != nil) {
		currentDocument, err = s.promotionDocumentWithAssignments(ctx, tx, in.SiteID, local)
		if err != nil {
			return work, err
		}
	}
	current, err := normalizePromotionDocument(currentDocument)
	if err != nil {
		return work, err
	}
	if base == nil {
		comparedIncoming, comparedCurrent := incoming, current
		if translation != nil {
			comparedIncoming.Values = rebaseOrdinals(slices.Clone(incoming.Values))
			comparedCurrent.Values = rebaseOrdinals(filterTranslationValues(current.Values, translationPolicies(fields), TranslationTranslated, true))
		}
		if !bytes.Equal(rawPromotionValue(comparedIncoming), rawPromotionValue(comparedCurrent)) {
			item.Conflicts = append(item.Conflicts, "source_base_revision_required")
			return work, nil
		}
		adoptedBase := incoming
		if translation == nil {
			adoptedBase = current
		}
		base = &adoptedBase
	}
	before, err := normalizePromotionDocument(*base)
	if err != nil {
		item.Conflicts = append(item.Conflicts, "invalid_source_base")
		return work, nil
	}
	if translation != nil {
		before.Values = promotionTranslationValues(fields, before.Values, local.Values)
		incoming.Values = promotionTranslationValues(fields, incoming.Values, local.Values)
	}
	for _, document := range []ContentPromotionDocument{before, incoming, current} {
		if _, err := validateValues(fields, document.Values); err != nil {
			item.Conflicts = append(item.Conflicts, "incompatible_field_values")
			return work, nil
		}
	}
	var priorOverrides []string
	if work.linked {
		if err := json.Unmarshal(overrides, &priorOverrides); err != nil {
			return work, err
		}
	}
	merge := contentPromotionMerge{includeExcerpts: in.signed, choices: target.Choices, used: make(map[string]bool), inherited: make(map[string]bool)}
	for _, path := range priorOverrides {
		merge.inherited[path] = true
	}
	work.document, err = merge.documents(before, incoming, current, fields)
	if err != nil {
		return work, err
	}
	item.Changes = merge.changes
	slices.Sort(merge.overrides)
	item.LocalOverridePaths = merge.overrides
	item.Conflicts = append(item.Conflicts, merge.conflicts...)
	doc, err := normalizePromotionDocument(work.document)
	if err != nil {
		item.Conflicts = append(item.Conflicts, "merged_document_invalid")
	} else {
		draft := SaveDraftInput{ContentID: item.ContentID, TypeID: target.TypeID, ExpectedVersion: item.CurrentVersion}
		if _, err := s.prepareSavedRevisionBody(ctx, tx, draft, doc.Body); errors.Is(err, content.ErrBlockLimit) {
			item.Conflicts = append(item.Conflicts, "merged_block_limit")
		} else if errors.Is(err, ErrInvalid) {
			item.Conflicts = append(item.Conflicts, "merged_document_invalid")
		} else if err != nil {
			return work, err
		}
	}
	if values, err := validateValues(fields, work.document.Values); err != nil {
		item.Conflicts = append(item.Conflicts, "merged_field_values_invalid")
	} else if len(item.Conflicts) == 0 {
		item.checkPromotionPayloadWithLimit(doc, values, local, s.maxSnapshotBytes())
	}
	if translation != nil && len(item.Conflicts) == 0 {
		if ok, err := chargePromotionTranslationFields(translation, fields, work.document.Values); err != nil {
			return work, err
		} else if !ok {
			item.Conflicts = append(item.Conflicts, "translation_materialization_limit")
		}
	}
	if bytes.Equal(rawPromotionValue(work.document), rawPromotionValue(current)) {
		item.Action = "unchanged"
	}
	return work, nil
}

func (item *ContentPromotionItem) checkPromotionPayload(doc ContentPromotionDocument, values []FieldValue, local Snapshot) {
	item.checkPromotionPayloadWithLimit(doc, values, local, MaxSnapshotBytes)
}

func (item *ContentPromotionItem) checkPromotionPayloadWithLimit(doc ContentPromotionDocument, values []FieldValue, local Snapshot, maxBytes int) {
	local.Title, local.Slug, local.Body, local.Values = doc.Title, doc.Slug, doc.Body, values
	if _, err := snapshotPayloadWithLimit(local, maxBytes); err != nil {
		item.Conflicts = append(item.Conflicts, "snapshot_payload_limit")
	}
}

func (s *Store) checkContentPromotionRoute(ctx context.Context, tx *sql.Tx, in ContentPromotionInput, target ContentPromotionTarget, item *ContentPromotionItem) error {
	if target.Path == "" {
		return nil
	}
	layout, err := s.languageLayout(ctx, tx, in.SiteID, in.HostID)
	if err != nil {
		return err
	}
	path, err := normalizePath(target.Path)
	if err != nil || !layout.Fits(path, target.Locale) {
		item.Conflicts = append(item.Conflicts, "invalid_destination_route")
		return nil
	}
	var owner uuid.UUID
	err = tx.QueryRowContext(ctx, s.bind("SELECT content_id FROM routes WHERE site_id=? AND host_id=? AND normalized_path=?"),
		s.id(in.SiteID), s.id(in.HostID), path).Scan(&owner)
	if err == nil && owner != item.ContentID {
		item.Conflicts = append(item.Conflicts, "destination_route_claimed")
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

// ApplyContentPromotion checks a reviewed plan again and applies every draft
// and source baseline in one transaction. It never changes the live selection.
func (s *Store) ApplyContentPromotion(ctx context.Context, in ContentPromotionInput, requestID uuid.UUID, expected string) (ContentPromotionReceipt, error) {
	if requestID == uuid.Nil || !promotionHash(expected) {
		return ContentPromotionReceipt{}, ErrInvalid
	}
	maxItems, maxBytes := s.contentPackageLimits()
	if err := validateContentPromotionWithLimits(in, maxItems, maxBytes); err != nil {
		return ContentPromotionReceipt{}, err
	}
	fingerprint, err := promotionDigest(struct {
		Input ContentPromotionInput
		Plan  string
	}{in, expected})
	if err != nil {
		return ContentPromotionReceipt{}, err
	}
	var receipt ContentPromotionReceipt
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, err := s.promotionGrant(ctx, tx, in.SiteID, in.ActorID)
		if err != nil {
			return err
		}
		prior, exists, err := s.contentPromotionReceipt(ctx, tx, in, requestID, fingerprint, grant)
		if err != nil {
			return err
		}
		if exists {
			receipt = prior
			return nil
		}
		plan, work, err := s.prepareContentPromotion(ctx, tx, in, grant)
		if err != nil {
			return err
		}
		if plan.Fingerprint != expected {
			return ErrPromotionPrecondition
		}
		for _, item := range plan.Entries {
			if len(item.Conflicts) > 0 {
				return ErrPromotionConflict
			}
		}
		receipt = ContentPromotionReceipt{Fingerprint: expected, Entries: make([]ContentPromotionDraft, 0, len(work))}
		for _, entry := range work {
			draft, err := s.applyContentPromotionDraft(ctx, tx, in, grant, entry)
			if err != nil {
				return err
			}
			receipt.Entries = append(receipt.Entries, draft)
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO content_promotion_receipts(site_id,request_id,fingerprint,actor_id,receipt)
			VALUES (?,?,?,?,?)`), s.id(in.SiteID), s.id(requestID), fingerprint, s.id(in.ActorID), string(rawPromotionValue(receipt)))
		if uniqueViolation(err) {
			return ErrConflict
		}
		return err
	})
	if err != nil {
		return ContentPromotionReceipt{}, err
	}
	return receipt, nil
}

func (s *Store) contentPromotionReceipt(ctx context.Context, tx *sql.Tx, in ContentPromotionInput, requestID uuid.UUID, fingerprint string, grant UserGrant) (ContentPromotionReceipt, bool, error) {
	var prior ContentPromotionReceipt
	var actor uuid.UUID
	var digest string
	var raw []byte
	err := tx.QueryRowContext(ctx, s.bind("SELECT actor_id,fingerprint,receipt FROM content_promotion_receipts WHERE site_id=? AND request_id=?"),
		s.id(in.SiteID), s.id(requestID)).Scan(&actor, &digest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return prior, false, nil
	}
	if err != nil {
		return prior, false, err
	}
	if actor != in.ActorID || digest != fingerprint {
		return prior, false, ErrConflict
	}
	if err = json.Unmarshal(raw, &prior); err != nil {
		return prior, false, err
	}
	for _, draft := range prior.Entries {
		var gardenID, typeID, ownerID uuid.UUID
		var locale string
		err = tx.QueryRowContext(ctx, s.bind("SELECT garden_id,type_id,owner_id,locale FROM content_items WHERE site_id=? AND content_id=? AND trashed=FALSE"),
			s.id(in.SiteID), s.id(draft.ContentID)).Scan(&gardenID, &typeID, &ownerID, &locale)
		dt := TargetFor(gardenID, locale, typeID, ownerID)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (!grant.Access().Item(CapContent, dt) ||
			!grant.Access().Item(CapReadDraft, dt))) {
			return ContentPromotionReceipt{}, false, ErrPromotionForbidden
		}
		if err != nil {
			return ContentPromotionReceipt{}, false, err
		}
	}
	return prior, true, nil
}

func (s *Store) applyContentPromotionDraft(ctx context.Context, tx *sql.Tx, in ContentPromotionInput, grant UserGrant, work preparedContentPromotion) (ContentPromotionDraft, error) {
	item, target, doc := work.item, work.target, work.document
	receipt := ContentPromotionDraft{SourceContentID: work.entry.ContentID, ContentID: item.ContentID, Revision: item.CurrentRevision, Version: item.CurrentVersion}
	var result Snapshot
	var err error
	var featuredImage *uuid.UUID
	var terms []uuid.UUID
	if assignments := doc.Assignments; assignments != nil {
		featuredImage = assignments.FeaturedImage
		if featuredImage == nil {
			featuredImage = new(uuid.UUID)
		}
		terms = make([]uuid.UUID, 0, len(assignments.Terms))
		for _, term := range assignments.Terms {
			terms = append(terms, term.ID)
		}
	}
	destGarden, err := s.promotionDestGarden(ctx, tx, in.SiteID, in.HostID)
	if err != nil {
		return receipt, err
	}
	scope := &EditorialScope{SiteID: in.SiteID, Reach: grant.Access().Reach(CapContent)}
	privateMedia := grant.Access().Place(CapMedia, PlaceIn(destGarden))
	switch item.Action {
	case "create":
		body, err := s.prepareRevisionBody(doc.Body)
		if err != nil {
			return receipt, err
		}
		var seed *Snapshot
		var group uuid.UUID
		referenceValues := doc.Values
		if work.translation != nil {
			seed = &work.translation.seed
			group = seed.TranslationGroupID
			referenceValues = work.translation.values
		}
		draft := CreateDraftInput{SiteID: in.SiteID, TypeID: target.TypeID, ContentID: item.ContentID, TranslationGroupID: group, OwnerID: in.ActorID, EditorID: in.ActorID,
			Locale: target.Locale, Title: doc.Title, Slug: doc.Slug, Body: doc.Body, Values: doc.Values,
			FeaturedImageVersionID: featuredImage, TermIDs: terms, ReferenceScope: scope}
		if err = s.prepareDraftReferences(ctx, tx, draftReferenceWrite{site: in.SiteID, typeID: target.TypeID, content: item.ContentID,
			locale: target.Locale, scope: scope, allowPrivateMedia: privateMedia, values: referenceValues, featuredImage: featuredImage, inlineImages: body.images}); err != nil {
			return receipt, err
		}
		result, err = s.createDraftFrom(ctx, tx, draft, body, seed)
		if err != nil {
			return receipt, err
		}
	case "update":
		draft := SaveDraftInput{ContentID: item.ContentID, TypeID: target.TypeID, EditorID: in.ActorID, ExpectedVersion: item.CurrentVersion,
			Title: doc.Title, Slug: doc.Slug, Body: doc.Body, Values: doc.Values,
			FeaturedImageVersionID: featuredImage, TermIDs: terms, ReferenceScope: scope}
		data, err := validatedJSONWithLimit(doc.Body, s.maxArticleBodyBytes())
		if err != nil {
			return receipt, err
		}
		body, err := s.prepareSavedRevisionBody(ctx, tx, draft, data)
		if err != nil {
			return receipt, err
		}
		if err = s.prepareDraftReferences(ctx, tx, draftReferenceWrite{typeID: target.TypeID, content: item.ContentID, source: item.ContentID,
			expectedVersion: item.CurrentVersion, scope: scope, allowPrivateMedia: privateMedia, values: doc.Values, featuredImage: featuredImage, inlineImages: body.images}); err != nil {
			return receipt, err
		}
		result, err = s.saveDraftWithEdition(ctx, tx, draft, body, uuid.Nil, false)
		if err != nil {
			return receipt, err
		}
	case "unchanged":
	default:
		return receipt, ErrInvalid
	}
	if result.Revision != 0 {
		receipt.Revision, receipt.Version = result.Revision, result.Version
	}
	if work.translation != nil {
		if err := s.applyPromotionTranslationProvenance(ctx, tx, in.SiteID, item.ContentID, work.translation.report); err != nil {
			return receipt, err
		}
	}
	baseline, err := normalizePromotionDocument(work.entry.Document)
	if err != nil {
		return receipt, err
	}
	source := in.Package.sourceIdentity()
	args := []any{s.id(in.SiteID), source.Kind, s.id(source.ID), s.id(work.entry.ContentID)}
	if source.Kind == "repository" {
		if err := s.provisionPoint("content-promotion:repository-before-link-write"); err != nil {
			return receipt, err
		}
	}
	var written sql.Result
	if work.linked {
		written, err = tx.ExecContext(ctx, s.bind(`UPDATE content_promotion_links SET source_revision=?,source_document=?,override_paths=?
			WHERE site_id=? AND source_kind=? AND source_site_id=? AND source_content_id=?`),
			append([]any{work.entry.Revision, string(rawPromotionValue(baseline)), string(rawPromotionValue(item.LocalOverridePaths))}, args...)...)
	} else {
		written, err = tx.ExecContext(ctx, s.bind(`INSERT INTO content_promotion_links
			(site_id,source_kind,source_site_id,source_content_id,target_content_id,source_revision,source_document,override_paths) VALUES (?,?,?,?,?,?,?,?)`),
			append(args, s.id(item.ContentID), work.entry.Revision, string(rawPromotionValue(baseline)), string(rawPromotionValue(item.LocalOverridePaths)))...)
	}
	if uniqueViolation(err) {
		return receipt, ErrConflict
	}
	if err != nil {
		return receipt, err
	}
	if source.Kind == "repository" {
		affected, err := written.RowsAffected()
		if err != nil {
			return receipt, err
		}
		if affected != 1 {
			// MySQL/MariaDB report changed rather than matched rows by default.
			// An unchanged baseline still owns the exact existing unique row lock.
			if !work.linked || affected != 0 || s.engine == PostgreSQL {
				return receipt, ErrConflict
			}
			var lockedTarget uuid.UUID
			err = tx.QueryRowContext(ctx, s.bind("SELECT target_content_id FROM content_promotion_links WHERE site_id=? AND source_kind=? AND source_site_id=? AND source_content_id=? FOR UPDATE"), args...).Scan(&lockedTarget)
			if err != nil || lockedTarget != item.ContentID {
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return receipt, err
				}
				return receipt, ErrConflict
			}
		}
		if err := s.provisionPoint("content-promotion:repository-linked"); err != nil {
			return receipt, err
		}
		retired, err := s.repositoryPromotionRetired(ctx, tx, in.SiteID, source, work.entry.ContentID, item.ContentID)
		if err != nil {
			return receipt, err
		}
		if retired {
			return receipt, ErrPromotionConflict
		}
	}
	return receipt, nil
}
