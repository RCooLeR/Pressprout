package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// PostObjectMapping binds one exact WordPress metadata value, scoped to its
// ACF field key, to an existing article on the receiving Pressprout site.
// The source type/status are operator-supplied facts for external exports.
type PostObjectMapping struct {
	ContentID  uuid.UUID `json:"content_id"`
	TypeID     uuid.UUID `json:"type_id"`
	PostType   string    `json:"post_type"`
	PostStatus string    `json:"post_status,omitempty"`
}

func validatePostObjectEntries(entries map[string]map[string]PostObjectMapping) error {
	for field, selections := range entries {
		if !strings.HasPrefix(field, "field_") || !mappingKey.MatchString(field) || len(selections) == 0 {
			return errors.New("post_objects requires an ACF field key and at least one selection")
		}
		for raw, entry := range selections {
			if raw == "" || raw == "0" || len(raw) > 4096 || !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) ||
				entry.ContentID == uuid.Nil || entry.TypeID == uuid.Nil || !mappingKey.MatchString(entry.PostType) ||
				(entry.PostStatus != "" && !mappingKey.MatchString(entry.PostStatus)) {
				return errors.New("invalid post object selection or destination identity")
			}
		}
	}
	return nil
}

type postObjectFilter struct {
	types, statuses []string
	taxonomies      postTaxonomyFilter
}

func (f postObjectFilter) allows(kind, status string) bool {
	return (len(f.types) == 0 || slices.Contains(f.types, kind)) &&
		(len(f.statuses) == 0 || slices.Contains(f.statuses, status))
}

type sourcePost struct {
	kind, status string
	// Retain only the selected destination ID for each indexed WXR record.
	// Field conversion needs the template route only while reading the item.
	typeID    uuid.UUID
	protected bool
	excluded  bool
	malformed bool
}

type postObjectField struct {
	route mappingRoute
	key   string
}

type postObjectImport struct {
	site        uuid.UUID
	mapping     Mapping
	definitions map[mappingRoute]acfDefinitions
	plans       map[mappingRoute]*acfPlan
	filters     map[postObjectField]postObjectFilter
	// Only native selectors may infer an identity from the current WXR.
	// External selections always use a field-scoped, explicitly verified map.
	index               *wxrItemIndex
	sources             map[int64]sourcePost
	taxonomies          *postTaxonomyEvidence
	dependencies        map[int64][]int64
	failed              map[int64]bool
	excludedCheckpoints map[int64]uuid.UUID
	destinations        map[string]map[uuid.UUID]bool
	// A route can use external selectors only (false) or also
	// contain native selectors that require dependency ordering (true).
	selectorRoutes map[mappingRoute]bool
}

func newPostObjectImport(ctx context.Context, target Target, site uuid.UUID, mapping Mapping, definitions map[mappingRoute]acfDefinitions, plans map[mappingRoute]*acfPlan) (*postObjectImport, error) {
	if err := validatePostObjectEntries(mapping.PostObjects); err != nil {
		return nil, err
	}
	p := &postObjectImport{site: site, mapping: mapping, definitions: definitions, plans: plans,
		filters: make(map[postObjectField]postObjectFilter), selectorRoutes: make(map[mappingRoute]bool)}
	hasNative := false
	domains := make(map[string]bool)
	mappedKeys := make(map[string]bool)
	for route, mapped := range mapping.routes() {
		for key, field := range mapped.Fields {
			if !field.PostObject {
				continue
			}
			source, err := definitions[route].unique(key)
			if err != nil {
				return nil, err
			}
			types, err := acfPostTypes(source)
			if err != nil {
				return nil, err
			}
			statuses, err := acfPostStatuses(source)
			if err != nil {
				return nil, err
			}
			native := acfNativePostObject(source.Type)
			taxonomies, err := acfPostTaxonomies(source)
			if err != nil {
				return nil, err
			}
			if !native && len(taxonomies) != 0 {
				return nil, errors.New("custom post object taxonomy filters require source evidence")
			}
			for domain := range taxonomies {
				domains[domain] = true
			}
			filter := postObjectFilter{types, statuses, taxonomies}
			for raw, entry := range mapping.PostObjects[key] {
				if acfReferenceList(source) && !attachmentID(raw) {
					return nil, errors.New("mapped ACF reference list selection requires a positive post ID")
				}
				if !filter.allows(entry.PostType, entry.PostStatus) {
					return nil, errors.New("mapped post object violates its source type or status filter")
				}
			}
			p.filters[postObjectField{route, key}] = filter
			mappedKeys[key] = true
			p.selectorRoutes[route] = p.selectorRoutes[route] || native
			hasNative = hasNative || native
		}
	}
	var external []storage.WordPressPostTarget
	for key, selections := range mapping.PostObjects {
		if !mappedKeys[key] {
			return nil, errors.New("post_objects specifies a field that is not mapped as a post object")
		}
		for _, entry := range selections {
			external = append(external, storage.WordPressPostTarget{ContentID: entry.ContentID, TypeID: entry.TypeID})
		}
	}
	if len(external) != 0 {
		lookup, ok := target.(interface {
			VerifyWordPressPostTargets(context.Context, uuid.UUID, []storage.WordPressPostTarget) error
		})
		if !ok {
			return nil, errors.New("import target cannot verify mapped post objects")
		}
		if err := lookup.VerifyWordPressPostTargets(ctx, site, external); err != nil {
			return nil, fmt.Errorf("verify mapped post objects on the destination site: %w", err)
		}
	}
	if len(p.filters) == 0 {
		return nil, nil
	}
	if hasNative {
		p.index = &wxrItemIndex{}
		p.sources = make(map[int64]sourcePost)
		p.dependencies = make(map[int64][]int64)
		p.failed = make(map[int64]bool)
	}
	if len(domains) != 0 {
		p.taxonomies = &postTaxonomyEvidence{
			domains: domains, terms: make(map[wxrTermKey]*postTaxonomyTerm),
			ids: make(map[int64]wxrTermKey), assigned: make(map[int64]postTaxonomyAssignments),
		}
	}
	return p, nil
}

