package importer

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const taxonomySelectorFilter = `{"2":"category:gardens","5":"category:forests","9":"topic:café"}`

func TestACFPostTaxonomyBoundsAncestry(t *testing.T) {
	p, _ := taxonomySelectorImport(t, "relationship", "")
	evidence := p.taxonomies
	for i := 1; i <= maxTermAncestryDepth+1; i++ {
		definition := wxrTermDefinition{ID: int64(i), Domain: "category", Slug: fmt.Sprint(i)}
		if i > 1 {
			definition.Parent = fmt.Sprint(i - 1)
		}
		if err := evidence.addDefinition(definition); err != nil {
			t.Fatal(err)
		}
	}
	evidence.addAssignments(1, []term{{Domain: "category", Key: fmt.Sprint(maxTermAncestryDepth)}})
	evidence.addAssignments(2, []term{{Domain: "category", Key: fmt.Sprint(maxTermAncestryDepth + 1)}})
	evidence.finalize()
	ancestor := postTaxonomyFilter{"category": {"1": true}}
	if !evidence.matches(1, ancestor, true) || evidence.matches(2, ancestor, true) {
		t.Fatal("hierarchy did not enforce the depth limit on descendant matches")
	}
}

func TestACFPostTaxonomySourceEvidence(t *testing.T) {
	const definitions = `<wp:category><wp:term_id>101</wp:term_id><wp:category_nicename>gardens</wp:category_nicename><wp:cat_name>Gardens</wp:cat_name></wp:category>
		<wp:category><wp:term_id>102</wp:term_id><wp:category_nicename>roses</wp:category_nicename><wp:category_parent>gardens</wp:category_parent></wp:category>
		<wp:term><wp:term_id>201</wp:term_id><wp:term_taxonomy>topic</wp:term_taxonomy><wp:term_slug>caf%C3%A9</wp:term_slug></wp:term>
		<wp:term><wp:term_id>202</wp:term_id><wp:term_taxonomy>topic</wp:term_taxonomy><wp:term_slug>espresso</wp:term_slug><wp:term_parent>caf%c3%a9</wp:term_parent></wp:term>`
	const category = `<category domain="category" nicename="roses">Roses</category>`
	const topic = `<category domain="topic" nicename="espresso">Espresso</category>`
	cases := []struct {
		name, defs, terms string
		wantAll, wantAny  bool
	}{
		{"descendants in two taxonomies", definitions, category + topic, true, true},
		{"equivalent category definition", definitions + `<wp:term><wp:term_id>102</wp:term_id><wp:term_taxonomy>category</wp:term_taxonomy><wp:term_slug>roses</wp:term_slug><wp:term_parent>gardens</wp:term_parent></wp:term>`, category + topic, true, true},
		{"category match only", definitions, category, false, true},
		{"topic match only", definitions, topic, false, true},
		{"no channel definitions", "", `<category domain="category" nicename="forests"/><category domain="topic" nicename="caf%c3%a9"/>`, true, true},
		{"missing ancestor definition", strings.ReplaceAll(definitions, ">gardens</wp:category_nicename>", ">missing</wp:category_nicename>"), category, false, false},
		{"cross-taxonomy slug", definitions, `<category domain="other" nicename="gardens"/>`, false, false},
		{"foreign element", definitions, `<f:category xmlns:f="urn:foreign" domain="category" nicename="forests"/>`, false, false},
		{"foreign attribute", definitions, `<category xmlns:f="urn:foreign" f:domain="category" nicename="forests"/>`, false, false},
		{"conflicting parent", definitions + `<wp:category><wp:category_nicename>roses</wp:category_nicename><wp:category_parent>forests</wp:category_parent></wp:category>`, category, false, false},
		{"conflicting ID across taxonomies", definitions + `<wp:tag><wp:term_id>102</wp:term_id><wp:tag_slug>unknown</wp:tag_slug></wp:tag>`, category, false, false},
		{"cyclic ancestry", strings.ReplaceAll(definitions, "</wp:cat_name>", "</wp:cat_name><wp:category_parent>roses</wp:category_parent>"), category, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, field := taxonomySelectorImport(t, "post_object", "")
			wxr := taxonomySelectorWXR(tc.defs, tc.terms)
			if err := taxonomySelectorPreflight(t, p, wxr); err != nil {
				t.Fatal(err)
			}
			var targets []storage.WordPressPostTarget
			resolver := p.resolver(mappingRoute{kind: "post"}, &targets)
			check := func(kind string, want bool) {
				t.Helper()
				field.Type = kind
				id, err := resolver(field, "2")
				if want && (err != nil || id != storage.WordPressContentID(p.site, p.mapping.SourceKey, 2)) ||
					!want && !errors.Is(err, errACFPostTaxonomyMismatch) {
					t.Fatalf("%s match = %v, %v; expected %v", kind, id, err, want)
				}
			}
			check("post_object", tc.wantAll)
			check("relationship", tc.wantAny)
		})
	}
}

