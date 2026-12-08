package importer

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const postObjectSchema = `{"key":"group_fixture","fields":[
  {"key":"field_native","name":"native","type":"post_object","post_type":["post"]},
  {"key":"field_group","name":"group","type":"group","sub_fields":[
    {"key":"field_show","name":"show","type":"true_false"},
    {"key":"field_custom","name":"custom","type":"custom_selector","blog_id":3,
     "post_type":{"4":"post","8":"page"},"post_status":["publish","draft"],
     "conditional_logic":[[{"field":"field_show","operator":"==","value":"1"}]]}
  ]},
  {"key":"field_multiple","name":"multiple","type":"post_object","multiple":1},
  {"key":"field_reverse","name":"reverse","type":"post_object","bidirectional":"1"},
  {"key":"field_reverse_target","name":"reverse_target","type":"post_object","bidirectional_target":["field_native"]},
  {"key":"field_taxonomy","name":"filtered","type":"post_object","taxonomy":["category:synthetic"]},
  {"key":"field_bad_taxonomy","name":"bad_filter","type":"post_object","taxonomy":["synthetic"]},
  {"key":"field_attachment","name":"attachment","type":"file"}
]}`

func TestACFSinglePostObjectsOptIn(t *testing.T) {
	dest := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "synthetic", Key: "post", Label: "Post"}
	compile := func(opts ACFCompileOptions) ACFCompilation {
		t.Helper()
		got, err := CompileACFWithOptions(strings.NewReader(postObjectSchema), dest, opts)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	unmapped := compile(ACFCompileOptions{})
	if unmapped.Fields["field_native"].FieldID != uuid.Nil || unmapped.Fields["field_custom"].FieldID != uuid.Nil {
		t.Fatal("post object was mapped without opt-in")
	}
	native := compile(ACFCompileOptions{MapPostObjects: true})
	if !native.Fields["field_native"].PostObject || native.Fields["field_custom"].FieldID != uuid.Nil {
		t.Fatal("custom selector was admitted without an explicit alias")
	}
	both := compile(ACFCompileOptions{MapPostObjects: true, MapAttachments: true, PostObjectTypes: []string{"custom_selector"}})
	if both.Fields["field_native"].FieldID != native.Fields["field_native"].FieldID || !both.Fields["field_custom"].PostObject ||
		both.Fields["field_attachment"].PostObject || !both.Fields["field_multiple"].PostObject || both.Fields["field_reverse"].FieldID != uuid.Nil {
		t.Fatal("post object admission changed known field identity or accepted an unsupported selector")
	}
	for _, reason := range []string{"taxonomy_filter", "bidirectional_selection"} {
		if !slices.ContainsFunc(both.Issues, func(issue ACFSchemaIssue) bool {
			return issue.Category == "unresolved_post_object" && issue.Reason == reason
		}) {
			t.Fatal("unsupported selector configuration was not explained")
		}
	}
	if !both.Fields["field_taxonomy"].PostObject || both.Fields["field_bad_taxonomy"].FieldID != uuid.Nil ||
		both.Fields["field_reverse_target"].FieldID != uuid.Nil {
		t.Fatal("supported taxonomy filter or unsupported configuration was misclassified")
	}
	for _, field := range both.Definition.Fields {
		expectList := field.ID == both.Fields["field_multiple"].FieldID
		expectPicker := field.ID == both.Fields["field_native"].FieldID || field.ID == both.Fields["field_custom"].FieldID ||
			field.ID == both.Fields["field_taxonomy"].FieldID || expectList
		if (field.ReferenceEditor == "article") != expectPicker {
			t.Fatal("article picker must apply only to mapped post objects")
		}
		if field.ReferenceList != expectList {
			t.Fatal("reference list marker does not match the selector cardinality")
		}
		if field.ID == both.Fields["field_custom"].FieldID && (field.Kind != "reference" || field.Conditions == "" ||
			field.ParentID != both.Fields["field_group"].FieldID) {
			t.Fatal("custom reference lost its parent or conditional rule")
		}
	}
	for _, alias := range []string{"post_object", "file", "number", "custom/selector"} {
		if _, err := CompileACFWithOptions(strings.NewReader(postObjectSchema), dest,
			ACFCompileOptions{MapPostObjects: true, PostObjectTypes: []string{alias}}); err == nil {
			t.Fatal("invalid or built-in alias was accepted")
		}
	}
	if _, err := CompileACFWithOptions(strings.NewReader(postObjectSchema), dest,
		ACFCompileOptions{PostObjectTypes: []string{"custom_selector"}}); err == nil {
		t.Fatal("alias opt-in without enabling post object mapping was accepted")
	}
}

