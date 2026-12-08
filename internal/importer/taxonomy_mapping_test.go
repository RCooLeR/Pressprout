package importer

import (
	"slices"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestMappedWordPressTerms(t *testing.T) {
	first, second := uuid.UUID{1}, uuid.UUID{2}
	mapping := map[string]TaxonomyMapping{
		"category": {Kind: "category", Locales: map[string]map[string]uuid.UUID{"en": {"birds": second, "aves": second}}},
		"post_tag": {Kind: "tag", Locales: map[string]map[string]uuid.UUID{"en": {"blue": first, "collision": second}}},
	}
	if err := validateTaxonomyMappings(mapping); err != nil {
		t.Fatal(err)
	}
	locales := indexTaxonomyLocales(mapping)
	terms := []term{{Domain: "category", Key: "birds"}, {Domain: "category", Key: "aves"}, {Domain: "country", Key: "fr"}, {Domain: "post_tag", Key: "blue"}}
	targets, matched, err := mappedWordPressTerms(locales["en"], terms)
	if err != nil || matched != 3 || !slices.Equal(targets, []storage.WordPressTermTarget{{TermID: first, Kind: "tag"}, {TermID: second, Kind: "category"}}) {
		t.Fatalf("aliases or source ordering changed the result: %v, %d, %v", targets, matched, err)
	}
	if targets, _, err = mappedWordPressTerms(locales["uk"], terms); err != nil || targets != nil {
		t.Fatal("unmanaged locale should preserve the current selection")
	}
	if targets, _, err = mappedWordPressTerms(locales["en"], nil); err != nil || targets == nil || len(targets) != 0 {
		t.Fatal("empty managed selection should clear earlier assignments")
	}
	for _, extra := range []term{{Domain: "post_tag", Key: "missing"}, {Domain: "category", Key: "birds", Untrusted: true}, {Domain: "post_tag", Key: "collision"}} {
		if _, _, err := mappedWordPressTerms(locales["en"], append(terms, extra)); err == nil {
			t.Fatalf("ambiguous or unverified assignment accepted: %+v", extra)
		}
	}
}

func TestMappedWordPressTermLimit(t *testing.T) {
	var terms []term
	slugs := map[string]uuid.UUID{}
	domains := map[string]localizedTaxonomy{"post_tag": {kind: "tag", slugs: slugs}}
	for n := range storage.MaxTermsPerRevision + 1 {
		key := strconv.Itoa(n)
		slugs[key] = uuid.UUID{byte(n + 1)}
		terms = append(terms, term{Domain: "post_tag", Key: key})
	}
	if _, _, err := mappedWordPressTerms(domains, terms[:storage.MaxTermsPerRevision]); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mappedWordPressTerms(domains, terms); err == nil {
		t.Fatal("per-revision term bound was bypassed")
	}
}
