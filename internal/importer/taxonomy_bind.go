package importer

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// WordPressTermStore provides localized term lookup and optional registration.
type WordPressTermStore interface {
	LookupWordPressTerms(context.Context, uuid.UUID, string, string, []string) (storage.WordPressTermMatches, error)
	LookupWordPressTermKinds(context.Context, uuid.UUID, string, []uuid.UUID) (map[uuid.UUID]string, error)
	EnsureWordPressTerm(context.Context, storage.TaxonomyTermInput) (storage.TaxonomyTerm, bool, error)
}

type TermBindingReport struct {
	Locale         string              `json:"locale"`
	Ready          bool                `json:"ready"`
	Counts         map[string]int      `json:"counts"`
	Details        []TermBindingDetail `json:"details"`
	OmittedDetails int                 `json:"omitted_details"`
	replaceBefore  int
}

type TermBindingDetail struct {
	Domain  string     `json:"domain,omitempty"`
	Slug    string     `json:"slug,omitempty"`
	Kind    string     `json:"kind,omitempty"`
	Outcome string     `json:"outcome"`
	Reason  string     `json:"reason,omitempty"`
	TermID  *uuid.UUID `json:"term_id,omitempty"`
}

type bindingCandidate struct {
	key  wxrTermKey
	slug string
	kind string
	name string
	id   uuid.UUID
	note string
	// A menu-only candidate has already been identified by its numeric ID.
	// An unrelated malformed slug cannot invalidate that source identity.
	menuOnly bool
}

type bindingEvidence struct {
	domains              map[string]string
	candidates           map[wxrTermKey]bindingCandidate
	definitions          map[wxrTermKey]wxrTermDefinition
	duplicate            map[wxrTermKey]bool
	ambiguous            map[string]bool
	menuAmbiguousDomains map[string]bool
	menuInvalidIDs       map[int64]bool
	menuSlugAliases      map[wxrTermKey]bool
	definitionIDs        map[int64]wxrTermKey
	report               *TermBindingReport
	eligible             bool
}

func newBindingEvidence(domains map[string]string, report *TermBindingReport) *bindingEvidence {
	return &bindingEvidence{
		domains: domains, report: report, candidates: map[wxrTermKey]bindingCandidate{},
		definitions: map[wxrTermKey]wxrTermDefinition{}, duplicate: map[wxrTermKey]bool{},
		ambiguous: map[string]bool{}, definitionIDs: map[int64]wxrTermKey{},
		menuAmbiguousDomains: map[string]bool{}, menuInvalidIDs: map[int64]bool{}, menuSlugAliases: map[wxrTermKey]bool{},
	}
}

// TermBindingOptions can include terms linked only from one selected menu.
// All source evidence is collected in the same WXR pass as article assignments.
type TermBindingOptions struct {
	CreateMissing, FlattenCategories bool
	MenuSlug                         string
	NavigationID                     int64
	GardenID                         uuid.UUID
}

// BindWordPressTerms prepares exact source-slug bindings for one destination
// locale. Every automatic binding is reviewed before any term registration.
// A report with Ready=false carries no usable mapping.
func BindWordPressTerms(ctx context.Context, store WordPressTermStore, input io.Reader, mapping Mapping, site uuid.UUID, locale string, createMissing, flattenCategories bool) (Mapping, TermBindingReport, error) {
	return BindWordPressTermsWithOptions(ctx, store, input, mapping, site, locale, TermBindingOptions{
		CreateMissing: createMissing, FlattenCategories: flattenCategories,
	})
}

