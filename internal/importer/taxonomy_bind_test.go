package importer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type termBindingStore struct {
	terms   map[wxrTermKey]storage.TaxonomyTerm
	aliases map[wxrTermKey]bool
	lookups int
	writes  int
	failAt  int
}

func (s *termBindingStore) LookupWordPressTerms(_ context.Context, _ uuid.UUID, _, kind string, slugs []string) (storage.WordPressTermMatches, error) {
	s.lookups++
	found := storage.WordPressTermMatches{Canonical: make(map[string]storage.TaxonomyTerm), HistoricalAliases: make(map[string]bool)}
	for _, slug := range slugs {
		key := wxrTermKey{kind, slug}
		if term, exists := s.terms[key]; exists {
			found.Canonical[slug] = term
		}
		if s.aliases[key] {
			found.HistoricalAliases[slug] = true
		}
	}
	return found, nil
}

func (s *termBindingStore) LookupWordPressTermKinds(_ context.Context, _ uuid.UUID, locale string, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	found := make(map[uuid.UUID]string)
	for key, term := range s.terms {
		if term.Locale == locale {
			for _, id := range ids {
				if term.ID == id {
					found[id] = key.domain
				}
			}
		}
	}
	return found, nil
}

func (s *termBindingStore) EnsureWordPressTerm(_ context.Context, in storage.TaxonomyTermInput) (storage.TaxonomyTerm, bool, error) {
	s.writes++
	if s.failAt == s.writes {
		return storage.TaxonomyTerm{}, false, storage.ErrConflict
	}
	key := wxrTermKey{in.Kind, in.Slug}
	if term, exists := s.terms[key]; exists {
		if term.Label != in.Label {
			return storage.TaxonomyTerm{}, false, storage.ErrConflict
		}
		return term, false, nil
	}
	term := storage.TaxonomyTerm{ID: uuid.New(), Kind: in.Kind, Locale: in.Locale, Label: in.Label, Slug: in.Slug}
	s.terms[key] = term
	return term, true, nil
}

func testBindingItem(id int, kind, status, assignments string) string {
	return "<item><wp:post_id>" + strconv.Itoa(id) + "</wp:post_id><wp:post_type>" + kind +
		"</wp:post_type><wp:status>" + status + "</wp:status>" + assignments + "</item>"
}

func testBindingExport(elements ...string) *strings.Reader {
	return strings.NewReader(`<rss xmlns:wp="http://wordpress.org/export/1.2/"><channel><wp:wxr_version>1.2</wp:wxr_version>` +
		strings.Join(elements, "") + "</channel></rss>")
}

func testTermDefinition(kind, id, slug, label, parent string) string {
	return "<wp:term><wp:term_id>" + id + "</wp:term_id><wp:term_taxonomy>" + kind + "</wp:term_taxonomy><wp:term_slug>" +
		slug + "</wp:term_slug><wp:term_name>" + label + "</wp:term_name><wp:term_parent>" + parent + "</wp:term_parent></wp:term>"
}

