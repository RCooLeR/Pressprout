package editorialservice

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestShortIDs(t *testing.T) {
	first := uuid.MustParse("11111111-1111-4111-8111-1111aaaa0001")
	second := uuid.MustParse("22222222-2222-4222-8222-2222aaaa0002")
	twin := uuid.MustParse("33333333-3333-4333-8333-3333aaaa0002")
	row := uuid.MustParse("44444444-4444-4444-8444-4444bbbb0004")
	field := uuid.MustParse("55555555-5555-4555-8555-5555cccc0005")
	other := uuid.MustParse("66666666-6666-4666-8666-6666dddd0006")
	values := ValueShortIDs([]storage.FieldValue{{ID: first, RowID: &row}, {ID: second}, {ID: twin}})
	fields := FieldShortIDs([]storage.FieldDefinition{{ID: field}})
	if values.Of(first) != "aaaa0001" || values.Of(second) != second.String() || values.Of(twin) != twin.String() || values.Of(other) != other.String() {
		t.Fatalf("short IDs: %s %s %s %s", values.Of(first), values.Of(second), values.Of(twin), values.Of(other))
	}
	body := `{"id":"` + first.String() + `","row":"` + row.String() + `","twin":"` + twin.String() + `","article":"` + other.String() + `","text":"see ` + first.String() + `"}`
	want := `{"id":"aaaa0001","row":"bbbb0004","twin":"` + twin.String() + `","article":"` + other.String() + `","text":"see ` + first.String() + `"}`
	if got := string(values.Shorten([]byte(body))); got != want {
		t.Fatalf("shortened\n%s\nwant\n%s", got, want)
	}

	raw := `{"content_id":"x","changes":{"title":"aaaa0001","set_values":[{"value_id":"aaaa0001","text_value":"aaaa0001","decimal_value":"1.10"}],` +
		`"add_values":[{"field_id":"cccc0005","parent_value_id":"bbbb0004","after":"` + second.String() + `","children":[{"field_id":"cccc0005","integer_value":9007199254740993}]}],"remove_values":["aaaa0001"]}}`
	expanded, problem := ExpandShortIDs([]byte(raw), values, fields)
	if problem != nil {
		t.Fatal(problem)
	}
	for _, part := range []string{`"title":"aaaa0001"`, `"value_id":"` + first.String() + `"`, `"text_value":"aaaa0001"`, `"decimal_value":"1.10"`,
		`"parent_value_id":"` + row.String() + `"`, `"after":"` + second.String() + `"`, `"integer_value":9007199254740993`, `"remove_values":["` + first.String() + `"]`} {
		if !strings.Contains(string(expanded), part) {
			t.Errorf("expanded arguments miss %s: %s", part, expanded)
		}
	}
	if strings.Count(string(expanded), field.String()) != 2 {
		t.Errorf("field IDs: %s", expanded)
	}
	if created, problem := ExpandShortIDs([]byte(`{"values":[{"field_id":"cccc0005","value_id":"x"}]}`), values, fields); problem != nil || !strings.Contains(string(created), field.String()) {
		t.Errorf("new article: %s %v", created, problem)
	}
	if changedValues, problem := ExpandShortIDs([]byte(`{"changes":{"values":[{"field_id":"cccc0005","text_value":"ok"}]}}`), values, fields); problem != nil || !strings.Contains(string(changedValues), field.String()) {
		t.Errorf("changes.values: %s %v", changedValues, problem)
	}
	// Keys named field_id inside json_value payloads must never be treated as schema field IDs.
	jsonPayload := `{"changes":{"add_values":[{"field_id":"cccc0005","json_value":{"field_id":"deadbeef"}}]}}`
	if got, problem := ExpandShortIDs([]byte(jsonPayload), values, fields); problem != nil || !strings.Contains(string(got), `"json_value":{"field_id":"deadbeef"}`) || !strings.Contains(string(got), field.String()) {
		t.Errorf("json_value field_id mutated or rejected: %s %v", got, problem)
	}
	// Two values share this end, so it names neither of them.
	for pointer, input := range map[string]string{
		"/changes/remove_values/1":                  `{"changes":{"remove_values":["aaaa0001","aaaa0002"]}}`,
		"/changes/set_values/0/value_id":            `{"changes":{"set_values":[{"value_id":"deadbeef"}]}}`,
		"/changes/add_values/0/field_id":            `{"changes":{"add_values":[{"field_id":"aaaa0001"}]}}`,
		"/changes/add_values/0/children/0/field_id": `{"changes":{"add_values":[{"field_id":"cccc0005","children":[{"field_id":"deadbeef"}]}]}}`,
	} {
		if _, problem := ExpandShortIDs([]byte(input), values, fields); problem == nil || problem.Pointer != pointer {
			t.Errorf("%s: %+v", pointer, problem)
		}
	}
	for _, broken := range []string{`{"changes":`, `[1,`, ``, `{"a":1} x`} {
		if got, problem := ExpandShortIDs([]byte(broken), values, fields); problem != nil || string(got) != broken {
			t.Errorf("broken input %q became %q, %v", broken, got, problem)
		}
	}
}
