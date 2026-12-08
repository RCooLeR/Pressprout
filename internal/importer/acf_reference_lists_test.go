package importer

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestACFReferenceListBoundedDenseArray(t *testing.T) {
	var raw strings.Builder
	fmt.Fprintf(&raw, "a:%d:{", storage.MaxFieldValues)
	for i := range storage.MaxFieldValues {
		fmt.Fprintf(&raw, "i:%d;s:19:\"%d\";", i, int64(9_223_372_036_854_760_000)+int64(i))
	}
	raw.WriteByte('}')
	values, err := readACFPositionalList(raw.String(), 19, storage.MaxFieldValues, true)
	if err != nil || len(values) != storage.MaxFieldValues || !attachmentID(values[len(values)-1]) {
		t.Fatalf("a complete dense list was not parsed: selections=%d, %v", len(values), err)
	}
	for _, input := range []string{
		fmt.Sprintf("a:%d:{}", storage.MaxFieldValues),
		fmt.Sprintf("a:%d:{}%s", storage.MaxFieldValues+1, strings.Repeat("x", 8*storage.MaxFieldValues)),
	} {
		if _, err := readACFPositionalList(input, 19, storage.MaxFieldValues, true); err == nil {
			t.Fatal("an inflated declared list length was accepted")
		}
	}
}

func TestACFReferenceListMaterialization(t *testing.T) {
	const schema = `{"key":"group_related","fields":[
		{"key":"field_related","name":"related","type":"relationship"},
		{"key":"field_group","name":"group","type":"group","sub_fields":[
			{"key":"field_ordered","name":"ordered","type":"post_object","multiple":"1","required":1,"min":"2","max":3}
		]}
	]}`
	dest := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "synthetic", Key: "post", Label: "Post"}
	compiled, err := CompileACFWithOptions(strings.NewReader(schema), dest, ACFCompileOptions{MapPostObjects: true})
	if err != nil {
		t.Fatal(err)
	}
	ordered := compiled.Definition.Fields[2]
	if !ordered.ReferenceList || !ordered.Required || ordered.ReferenceEditor != "article" || ordered.MinRows != 2 || ordered.MaxRows != 3 {
		t.Fatalf("nested list settings were lost: %+v", ordered)
	}
	catalog, err := loadACF(strings.NewReader(schema))
	definitions := catalog.definitions
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareACFTarget(compiled.Fields, definitions, dest.Fields); err == nil {
		t.Fatal("missing destination definition was accepted")
	}
	plan, err := prepareACFTarget(compiled.Fields, definitions, compiled.Definition.Fields)
	if err != nil {
		t.Fatal(err)
	}
	compiled.Definition.Fields[0].ReferenceList = false
	if _, err := prepareACFTarget(compiled.Fields, definitions, compiled.Definition.Fields); err == nil {
		t.Fatal("relationship reinterpreted as a scalar destination")
	}
	namespace, first, second := uuid.New(), uuid.New(), uuid.New()
	resolve := func(_ acfField, raw string) (uuid.UUID, error) {
		return map[string]uuid.UUID{"23": first, "42": second, "43": second}[raw], nil
	}
	item := sourceItem{Meta: []metaEntry{{Key: "_related", Value: "field_related"}, {Key: "group_ordered", Value: `a:2:{i:0;s:2:"23";i:1;i:42;}`}}}
	values, unresolved, err := plan.convert(namespace, item, nil, resolve)
	if err != nil || unresolved != 0 || len(values) != 3 || values[1].ParentID == nil || *values[1].ParentID != values[0].ID ||
		values[1].Ordinal != 0 || values[2].Ordinal != 1 || *values[1].Reference != first || *values[2].Reference != second {
		t.Fatalf("nested list did not retain selection order: %+v, %v", values, err)
	}
	item.Meta[1].Value = `a:2:{i:0;i:42;i:1;s:2:"23";}`
	reordered, _, err := plan.convert(namespace, item, nil, resolve)
	if err != nil || len(reordered) != 3 || values[1].ID != reordered[2].ID || values[2].ID != reordered[1].ID {
		t.Fatal("reorder changed the selection identities")
	}
	flat := map[string]FieldMapping{"field_related": compiled.Fields["field_related"]}
	explicitEmpty := sourceItem{Meta: []metaEntry{{Key: "related", Value: "a:0:{}"}}}
	values, _, err = convertFields(namespace, explicitEmpty, flat, definitions, nil, nil)
	if err != nil || len(values) != 1 || values[0].State != "null" {
		t.Fatal("explicit optional empty list did not produce null")
	}
	explicitEmpty.Meta = append(explicitEmpty.Meta, metaEntry{Key: "_related", Value: "field_wrong"})
	if _, _, err := convertFields(namespace, explicitEmpty, flat, definitions, nil, nil); !errors.Is(err, errACFReferenceListInvalid) {
		t.Fatal("flat list accepted a foreign hidden field key")
	}
	for _, raw := range []string{
		"a:0:{}", "42", "a:1:{i:1;i:42;}", "a:1:{i:0;i:9223372036854775808;}",
		"a:2:{i:0;i:42;i:1;i:43;}", `a:2:{i:0;i:42;i:1;s:2:"42";}`,
		"a:4:{i:0;i:23;i:1;i:42;i:2;i:43;i:3;i:44;}", "a:2:{i:0;i:42;i:1;R:2;}",
	} {
		item.Meta[1].Value = raw
		if values, _, err := plan.convert(namespace, item, nil, resolve); values != nil || !errors.Is(err, errACFReferenceListInvalid) {
			t.Fatalf("invalid list was accepted: %q (%v)", raw, err)
		}
	}
	item.Meta[1].Value = "a:2:{i:0;i:42;i:1;i:99;}"
	if values, _, err := plan.convert(namespace, item, nil, resolve); values != nil || !errors.Is(err, errACFPostObjectUnmapped) {
		t.Fatal("a partially resolved list was accepted")
	}
}