func TestBindWordPressTermsPlanAndRetry(t *testing.T) {
	site, manual, existing := uuid.New(), uuid.New(), uuid.New()
	mapping := Mapping{SourceKey: "wp", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}},
		Items: map[string]ItemMapping{"2": {Locale: "en-GB"}, "5": {Locale: "en"}},
		Taxonomies: map[string]TaxonomyMapping{"topic": {Kind: "tag", Locales: map[string]map[string]uuid.UUID{
			"en": {"manual": manual}, "uk": {"manual": uuid.New()},
		}}}}
	export := func() *strings.Reader {
		return testBindingExport(
			testBindingItem(1, "post", "publish", `<category domain="category" nicename="news">News</category>
				<category domain="post_tag" nicename="tea">Tea</category><category domain="post_tag" nicename="craft">Craft</category>
				<category domain="topic" nicename="manual">Operator selection</category><category domain="other" nicename="ignored">Other</category>`),
			testBindingItem(2, "post", "draft", `<category domain="post_tag" nicename="english">UK</category>`),
			testBindingItem(3, "post", "trash", `<category domain="post_tag" nicename="deleted">Deleted</category>`),
			testBindingItem(4, "page", "draft", `<category domain="post_tag" nicename="page">Page</category>`),
			testBindingItem(5, "post", "pending", `<category domain="category" nicename="news">News</category>`),
			`<wp:category><wp:term_id>19</wp:term_id><wp:category_nicename>news</wp:category_nicename><wp:category_parent></wp:category_parent><wp:cat_name>News</wp:cat_name></wp:category>`,
			testTermDefinition("category", "19", "news", "News", ""),
		)
	}
	store := &termBindingStore{terms: map[wxrTermKey]storage.TaxonomyTerm{
		{"category", "news"}:      {ID: existing, Kind: "category", Locale: "en", Label: "News", Slug: "news"},
		{"tag", "manual-renamed"}: {ID: manual, Kind: "tag", Locale: "en", Label: "Different manual label", Slug: "manual-renamed"},
	}}
	bind := func(create bool) (Mapping, TermBindingReport, error) {
		return BindWordPressTerms(t.Context(), store, export(), mapping, site, "en", create, false)
	}
	if got, report, err := bind(false); err != nil || report.Ready || got.Types != nil || report.Counts["missing"] != 2 ||
		report.Counts["existing"] != 1 || report.Counts["explicit"] != 1 || store.writes != 0 || store.lookups != 2 {
		t.Fatalf("dry run returned %+v, %v, writes=%d lookups=%d", report, err, store.writes, store.lookups)
	}
	store.failAt = 2
	if got, report, err := bind(true); !errors.Is(err, ErrUnreconciled) || report.Ready || got.Types != nil || report.Counts["created"] != 1 {
		t.Fatalf("concurrent conflict returned %+v, %v", report, err)
	}
	got, report, err := bind(true)
	if err != nil || !report.Ready || report.Counts["created"] != 1 || report.Counts["existing"] != 2 || len(got.Taxonomies) != 3 {
		t.Fatalf("retry returned %+v, %v", report, err)
	}
	gotTags := got.Taxonomies["post_tag"].Locales["en"]
	if len(gotTags) != 2 || gotTags["tea"] == uuid.Nil || gotTags["craft"] == uuid.Nil ||
		got.Taxonomies["category"].Locales["en"]["news"] != existing || got.Taxonomies["topic"].Locales["uk"]["manual"] != mapping.Taxonomies["topic"].Locales["uk"]["manual"] ||
		got.Taxonomies["topic"].Locales["en"]["manual"] != manual || len(mapping.Taxonomies) != 1 {
		t.Fatalf("binding output changed input or selected the wrong terms: %+v", got.Taxonomies)
	}
	if _, report, err := bind(true); err != nil || !report.Ready || report.Counts["created"] != 0 || store.writes != 3 {
		t.Fatalf("completed retry wrote unexpected terms: %+v, %v, writes=%d", report, err, store.writes)
	}
}

func TestBindWordPressTermsReviewsHistoricalAliasBeforeCreation(t *testing.T) {
	owner := uuid.New()
	store := &termBindingStore{
		terms:   map[wxrTermKey]storage.TaxonomyTerm{{"tag", "renamed"}: {ID: owner, Kind: "tag", Locale: "en", Label: "Same label"}},
		aliases: map[wxrTermKey]bool{{"tag", "old"}: true},
	}
	mapping := Mapping{SourceKey: "wp", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}}}
	bind := func(create bool) (Mapping, TermBindingReport, error) {
		export := testBindingExport(testBindingItem(1, "post", "publish",
			`<category domain="post_tag" nicename="old">Same label</category><category domain="post_tag" nicename="new">New</category>`))
		return BindWordPressTerms(t.Context(), store, export, mapping, uuid.New(), "en", create, false)
	}
	for _, create := range []bool{false, true} {
		out, report, err := bind(create)
		if !errors.Is(err, ErrUnreconciled) || out.Taxonomies != nil || report.Ready || store.writes != 0 ||
			report.Counts["review"] != 1 || report.Counts["missing"] != 1 ||
			!slices.ContainsFunc(report.Details, func(item TermBindingDetail) bool {
				return item.Slug == "old" && item.Outcome == "review" && strings.Contains(item.Reason, "reserved as a historical alias")
			}) {
			t.Fatalf("historical alias create=%t returned %+v, %v, writes=%d", create, report, err, store.writes)
		}
	}
	mapping.Taxonomies = map[string]TaxonomyMapping{"post_tag": {Kind: "tag", Locales: map[string]map[string]uuid.UUID{"en": {"old": owner}}}}
	out, report, err := bind(true)
	if err != nil || !report.Ready || report.Counts["explicit"] != 1 || report.Counts["created"] != 1 ||
		out.Taxonomies["post_tag"].Locales["en"]["old"] != owner || store.writes != 1 {
		t.Fatalf("valid explicit binding did not survive rename: %+v, %v, writes=%d", report, err, store.writes)
	}
}

