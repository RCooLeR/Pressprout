package importer

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const presentationSchema = `{"key":"group_presentation","fields":[
	{"key":"field_title","name":"title","label":"Title","type":"text","instructions":"Keep it <strong>short</strong>.<br>No full stop.",
		"placeholder":"A short line","prepend":"#","wrapper":{"width":"50","class":"","id":""}},
	{"key":"field_contact","name":"contact","label":"Contact","type":"email","wrapper":{"width":50}},
	{"key":"field_site","name":"site","label":"Site","type":"url"},
	{"key":"field_opens","name":"opens","label":"Opens","type":"time_picker"},
	{"key":"field_cta","name":"cta","label":"Call to action","type":"link"},
	{"key":"field_rating","name":"rating","label":"Rating","type":"range","min":"1","max":10,"step":"0.5","append":"stars"},
	{"key":"field_tone","name":"tone","label":"Tone","type":"radio","choices":{"calm":"Calm","bold":"Bold"}},
	{"key":"field_size","name":"size","label":"Size","type":"button_group","choices":{"s":"Small","l":"Large"}},
	{"key":"field_featured","name":"featured","label":"Featured","type":"true_false","ui":1,"ui_on_text":"Shown","ui_off_text":"Hidden"},
	{"key":"field_note","name":"","label":"Before you start","type":"message","message":"<p>Modules appear in order.</p><p>Drag to sort.</p>",
		"conditional_logic":[[{"field":"field_featured","operator":"==","value":"1"}]]},
	{"key":"field_faq","name":"faq","label":"Questions","type":"repeater","layout":"table","button_label":"Add question","collapsed":"field_question",
		"sub_fields":[
			{"key":"field_question","name":"question","label":"Question","type":"text"},
			{"key":"field_answer_link","name":"answer_link","label":"Answer link","type":"link"},
			{"key":"field_answer_score","name":"answer_score","label":"Score","type":"range","min":0,"max":5}
		]},
	{"key":"field_modules","name":"modules","label":"Modules","type":"flexible_content","button_label":"Add module",
		"layouts":{"layout_hero":{"key":"layout_hero","name":"hero","label":"Hero","display":"row","sub_fields":[
			{"key":"field_heading","name":"heading","label":"Heading","type":"text"}]}}}
]}`

func TestCompileACFPresentationAndNewTypes(t *testing.T) {
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "demo", Key: "page", Label: "Page"}
	result, err := CompileACF(strings.NewReader(presentationSchema), target)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]storage.FieldDefinition{}
	for _, field := range result.Definition.Fields {
		byKey[field.Key] = field
	}
	check := func(key, kind string, want storage.FieldPresentation) storage.FieldDefinition {
		t.Helper()
		field, ok := byKey[key]
		if !ok || field.Kind != kind {
			t.Fatalf("%s compiled as %q (present %t), want %s", key, field.Kind, ok, kind)
		}
		if field.Presentation != want {
			t.Fatalf("%s presentation = %#v, want %#v", key, field.Presentation, want)
		}
		return field
	}
	title := check("title", "text", storage.FieldPresentation{Width: 50, Placeholder: "A short line", Prepend: "#"})
	if title.Instructions != "Keep it short.\nNo full stop." {
		t.Fatalf("instructions = %q", title.Instructions)
	}
	check("contact", "text", storage.FieldPresentation{Format: "email", Width: 50})
	check("site", "text", storage.FieldPresentation{Format: "url"})
	check("opens", "text", storage.FieldPresentation{Format: "time"})
	check("cta", "json", storage.FieldPresentation{Format: "link"})
	check("rating", "decimal", storage.FieldPresentation{Control: "range", RangeMin: "1", RangeMax: "10", RangeStep: "0.5", Append: "stars"})
	if tone := check("tone", "text", storage.FieldPresentation{Control: "radio"}); tone.Choices == "" {
		t.Fatal("radio choices were not kept")
	}
	check("size", "text", storage.FieldPresentation{Control: "button_group"})
	check("featured", "boolean", storage.FieldPresentation{Control: "switch", OnText: "Shown", OffText: "Hidden"})
	note := check("field_note", "text", storage.FieldPresentation{Control: "message", Message: "Modules appear in order.\n\nDrag to sort."})
	if note.Conditions == "" || note.Required {
		t.Fatalf("the message lost its condition: %#v", note)
	}
	if _, mapped := result.Fields["field_note"]; mapped {
		t.Fatal("a message, which stores no value, joined the value mapping")
	}
	faq := check("faq", "container", storage.FieldPresentation{RowLayout: "table", ButtonLabel: "Add question", RowTitle: byKey["question"].ID})
	if byKey["question"].ParentID != faq.ID {
		t.Fatal("row title does not name a direct sub-field")
	}
	check("answer_score", "decimal", storage.FieldPresentation{Control: "range", RangeMin: "0", RangeMax: "5", RangeStep: "1"})
	check("modules", "container", storage.FieldPresentation{ButtonLabel: "Add module"})
	check("hero", "container", storage.FieldPresentation{RowLayout: "row"})
	if len(result.Issues) != 0 {
		t.Fatalf("unexpected issues %#v", result.Issues)
	}
}

