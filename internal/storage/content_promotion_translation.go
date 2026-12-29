package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// Translation mode adds no source registry or import journal. The ordinary
// promotion transaction owns every destination and still supplies its receipt.
type promotionTranslationFieldBudget struct{ remaining int }

const maxPromotionTranslationFieldBytes = MaxContentPackageBytes

type preparedPromotionTranslation struct {
	seed               Snapshot
	report             *ContentPromotionTranslation
	conflicts          []string
	values             []FieldValue
	fieldBudget        *promotionTranslationFieldBudget
	reservedFieldBytes int
}

func promotionTranslatedInput(fields []FieldDefinition, values []FieldValue, base *ContentPromotionDocument) bool {
	policies := translationPolicies(fields)
	allowed := func(values []FieldValue) bool {
		for _, v := range values {
			if policies[v.FieldID] != TranslationTranslated {
				return false
			}
		}
		return true
	}
	return allowed(values) && (base == nil || allowed(base.Values))
}

// Incoming/base own only translated fields. Destination-managed copy-once and
// shared values stay in their native edition when a linked article is updated.
func promotionTranslationValues(fields []FieldDefinition, incoming, current []FieldValue) []FieldValue {
	policies := translationPolicies(fields)
	values := slices.Clone(incoming)
	values = append(values, filterTranslationValues(current, policies, TranslationTranslated, false)...)
	return rebaseOrdinals(values)
}

func promotionDestinationID(site uuid.UUID, artifact ContentPackage, entry ContentPackageEntry, target ContentPromotionTarget, linked uuid.UUID) uuid.UUID {
	if linked != uuid.Nil {
		return linked
	}
	if target.ContentID != uuid.Nil {
		return target.ContentID
	}
	return artifact.destinationID(site, entry.ContentID)
}

