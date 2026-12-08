package importer

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestCompileACFLayoutIdentity(t *testing.T) {
	const source = `{"key":"group_demo","fields":[{"key":"field_sections","type":"flexible_content","name":"sections","layouts":{
		"layout_body":{"key":"layout_body","name":"body","label":"Body & notes","sub_fields":[{"key":"field_notes","name":"notes","type":"repeater","sub_fields":[
		   {"key":"field_text","name":"note","label":"Editor's note","type":"text","required":1}]}]},
		"layout_illustration":{"key":"layout_illustration","name":"illustration","sub_fields":[{"key":"field_image","name":"picture","type":"image"}]}
	}}]}`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	compiled, err := CompileACF(strings.NewReader(source), target)
	if err != nil {
		t.Fatal(err)
	}
	if compiled.Review.SourceFields != 4 || compiled.Review.MappedFields != 3 || compiled.Review.SyntheticLayouts != 2 || compiled.Review.Unsupported["image"] != 1 {
		t.Fatalf("unexpected review: %+v", compiled.Review)
	}
	fields := compiled.Definition.Fields
	if len(fields) != 5 || !fields[0].OneLayout || fields[0].Layout != "flexible" || fields[2].ParentID != fields[1].ID ||
		fields[3].ParentID != fields[2].ID || !fields[3].Required || compiled.Fields["field_sections"].Layouts["body"].FieldID != fields[1].ID {
		t.Fatal("layout or nested field identity lost")
	}
	if fields[1].Label != "Body & notes" || fields[1].Key != "body" || fields[3].Label != "Editor's note" || fields[3].Key != "note" || fields[2].Label != "" {
		t.Fatal("display labels replaced a key or were lost during compilation")
	}
	relabeled, err := CompileACF(strings.NewReader(strings.Replace(source, `Body & notes`, `Main text`, 1)), target)
	if err != nil || relabeled.Definition.Fields[1].Label != "Main text" || relabeled.Definition.Fields[1].ID != fields[1].ID {
		t.Fatal("layout relabel must preserve its target identity", err)
	}
	renamed, err := CompileACF(strings.NewReader(strings.Replace(source, `"name":"note"`, `"name":"annotation"`, 1)), target)
	if err != nil || renamed.Fields["field_text"].FieldID != compiled.Fields["field_text"].FieldID {
		t.Fatal("field rename must preserve its target identity", err)
	}
}

func TestCompileACFContainerRowLimits(t *testing.T) {
	const source = `{"key":"sample","fields":[
		{"key":"field_flex","name":"sections","type":"flexible_content","min":"1","max":3,
			"layouts":[{"key":"l_card","name":"card","sub_fields":[
				{"key":"field_group","name":"details","type":"group"},
				{"key":"field_rows","name":"notes","type":"repeater","min":"","max":"0"}
			]}]}
	]}`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	out, err := CompileACF(strings.NewReader(source), target)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range [][2]int{{1, 3}, {0, 0}, {0, 1}, {0, 0}} {
		field := out.Definition.Fields[i]
		if got := [2]int{field.MinRows, field.MaxRows}; got != want {
			t.Errorf("field %d limits = %v, want %v", i, got, want)
		}
	}
	for _, broken := range []string{
		strings.Replace(source, "field_flex", "not_a_field_key", 1),
		strings.Replace(source, `"max":3`, `"max":1.5`, 1),
		strings.Replace(source, `"min":"1"`, `"min":"4"`, 1),
	} {
		if _, err := CompileACF(strings.NewReader(broken), target); err == nil {
			t.Fatal("invalid source row limit accepted")
		}
	}
}

func TestCompileACFFlexibleLayoutLimits(t *testing.T) {
	const prefix = `{"key":"group_sample","fields":[{"key":"field_sections","name":"sections","type":"flexible_content","min":1,"max":"5","layouts":`
	const suffix = `}]}`
	const feature = `{"key":"layout_feature","name":"feature","min":"2","max":3,"sub_fields":[{"key":"field_title","name":"title","type":"text"}]}`
	const note = `{"key":"layout_note","name":"note","min":"","max":"0"}`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	for _, layouts := range []string{
		`[` + feature + `,` + note + `]`,
		`{"layout_feature":` + feature + `,"layout_note":` + note + `}`,
	} {
		out, err := CompileACF(strings.NewReader(prefix+layouts+suffix), target)
		if err != nil {
			t.Fatal(err)
		}
		if out.Review.SyntheticLayouts != 2 || out.Review.LayoutsWithLimits != 1 {
			t.Fatalf("bad aggregate coverage: %+v", out.Review)
		}
		fields := out.Definition.Fields
		if fields[0].MinRows != 1 || fields[0].MaxRows != 5 || fields[0].LayoutMinRows != 0 || fields[0].LayoutMaxRows != 0 {
			t.Fatal("field-level limits changed")
		}
		if fields[1].LayoutMinRows != 2 || fields[1].LayoutMaxRows != 3 || fields[1].MinRows != 0 || fields[1].MaxRows != 0 ||
			fields[3].LayoutMinRows != 0 || fields[3].LayoutMaxRows != 0 {
			t.Fatal("layout limits did not stay on the selected layout")
		}
	}
	for _, tt := range []struct{ from, to, want string }{
		{`"min":"2"`, `"min":true`, `.layouts[0] min: ACF row limit must be a nonnegative integer`},
		{`"max":3`, `"max":{}`, `.layouts[0] max: ACF row limit must be a nonnegative integer`},
		{`"max":3`, `"max":3.5`, `.layouts[0] max: ACF row limit must be a nonnegative integer`},
		{`"max":3`, `"max":"4294967296"`, `.layouts[0] max: ACF row limit is outside the supported integer range`},
		{`"max":3`, `"max":1`, `.layouts[0]: layout min exceeds max`},
	} {
		layouts := strings.Replace(feature, tt.from, tt.to, 1)
		_, err := CompileACF(strings.NewReader(prefix+`[`+layouts+`]`+suffix), target)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("limits %s: got %v, want %q", tt.to, err, tt.want)
		}
	}
}