func TestACFPostTaxonomyExplicitMapping(t *testing.T) {
	const assignments = `<category domain="category" nicename="forests"/><category domain="topic" nicename="café"/>`
	for _, tc := range []struct {
		name, raw, terms, replacement string
		wantErr                       error
	}{
		{"explicit native selection with WXR evidence", "2", assignments, "", nil},
		{"exact native mapping cannot bypass filter", "2", "", "", errACFPostTaxonomyMismatch},
		{"exact mapping with absent source", "999", assignments, "", errACFPostTaxonomyMismatch},
		{"external selection with no evidence", "remote", assignments, "", errACFPostTaxonomyMismatch},
		{"password protection", "2", assignments, "<wp:post_password>protected</wp:post_password>", errACFPostObjectUnmapped},
		{"actual WXR status differs from mapping", "2", assignments, "", errACFPostObjectUnmapped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, field := taxonomySelectorImport(t, "post_object", tc.raw)
			wxr := taxonomySelectorWXR("", tc.terms+tc.replacement)
			if tc.name == "actual WXR status differs from mapping" {
				wxr = strings.Replace(wxr, ">draft</wp:status>", ">private</wp:status>", 1)
			}
			if err := taxonomySelectorPreflight(t, p, wxr); err != nil {
				t.Fatal(err)
			}
			var targets []storage.WordPressPostTarget
			id, err := p.resolver(mappingRoute{kind: "post"}, &targets)(field, tc.raw)
			if !errors.Is(err, tc.wantErr) ||
				tc.wantErr == nil && (id != p.mapping.PostObjects[field.Key][tc.raw].ContentID || len(targets) != 1) ||
				tc.wantErr != nil && len(targets) != 0 {
				t.Fatalf("unexpected mapped target %v: %v", id, err)
			}
		})
	}
}

func TestACFPostTaxonomyMismatchReport(t *testing.T) {
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
	destination := storage.TypeDefinition{SiteID: opts.SiteID, TypeID: uuid.New(), Namespace: "test", Key: "post", Label: "Post"}
	const acf = `{"key":"group_related","fields":[{"key":"field_related","name":"related","type":"post_object","taxonomy":["category:gardens"]}]}`
	compiled, err := CompileACFWithOptions(strings.NewReader(acf), destination, ACFCompileOptions{MapPostObjects: true})
	if err != nil {
		t.Fatal(err)
	}
	target := &nestedFixtureTarget{fakeTarget: fakeTarget{items: make(map[int64]storage.WordPressImportInput)}, definition: compiled.Definition}
	mapping := Mapping{SourceKey: "taxonomy-mismatch", Types: map[string]TypeMapping{"post": {
		TypeID: destination.TypeID, Locale: "en", Fields: compiled.Fields,
	}}}
	const conflictID = maxReportDetails + 2
	items := make([]postObjectFixtureItem, conflictID)
	for i := range items {
		items[i] = postObjectFixtureItem{id: int64(i + 1), status: "draft"}
	}
	items[conflictID-1].target = "1"
	wxr := postObjectFixtureWXR(items...)
	wxr = strings.Replace(wxr, "</item>", `<category domain="category" nicename="forests"/></item>`, 1)
	report, err := Apply(t.Context(), target, strings.NewReader(wxr), strings.NewReader(acf), mapping, opts)
	if !errors.Is(err, ErrUnreconciled) || !report.Complete || report.Outcomes["created"] != conflictID-1 ||
		report.Outcomes["conflict"] != 1 || report.OmittedDetails != 2 || len(report.Details) != maxReportDetails ||
		report.Inventory.Unsupported["acf_post_taxonomy_mismatch"] != 1 || report.Inventory.Unsupported["acf_unresolved_post_objects"] != 1 {
		t.Fatalf("unexpected taxonomy mismatch report: %v, omitted %d, error %v", report.Outcomes, report.OmittedDetails, err)
	}
	last := report.Details[len(report.Details)-1]
	if last.ExternalID != conflictID || last.Outcome != "conflict" || last.Reason != errACFPostTaxonomyMismatch.Error() {
		t.Fatalf("late taxonomy mismatch reason missing from report: %+v", last)
	}
}

func taxonomySelectorImport(t *testing.T, kind, explicit string) (*postObjectImport, acfField) {
	t.Helper()
	site, typeID := uuid.New(), uuid.New()
	field := acfField{Key: "field_related", Type: kind, Taxonomy: []byte(taxonomySelectorFilter)}
	mapping := Mapping{SourceKey: "taxonomy-source", Types: map[string]TypeMapping{"post": {
		TypeID: typeID, Locale: "en", Fields: map[string]FieldMapping{field.Key: {PostObject: true}},
	}}}
	if explicit != "" {
		mapping.PostObjects = map[string]map[string]PostObjectMapping{field.Key: {
			explicit: {ContentID: uuid.New(), TypeID: typeID, PostType: "post", PostStatus: "draft"},
		}}
	}
	p, err := newPostObjectImport(t.Context(), new(postObjectLookupFixture), site, mapping, map[mappingRoute]acfDefinitions{{kind: "post"}: {field.Key: {field}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p, field
}

func taxonomySelectorWXR(definitions, assignments string) string {
	wxr := postObjectFixtureWXR(postObjectFixtureItem{2, "draft", ""})
	return strings.Replace(wxr, "</item></channel>", assignments+"</item>"+definitions+"</channel>", 1)
}

func taxonomySelectorPreflight(t *testing.T, p *postObjectImport, wxr string) error {
	t.Helper()
	run := wordpressRun{mapping: p.mapping, report: &Report{Inventory: newInventory()}, relations: p, index: p.index}
	return run.preflight(t.Context(), strings.NewReader(wxr))
}