// This opt-in preflight collects the complete bounded article lock set before
// any item lock. Writable targets are never first locked shared and upgraded.
// The nil path performs no additional queries or changes to legacy plans.
func (s *Store) prepareContentPromotionTranslations(ctx context.Context, tx *sql.Tx, in ContentPromotionInput, grant UserGrant) (map[uuid.UUID]*preparedPromotionTranslation, error) {
	enabled := slices.ContainsFunc(in.Targets, func(t ContentPromotionTarget) bool { return t.TranslationSource != nil })
	if !enabled {
		return nil, nil
	}
	if !grant.Access().Anywhere(CapReadDraft) || !grant.Access().Anywhere(CapContent) {
		return nil, ErrPromotionForbidden
	}
	sourceIdentity := in.Package.sourceIdentity()
	targets := make(map[uuid.UUID]ContentPromotionTarget, len(in.Targets))
	for _, target := range in.Targets {
		targets[target.SourceContentID] = target
	}
	entries := slices.Clone(in.Package.Entries)
	slices.SortFunc(entries, func(a, b ContentPackageEntry) int { return bytes.Compare(a.ContentID[:], b.ContentID[:]) })
	result := make(map[uuid.UUID]*preparedPromotionTranslation)
	destinations := make(map[uuid.UUID]bool, len(entries))
	ids := make(map[uuid.UUID]bool)
	types := make(map[uuid.UUID]bool)
	targetIDs := make(map[uuid.UUID]uuid.UUID)
	linkedTargets := make(map[uuid.UUID]uuid.UUID)
	anchorIDs := make(map[uuid.UUID]bool)
	type candidateSchema struct {
		version int64
		fields  []FieldDefinition
	}
	candidateSchemas := make(map[uuid.UUID]candidateSchema)
	for _, entry := range entries {
		target := targets[entry.ContentID]
		var linked uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind("SELECT target_content_id FROM content_promotion_links WHERE site_id=? AND source_kind=? AND source_site_id=? AND source_content_id=? FOR UPDATE"), s.id(in.SiteID), sourceIdentity.Kind, s.id(sourceIdentity.ID), s.id(entry.ContentID)).Scan(&linked)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		id := promotionDestinationID(in.SiteID, in.Package, entry, target, linked)
		targetIDs[entry.ContentID] = id
		linkedTargets[entry.ContentID] = linked
		destGarden, err := s.promotionDestGarden(ctx, tx, in.SiteID, in.HostID)
		if err != nil {
			return nil, err
		}
		destTarget := TargetFor(destGarden, target.Locale, target.TypeID, in.ActorID)
		if target.TranslationSource != nil && (!grant.Access().Item(CapReadDraft, destTarget) || !grant.Access().Item(CapContent, destTarget)) {
			return nil, ErrPromotionForbidden
		}
		destinations[id] = true
		ids[id] = true
		types[target.TypeID] = true
		for _, doc := range []*ContentPromotionDocument{&entry.Document, entry.Base} {
			if doc != nil {
				for _, value := range doc.Values {
					if value.Reference != nil {
						ids[*value.Reference] = true
					}
				}
			}
		}
		for _, id := range target.Mappings.Articles {
			ids[id] = true
		}
	}
	budget := MaxContentPackageBytes
	fieldBudget := &promotionTranslationFieldBudget{remaining: maxPromotionTranslationFieldBytes}
	cache := make(map[ContentPromotionTranslationSource]Snapshot)
	for _, entry := range entries {
		target := targets[entry.ContentID]
		if target.TranslationSource == nil {
			continue
		}
		source := *target.TranslationSource
		work := &preparedPromotionTranslation{fieldBudget: fieldBudget}
		result[entry.ContentID] = work
		if destinations[source.ContentID] {
			work.conflicts = append(work.conflicts, "translation_source_is_batch_destination")
			continue
		}
		seed, found := cache[source]
		if !found {
			var err error
			seed, err = s.promotionTranslationSnapshot(ctx, tx, in.SiteID, source, grant, &budget)
			if errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) {
				work.conflicts = append(work.conflicts, "translation_source_unavailable_or_changed")
				continue
			}
			if err != nil {
				return nil, err
			}
			cache[source] = seed
		}
		if seed.TypeID != target.TypeID {
			work.conflicts = append(work.conflicts, "translation_source_type_mismatch")
			continue
		}
		work.seed = seed
		work.report = &ContentPromotionTranslation{ContentPromotionTranslationSource: source, TranslationGroupID: seed.TranslationGroupID}
		ids[source.ContentID] = true
		anchorIDs[source.ContentID] = true
		schema, found := candidateSchemas[target.TypeID]
		if !found {
			version, fields, _, err := s.draftSchema(ctx, tx, target.TypeID, uuid.Nil, 0)
			if err != nil {
				return nil, err
			}
			schema = candidateSchema{version, fields}
			candidateSchemas[target.TypeID] = schema
		}
		work.report.SchemaVersion = schema.version
		if linkedTargets[entry.ContentID] == uuid.Nil && target.ContentID == uuid.Nil {
			policies := translationPolicies(schema.fields)
			for _, value := range seed.Values {
				if value.Reference != nil && (policies[value.FieldID] == TranslationCopyOnce || policies[value.FieldID] == TranslationShared) {
					ids[*value.Reference] = true
				}
			}
		}
	}
	delete(ids, uuid.Nil)
	if len(ids) > MaxFieldValues+2*MaxContentPackageItems {
		return nil, ErrInvalid
	}
	ordered := slices.SortedFunc(func(yield func(uuid.UUID) bool) {
		for id := range ids {
			if !yield(id) {
				return
			}
		}
	}, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	existing := make(map[uuid.UUID]bool, len(ordered))
	for batch := range slices.Chunk(ordered, 200) {
		query := "SELECT content_id,garden_id,type_id,owner_id,locale FROM content_items WHERE site_id=? AND content_id IN (" + strings.Repeat("?,", len(batch)-1) + "?)"
		args := []any{s.id(in.SiteID)}
		for _, id := range batch {
			args = append(args, s.id(id))
		}
		rows, err := tx.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, gID, typ, oID uuid.UUID
			var locale string
			if err := rows.Scan(&id, &gID, &typ, &oID, &locale); err != nil {
				rows.Close()
				return nil, err
			}
			if !grant.Access().Item(CapReadDraft, TargetFor(gID, locale, typ, oID)) {
				if destinations[id] || anchorIDs[id] {
					rows.Close()
					return nil, ErrPromotionForbidden
				}
				continue
			}
			existing[id] = true
			types[typ] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	typeOrder := make([]uuid.UUID, 0, len(types))
	for id := range types {
		typeOrder = append(typeOrder, id)
	}
	slices.SortFunc(typeOrder, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	for _, typ := range typeOrder {
		if err := s.lockActiveDraftType(ctx, tx, in.SiteID, typ); err != nil {
			return nil, err
		}
	}
	for typ, candidate := range candidateSchemas {
		version, _, _, err := s.draftSchema(ctx, tx, typ, uuid.Nil, 0)
		if err != nil {
			return nil, err
		}
		if version != candidate.version {
			return nil, ErrConflict
		}
	}
	if err := s.provisionPoint("content-promotion:translation-before-item-locks"); err != nil {
		return nil, err
	}
	share := " FOR SHARE"
	if s.engine != PostgreSQL {
		share = " LOCK IN SHARE MODE"
	}
	// Source/reference SH and destination EX locks follow the same global UUID
	// order as native draft-reference writes, without a lock upgrade.
	for _, id := range ordered {
		if !existing[id] {
			continue
		}
		lock := share
		if destinations[id] {
			lock = " FOR UPDATE"
		}
		var locked uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind("SELECT content_id FROM content_items WHERE site_id=? AND content_id=?"+lock), s.id(in.SiteID), s.id(id)).Scan(&locked)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	groups := make(map[uuid.UUID]bool)
	for _, work := range result {
		if work.report != nil {
			groups[work.seed.TranslationGroupID] = true
		}
	}
	groupOrder := make([]uuid.UUID, 0, len(groups))
	for id := range groups {
		groupOrder = append(groupOrder, id)
	}
	slices.SortFunc(groupOrder, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	missingGroups := make(map[uuid.UUID]bool)
	for _, id := range groupOrder {
		var locked uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind("SELECT translation_group_id FROM translation_groups WHERE site_id=? AND translation_group_id=? FOR UPDATE"), s.id(in.SiteID), s.id(id)).Scan(&locked)
		if errors.Is(err, sql.ErrNoRows) {
			missingGroups[id] = true
			continue
		}
		if err != nil {
			return nil, err
		}
	}
	occupied := make(map[string]uuid.UUID)
	for _, entry := range entries {
		work := result[entry.ContentID]
		if work == nil || work.report == nil {
			continue
		}
		if missingGroups[work.seed.TranslationGroupID] {
			work.conflicts = append(work.conflicts, "translation_source_unavailable_or_changed")
			continue
		}
		target := targets[entry.ContentID]
		id := targetIDs[entry.ContentID]
		var currentGarden, currentType, currentGroup, currentOwner uuid.UUID
		var locale string
		var version int64
		var trashed bool
		err := tx.QueryRowContext(ctx, s.bind("SELECT garden_id,type_id,translation_group_id,owner_id,locale,concurrency_version,trashed FROM content_items WHERE site_id=? AND content_id=?"), s.id(in.SiteID), s.id(work.seed.ContentID)).Scan(&currentGarden, &currentType, &currentGroup, &currentOwner, &locale, &version, &trashed)
		if errors.Is(err, sql.ErrNoRows) || err == nil && (trashed || version != work.report.Version || currentType != target.TypeID || currentGroup != work.seed.TranslationGroupID) {
			work.conflicts = append(work.conflicts, "translation_source_unavailable_or_changed")
			continue
		}
		if err != nil {
			return nil, err
		}
		if !grant.Access().Item(CapReadDraft, TargetFor(currentGarden, locale, currentType, currentOwner)) {
			return nil, ErrPromotionForbidden
		}
		var sourceRetired bool
		if err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM content_purges WHERE site_id=? AND content_id=?)"), s.id(in.SiteID), s.id(work.seed.ContentID)).Scan(&sourceRetired); err != nil {
			return nil, err
		}
		if sourceRetired {
			work.conflicts = append(work.conflicts, "translation_source_unavailable_or_changed")
			continue
		}
		var retired bool
		if err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM content_purges WHERE site_id=? AND content_id=?)"), s.id(in.SiteID), s.id(id)).Scan(&retired); err != nil {
			return nil, err
		}
		if retired {
			work.conflicts = append(work.conflicts, "destination_article_purged")
		}
		destTarget := TargetFor(currentGarden, target.Locale, target.TypeID, in.ActorID)
		if !grant.Access().Item(CapReadDraft, destTarget) || !grant.Access().Item(CapContent, destTarget) {
			return nil, ErrPromotionForbidden
		}
		if existing[id] && !retired {
			lengthSQL := "OCTET_LENGTH(a.fields)"
			if s.engine == PostgreSQL {
				lengthSQL = "OCTET_LENGTH(a.fields::text)"
			}
			var length int64
			err := tx.QueryRowContext(ctx, s.bind("SELECT "+lengthSQL+" FROM content_items i JOIN article_revisions a ON a.content_id=i.content_id AND a.revision=i.draft_revision WHERE i.site_id=? AND i.content_id=?"), s.id(in.SiteID), s.id(id)).Scan(&length)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			if err == nil {
				if length < 0 || length > int64(fieldBudget.remaining) {
					work.conflicts = append(work.conflicts, "translation_materialization_limit")
				} else {
					work.reservedFieldBytes = int(length)
					fieldBudget.remaining -= int(length)
				}
			}
		}
		key := currentGroup.String() + ":" + target.Locale
		if prior, ok := occupied[key]; ok && prior != id {
			work.conflicts = append(work.conflicts, "duplicate_translation_locale")
		}
		occupied[key] = id
		var owner uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind("SELECT content_id FROM content_items WHERE site_id=? AND translation_group_id=? AND locale=?"), s.id(in.SiteID), s.id(currentGroup), target.Locale).Scan(&owner)
		if err == nil && owner != id {
			work.conflicts = append(work.conflicts, "translation_locale_already_exists")
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if err := s.provisionPoint("content-promotion:translation-prepared"); err != nil {
		return nil, err
	}
	return result, nil
}