func TestBindWordPressTermsReviewsEvidenceBeforeCreating(t *testing.T) {
	const (
		child = `<category domain="category" nicename="child">Child</category>`
		tag   = `<category domain="post_tag" nicename="other">Other</category>`
	)
	site := uuid.New()
	mapping := Mapping{SourceKey: "wp", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}}}
	for _, tt := range []struct {
		name, assignments, definitions string
		flatten                        bool
		destinationConflict            bool
		reason                         string
	}{
		{name: "unknown hierarchy", assignments: child, reason: "--flatten-categories"},
		{name: "parent", assignments: child, definitions: testTermDefinition("category", "1", "child", "Child", "root"), reason: "--flatten-categories"},
		{name: "cycle", assignments: child, definitions: testTermDefinition("category", "1", "child", "Child", "child"), flatten: true, reason: "cyclic"},
		{name: "canonical duplicate", assignments: child, definitions: testTermDefinition("category", "1", "child", "Child", "") +
			testTermDefinition("category", "2", "%63hild", "Child", ""), reason: "ambiguous"},
		{name: "destination collision", assignments: tag + `<category domain="post_tag" nicename="%6Fther">Other</category>`, reason: "normalize"},
		{name: "definition label conflict", assignments: child, definitions: testTermDefinition("category", "1", "child", "Different", ""), reason: "labels differ"},
		{name: "assignment label conflict", assignments: child + `<category domain="category" nicename="child">Different</category>`, reason: "inconsistent labels"},
		{name: "guarded assignment", assignments: `<category domain="category" nicename="child" nicename="other">Child</category>`, reason: "malformed taxonomy assignment"},
		{name: "destination label conflict", assignments: tag, destinationConflict: true, reason: "different label"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &termBindingStore{terms: make(map[wxrTermKey]storage.TaxonomyTerm)}
			if tt.destinationConflict {
				store.terms[wxrTermKey{"tag", "other"}] = storage.TaxonomyTerm{ID: uuid.New(), Label: "Different"}
			}
			export := testBindingExport(testBindingItem(1, "post", "draft", tt.assignments+`<category domain="post_tag" nicename="missing">Missing</category>`), tt.definitions)
			_, report, err := BindWordPressTerms(t.Context(), store, export, mapping, site, "en", true, tt.flatten)
			reasonFound := false
			for _, detail := range report.Details {
				reasonFound = reasonFound || detail.Outcome == "review" && strings.Contains(detail.Reason, tt.reason)
			}
			if !errors.Is(err, ErrUnreconciled) || report.Ready || !reasonFound || store.writes != 0 {
				t.Fatalf("ambiguous evidence did not stop registration: %+v, %v, writes=%d", report, err, store.writes)
			}
		})
	}
	for _, manual := range []bool{false, true} {
		store := &termBindingStore{terms: make(map[wxrTermKey]storage.TaxonomyTerm)}
		current := mapping
		if manual {
			id := uuid.New()
			current.Taxonomies = map[string]TaxonomyMapping{"category": {Kind: "category", Locales: map[string]map[string]uuid.UUID{"en": {"child": id}}}}
			store.terms[wxrTermKey{"category", "renamed"}] = storage.TaxonomyTerm{ID: id, Locale: "en"}
		}
		result, report, err := BindWordPressTerms(t.Context(), store, testBindingExport(testBindingItem(1, "post", "draft", child)), current, site, "en", true, !manual)
		if err != nil || !report.Ready || result.Taxonomies["category"].Locales["en"]["child"] == uuid.Nil || (store.writes == 0) != manual {
			t.Fatalf("approved hierarchy returned %+v, %v, writes=%d", report, err, store.writes)
		}
	}
}

