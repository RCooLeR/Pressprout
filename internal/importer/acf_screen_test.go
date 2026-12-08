package importer

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const screenTestJSON = `[
	{"key":"group_standard","location":[[{"param":"post_template","operator":"==","value":"default"}]],"fields":[{"key":"field_year","name":"year","type":"number"}]},
	{"key":"group_other","location":[[{"param":"post_template","operator":"==","value":"other.php"}]],"fields":[{"key":"field_year","name":"other","type":"text"},{"key":"field_other","name":"unrelated","type":"number"}]}
]`

func TestACFScreenUsesExactTemplateAndRegistryEvidence(t *testing.T) {
	const slug = "plugin:templates/landing.php"
	item := sourceItem{Meta: []metaEntry{{Key: "_wp_page_template", Value: slug}}}
	for _, tt := range []struct {
		screen ACFLocationContext
		want   bool
	}{
		{screen: ACFLocationContext{PostType: "post", PostTemplate: slug}, want: true},
		{screen: ACFLocationContext{PostType: "post", PostTemplate: "Plugin:templates/landing.php"}},
		{screen: ACFLocationContext{PostType: "post"}, want: true},
		{screen: ACFLocationContext{PostType: "post", NoPostTemplates: true}, want: true},
	} {
		if err := validateMappingACFScreen("post", &tt.screen); err != nil {
			t.Fatal(err)
		}
		if got, err := matchesItemACFScreen(item, &tt.screen); got != tt.want || err != nil {
			t.Fatalf("unexpected template match: %t (%v)", got, err)
		}
	}
}

type screenFixtureTarget struct {
	nestedFixtureTarget
	checkpoints map[int64]uuid.UUID
	lookups     int
}

type failingScreenBatchTarget struct {
	*fakeTarget
	batchSizes []int
}

func (f *failingScreenBatchTarget) WordPressImportItemTypes(_ context.Context, _ uuid.UUID, _ string, ids []int64) (map[int64]uuid.UUID, error) {
	f.batchSizes = append(f.batchSizes, len(ids))
	if len(f.batchSizes) == 2 {
		return nil, context.DeadlineExceeded
	}
	return nil, nil
}

func TestACFScreenCheckpointFailurePrecedesWrites(t *testing.T) {
	mapping := Mapping{SourceKey: "screens", Types: map[string]TypeMapping{
		"post": {TypeID: uuid.New(), Locale: "en", ACFScreen: &ACFLocationContext{PostType: "post", PostTemplate: "default"}},
	}}
	target := &failingScreenBatchTarget{fakeTarget: newFakeTarget(mapping)}
	// The first article is eligible. A failed lookup at the end of the WXR
	// must still abort before the first draft or media operation is committed.
	rows := []string{testBindingItem(1, "post", "publish", "")}
	for i := range storage.WordPressImportLookupBatch + 1 {
		rows = append(rows, testBindingItem(i+2, "post", "publish", menuMeta("_wp_page_template", "other.php")))
	}
	report, err := Apply(t.Context(), target, testBindingExport(rows...), strings.NewReader(screenTestJSON), mapping,
		Options{SiteID: uuid.New(), ActorID: uuid.New()})
	if !errors.Is(err, context.DeadlineExceeded) || report.Complete || len(target.items) != 0 ||
		!slices.Equal(target.batchSizes, []int{storage.WordPressImportLookupBatch, 1}) {
		t.Fatalf("unexpected preflight outcome: %v, complete=%v, writes=%d, batches=%v", err, report.Complete, len(target.items), target.batchSizes)
	}
}

func (f *screenFixtureTarget) WordPressImportItemTypes(_ context.Context, _ uuid.UUID, _ string, ids []int64) (map[int64]uuid.UUID, error) {
	f.lookups++
	known := make(map[int64]uuid.UUID)
	for _, id := range ids {
		if entry, ok := f.items[id]; ok {
			known[id] = entry.Draft.TypeID
		} else if kind, ok := f.checkpoints[id]; ok {
			known[id] = kind
		}
	}
	return known, nil
}