// Read only the bounded fields needed by native translation seeding. The
// article's body/title are neither selected nor hashed by this operation.
func (s *Store) promotionTranslationSnapshot(ctx context.Context, tx *sql.Tx, site uuid.UUID, source ContentPromotionTranslationSource, grant UserGrant, budget *int) (Snapshot, error) {
	snap := Snapshot{ContentID: source.ContentID, Revision: source.Revision, Version: source.Version}
	var srcGarden, srcOwner uuid.UUID
	var locale string
	var version int64
	var trashed bool
	err := tx.QueryRowContext(ctx, s.bind("SELECT garden_id,type_id,translation_group_id,owner_id,locale,concurrency_version,trashed FROM content_items WHERE site_id=? AND content_id=?"), s.id(site), s.id(source.ContentID)).Scan(&srcGarden, &snap.TypeID, &snap.TranslationGroupID, &srcOwner, &locale, &version, &trashed)
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{}, ErrNotFound
	}
	if err != nil {
		return Snapshot{}, err
	}
	if !grant.Access().Item(CapReadDraft, TargetFor(srcGarden, locale, snap.TypeID, srcOwner)) {
		return Snapshot{}, ErrPromotionForbidden
	}
	var retired bool
	if err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM content_purges WHERE site_id=? AND content_id=?)"), s.id(site), s.id(source.ContentID)).Scan(&retired); err != nil {
		return Snapshot{}, err
	}
	if retired || trashed || version != source.Version {
		return Snapshot{}, ErrConflict
	}
	var length int64
	var raw []byte
	var edition uuid.NullUUID
	lengthSQL := "OCTET_LENGTH(a.fields)"
	if s.engine == PostgreSQL {
		lengthSQL = "OCTET_LENGTH(a.fields::text)"
	}
	err = tx.QueryRowContext(ctx, s.bind("SELECT a.schema_version,"+lengthSQL+",CASE WHEN "+lengthSQL+"<=? THEN a.fields ELSE NULL END,l.edition_id FROM article_revisions a LEFT JOIN revision_shared_editions l ON l.content_id=a.content_id AND l.revision=a.revision WHERE a.content_id=? AND a.type_id=? AND a.revision=?"), *budget, s.id(source.ContentID), s.id(snap.TypeID), source.Revision).Scan(&snap.SchemaVersion, &length, &raw, &edition)
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{}, ErrNotFound
	}
	if err != nil {
		return Snapshot{}, err
	}
	if length < 0 || length > int64(*budget) || length > 0 && raw == nil {
		return Snapshot{}, ErrInvalid
	}
	*budget -= int(length)
	snap.Values, err = s.decodeRevisionFields(ctx, tx, snap.TypeID, snap.SchemaVersion, raw)
	if err != nil {
		return Snapshot{}, err
	}
	if edition.Valid {
		snap.SharedEditionID = edition.UUID
	}
	return snap, nil
}