func BindWordPressTermsWithOptions(ctx context.Context, store WordPressTermStore, input io.Reader, mapping Mapping, site uuid.UUID, locale string, opts TermBindingOptions) (Mapping, TermBindingReport, error) {
	locale = canonicalLocale(locale)
	report := TermBindingReport{Locale: locale, Counts: map[string]int{}, Details: []TermBindingDetail{}}
	// Sorting in place also orders the backing array in the returned report.
	defer report.sortDetails()
	if locale == "" || site == uuid.Nil || store == nil || input == nil || opts.NavigationID < 0 ||
		(opts.MenuSlug != "" && (opts.NavigationID != 0 || strings.TrimSpace(opts.MenuSlug) != opts.MenuSlug || utf8.RuneCountInString(opts.MenuSlug) > 200)) {
		return Mapping{}, report, storage.ErrInvalid
	}
	raw, err := marshalBindingMapping(mapping)
	if err != nil {
		return Mapping{}, report, err
	}
	if _, err := ReadMapping(bytes.NewReader(raw)); err != nil {
		return Mapping{}, report, err
	}
	evidence := newBindingEvidence(map[string]string{"category": "category", "post_tag": "tag"}, &report)
	withMenu := opts.MenuSlug != "" || opts.NavigationID != 0
	selection := wordpressMenuSelection{classicSlug: opts.MenuSlug, blockID: opts.NavigationID}
	for domain, taxonomy := range mapping.Taxonomies {
		evidence.domains[domain] = taxonomy.Kind
	}
	// A malformed template can belong to any route for its source type.
	// Only hold this locale's binding run when the record could belong to it.
	mayUseLocale := make(map[string]bool)
	for route, target := range mapping.routes() {
		if canonicalLocale(target.Locale) == locale {
			mayUseLocale[route.kind] = true
		}
	}
	err = scanWXRWithTerms(input, nil, func(id int64, item sourceItem) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if withMenu {
			if err := selection.visit(id, item); err != nil {
				return err
			}
		}
		if !articleType(item.Type) || !importableStatus(item.Status) {
			return nil
		}
		override := mapping.Items[strconv.FormatInt(id, 10)]
		eligibleLocale := mayUseLocale[item.Type]
		if override.Locale != "" {
			eligibleLocale = canonicalLocale(override.Locale) == locale
		}
		if !eligibleLocale {
			return nil
		}
		_, target, inScreen, err := mapping.selectRoute(item)
		if err != nil {
			return fmt.Errorf("cannot select taxonomy assignments for WXR item %d: %w", id, err)
		}
		if !inScreen || destinationLocale(target, override) != locale {
			return nil
		}
		evidence.eligible = true
		return evidence.addAssignments(item.Terms, mapping, locale)
	}, nil, nil, func(definition wxrTermDefinition) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		evidence.addDefinition(definition)
		return nil
	})
	if err != nil {
		return Mapping{}, report, err
	}
	if withMenu {
		items, err := selection.selectedItems()
		if err != nil {
			return Mapping{}, report, err
		}
		for _, item := range items {
			if !item.targetTaxonomy {
				continue
			}
			def, err := evidence.menuDefinition(item.targetType, item.targetID)
			if err == nil {
				err = prepareWordPressMenuTerm(&item, def)
			}
			if err != nil {
				// A WordPress menu stores a numeric term ID. Its URL or menu
				// label cannot substitute for an unambiguous source slug.
				evidence.report.add(bindingCandidate{key: wxrTermKey{domain: item.targetType}}, "review",
					fmt.Sprintf("menu entry %d, source term %d: %v", item.id, item.targetID, err))
				continue
			}
			key := wxrTermKey{def.Domain, def.Slug}
			if _, exists := evidence.candidates[key]; exists {
				continue
			}
			if err := evidence.addAssignments([]term{{Domain: def.Domain, Key: def.Slug, Name: def.Name}}, mapping, locale); err != nil {
				return Mapping{}, report, err
			}
			candidate := evidence.candidates[key]
			candidate.menuOnly = true
			evidence.candidates[key] = candidate
		}
	}
	candidates := evidence.reconcile(opts.FlattenCategories)
	var explicitIDs []uuid.UUID
	seenIDs := make(map[uuid.UUID]bool)
	for _, candidate := range candidates {
		if candidate.id != uuid.Nil && !seenIDs[candidate.id] {
			seenIDs[candidate.id] = true
			explicitIDs = append(explicitIDs, candidate.id)
		}
	}
	gardenID := opts.GardenID
	if gardenID == uuid.Nil && mapping.Garden != "" {
		if resolver, ok := store.(interface {
			GardenByKey(context.Context, uuid.UUID, string) (storage.Garden, error)
		}); ok {
			g, gErr := resolver.GardenByKey(ctx, site, mapping.Garden)
			if gErr != nil {
				return Mapping{}, report, gErr
			}
			gardenID = g.GardenID
		}
	}
	var explicitKinds map[uuid.UUID]string
	if len(explicitIDs) != 0 {
		if gardenID != uuid.Nil {
			if gk, ok := store.(interface {
				LookupWordPressTermKindsForGarden(context.Context, uuid.UUID, uuid.UUID, string, []uuid.UUID) (map[uuid.UUID]string, error)
			}); ok {
				explicitKinds, err = gk.LookupWordPressTermKindsForGarden(ctx, site, gardenID, locale, explicitIDs)
			} else {
				explicitKinds, err = store.LookupWordPressTermKinds(ctx, site, locale, explicitIDs)
			}
		} else {
			explicitKinds, err = store.LookupWordPressTermKinds(ctx, site, locale, explicitIDs)
		}
		if err != nil {
			return Mapping{}, report, err
		}
	}
	found := make(map[string]storage.WordPressTermMatches)
	for _, kind := range []string{"category", "tag"} {
		slugs := []string{}
		for _, candidate := range candidates {
			if candidate.kind == kind && candidate.id == uuid.Nil && candidate.note == "" {
				slugs = append(slugs, candidate.slug)
			}
		}
		if len(slugs) == 0 {
			continue
		}
		if gardenID != uuid.Nil {
			if gt, ok := store.(interface {
				LookupWordPressTermsForGarden(context.Context, uuid.UUID, uuid.UUID, string, string, []string) (storage.WordPressTermMatches, error)
			}); ok {
				found[kind], err = gt.LookupWordPressTermsForGarden(ctx, site, gardenID, locale, kind, slugs)
			} else {
				found[kind], err = store.LookupWordPressTerms(ctx, site, locale, kind, slugs)
			}
		} else {
			found[kind], err = store.LookupWordPressTerms(ctx, site, locale, kind, slugs)
		}
		if err != nil {
			return Mapping{}, report, err
		}
	}
	result := mapping
	result.Taxonomies = maps.Clone(mapping.Taxonomies)
	if result.Taxonomies == nil {
		result.Taxonomies = make(map[string]TaxonomyMapping)
	}
	enabled := make(map[string]bool)
	if evidence.eligible {
		for _, domain := range []string{"category", "post_tag"} {
			enableWordPressBindings(result.Taxonomies, domain, evidence.domains[domain], locale)
			enabled[domain] = true
		}
	}
	// Enable each other selected domain once, copying only its selected locale.
	for _, candidate := range candidates {
		if !enabled[candidate.key.domain] {
			enableWordPressBindings(result.Taxonomies, candidate.key.domain, candidate.kind, locale)
			enabled[candidate.key.domain] = true
		}
	}
	var missing []bindingCandidate
	for _, candidate := range candidates {
		matches := found[candidate.kind]
		term, exists := matches.Canonical[candidate.slug]
		switch {
		case candidate.id != uuid.Nil && explicitKinds[candidate.id] != candidate.kind:
			report.add(candidate, "review", "explicit term UUID is absent in this site and locale or has the wrong kind")
		case candidate.id != uuid.Nil:
			report.add(candidate, "explicit", "")
		case candidate.note != "":
			report.add(candidate, "review", candidate.note)
		case matches.HistoricalAliases[candidate.slug]:
			report.add(candidate, "review", "destination slug is reserved as a historical alias; reconcile it or supply an explicit binding")
		case exists && term.Label != candidate.name:
			report.add(candidate, "review", "destination slug has a different label; reconcile it or supply an explicit binding")
		case exists:
			candidate.id = term.ID
			result.Taxonomies[candidate.key.domain].Locales[locale][candidate.key.slug] = term.ID
			report.add(candidate, "existing", "")
		default:
			missing = append(missing, candidate)
			// A UUID placeholder has the same serialized width as the eventual ID.
			result.Taxonomies[candidate.key.domain].Locales[locale][candidate.key.slug] = uuid.UUID{1}
		}
	}
	if report.Counts["review"] != 0 || !opts.CreateMissing {
		for _, candidate := range missing {
			report.add(candidate, "missing", "destination term does not exist")
		}
	}
	if report.Counts["review"] != 0 {
		return Mapping{}, report, ErrUnreconciled
	}
	if _, err := marshalBindingMapping(result); err != nil {
		return Mapping{}, report, err
	}
	if !opts.CreateMissing && len(missing) != 0 {
		return Mapping{}, report, nil
	}
	for _, candidate := range missing {
		term, created, err := store.EnsureWordPressTerm(ctx, storage.TaxonomyTermInput{
			SiteID: site, GardenID: gardenID, Kind: candidate.kind, Locale: locale, Label: candidate.name, Slug: candidate.slug,
		})
		if errors.Is(err, storage.ErrConflict) {
			report.add(candidate, "review", "destination term changed during registration; rerun the term mapping")
			return Mapping{}, report, errors.Join(ErrUnreconciled, err)
		}
		if err != nil {
			return Mapping{}, report, err
		}
		candidate.id = term.ID
		result.Taxonomies[candidate.key.domain].Locales[locale][candidate.key.slug] = term.ID
		outcome := "existing"
		if created {
			outcome = "created"
		}
		report.add(candidate, outcome, "")
	}
	report.Ready = true
	return result, report, nil
}

