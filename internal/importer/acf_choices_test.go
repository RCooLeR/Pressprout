package importer

import (
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestCompileACFStaticAndDynamicChoices(t *testing.T) {
	const schema = `{"key":"group_sample","fields":[
		{"key":"field_object","name":"object","type":"select","choices":{"z":"Last token first","a":"First token second"}},
		{"key":"field_array","name":"array","type":"button_group","choices":["One","Two"]},
		{"key":"field_empty","name":"empty","type":"select","choices":{}},
		{"key":"field_dynamic","name":"dynamic","type":"select","ajax":"1","choices":{"stale":"Stale"}},
		{"key":"field_many","name":"many","type":"select","multiple":1,"choices":{"news":"News"}},
		{"key":"field_checks","name":"checks","type":"checkbox","choices":[]}
	]}`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "demo", Key: "sample", Label: "Sample"}
	result, err := CompileACF(strings.NewReader(schema), target)
	if err != nil {
		t.Fatal(err)
	}
	if result.Review.ChoiceFields != 3 || result.Review.DynamicChoiceFields != 3 || result.Review.MultipleChoiceFields != 2 {
		t.Fatalf("unexpected choice coverage %#v", result.Review)
	}
	want := [][]storage.FieldChoice{
		{{Value: "z", Label: "Last token first"}, {Value: "a", Label: "First token second"}},
		{{Value: "0", Label: "One"}, {Value: "1", Label: "Two"}}, nil, nil,
		{{Value: "news", Label: "News"}}, nil,
	}
	for n, field := range result.Definition.Fields {
		got, err := field.Choices.Options()
		if err != nil || !reflect.DeepEqual(got, want[n]) {
			t.Fatalf("choices at index %d were not preserved: %#v, %v", n, got, err)
		}
		if field.ChoiceList != (n >= 4) || field.ChoiceList && field.Kind != "json" {
			t.Fatalf("unexpected choice value type at %d: %s, list %t", n, field.Kind, field.ChoiceList)
		}
	}
}