func TestBindWordPressTermsVerifiesExplicitDestinations(t *testing.T) {
	for _, tt := range []struct{ locale, kind string }{{"uk", "tag"}, {"en", "category"}} {
		termID := uuid.New()
		store := &termBindingStore{terms: map[wxrTermKey]storage.TaxonomyTerm{
			{tt.kind, "renamed"}: {ID: termID, Locale: tt.locale, Label: "Different"},
		}}
		mapping := Mapping{SourceKey: "wp", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}},
			Taxonomies: map[string]TaxonomyMapping{"post_tag": {Kind: "tag", Locales: map[string]map[string]uuid.UUID{"en": {"manual": termID}}}}}
		export := testBindingExport(testBindingItem(1, "post", "draft",
			`<category domain="post_tag" nicename="manual">Manual</category><category domain="post_tag" nicename="new">New</category>`))
		if _, report, err := BindWordPressTerms(t.Context(), store, export, mapping, uuid.New(), "en", true, false); !errors.Is(err, ErrUnreconciled) ||
			report.Ready || report.Counts["review"] != 1 || store.writes != 0 {
			t.Fatalf("invalid explicit UUID returned %+v, %v, writes=%d", report, err, store.writes)
		}
	}
}

func TestBindWordPressTermsReportKeepsTrailingReview(t *testing.T) {
	store := &termBindingStore{terms: make(map[wxrTermKey]storage.TaxonomyTerm)}
	mapping := Mapping{SourceKey: "wp", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}}}
	items := []string{testBindingItem(1, "post", "draft", `<category domain="post_tag" nicename="duplicated" nicename="z-guard">Invalid</category>`)}
	for i := range maxReportDetails + 1 {
		slug := fmt.Sprintf("alpha-%04d", i)
		store.terms[wxrTermKey{"tag", slug}] = storage.TaxonomyTerm{ID: uuid.New(), Label: "Existing"}
		items = append(items, testBindingItem(i+2, "post", "draft", fmt.Sprintf(`<category domain="post_tag" nicename="%s">Existing</category>`, slug)))
	}
	const reviewSlug = "z-review"
	store.terms[wxrTermKey{"tag", reviewSlug}] = storage.TaxonomyTerm{ID: uuid.New(), Label: "Destination"}
	items = append(items, testBindingItem(len(items)+1, "post", "draft", fmt.Sprintf(`<category domain="post_tag" nicename="%s">Source</category>`, reviewSlug)))
	export := testBindingExport(items...)
	_, report, err := BindWordPressTerms(t.Context(), store, export, mapping, uuid.New(), "en", false, false)
	if !errors.Is(err, ErrUnreconciled) || len(report.Details) != maxReportDetails ||
		report.Counts["existing"] != maxReportDetails+1 || report.Counts["review"] != 2 || report.OmittedDetails != 3 {
		t.Fatalf("incorrect capped report: details=%d, counts=%v, omitted=%d, error=%v", len(report.Details), report.Counts, report.OmittedDetails, err)
	}
	last := report.Details[len(report.Details)-1]
	if last.Slug != reviewSlug || last.Outcome != "review" || !strings.Contains(last.Reason, "different label") {
		t.Fatalf("capped report lost actionable review: %+v", last)
	}
	if first := report.Details[0]; first.Slug != "alpha-0000" {
		t.Fatalf("returned report details are not sorted: %+v", first)
	}
}
