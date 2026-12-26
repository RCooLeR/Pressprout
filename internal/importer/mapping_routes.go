package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"

	"github.com/google/uuid"
)

type mappingRoute struct {
	kind, template string
}

func typeRoute(kind string, target TypeMapping) mappingRoute {
	route := mappingRoute{kind: kind}
	if target.ACFScreen != nil {
		route.template = target.ACFScreen.PostTemplate
	}
	return route
}

func (m Mapping) routes() iter.Seq2[mappingRoute, TypeMapping] {
	return func(yield func(mappingRoute, TypeMapping) bool) {
		for _, kind := range slices.Sorted(maps.Keys(m.Types)) {
			target := m.Types[kind]
			if !yield(typeRoute(kind, target), target) {
				return
			}
		}
		for _, kind := range slices.Sorted(maps.Keys(m.TemplateTypes)) {
			for _, template := range slices.Sorted(maps.Keys(m.TemplateTypes[kind])) {
				if !yield(mappingRoute{kind, template}, m.TemplateTypes[kind][template]) {
					return
				}
			}
		}
	}
}

// selectRoute distinguishes an unmapped post type (empty kind), a known type
// outside the selected screens (matched=false), and malformed template data
// (err). Only a match can supply a destination for a new article.
func (m Mapping) selectRoute(item sourceItem) (mappingRoute, TypeMapping, bool, error) {
	kind := item.Type
	base, hasBase := m.Types[kind]
	named := m.TemplateTypes[kind]
	route := typeRoute(kind, base)
	if len(named) == 0 {
		if !hasBase {
			return mappingRoute{}, TypeMapping{}, false, nil
		}
		matched, err := matchesItemACFScreen(item, base.ACFScreen)
		return route, base, matched, err
	}

	template, err := itemWordPressTemplate(item)
	if err == nil {
		if target, ok := named[template]; ok {
			return mappingRoute{kind, template}, target, true, nil
		}
		if hasBase && (route.template == "" || route.template == template) {
			return route, base, true, nil
		}
	}
	if hasBase && route.template == "" {
		return route, base, false, err
	}
	// A singleton can report its own exclusions. Otherwise an exclusion
	// with no fallback belongs to the source type.
	if !hasBase && len(named) == 1 {
		for template, target := range named {
			return mappingRoute{kind, template}, target, false, err
		}
	}
	return mappingRoute{kind: kind}, TypeMapping{}, false, err
}

func validateMappingRoutes(m Mapping) error {
	for _, kind := range slices.Sorted(maps.Keys(m.TemplateTypes)) {
		named := m.TemplateTypes[kind]
		if len(named) == 0 {
			return fmt.Errorf("template_types for %q requires at least one template", kind)
		}
		if screen := m.Types[kind].ACFScreen; screen != nil {
			if screen.NoPostTemplates {
				return fmt.Errorf("mapping for %q without a template registry cannot include named templates", kind)
			}
			if _, duplicate := named[screen.PostTemplate]; duplicate {
				return fmt.Errorf("duplicate template mapping for %q at %q", kind, screen.PostTemplate)
			}
		}
		for _, template := range slices.Sorted(maps.Keys(named)) {
			screen := named[template].ACFScreen
			if !validWordPressPostTemplate(template) || screen == nil || screen.PostTemplate != template {
				return fmt.Errorf("template mapping for %q at %q must match its ACF screen", kind, template)
			}
		}
	}
	for route, target := range m.routes() {
		if !mappingKey.MatchString(route.kind) || !articleType(route.kind) || target.TypeID == uuid.Nil || canonicalLocale(target.Locale) == "" {
			return fmt.Errorf("invalid type or locale mapping for %q", route.kind)
		}
		if !validMappingGardenRef(target.Garden) {
			return fmt.Errorf("invalid destination garden %q for %q", target.Garden, route.kind)
		}
		if err := validateMappingACFScreen(route.kind, target.ACFScreen); err != nil {
			return fmt.Errorf("invalid mapping for %q: %w", route.kind, err)
		}
	}
	return nil
}