func TestACFPostObjectConvertsExactMetadata(t *testing.T) {
	dest := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "synthetic", Key: "post", Label: "Post"}
	compiled, err := CompileACFWithOptions(strings.NewReader(postObjectSchema), dest,
		ACFCompileOptions{MapPostObjects: true, PostObjectTypes: []string{"custom_selector"}})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := loadACF(strings.NewReader(postObjectSchema))
	definitions := catalog.definitions
	if err != nil {
		t.Fatal(err)
	}
	plan, err := prepareACFTarget(compiled.Fields, definitions, compiled.Definition.Fields)
	if err != nil || plan == nil {
		t.Fatalf("compile nested plan: %v", err)
	}
	id, namespace := uuid.New(), uuid.New()
	calls := 0
	resolve := func(field acfField, raw string) (uuid.UUID, error) {
		calls++
		types, typeErr := acfPostTypes(field)
		status, statusErr := acfPostStatuses(field)
		if raw != " exact: foreign candidate " || typeErr != nil || statusErr != nil ||
			!slices.Equal(types, []string{"page", "post"}) || !slices.Equal(status, []string{"draft", "publish"}) {
			t.Fatal("custom post object resolver received altered metadata")
		}
		return id, nil
	}
	metadata := sourceItem{Meta: []metaEntry{
		{Key: "group", Value: ""}, {Key: "_group", Value: "field_group"},
		{Key: "group_show", Value: "1"}, {Key: "group_custom", Value: " exact: foreign candidate "},
	}}
	var occurrence uuid.UUID
	for range 2 {
		values, unresolved, err := plan.convert(namespace, metadata, nil, resolve)
		if err != nil || unresolved != 0 || len(values) != 3 || values[2].Reference == nil ||
			*values[2].Reference != id || values[2].ParentID == nil || *values[2].ParentID != values[0].ID {
			t.Fatalf("nested post object conversion failed: %v", err)
		}
		if occurrence != uuid.Nil && occurrence != values[2].ID {
			t.Fatal("same source occurrence did not preserve its stable ID")
		}
		occurrence = values[2].ID
	}
	if calls != 2 {
		t.Fatal("an absent selector reached the resolver")
	}
	flat := map[string]FieldMapping{"field_native": compiled.Fields["field_native"]}
	item := sourceItem{Meta: []metaEntry{{Key: "native", Value: "0"}}}
	values, _, err := convertFields(namespace, item, flat, definitions, nil, resolve)
	if err != nil || len(values) != 1 || values[0].State != "null" || values[0].Reference != nil || calls != 2 {
		t.Fatal("explicit zero did not materialize as null without consulting the resolver")
	}
	item.Meta[0].Value = "42"
	if _, _, err := convertFields(namespace, item, flat, definitions, nil, nil); !errors.Is(err, errACFPostObjectUnmapped) {
		t.Fatal("unmapped nonempty reference did not fail")
	}
	item.Meta = []metaEntry{{Key: "_native", Value: "field_native"}}
	if values, count, err := convertFields(namespace, item, flat, definitions, nil, nil); err != nil || len(values) != 0 || count != 0 {
		t.Fatal("an ACF key without its raw value did not remain absent")
	}
	metadata.Meta[3] = metaEntry{Key: "_group_custom", Value: "field_custom"}
	if values, count, err := plan.convert(namespace, metadata, nil, nil); err != nil || len(values) != 2 || count != 0 {
		t.Fatal("a nested ACF key without its raw value did not remain absent")
	}
}

func TestACFPostObjectPreflightRejectsReinterpretation(t *testing.T) {
	postObject := FieldMapping{Kind: "reference", PostObject: true}
	for _, kind := range []string{"", "file", "image", "group", "number", "text", "user"} {
		if supportedACFMappedScalar(acfField{Key: "field_x", Type: kind}, postObject) {
			t.Fatal("built-in or absent source kind was reinterpreted as a post object")
		}
	}
	if supportedACFMappedScalar(acfField{Type: "post_object"}, postObject) ||
		supportedACFMappedScalar(acfField{Key: "field_x", Type: "custom_selector", Multiple: true}, postObject) {
		t.Fatal("missing definition or unsupported multiple selector was accepted")
	}
}