func TestApplyMatchedACFScreen(t *testing.T) {
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New(), HostID: uuid.New(), Publish: true}
	dest := storage.TypeDefinition{SiteID: opts.SiteID, TypeID: uuid.New(), Namespace: "test", Key: "page", Label: "Page"}
	screen := &ACFLocationContext{PostType: "post", PostTemplate: "default"}
	compiled, err := CompileACFWithOptions(strings.NewReader(screenTestJSON), dest, ACFCompileOptions{Screen: screen})
	if err != nil {
		t.Fatal(err)
	}
	mapping := Mapping{SourceKey: "screen-test", Types: map[string]TypeMapping{
		"post": {TypeID: dest.TypeID, Locale: "en", Fields: compiled.Fields, ACFScreen: screen},
	}, Items: map[string]ItemMapping{"1": {PublishPath: "/en/guide"}, "6": {PublishPath: "/en/excluded"}}}
	target := &screenFixtureTarget{
		nestedFixtureTarget: nestedFixtureTarget{fakeTarget: *newFakeTarget(mapping), definition: compiled.Definition},
		checkpoints:         map[int64]uuid.UUID{2: uuid.New()},
	}
	meta := func(template string) string { return menuMeta("_wp_page_template", template) }
	year := menuMeta("_year", "field_year") + menuMeta("year", "2026")
	wx := func(first string) *strings.Reader {
		return testBindingExport(
			testBindingItem(1, "post", "publish", first+year),
			testBindingItem(2, "post", "publish", meta("other.php")),
			testBindingItem(3, "post", "publish", meta("")+meta("default")),
			testBindingItem(4, "post", "publish", meta("other.php")+meta("default")),
			testBindingItem(5, "post", "publish", meta("bad\n.php")),
			testBindingItem(6, "post", "publish", meta("other.php")),
			testBindingItem(7, "post", "publish", `<wp:postmeta><wp:meta_key>_wp_page_template</wp:meta_key><wp:meta_value>other.php</wp:meta_value><wp:meta_value>default</wp:meta_value></wp:postmeta>`),
		)
	}
	report, err := Apply(t.Context(), target, wx(""), strings.NewReader(screenTestJSON), mapping, opts)
	if !errors.Is(err, ErrUnreconciled) || !report.Complete || report.Outcomes["created"] != 2 ||
		report.Outcomes["skipped"] != 1 || report.Outcomes["conflict"] != 1 || report.Outcomes["rejected"] != 3 || target.lookups != 1 {
		t.Fatalf("unexpected screen results: %+v (%v)", report, err)
	}
	first := target.items[1]
	if len(target.items) != 2 || first.PublishPath != "/en/guide" || len(first.Draft.Values) != 1 ||
		first.Draft.Values[0].Kind != "decimal" || first.Draft.Values[0].Decimal == nil || *first.Draft.Values[0].Decimal != "2026" {
		t.Fatalf("screen applied the wrong source definitions or wrote excluded items: %+v", target.items)
	}
	delete(mapping.Items, "1")
	report, err = Apply(t.Context(), target, wx(meta("other.php")), strings.NewReader(screenTestJSON), mapping, opts)
	if !errors.Is(err, ErrUnreconciled) || report.Outcomes["conflict"] != 2 || report.Outcomes["unchanged"] != 1 ||
		!strings.Contains(report.Details[0].Reason, "prior import") || target.items[1].PublishPath != "/en/guide" {
		t.Fatalf("scope change did not surface an existing publication: %+v (%v)", report, err)
	}
	post := mapping.Types["post"]
	post.Fields = map[string]FieldMapping{"field_other": compiled.Fields["field_year"]}
	mapping.Types["post"] = post
	for _, acf := range []io.Reader{nil, strings.NewReader(screenTestJSON)} {
		report, err = Apply(t.Context(), target, wx(""), acf, mapping, opts)
		if err == nil || report.Complete {
			t.Fatalf("accepted scoped fields without the matched definitions: %+v", report)
		}
	}
}

func (f *screenFixtureTarget) VerifyWordPressPostTargets(context.Context, uuid.UUID, []storage.WordPressPostTarget) error {
	return nil
}

