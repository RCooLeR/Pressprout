package importer

import (
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestACFColorPickerCompilation(t *testing.T) {
	raw := `{"key":"group_colors","fields":[
		{"key":"field_color","name":"accent","type":"color_picker","return_format":"string","enable_opacity":"0","default_value":"#AbCdEf"},
		{"key":"field_alpha","name":"transparent","type":"color_picker","enable_opacity":1,"return_format":"string"},
		{"key":"field_array","name":"channels","type":"color_picker","return_format":"array"},
		{"key":"field_palette_only","name":"palette","type":"color_picker","show_color_wheel":0},
		{"key":"field_palette","name":"normal","type":"color_picker","custom_palette_source":"themejson"}
	]}`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	out, err := CompileACF(strings.NewReader(raw), target)
	if err != nil {
		t.Fatal(err)
	}
	if out.Review.Unsupported["color_picker"] != 3 || len(out.Definition.Fields) != 2 || out.Definition.Fields[0].TextEditor != "color" ||
		out.Definition.Fields[0].EditorDefault != `"#AbCdEf"` {
		t.Fatalf("color mapping or default lost: %+v", out)
	}
	var reasons []string
	for _, issue := range out.Issues {
		if issue.Category == "unresolved_color_picker" || issue.Category == "color_picker_presentation" {
			reasons = append(reasons, issue.Reason)
		}
	}
	want := []string{"transparency_enabled_or_unknown", "unsupported_return_format", "nonstandard_color_wheel", "custom_palette_not_transferred"}
	if !reflect.DeepEqual(reasons, want) {
		t.Fatalf("got reasons %v, want %v", reasons, want)
	}
}