func marshalBindingMapping(mapping Mapping) ([]byte, error) {
	raw, err := json.Marshal(mapping)
	if err != nil {
		return nil, err
	}
	// The command writes a terminating newline.
	if len(raw) >= MaxWordPressMappingBytes {
		return nil, errors.New("WordPress mapping exceeds the size limit")
	}
	return raw, nil
}

func enableWordPressBindings(taxonomies map[string]TaxonomyMapping, domain, kind, locale string) {
	entry := taxonomies[domain]
	locales := make(map[string]map[string]uuid.UUID, len(entry.Locales)+1)
	maps.Copy(locales, entry.Locales)
	bindings := make(map[string]uuid.UUID, len(locales[locale]))
	maps.Copy(bindings, locales[locale])
	locales[locale] = bindings
	taxonomies[domain] = TaxonomyMapping{Kind: kind, Locales: locales}
}

func (e *bindingEvidence) addAssignments(terms []term, mapping Mapping, locale string) error {
	for _, assignment := range terms {
		kind := e.domains[assignment.Domain]
		if kind == "" {
			continue
		}
		key := wxrTermKey{assignment.Domain, assignment.Key}
		slug, err := storage.NormalizeTaxonomySlug(key.slug)
		if assignment.Untrusted || err != nil {
			if err != nil {
				key.slug = ""
			}
			e.report.add(bindingCandidate{key: key, kind: kind}, "review", "an item has malformed taxonomy assignment metadata")
			continue
		}
		name := html.UnescapeString(assignment.Name)
		if previous, exists := e.candidates[key]; exists {
			if previous.id == uuid.Nil && previous.name != name {
				previous.note = "source items use inconsistent labels for this slug"
				e.candidates[key] = previous
			}
			continue
		}
		if len(e.candidates) >= maxItems {
			return errors.New("WXR distinct taxonomy assignments exceed import limits")
		}
		id := mapping.Taxonomies[key.domain].Locales[locale][key.slug]
		note := ""
		if id == uuid.Nil && name != "" && !storage.ValidTaxonomyLabel(name) {
			name, note = "", "source item label exceeds destination limits or contains invalid characters"
		}
		e.candidates[key] = bindingCandidate{key: key, slug: slug, kind: kind, id: id, name: name, note: note}
	}
	return nil
}

