package storage

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

type ContentPromotionDependency struct {
	Kind     string    `json:"kind"`
	ID       uuid.UUID `json:"source_id"`
	Revision int64     `json:"source_revision,omitempty"`
}

func promotionSectionKey(pin content.SectionPin) string {
	return pin.SectionID.String() + "@" + strconv.FormatInt(pin.Revision, 10)
}

func (m ContentPromotionMappings) valid() bool {
	if len(m.Articles)+len(m.Media) > MaxFieldValues || len(m.Terms) > 2*250 {
		return false
	}
	for _, group := range []map[uuid.UUID]uuid.UUID{m.Articles, m.Media, m.Terms} {
		for source, destination := range group {
			if source == uuid.Nil || destination == uuid.Nil {
				return false
			}
		}
	}
	if len(m.Sections) > 2048 {
		return false
	}
	for source, target := range m.Sections {
		id, revision, found := strings.Cut(source, "@")
		parsedID, idErr := uuid.Parse(id)
		parsedRevision, revisionErr := strconv.ParseInt(revision, 10, 64)
		if !found || idErr != nil || revisionErr != nil || parsedID == uuid.Nil || parsedRevision < 1 ||
			source != promotionSectionKey(content.SectionPin{SectionID: parsedID, Revision: parsedRevision}) ||
			target.SectionID == uuid.Nil || target.Revision < 1 {
			return false
		}
	}
	return true
}

type promotionReferences struct {
	mappings       ContentPromotionMappings
	maxTerms       int
	required       map[uuid.UUID]string
	articles       map[uuid.UUID]bool
	media          map[uuid.UUID]bool
	terms          map[uuid.UUID]string
	termSources    map[uuid.UUID]string
	sectionSources map[string]content.SectionPin
	item           *ContentPromotionItem
}

func (refs *promotionReferences) resolve(kind string, id uuid.UUID) uuid.UUID {
	group := refs.mappings.Media
	if kind == "article" {
		group = refs.mappings.Articles
	}
	// Media IDs have one destination across inline, image and file uses.
	// Article IDs are tracked separately because they name a different object.
	if kind == "article" {
		refs.item.Dependencies = append(refs.item.Dependencies, ContentPromotionDependency{Kind: kind, ID: id})
	} else if refs.required[id] != "image" {
		refs.required[id] = kind
	}
	target := group[id]
	if target == uuid.Nil {
		refs.item.Conflicts = append(refs.item.Conflicts, "missing_mapping:"+kind+":"+id.String())
		return id
	}
	if kind == "article" {
		refs.articles[target] = true
	} else {
		refs.media[target] = refs.media[target] || kind == "image"
	}
	return target
}

func (refs *promotionReferences) rewrite(doc ContentPromotionDocument, pickers map[uuid.UUID]string) ContentPromotionDocument {
	if doc.Assignments != nil {
		assignments := *doc.Assignments
		if cover := assignments.FeaturedImage; cover != nil {
			if *cover == uuid.Nil {
				refs.item.Conflicts = append(refs.item.Conflicts, "invalid_featured_image")
			} else {
				target := refs.resolve("image", *cover)
				assignments.FeaturedImage = &target
			}
		}
		assignments.Terms = refs.rewriteTerms(assignments.Terms)
		doc.Assignments = &assignments
	}
	doc.Values = slices.Clone(doc.Values)
	for i, value := range doc.Values {
		if value.Reference == nil {
			continue
		}
		switch kind := pickers[value.FieldID]; kind {
		case "article", "image", "file", "video":
			target := refs.resolve(kind, *value.Reference)
			doc.Values[i].Reference = &target
		default:
			refs.item.Conflicts = append(refs.item.Conflicts, "destination_dependency:field_reference:"+value.Reference.String())
		}
	}
	body, err := validatedJSON(doc.Body)
	if err != nil {
		refs.item.Conflicts = append(refs.item.Conflicts, "destination_dependency:invalid_body")
		return doc
	}
	doc.Body = body
	blocks, native, err := content.ParseBlocksRetainingOpaqueImages(body, nil)
	if err != nil {
		refs.item.Conflicts = append(refs.item.Conflicts, "destination_dependency:invalid_body")
		return doc
	}
	if !native {
		return doc
	}
	images := make(map[string]uuid.UUID)
	sections := make(map[string]content.SectionPin)
	for _, block := range blocks {
		if block.ImageVersionID != uuid.Nil {
			images[block.ID] = block.ImageVersionID
		}
		if block.Section != nil {
			sections[block.ID] = *block.Section
		}
	}
	var envelope map[string]json.RawMessage
	var rawBlocks []json.RawMessage
	// The native parser already verified the envelope and image attributes.
	_ = json.Unmarshal(doc.Body, &envelope)
	_ = json.Unmarshal(envelope["blocks"], &rawBlocks)
	for i, raw := range rawBlocks {
		var identity struct {
			ID   uuid.UUID
			Type string
		}
		_ = json.Unmarshal(raw, &identity)
		switch identity.Type {
		case "core.paragraph", "core.heading", "core.rich-text", "core.list", "core.image", "core.section":
		default:
			refs.item.Conflicts = append(refs.item.Conflicts, "destination_dependency:block:"+identity.Type)
		}
		if pin, ok := sections[identity.ID.String()]; ok {
			key := promotionSectionKey(pin)
			refs.sectionSources[key] = pin
			target, mapped := refs.mappings.Sections[key]
			if !mapped {
				refs.item.Conflicts = append(refs.item.Conflicts, "missing_mapping:section:"+key)
				continue
			}
			var rawBlock map[string]json.RawMessage
			_ = json.Unmarshal(raw, &rawBlock)
			rawBlock["attrs"] = rawPromotionValue(target)
			rawBlocks[i] = rawPromotionValue(rawBlock)
			continue
		}
		version := images[identity.ID.String()]
		if version == uuid.Nil {
			continue
		}
		target := refs.resolve("image", version)
		var rawBlock, attrs map[string]json.RawMessage
		_ = json.Unmarshal(rawBlocks[i], &rawBlock)
		_ = json.Unmarshal(rawBlock["attrs"], &attrs)
		attrs["version_id"] = rawPromotionValue(target)
		rawBlock["attrs"] = rawPromotionValue(attrs)
		rawBlocks[i] = rawPromotionValue(rawBlock)
	}
	if len(images)+len(sections) != 0 {
		envelope["blocks"] = rawPromotionValue(rawBlocks)
		doc.Body = rawPromotionValue(envelope)
	}
	// Background images in the design settings move with the same image mappings.
	mapped, changed, err := content.MapDesignImages(doc.Body, func(version uuid.UUID) uuid.UUID { return refs.resolve("image", version) })
	if err != nil {
		refs.item.Conflicts = append(refs.item.Conflicts, "destination_dependency:invalid_body")
	} else if changed {
		doc.Body = mapped
	}
	return doc
}