func TestACFScreenRestrictsPostObjectEvidence(t *testing.T) {
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
	dest := storage.TypeDefinition{SiteID: opts.SiteID, TypeID: uuid.New(), Namespace: "test", Key: "post", Label: "Post"}
	screen := &ACFLocationContext{PostType: "post", PostTemplate: "default"}
	const schema = `{"key":"group_related","location":[[{"param":"post_type","operator":"==","value":"post"}]],"fields":[{"key":"field_related","name":"related","type":"post_object"}]}`
	compiled, err := CompileACFWithOptions(strings.NewReader(schema), dest, ACFCompileOptions{MapPostObjects: true, Screen: screen})
	if err != nil {
		t.Fatal(err)
	}
	wx := postObjectFixtureWXR(postObjectFixtureItem{1, "draft", "2"}, postObjectFixtureItem{2, "draft", "1"}, postObjectFixtureItem{3, "draft", ""})
	wx = strings.Replace(wx, "Object fixture 2</title>", "Object fixture 2</title>"+menuMeta("_wp_page_template", "other.php"), 1)
	mapping := Mapping{SourceKey: "screen-reference", Types: map[string]TypeMapping{
		"post": {TypeID: dest.TypeID, Locale: "en", Fields: compiled.Fields, ACFScreen: screen},
	}}
	otherType := uuid.New()
	explicitID := uuid.New()
	for _, tt := range []struct {
		name       string
		priorType  uuid.UUID
		explicit   bool
		malformed  bool
		wantTarget uuid.UUID
		conflicts  int
	}{
		{name: "not imported", conflicts: 1},
		{name: "prior type from another screen", priorType: otherType, wantTarget: storage.WordPressContentID(opts.SiteID, mapping.SourceKey, 2)},
		{name: "prior import in this type", priorType: dest.TypeID, conflicts: 2},
		{name: "verified explicit destination", explicit: true, wantTarget: explicitID},
		{name: "malformed source", explicit: true, malformed: true, conflicts: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			current := mapping
			if tt.explicit {
				current.PostObjects = map[string]map[string]PostObjectMapping{"field_related": {
					"2": {ContentID: explicitID, TypeID: otherType, PostType: "post", PostStatus: "draft"},
				}}
			}
			export := wx
			if tt.malformed {
				export = strings.Replace(export, "Object fixture 2</title>", "Object fixture 2</title>"+menuMeta("_wp_page_template", "default"), 1)
			}
			target := &screenFixtureTarget{
				nestedFixtureTarget: nestedFixtureTarget{fakeTarget: *newFakeTarget(current), definition: compiled.Definition},
			}
			if tt.priorType != uuid.Nil {
				target.checkpoints = map[int64]uuid.UUID{2: tt.priorType}
			}
			report, err := Apply(t.Context(), target, strings.NewReader(export), strings.NewReader(schema), current, opts)
			if !report.Complete || report.Outcomes["conflict"] != tt.conflicts || errors.Is(err, ErrUnreconciled) != (tt.conflicts != 0) ||
				target.items[2].ExternalID != 0 || target.items[3].ExternalID != 3 {
				t.Fatalf("unexpected scoped post object outcomes: %+v (%v)", report, err)
			}
			dependent := target.items[1]
			if tt.wantTarget == uuid.Nil {
				if dependent.ExternalID != 0 {
					t.Fatal("unreconciled dependent item was written")
				}
				return
			}
			if len(dependent.PostTargets) != 1 || dependent.PostTargets[0].ContentID != tt.wantTarget || dependent.PostTargets[0].TypeID != otherType {
				t.Fatalf("incorrect scoped post object dependency: %+v", dependent.PostTargets)
			}
		})
	}
}

func TestACFScreenRestrictsMenuAndTermEvidence(t *testing.T) {
	mapping := Mapping{SourceKey: "screen-test", Types: map[string]TypeMapping{
		"page": {TypeID: uuid.New(), Locale: "en", ACFScreen: &ACFLocationContext{PostType: "page", PostTemplate: "default"}},
	}}
	outside := testBindingItem(7, "page", "publish", menuMeta("_wp_page_template", "other.php")+
		`<category domain="category" nicename="outside">Outside</category>`)
	inside := testBindingItem(8, "page", "publish", `<category domain="category" nicename="inside">Inside</category>`)
	menu := wxrMenuItem(10, 0, "1", "primary", "Guide", "post_type", "page", "7", "")
	site := uuid.New()
	if _, err := CompileWordPressMenu(t.Context(), menuWXR(outside, menu), mapping, site, "en", "primary"); err == nil ||
		!strings.Contains(err.Error(), "outside the matched ACF screen") {
		t.Fatalf("menu accepted an excluded target: %v", err)
	}
	store := &termBindingStore{terms: make(map[wxrTermKey]storage.TaxonomyTerm)}
	result, report, err := BindWordPressTerms(t.Context(), store, testBindingExport(outside, inside), mapping, site, "en", true, true)
	categories := result.Taxonomies["category"].Locales["en"]
	if err != nil || report.Counts["created"] != 1 || categories["inside"] == uuid.Nil || categories["outside"] != uuid.Nil {
		t.Fatalf("term binding used excluded evidence: %+v (%v)", report, err)
	}
}