func (e *bindingEvidence) addDefinition(definition wxrTermDefinition) {
	slug, err := storage.NormalizeTaxonomySlug(definition.Slug)
	domain := definition.Domain
	// Numeric references need a narrower ambiguity check than slug matching.
	// If the ID is known, other malformed records in the same vocabulary
	// cannot shadow it. A repeated ID element can name another candidate.
	if definition.AmbiguousID {
		scope := domain
		if definition.AmbiguousDomain {
			scope = ""
		}
		e.menuAmbiguousDomains[scope] = true
	} else if definition.ID > 0 && (definition.AmbiguousIdentity || err != nil || !mappingKey.MatchString(domain)) {
		e.menuInvalidIDs[definition.ID] = true
	}
	if definition.AmbiguousIdentity && (domain == "" || e.domains[domain] != "") || err != nil && e.domains[domain] != "" {
		e.ambiguous[domain] = true
	}
	if err != nil || !mappingKey.MatchString(domain) {
		return
	}
	key := wxrTermKey{domain, slug}
	if definition.ID > 0 {
		if prior, exists := e.definitionIDs[definition.ID]; exists && prior != key {
			e.duplicate[prior], e.duplicate[key] = true, true
		} else {
			e.definitionIDs[definition.ID] = key
		}
	}
	if e.domains[domain] == "" {
		return
	}
	if definition.Parent != "" {
		definition.Parent, err = storage.NormalizeTaxonomySlug(definition.Parent)
	}
	definition.Invalid = definition.Invalid || definition.ID < 1 || err != nil ||
		(definition.Name != "" && !storage.ValidTaxonomyLabel(html.UnescapeString(definition.Name)))
	if definition.Invalid {
		definition.Name = ""
	}
	if prior, exists := e.definitions[key]; exists {
		if prior.Slug != definition.Slug {
			// Numeric menu items do not tell us which spelling was intended
			// as the exact key in the operator's slug-to-UUID mapping.
			e.menuSlugAliases[key] = true
		}
		prior.Slug = definition.Slug
		if prior.Invalid || definition.Invalid || prior != definition {
			e.duplicate[key] = true
		}
		return
	}
	e.definitions[key] = definition
}