func TestACFReferenceListDependencies(t *testing.T) {
	const schema = `{"key":"group_related","fields":[
		{"key":"field_related","name":"related","type":"relationship","post_status":["draft"]}
	]}`
	dest := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "synthetic", Key: "post", Label: "Post"}
	compiled, err := CompileACFWithOptions(strings.NewReader(schema), dest, ACFCompileOptions{MapPostObjects: true})
	if err != nil {
		t.Fatal(err)
	}
	target := &offlineAttachmentTarget{attachmentTarget: attachmentTarget{
		nestedFixtureTarget: nestedFixtureTarget{fakeTarget: fakeTarget{items: map[int64]storage.WordPressImportInput{}}, definition: compiled.Definition},
	}}
	mapping := Mapping{SourceKey: "list-fixture", Types: map[string]TypeMapping{
		"post": {TypeID: dest.TypeID, Locale: "en", Fields: compiled.Fields},
	}}
	wxr := postObjectFixtureWXR(
		postObjectFixtureItem{1, "draft", "a:2:{i:0;i:3;i:1;i:2;}"},
		postObjectFixtureItem{2, "draft", ""},
		postObjectFixtureItem{3, "draft", ""},
		postObjectFixtureItem{4, "draft", "a:2:{i:0;i:3;i:1;i:5;}"},
		postObjectFixtureItem{5, "publish", ""},
		postObjectFixtureItem{6, "draft", "a:2:{i:0;i:3;i:1;i:3;}"},
	)
	report, err := Apply(t.Context(), target, strings.NewReader(wxr), strings.NewReader(schema), mapping,
		Options{SiteID: dest.SiteID, ActorID: uuid.New()})
	if !errors.Is(err, ErrUnreconciled) || report.Inventory.Unsupported["acf_unresolved_post_objects"] != 1 ||
		report.Inventory.Unsupported["acf_invalid_reference_lists"] != 1 || !slices.Equal(target.order, []int64{3, 2, 1, 5}) {
		t.Fatalf("selection dependency or rejection failed: %v, order=%v, outcomes=%v", err, target.order, report.Outcomes)
	}
	values := target.items[1].Draft.Values
	if len(values) != 2 || *values[0].Reference != storage.WordPressContentID(dest.SiteID, mapping.SourceKey, 3) ||
		*values[1].Reference != storage.WordPressContentID(dest.SiteID, mapping.SourceKey, 2) {
		t.Fatal("the forward references were not written in source order")
	}
}