func materializeFields(namespace uuid.UUID, item sourceItem, fields map[string]FieldMapping, definitions acfDefinitions, plan *acfPlan, attachments map[string]verifiedAttachment, resolve postObjectResolver) ([]storage.FieldValue, int, error) {
	if plan != nil {
		return plan.convert(namespace, item, attachments, resolve)
	}
	return convertFields(namespace, item, fields, definitions, attachments, resolve)
}

// Follow the ordinary flat/nested positional rules during preflight. This
// collects edges from the selected layout only, including values whose hidden
// ACF key is missing. Full validation and reporting happen during the write pass.
func (p *postObjectImport) indexDependencies(id int64, item sourceItem, route mappingRoute, destination TypeMapping, attachments map[string]verifiedAttachment, offlineMedia bool) {
	if !p.selectorRoutes[route] {
		return
	}
	if offlineMedia {
		// Media availability is checked during materialization. Let valid
		// attachment selectors through so they cannot hide post-object edges.
		attachments = make(map[string]verifiedAttachment)
		addPlaceholder := func(raw string) {
			if attachmentID(raw) {
				attachments[raw] = verifiedAttachment{version: uuid.NewSHA1(p.site, []byte(raw)), image: true}
			}
		}
		for _, meta := range item.Meta {
			addPlaceholder(meta.Value)
			// Galleries carry several IDs in one metadata value. Distinct
			// placeholders let every valid selection pass duplicate checks.
			if strings.HasPrefix(meta.Value, "a:") {
				selections, _ := readACFPositionalList(meta.Value, 19, storage.MaxFieldValues, true)
				for _, raw := range selections {
					addPlaceholder(raw)
				}
			}
		}
	}
	seen := make(map[int64]bool)
	collect := func(field acfField, raw string) (uuid.UUID, error) {
		if acfNativePostObject(field.Type) && attachmentID(raw) {
			if _, explicit := p.mapping.PostObjects[field.Key][raw]; !explicit {
				targetID, _ := strconv.ParseInt(raw, 10, 64)
				if !seen[targetID] {
					p.dependencies[id] = append(p.dependencies[id], targetID)
					seen[targetID] = true
				}
			}
		}
		// Distinct placeholders let the list collect every edge. Real target
		// identity, including duplicate mappings, is checked before writing.
		return uuid.NewSHA1(p.site, []byte(raw)), nil
	}
	_, _, _ = materializeFields(p.site, item, destination.Fields, p.definitions[route], p.plans[route], attachments, collect)
}

func (p *postObjectImport) hasSelectors(route mappingRoute) bool {
	if p == nil {
		return false
	}
	_, ok := p.selectorRoutes[route]
	return ok
}

func (p *postObjectImport) removeExcludedDependencies() {
	for id, dependencies := range p.dependencies {
		p.dependencies[id] = slices.DeleteFunc(dependencies, func(target int64) bool {
			return p.sources[target].excluded
		})
	}
}

func (p *postObjectImport) markFailed(id int64) {
	if p != nil && p.failed != nil {
		p.failed[id] = true
	}
}