// menuDefinition resolves numeric WordPress menu targets to an exact WXR
// domain and original wire slug. Built-in and generic export records often
// describe the same term. Only matching records prove its identity.
func (e *bindingEvidence) menuDefinition(domain string, id int64) (wxrTermDefinition, error) {
	if e.domains[domain] == "" {
		return wxrTermDefinition{}, errors.New("source taxonomy requires a destination category or tag mapping")
	}
	key, found := e.definitionIDs[id]
	d := e.definitions[key]
	if !found || id <= 0 || key.domain != domain || d.ID != id {
		return wxrTermDefinition{}, errors.New("WXR has no matching term definition for this taxonomy and ID")
	}
	if d.Invalid || e.menuInvalidIDs[id] || e.menuSlugAliases[key] || e.duplicate[key] ||
		e.menuAmbiguousDomains[""] || e.menuAmbiguousDomains[domain] {
		return wxrTermDefinition{}, errors.New("WXR contains conflicting or malformed term identity metadata")
	}
	return d, nil
}

func (e *bindingEvidence) reconcile(flatten bool) []bindingCandidate {
	keys := slices.SortedFunc(maps.Keys(e.candidates), compareBindingKeys)
	destinations := make(map[wxrTermKey]int)
	for _, candidate := range e.candidates {
		destinations[wxrTermKey{candidate.kind, candidate.slug}]++
	}
	ordered := make([]bindingCandidate, 0, len(keys))
	for _, key := range keys {
		candidate := e.candidates[key]
		if candidate.id == uuid.Nil && candidate.note == "" {
			e.reconcileCandidate(&candidate, flatten, destinations[wxrTermKey{candidate.kind, candidate.slug}] > 1)
		}
		ordered = append(ordered, candidate)
	}
	return ordered
}