func (refs *promotionReferences) rewriteTerms(terms []ContentPromotionTerm) []ContentPromotionTerm {
	maxTerms := refs.maxTerms
	if maxTerms <= 0 {
		maxTerms = MaxTermsPerRevision
	}
	if len(terms) > maxTerms {
		refs.item.Conflicts = append(refs.item.Conflicts, "invalid_taxonomy_assignments")
		return terms
	}
	terms = slices.Clone(terms)
	destinations := make(map[uuid.UUID]bool, len(terms))
	for i, term := range terms {
		if term.ID == uuid.Nil || !taxonomyKind(term.Kind) {
			refs.item.Conflicts = append(refs.item.Conflicts, "invalid_taxonomy_assignments")
			continue
		}
		if kind, seen := refs.termSources[term.ID]; seen && kind != term.Kind {
			refs.item.Conflicts = append(refs.item.Conflicts, "conflicting_taxonomy_kind:"+term.ID.String())
		}
		refs.termSources[term.ID] = term.Kind
		target := refs.mappings.Terms[term.ID]
		if target == uuid.Nil {
			refs.item.Conflicts = append(refs.item.Conflicts, "missing_mapping:"+term.Kind+":"+term.ID.String())
			continue
		}
		if destinations[target] {
			refs.item.Conflicts = append(refs.item.Conflicts, "duplicate_mapped_taxonomy_assignment")
		}
		destinations[target] = true
		if kind, exists := refs.terms[target]; exists && kind != term.Kind {
			refs.item.Conflicts = append(refs.item.Conflicts, "conflicting_mapped_taxonomy_kind")
		}
		refs.terms[target] = term.Kind
		terms[i].ID = target
	}
	slices.SortFunc(terms, func(a, b ContentPromotionTerm) int {
		return strings.Compare(a.ID.String(), b.ID.String())
	})
	return terms
}