func TestCompileACFPresentationLeavesOutWhatTheDeskCannotHold(t *testing.T) {
	const schema = `{"key":"group_limits","fields":[
		{"key":"field_body","name":"body","type":"textarea","placeholder":"Write here"},
		{"key":"field_narrow","name":"narrow","type":"text","wrapper":{"width":"5"}},
		{"key":"field_backwards","name":"backwards","type":"range","min":10,"max":1},
		{"key":"field_list","name":"list","type":"repeater","collapsed":"field_missing","sub_fields":[{"key":"field_item","name":"item","type":"text"}]}
	]}`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "demo", Key: "page", Label: "Page"}
	result, err := CompileACF(strings.NewReader(schema), target)
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]bool{}
	for _, issue := range result.Issues {
		if issue.Category == "presentation_not_transferred" {
			reasons[issue.Reason] = true
		}
	}
	for _, reason := range []string{"placeholder", "width", "range_bounds", "row_title"} {
		if !reasons[reason] {
			t.Fatalf("missing presentation issue %q in %#v", reason, result.Issues)
		}
	}
	for _, field := range result.Definition.Fields {
		if field.Presentation != (storage.FieldPresentation{}) {
			t.Fatalf("%s kept presentation the desk cannot hold: %#v", field.Key, field.Presentation)
		}
	}
}

func TestACFNewTypeValues(t *testing.T) {
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "demo", Key: "page", Label: "Page"}
	compiled, err := CompileACF(strings.NewReader(presentationSchema), target)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := loadACF(strings.NewReader(presentationSchema))
	if err != nil {
		t.Fatal(err)
	}
	flat := map[string]FieldMapping{}
	for _, key := range []string{"field_cta", "field_rating", "field_opens", "field_tone"} {
		flat[key] = compiled.Fields[key]
	}
	item := sourceItem{Meta: []metaEntry{
		{Key: "cta", Value: `a:3:{s:5:"title";s:4:"Read";s:3:"url";s:19:"https://example.com";s:6:"target";s:6:"_blank";}`},
		{Key: "rating", Value: "7.5"}, {Key: "opens", Value: "09:30:00"}, {Key: "tone", Value: "bold"},
	}}
	values, _, err := convertFields(uuid.New(), item, flat, catalog.definitions, nil, nil)
	if err != nil || len(values) != 4 {
		t.Fatalf("top-level values: %v, %d", err, len(values))
	}
	got := map[uuid.UUID]storage.FieldValue{}
	for _, value := range values {
		got[value.FieldID] = value
	}
	if link := got[compiled.Fields["field_cta"].FieldID]; string(link.JSON) != `{"target":"_blank","title":"Read","url":"https://example.com"}` {
		t.Fatalf("link = %s", link.JSON)
	}
	if rating := got[compiled.Fields["field_rating"].FieldID]; rating.Decimal == nil || *rating.Decimal != "7.5" {
		t.Fatal("range value was not kept")
	}
	if opens := got[compiled.Fields["field_opens"].FieldID]; opens.Text == nil || *opens.Text != "09:30:00" {
		t.Fatal("time value was not kept")
	}
	plan, err := prepareACFTarget(compiled.Fields, catalog.definitions, compiled.Definition.Fields)
	if err != nil || plan == nil {
		t.Fatalf("nested plan: %v", err)
	}
	nested := sourceItem{Meta: []metaEntry{
		{Key: "faq", Value: "1"}, {Key: "_faq", Value: "field_faq"},
		{Key: "faq_0_question", Value: "Where?"}, {Key: "_faq_0_question", Value: "field_question"},
		{Key: "faq_0_answer_link", Value: `a:3:{s:5:"title";s:0:"";s:3:"url";s:6:"/where";s:6:"target";s:0:"";}`},
		{Key: "_faq_0_answer_link", Value: "field_answer_link"},
		{Key: "faq_0_answer_score", Value: "4"}, {Key: "_faq_0_answer_score", Value: "field_answer_score"},
	}}
	rows, _, err := plan.convert(uuid.New(), nested, nil, nil)
	if err != nil {
		t.Fatalf("nested values: %v", err)
	}
	var link storage.FieldValue
	for _, value := range rows {
		if value.FieldID == compiled.Fields["field_answer_link"].FieldID {
			link = value
		}
	}
	if string(link.JSON) != `{"url":"/where"}` {
		t.Fatalf("nested link = %s", link.JSON)
	}
	for _, bad := range []string{`a:1:{s:4:"href";s:1:"x";}`, `O:8:"stdClass":0:{}`, `a:2:{s:3:"url";s:1:"/";s:3:"url";s:1:"/";}`} {
		var value storage.FieldValue
		value.Kind = "json"
		if err := acfLinkValue(&value, bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	var empty storage.FieldValue
	if err := acfLinkValue(&empty, ""); err != nil || string(empty.JSON) != "null" {
		t.Fatal("an empty link did not become null")
	}
}