func (e *bindingEvidence) reconcileCandidate(candidate *bindingCandidate, flatten, collision bool) {
	key := wxrTermKey{candidate.key.domain, candidate.slug}
	definition, defined := e.definitions[key]
	// WordPress stores character references in term names even inside WXR
	// CDATA. Decode the display label once. Keep the original name on the
	// source definition for menu-title parsing and its original wire slug.
	displayName := html.UnescapeString(definition.Name)
	switch {
	case collision:
		candidate.note = "multiple source slugs normalize to the same destination kind and slug; supply explicit bindings"
	case (!candidate.menuOnly && (e.ambiguous[""] || e.ambiguous[key.domain])) || e.duplicate[key] || definition.Invalid || (defined && definition.Name == ""):
		candidate.note = "source taxonomy definitions are malformed or ambiguous; correct the export or supply an explicit binding"
	case defined && candidate.name != "" && candidate.name != displayName:
		candidate.note = "source definition and item assignment labels differ"
	case defined && definition.Parent != "" && e.invalidAncestry(key):
		candidate.note = "source taxonomy ancestry contains malformed or cyclic definitions"
	case !flatten && (definition.Parent != "" || !defined && (key.domain == "category" || key.domain != "post_tag" && candidate.kind == "category")):
		candidate.note = "source category has a parent or unknown hierarchy; use --flatten-categories or supply an explicit binding"
	case defined:
		candidate.name = displayName
	case candidate.name == "":
		candidate.note = "source term has no label"
	}
}

func (e *bindingEvidence) invalidAncestry(key wxrTermKey) bool {
	for range maxTermAncestryDepth {
		definition := e.definitions[key]
		if definition.Invalid || (definition.ID != 0 && definition.Name == "") || e.duplicate[key] {
			return true
		}
		if definition.Parent == "" {
			return false
		}
		key.slug = definition.Parent
	}
	return true
}

func compareBindingKeys(a, b wxrTermKey) int {
	if order := cmp.Compare(a.domain, b.domain); order != 0 {
		return order
	}
	return cmp.Compare(a.slug, b.slug)
}

func (r *TermBindingReport) add(candidate bindingCandidate, outcome, reason string) {
	r.Counts[outcome]++
	detail := TermBindingDetail{Domain: candidate.key.domain, Kind: candidate.kind, Slug: candidate.key.slug, Outcome: outcome, Reason: reason}
	if candidate.id != uuid.Nil {
		detail.TermID = &candidate.id
	}
	if len(r.Details) < maxReportDetails {
		r.Details = append(r.Details, detail)
		r.replaceBefore = len(r.Details)
		return
	}
	r.OmittedDetails++
	if outcome == "review" {
		// Scan each retained entry at most once and keep earlier reviews
		// when the report fills with review outcomes.
		for r.replaceBefore > 0 {
			r.replaceBefore--
			if r.Details[r.replaceBefore].Outcome != "review" {
				r.Details[r.replaceBefore] = detail
				return
			}
		}
	}
}

func (r *TermBindingReport) sortDetails() {
	slices.SortFunc(r.Details, func(a, b TermBindingDetail) int {
		if order := compareBindingKeys(wxrTermKey{a.Domain, a.Slug}, wxrTermKey{b.Domain, b.Slug}); order != 0 {
			return order
		}
		if order := cmp.Compare(a.Outcome, b.Outcome); order != 0 {
			return order
		}
		return cmp.Compare(a.Reason, b.Reason)
	})
}