func (p *postObjectImport) resolver(route mappingRoute, targets *[]storage.WordPressPostTarget) postObjectResolver {
	if p == nil {
		return nil
	}
	seen := make(map[storage.WordPressPostTarget]bool)
	return func(field acfField, raw string) (uuid.UUID, error) {
		filter := p.filters[postObjectField{route, field.Key}]
		var id int64
		var source sourcePost
		var exists bool
		if acfNativePostObject(field.Type) && attachmentID(raw) {
			id, _ = strconv.ParseInt(raw, 10, 64)
			source, exists = p.sources[id]
		}
		checkpoint, previouslyImported := p.excludedCheckpoints[id]
		if source.excluded && (source.malformed || source.protected || !importableStatus(source.status) ||
			!filter.allows(source.kind, source.status) || p.destinations[source.kind][checkpoint]) {
			return uuid.Nil, errACFPostObjectUnmapped
		}
		if len(filter.taxonomies) != 0 {
			if exists && (source.protected || !articleType(source.kind) || !importableStatus(source.status) ||
				!filter.allows(source.kind, source.status)) {
				return uuid.Nil, errACFPostObjectUnmapped
			}
			if !exists || !p.taxonomies.matches(id, filter.taxonomies, field.Type == "relationship") {
				return uuid.Nil, errACFPostTaxonomyMismatch
			}
		}
		var target storage.WordPressPostTarget
		if mapped, ok := p.mapping.PostObjects[field.Key][raw]; ok {
			if (source.excluded || len(filter.taxonomies) != 0) && (source.kind != mapped.PostType ||
				(mapped.PostStatus != "" && source.status != mapped.PostStatus)) {
				return uuid.Nil, errACFPostObjectUnmapped
			}
			target = storage.WordPressPostTarget{ContentID: mapped.ContentID, TypeID: mapped.TypeID}
		} else if source.excluded {
			if !previouslyImported {
				return uuid.Nil, errACFPostObjectUnmapped
			}
			target = storage.WordPressPostTarget{ContentID: storage.WordPressContentID(p.site, p.mapping.SourceKey, id), TypeID: checkpoint}
		} else {
			if !exists || source.typeID == uuid.Nil || !articleType(source.kind) || source.protected ||
				!importableStatus(source.status) || p.failed[id] ||
				!filter.allows(source.kind, source.status) {
				return uuid.Nil, errACFPostObjectUnmapped
			}
			target = storage.WordPressPostTarget{ContentID: storage.WordPressContentID(p.site, p.mapping.SourceKey, id), TypeID: source.typeID}
		}
		if !seen[target] {
			*targets = append(*targets, target)
			seen[target] = true
		}
		return target.ContentID, nil
	}
}

func (run *wordpressRun) applyInDependencyOrder(ctx context.Context, input io.ReadSeeker) error {
	p := run.relations
	for group := range postObjectGroups(p.index.order, p.dependencies) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(group) == 1 && !slices.Contains(p.dependencies[group[0]], group[0]) {
			item, err := p.index.read(input, group[0])
			if err != nil {
				return err
			}
			if err = run.applyOne(ctx, group[0], item); err != nil {
				return err
			}
			run.advance(1)
			continue
		}
		if err := run.applyPostObjectGroup(ctx, input, group); err != nil {
			return err
		}
		run.advance(len(group))
	}
	return nil
}

// Every member of a cycle must be valid before any draft, publication or
// checkpoint becomes visible. Unrelated groups can still complete independently.
func (run *wordpressRun) applyPostObjectGroup(ctx context.Context, input io.ReadSeeker, ids []int64) error {
	headers := make([]storage.WordPressImportInput, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		item, err := run.relations.index.read(input, id)
		if err != nil {
			return err
		}
		in, err := run.prepare(id, item)
		if err != nil {
			return err
		}
		if in != nil {
			// A small source repeater count can expand to thousands of values.
			// Retain only the identities, fingerprint and lock targets until the
			// transaction asks for this particular member's draft.
			in.Draft.Body, in.Draft.Values = nil, nil
			headers = append(headers, *in)
		}
	}
	if len(headers) != len(ids) {
		for _, in := range headers {
			run.relations.markFailed(in.ExternalID)
			run.report.record(ItemResult{ExternalID: in.ExternalID, Outcome: "conflict", Reason: "a related item in the same post object cycle could not be imported"})
		}
		return nil
	}
	store, ok := run.target.(interface {
		ImportWordPressGroupFrom(context.Context, []storage.WordPressImportInput, func(int) (storage.WordPressImportInput, error)) ([]storage.WordPressImportResult, error)
	})
	if !ok {
		return errors.New("import target cannot commit a post object cycle")
	}
	// Storage may replay its transaction after a transient failure. Rereads
	// validate the indexed record digest and never double count the inventory.
	replay := *run
	replay.report = &Report{Inventory: newInventory(), Outcomes: make(map[string]int)}
	results, err := store.ImportWordPressGroupFrom(ctx, headers, func(index int) (storage.WordPressImportInput, error) {
		id := ids[index]
		item, err := run.relations.index.read(input, id)
		if err != nil {
			return storage.WordPressImportInput{}, err
		}
		in, err := replay.prepare(id, item)
		if err != nil {
			return storage.WordPressImportInput{}, err
		}
		if in == nil {
			return storage.WordPressImportInput{}, errors.New("post object cycle member changed after review")
		}
		return *in, nil
	})
	if err == nil && len(results) != len(ids) {
		return errors.New("import target returned an incomplete group receipt")
	}
	for i, id := range ids {
		var result storage.WordPressImportResult
		if err == nil {
			result = results[i]
		}
		if reportErr := run.recordWrite(id, result, err); reportErr != nil {
			return reportErr
		}
	}
	return nil
}