func (s *Store) preparePromotionTranslationSeed(ctx context.Context, tx *sql.Tx, in ContentPromotionInput, grant UserGrant, work *preparedContentPromotion, fields []FieldDefinition) ([]FieldValue, error) {
	translation := work.translation
	policies := translationPolicies(fields)
	copied := make(map[uuid.UUID]bool)
	for _, value := range translation.seed.Values {
		if policies[value.FieldID] != TranslationCopyOnce && policies[value.FieldID] != TranslationShared {
			continue
		}
		copied[value.FieldID] = true
	}
	translation.report.SchemaVersion = work.item.SchemaVersion
	for id := range copied {
		translation.report.SeedFieldIDs = append(translation.report.SeedFieldIDs, id)
	}
	slices.SortFunc(translation.report.SeedFieldIDs, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	values, _, err := s.translationSeed(ctx, tx, CreateDraftInput{TypeID: work.target.TypeID, Values: work.entry.Document.Values}, translation.seed, policies)
	if err != nil {
		return nil, err
	}
	body, err := s.prepareRevisionBody(work.entry.Document.Body)
	if err != nil {
		return nil, err
	}
	destGarden, err := s.promotionDestGarden(ctx, tx, in.SiteID, in.HostID)
	if err != nil {
		return nil, err
	}
	scope := EditorialScope{SiteID: in.SiteID, Reach: grant.Access().Reach(CapContent)}
	if err := s.prepareDraftReferences(ctx, tx, draftReferenceWrite{site: in.SiteID, typeID: work.target.TypeID, content: work.item.ContentID, locale: work.target.Locale, scope: &scope, allowPrivateMedia: grant.Access().Place(CapMedia, PlaceIn(destGarden)), values: values, inlineImages: body.images}); err != nil {
		if errors.Is(err, ErrArticleReferenceUnavailable) || errors.Is(err, ErrMediaReferenceUnavailable) {
			work.item.Conflicts = append(work.item.Conflicts, "translation_seed_reference_unavailable")
			return nil, nil
		}
		return nil, err
	}
	if _, err := validateValues(fields, values); err != nil {
		work.item.Conflicts = append(work.item.Conflicts, "incompatible_field_values")
		return nil, nil
	}
	if ok, err := chargePromotionTranslationFields(translation, fields, values); err != nil {
		return nil, err
	} else if !ok {
		work.item.Conflicts = append(work.item.Conflicts, "translation_materialization_limit")
		return nil, nil
	}
	translation.values = values
	return values, nil
}

func (s *Store) preparePromotionTranslationProvenance(ctx context.Context, tx *sql.Tx, site uuid.UUID, work *preparedContentPromotion) error {
	policy, err := s.readQualityPolicy(ctx, tx, site, work.item.ContentID)
	if err != nil {
		return err
	}
	report := work.translation.report
	report.PolicyVersion = policy.Version
	if policy.SourceContentID == nil {
		report.ProvenanceAction = "establish"
		report.RecordedSourceRevision = report.Revision
		return nil
	}
	if *policy.SourceContentID != report.ContentID {
		work.item.Conflicts = append(work.item.Conflicts, "translation_source_policy_mismatch")
		return nil
	}
	// A transfer is not an acknowledgement that an existing translation has
	// caught up with a later source. Keep its reviewed revision and deadline.
	report.ProvenanceAction = "retain"
	report.RecordedSourceRevision = policy.SourceRevision
	return nil
}

func (s *Store) applyPromotionTranslationProvenance(ctx context.Context, tx *sql.Tx, site, content uuid.UUID, report *ContentPromotionTranslation) error {
	switch report.ProvenanceAction {
	case "retain":
		return nil
	case "create":
		return s.insertTranslationSource(ctx, tx, site, content, report.ContentID, report.Revision)
	case "establish":
		if report.PolicyVersion == 0 {
			return s.insertTranslationSource(ctx, tx, site, content, report.ContentID, report.Revision)
		}
		result, err := tx.ExecContext(ctx, s.bind("UPDATE article_quality_policies SET version=version+1,source_content_id=?,source_revision=? WHERE site_id=? AND content_id=? AND version=? AND source_content_id IS NULL AND source_revision IS NULL"), s.id(report.ContentID), report.Revision, s.id(site), s.id(content), report.PolicyVersion)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrConflict
		}
		return nil
	default:
		return ErrInvalid
	}
}

// Count the actual native encoded document, including escaping and envelope.
// Existing targets reserve their stored field length before hydration; any
// canonical encoding expansion is charged before retention or SQL mutation.
func chargePromotionTranslationFields(work *preparedPromotionTranslation, fields []FieldDefinition, values []FieldValue) (bool, error) {
	raw, err := encodeFieldValues(fields, values)
	if err != nil {
		return false, err
	}
	additional := len(raw) - work.reservedFieldBytes
	if additional <= 0 {
		return true, nil
	}
	if additional > work.fieldBudget.remaining {
		return false, nil
	}
	work.fieldBudget.remaining -= additional
	work.reservedFieldBytes = len(raw)
	return true, nil
}
