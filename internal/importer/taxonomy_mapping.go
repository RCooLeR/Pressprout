package importer

import (
	"bytes"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// TaxonomyMapping binds exact WordPress term slugs to stable destination
// identities. An explicit locale enables assignment import for that language.
type TaxonomyMapping struct {
	Kind    string                          `json:"kind"`
	Locales map[string]map[string]uuid.UUID `json:"locales"`
}

func validateTaxonomyMappings(mappings map[string]TaxonomyMapping) error {
	for domain, m := range mappings {
		if !mappingKey.MatchString(domain) || (m.Kind != "category" && m.Kind != "tag") || len(m.Locales) == 0 {
			return errors.New("taxonomy binding needs a source taxonomy, destination category or tag, and locales")
		}
		for locale, bindings := range m.Locales {
			if locale == "" || canonicalLocale(locale) != locale || bindings == nil {
				return errors.New("taxonomy bindings need a canonical destination locale and a slug map")
			}
			for slug, id := range bindings {
				if _, err := storage.NormalizeTaxonomySlug(slug); err != nil || id == uuid.Nil {
					return errors.New("taxonomy bindings need a valid source slug and a nonzero destination term UUID")
				}
			}
		}
	}
	return nil
}

type localizedTaxonomy struct {
	kind  string
	slugs map[string]uuid.UUID
}

// Index the existing slug maps once. Importing a post then costs one lookup
// per source assignment regardless of how many other taxonomies are mapped.
func indexTaxonomyLocales(mappings map[string]TaxonomyMapping) map[string]map[string]localizedTaxonomy {
	locales := make(map[string]map[string]localizedTaxonomy)
	for domain, m := range mappings {
		for locale, slugs := range m.Locales {
			if locales[locale] == nil {
				locales[locale] = make(map[string]localizedTaxonomy)
			}
			locales[locale][domain] = localizedTaxonomy{kind: m.Kind, slugs: slugs}
		}
	}
	return locales
}

// A locale missing from all bindings leaves its previous assignments alone.
// Once enabled, all assignments from mapped taxonomies must reconcile before
// the article can advance. Several explicitly mapped slugs may share a term.
func mappedWordPressTerms(domains map[string]localizedTaxonomy, terms []term) ([]storage.WordPressTermTarget, int, error) {
	if domains == nil {
		return nil, 0, nil
	}
	targets := []storage.WordPressTermTarget{}
	seen := make(map[uuid.UUID]string)
	matched := 0
	for _, assignment := range terms {
		m, enabled := domains[assignment.Domain]
		if !enabled {
			continue
		}
		id := m.slugs[assignment.Key]
		if id == uuid.Nil || assignment.Untrusted {
			return nil, 0, errors.New("source term assignment has no verified binding for this locale")
		}
		matched++
		if kind := seen[id]; kind != "" {
			if kind != m.kind {
				return nil, 0, errors.New("one destination term is bound as both category and tag")
			}
			continue
		}
		if len(targets) == storage.MaxTermsPerRevision {
			return nil, 0, errors.New("article has too many distinct destination terms")
		}
		seen[id] = m.kind
		targets = append(targets, storage.WordPressTermTarget{TermID: id, Kind: m.kind})
	}
	slices.SortFunc(targets, func(a, b storage.WordPressTermTarget) int { return bytes.Compare(a.TermID[:], b.TermID[:]) })
	return targets, matched, nil
}