// CombineWordPressMappings combines independently prepared mappings for the
// same source. Two inputs cannot claim the same source route.
func CombineWordPressMappings(mappings ...Mapping) (Mapping, error) {
	if len(mappings) == 0 {
		return Mapping{}, errors.New("at least one WordPress mapping is required")
	}
	result := Mapping{SourceKey: mappings[0].SourceKey, Types: make(map[string]TypeMapping)}
	routes := make(map[mappingRoute]TypeMapping)
	legacy := make(map[mappingRoute]bool)
	routeCounts := make(map[string]int)
	for _, input := range mappings {
		if err := validateWordPressMapping(input); err != nil {
			return Mapping{}, err
		}
		if input.SourceKey != result.SourceKey {
			return Mapping{}, errors.New("WordPress mappings must use the same source_key")
		}
		if err := mergeMappingText(&result.Garden, input.Garden); err != nil {
			return Mapping{}, fmt.Errorf("conflicting garden values: %w", err)
		}
		if err := mergeMappingText(&result.SEOProvider, input.SEOProvider); err != nil {
			return Mapping{}, fmt.Errorf("conflicting seo_provider values: %w", err)
		}
		result.ConvertLists = result.ConvertLists || input.ConvertLists
		for kind, target := range input.Types {
			legacy[typeRoute(kind, target)] = true
		}
		for route, target := range input.routes() {
			if _, exists := routes[route]; exists {
				return Mapping{}, fmt.Errorf("duplicate type mapping for %q at template %q", route.kind, route.template)
			}
			routes[route] = target
			routeCounts[route.kind]++
		}
		if err := mergeMappingBindings(&result, input); err != nil {
			return Mapping{}, err
		}
	}
	for route, target := range routes {
		if route.template == "" || (legacy[route] && routeCounts[route.kind] == 1) {
			result.Types[route.kind] = target
			continue
		}
		if result.TemplateTypes == nil {
			result.TemplateTypes = make(map[string]map[string]TypeMapping)
		}
		if result.TemplateTypes[route.kind] == nil {
			result.TemplateTypes[route.kind] = make(map[string]TypeMapping)
		}
		result.TemplateTypes[route.kind][route.template] = target
	}
	if err := validateWordPressMapping(result); err != nil {
		return Mapping{}, err
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return Mapping{}, fmt.Errorf("encode combined WordPress mapping: %w", err)
	}
	if len(raw) > MaxWordPressMappingBytes {
		return Mapping{}, errors.New("combined WordPress mapping exceeds size limit")
	}
	return result, nil
}

func mergeMappingBindings(result *Mapping, input Mapping) error {
	for _, id := range slices.Sorted(maps.Keys(input.Items)) {
		entry := result.Items[id]
		incoming := input.Items[id]
		if err := mergeMappingText(&entry.Locale, incoming.Locale); err != nil {
			return fmt.Errorf("conflicting locale for item %q: %w", id, err)
		}
		if err := mergeMappingText(&entry.Garden, incoming.Garden); err != nil {
			return fmt.Errorf("conflicting garden for item %q: %w", id, err)
		}
		if err := mergeMappingText(&entry.Group, incoming.Group); err != nil {
			return fmt.Errorf("conflicting translation_group for item %q: %w", id, err)
		}
		if err := mergeMappingText(&entry.PublishPath, incoming.PublishPath); err != nil {
			return fmt.Errorf("conflicting publish_path for item %q: %w", id, err)
		}
		putMappingEntry(&result.Items, id, entry)
	}
	if err := mergeMappingEntries(&result.Attachments, input.Attachments); err != nil {
		return fmt.Errorf("conflicting attachments: %w", err)
	}
	// An explicitly empty authors object enables ownership reconciliation.
	// With no matching entry the article must be held for review.
	if input.Authors != nil && result.Authors == nil {
		result.Authors = make(WordPressAuthorMappings)
	}
	if err := mergeMappingEntries(&result.Authors, input.Authors); err != nil {
		return fmt.Errorf("conflicting authors: %w", err)
	}
	for _, field := range slices.Sorted(maps.Keys(input.PostObjects)) {
		entries := result.PostObjects[field]
		if err := mergeMappingEntries(&entries, input.PostObjects[field]); err != nil {
			return fmt.Errorf("conflicting post_objects for field %q: %w", field, err)
		}
		putMappingEntry(&result.PostObjects, field, entries)
	}
	for _, domain := range slices.Sorted(maps.Keys(input.Taxonomies)) {
		taxonomy := result.Taxonomies[domain]
		incoming := input.Taxonomies[domain]
		if err := mergeMappingText(&taxonomy.Kind, incoming.Kind); err != nil {
			return fmt.Errorf("conflicting taxonomy kind for %q: %w", domain, err)
		}
		for _, locale := range slices.Sorted(maps.Keys(incoming.Locales)) {
			slugs := taxonomy.Locales[locale]
			if slugs == nil {
				slugs = make(map[string]uuid.UUID)
			}
			if err := mergeMappingEntries(&slugs, incoming.Locales[locale]); err != nil {
				return fmt.Errorf("conflicting taxonomy %q bindings for locale %q: %w", domain, locale, err)
			}
			putMappingEntry(&taxonomy.Locales, locale, slugs)
		}
		putMappingEntry(&result.Taxonomies, domain, taxonomy)
	}
	return nil
}

func mergeMappingText(value *string, incoming string) error {
	if incoming == "" {
		return nil
	}
	if *value != "" && *value != incoming {
		return errors.New("both mappings specify different values")
	}
	*value = incoming
	return nil
}

func mergeMappingEntries[M ~map[string]V, V comparable](entries *M, incoming M) error {
	for _, key := range slices.Sorted(maps.Keys(incoming)) {
		value := incoming[key]
		if existing, ok := (*entries)[key]; ok && existing != value {
			return fmt.Errorf("different values for %q", key)
		}
		putMappingEntry(entries, key, value)
	}
	return nil
}

func putMappingEntry[M ~map[string]V, V any](entries *M, key string, value V) {
	if *entries == nil {
		*entries = make(M)
	}
	(*entries)[key] = value
}