func (s *Store) preparePromotionReferences(ctx context.Context, tx *sql.Tx, in ContentPromotionInput, grant UserGrant, work *preparedContentPromotion, fields []FieldDefinition, source uuid.UUID) error {
	item := &work.item
	refs := promotionReferences{
		mappings: work.target.Mappings, maxTerms: s.Limits().MaxTermsPerRevision, item: item, required: make(map[uuid.UUID]string),
		articles: make(map[uuid.UUID]bool), media: make(map[uuid.UUID]bool),
		terms: make(map[uuid.UUID]string), termSources: make(map[uuid.UUID]string),
		sectionSources: make(map[string]content.SectionPin),
	}
	pickers := make(map[uuid.UUID]string, len(fields))
	for _, field := range fields {
		pickers[field.ID] = field.ReferenceEditor
	}
	for _, dependency := range work.entry.Dependencies {
		switch {
		case strings.HasPrefix(dependency, "field_reference:"), strings.HasPrefix(dependency, "inline_image:"):
		case dependency == "block:core.section", strings.HasPrefix(dependency, "section:"):
		case work.entry.Document.Assignments != nil &&
			(strings.HasPrefix(dependency, "featured_image:") || strings.HasPrefix(dependency, "taxonomy_term:")):
		default:
			item.Conflicts = append(item.Conflicts, "destination_dependency:"+dependency)
		}
	}
	work.entry.Document = refs.rewrite(work.entry.Document, pickers)
	if work.entry.Base != nil && !work.linked && source != uuid.Nil {
		base := refs.rewrite(*work.entry.Base, pickers)
		work.entry.Base = &base
	}
	for id, kind := range refs.required {
		item.Dependencies = append(item.Dependencies, ContentPromotionDependency{Kind: kind, ID: id})
	}
	for id, kind := range refs.termSources {
		item.Dependencies = append(item.Dependencies, ContentPromotionDependency{Kind: kind, ID: id})
	}
	for _, pin := range refs.sectionSources {
		item.Dependencies = append(item.Dependencies, ContentPromotionDependency{Kind: "section", ID: pin.SectionID, Revision: pin.Revision})
	}
	for key := range refs.mappings.Sections {
		if _, used := refs.sectionSources[key]; !used {
			item.Conflicts = append(item.Conflicts, "unused_mapping:section:"+key)
		}
	}
	for id := range refs.mappings.Terms {
		if _, used := refs.termSources[id]; !used {
			item.Conflicts = append(item.Conflicts, "unused_mapping:term:"+id.String())
		}
	}
	usedArticles := make(map[uuid.UUID]bool)
	for _, dependency := range item.Dependencies {
		if dependency.Kind == "article" {
			usedArticles[dependency.ID] = true
		}
	}
	for id := range maps.Keys(refs.mappings.Articles) {
		if !usedArticles[id] {
			item.Conflicts = append(item.Conflicts, "unused_mapping:article:"+id.String())
		}
	}
	for id := range maps.Keys(refs.mappings.Media) {
		if _, used := refs.required[id]; !used {
			item.Conflicts = append(item.Conflicts, "unused_mapping:media:"+id.String())
		}
	}
	slices.SortFunc(item.Dependencies, func(a, b ContentPromotionDependency) int {
		if a.Kind != b.Kind {
			return strings.Compare(a.Kind, b.Kind)
		}
		if a.ID != b.ID {
			return strings.Compare(a.ID.String(), b.ID.String())
		}
		return cmp.Compare(a.Revision, b.Revision)
	})
	item.Dependencies = slices.Compact(item.Dependencies)
	scope := EditorialScope{SiteID: in.SiteID, Reach: grant.Access().Reach(CapContent)}
	if len(refs.sectionSources) != 0 && len(item.Conflicts) == 0 {
		documents := []*ContentPromotionDocument{&work.entry.Document}
		if !work.linked && source != uuid.Nil && work.entry.Base != nil {
			documents = append(documents, work.entry.Base)
		}
		for _, doc := range documents {
			if doc == nil {
				continue
			}
			if _, err := s.validateDraftSections(ctx, tx, in.SiteID, uuid.Nil, item.ContentID, work.target.TypeID, work.target.Locale, 0, doc.Body, &scope); err != nil {
				if !errors.Is(err, ErrInvalid) {
					return err
				}
				item.Conflicts = append(item.Conflicts, "mapped_section_unavailable")
			}
		}
	}
	if err := s.validateNewArticleTargets(ctx, tx, draftReferenceWrite{source: source}, scope, refs.articles); err != nil {
		if !errors.Is(err, ErrArticleReferenceUnavailable) {
			return err
		}
		item.Conflicts = append(item.Conflicts, "mapped_article_unavailable")
	}
	if len(refs.media) != 0 {
		destGarden, err := s.promotionDestGarden(ctx, tx, in.SiteID, in.HostID)
		if err != nil {
			return err
		}
		if err := s.checkDraftMediaTargets(ctx, tx, in.SiteID, grant.Access().Place(CapMedia, PlaceIn(destGarden)), refs.media); err != nil {
			if !errors.Is(err, ErrMediaReferenceUnavailable) {
				return err
			}
			item.Conflicts = append(item.Conflicts, "mapped_media_unavailable")
		}
	}
	if len(item.Conflicts) == 0 {
		if err := s.validateVideoFields(ctx, tx, in.SiteID, fields, work.entry.Document.Values); err != nil {
			if !errors.Is(err, ErrMediaReferenceUnavailable) {
				return err
			}
			item.Conflicts = append(item.Conflicts, "mapped_media_unavailable")
		}
	}
	for _, id := range slices.SortedFunc(maps.Keys(refs.terms), func(a, b uuid.UUID) int {
		return strings.Compare(a.String(), b.String())
	}) {
		var kind string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT t.kind FROM taxonomy_terms t JOIN taxonomy_localizations l
			ON l.site_id=t.site_id AND l.term_id=t.term_id WHERE t.site_id=? AND t.term_id=? AND l.locale=? FOR UPDATE`),
			s.id(in.SiteID), s.id(id), work.target.Locale).Scan(&kind)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if kind != refs.terms[id] {
			item.Conflicts = append(item.Conflicts, "mapped_taxonomy_term_unavailable")
		}
	}
	slices.Sort(item.Conflicts)
	item.Conflicts = slices.Compact(item.Conflicts)
	return nil
}