func TestMultipleTemplateMenuAndTermEvidence(t *testing.T) {
	site := uuid.New()
	screen := func(template string) Mapping {
		return Mapping{SourceKey: "screen-test", Types: map[string]TypeMapping{
			"page": {TypeID: uuid.New(), Locale: "en", ACFScreen: &ACFLocationContext{PostType: "page", PostTemplate: template}},
		}}
	}
	mapping, err := CombineWordPressMappings(screen("default"), screen("landing.php"))
	if err != nil {
		t.Fatal(err)
	}
	standard := testBindingItem(7, "page", "publish", `<category domain="post_tag" nicename="guide">Guide</category>`)
	landing := testBindingItem(8, "page", "publish", menuMeta("_wp_page_template", "landing.php")+
		`<category domain="post_tag" nicename="offers">Offers</category>`)
	outside := testBindingItem(9, "page", "publish", menuMeta("_wp_page_template", "other.php")+
		`<category domain="post_tag" nicename="unused">Unused</category>`)
	menu := menuWXR(standard, landing, outside, wxrMenuItem(10, 0, "1", "primary", "Guide", "post_type", "page", "7", ""),
		wxrMenuItem(11, 0, "2", "primary", "Offers", "post_type", "page", "8", ""))
	entries, err := CompileWordPressMenu(t.Context(), menu, mapping, site, "en", "primary")
	if err != nil || len(entries) != 2 {
		t.Fatalf("menu must retain both screens: %+v (%v)", entries, err)
	}
	for i, sourceID := range []int64{7, 8} {
		if entries[i].ContentID == nil || *entries[i].ContentID != storage.WordPressContentID(site, mapping.SourceKey, sourceID) {
			t.Fatalf("menu entry %d points to the wrong article: %+v", i, entries[i])
		}
	}
	store := &termBindingStore{terms: make(map[wxrTermKey]storage.TaxonomyTerm)}
	bound, report, err := BindWordPressTerms(t.Context(), store, testBindingExport(standard, landing, outside), mapping, site, "en", true, false)
	tags := bound.Taxonomies["post_tag"].Locales["en"]
	if err != nil || !report.Ready || len(tags) != 2 || tags["guide"] == uuid.Nil || tags["offers"] == uuid.Nil ||
		len(bound.TemplateTypes["page"]) != 2 {
		t.Fatalf("bound mapping lost template routes or tags: %+v (%v)", report, err)
	}
}

func TestTermBindingConfinesAmbiguousTemplatesToPossibleLocales(t *testing.T) {
	mapping := Mapping{SourceKey: "locales", Types: map[string]TypeMapping{
		"page": {TypeID: uuid.New(), Locale: "en"},
	}, TemplateTypes: map[string]map[string]TypeMapping{"page": {
		"uk.php": {TypeID: uuid.New(), Locale: "uk", ACFScreen: &ACFLocationContext{PostType: "page", PostTemplate: "uk.php"}},
	}}}
	store := &termBindingStore{terms: make(map[wxrTermKey]storage.TaxonomyTerm)}
	site := uuid.New()
	item := testBindingItem(5, "page", "publish", menuMeta("_wp_page_template", "uk.php")+menuMeta("_wp_page_template", "default"))
	check := func(locale string, wantReview bool) {
		t.Helper()
		_, _, err := BindWordPressTerms(t.Context(), store, testBindingExport(item), mapping, site, locale, true, false)
		if (err != nil) != wantReview || err != nil && !strings.Contains(err.Error(), "contradictory") || store.writes != 0 {
			t.Fatalf("binding locale %q: review=%t, error=%v, writes=%d", locale, wantReview, err, store.writes)
		}
	}
	check("fr", false)
	check("uk", true)
	check("en", true)
	mapping.Items = map[string]ItemMapping{"5": {Locale: "fr"}}
	check("en", false)
	check("fr", true)
}
