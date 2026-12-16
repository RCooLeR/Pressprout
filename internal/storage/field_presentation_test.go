package storage

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestHiddenFieldPresentation(t *testing.T) {
	field := FieldDefinition{ID: uuid.New(), Key: "old", Kind: "text", Public: true}
	hidden := field
	hidden.Presentation.Hidden = true
	if err := validateFields([]FieldDefinition{hidden}); err != nil {
		t.Fatal(err)
	}
	if len(fieldConflicts([]FieldDefinition{field}, []FieldDefinition{hidden})) != 0 ||
		len(fieldConflicts([]FieldDefinition{hidden}, []FieldDefinition{field})) != 0 {
		t.Fatal("hiding and restoring must preserve the value contract")
	}
	dependent := FieldDefinition{ID: uuid.New(), Key: "other", Kind: "text"}
	dependent.Conditions, _ = NewFieldConditions([][]FieldPredicate{{{Controller: field.ID, Operator: FieldNotEmpty}}})
	if err := validateFields([]FieldDefinition{field, dependent}); err != nil {
		t.Fatal(err)
	}
	if err := validateFields([]FieldDefinition{hidden, dependent}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("hidden controller: %v", err)
	}
	hidden.Required = true
	if err := validateFields([]FieldDefinition{hidden}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("hidden required field: %v", err)
	}
}

func TestFieldPresentationFitsTheStoredShape(t *testing.T) {
	text := func(p FieldPresentation) FieldDefinition {
		return FieldDefinition{ID: uuid.New(), Key: "field", Kind: "text", Presentation: p}
	}
	choices := FieldChoices(`[{"value":"a","label":"A"},{"value":"b","label":"B"}]`)
	for name, tc := range map[string]struct {
		field FieldDefinition
		ok    bool
	}{
		"button group":             {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "text", Choices: choices, Presentation: FieldPresentation{Control: "button_group"}}, true},
		"radio without choices":    {text(FieldPresentation{Control: "radio"}), false},
		"checkboxes":               {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "json", ChoiceList: true, Choices: choices, Presentation: FieldPresentation{Control: "checkboxes"}}, true},
		"switch":                   {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "boolean", Presentation: FieldPresentation{Control: "switch", OnText: "Yes", OffText: "No"}}, true},
		"switch on text":           {text(FieldPresentation{Control: "switch"}), false},
		"captions without switch":  {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "boolean", Presentation: FieldPresentation{OnText: "Yes"}}, false},
		"range":                    {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "integer", Presentation: FieldPresentation{Control: "range", RangeMin: "0", RangeMax: "100", RangeStep: "5"}}, true},
		"fractional integer range": {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "integer", Presentation: FieldPresentation{Control: "range", RangeMin: "0", RangeMax: "1", RangeStep: "0.5"}}, false},
		"empty range":              {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "decimal", Presentation: FieldPresentation{Control: "range", RangeMin: "5", RangeMax: "5", RangeStep: "1"}}, false},
		"message":                  {text(FieldPresentation{Control: "message", Message: "Read this first."}), true},
		"required message":         {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "text", Required: true, Presentation: FieldPresentation{Control: "message"}}, false},
		"public message":           {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "text", Public: true, Presentation: FieldPresentation{Control: "message"}}, false},
		"stray message":            {text(FieldPresentation{Message: "x"}), false},
		"email":                    {text(FieldPresentation{Format: "email", Placeholder: "name@example.org"}), true},
		"email on rich text":       {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "text", TextEditor: "html_source", Presentation: FieldPresentation{Format: "email"}}, false},
		"link":                     {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "json", Presentation: FieldPresentation{Format: "link"}}, true},
		"link on text":             {text(FieldPresentation{Format: "link"}), false},
		"width":                    {text(FieldPresentation{Width: 50, Prepend: "€", Append: "per month"}), true},
		"narrow width":             {text(FieldPresentation{Width: 5}), false},
		"decorated boolean":        {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "boolean", Presentation: FieldPresentation{Prepend: "x"}}, false},
		"table rows":               {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "container", Layout: "repeater", Presentation: FieldPresentation{RowLayout: "table", ButtonLabel: "Add card"}}, true},
		"rows on text":             {text(FieldPresentation{RowLayout: "table"}), false},
		"unknown control":          {text(FieldPresentation{Control: "slider"}), false},
		"unknown drawing":          {FieldDefinition{ID: uuid.New(), Key: "f", Kind: "container", Layout: "layout", Presentation: FieldPresentation{Thumbnail: "spaceship"}}, false},
		"control characters":       {text(FieldPresentation{Placeholder: "a\x07b"}), false},
	} {
		err := tc.field.Presentation.validate(tc.field)
		if tc.ok != (err == nil) {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v is not ErrInvalid", name, err)
		}
	}
}

func TestFieldPresentationRelations(t *testing.T) {
	flexible := FieldDefinition{ID: uuid.New(), Key: "modules", Kind: "container", Layout: "flexible", OneLayout: true}
	cards := FieldDefinition{ID: uuid.New(), Key: "cards", Kind: "container", Layout: "layout", ParentID: flexible.ID,
		Presentation: FieldPresentation{Thumbnail: "cards", Description: "A grid of cards"}}
	heading := FieldDefinition{ID: uuid.New(), Key: "heading", Kind: "text", ParentID: cards.ID}
	cards.Presentation.RowTitle = heading.ID
	repeater := FieldDefinition{ID: uuid.New(), Key: "items", Kind: "container", Layout: "repeater", Presentation: FieldPresentation{Thumbnail: "cards"}}
	other := FieldDefinition{ID: uuid.New(), Key: "other", Kind: "container", Layout: "repeater", Presentation: FieldPresentation{RowTitle: heading.ID}}
	fields := []FieldDefinition{flexible, cards, heading, repeater, other}
	if err := validateFields(fields[:3]); err != nil {
		t.Fatalf("layout drawing and row summary refused: %v", err)
	}
	if err := validateFields([]FieldDefinition{flexible, cards, heading, repeater}); !errors.Is(err, ErrInvalid) {
		t.Fatal("drawing outside flexible content accepted")
	}
	if err := validateFields([]FieldDefinition{flexible, cards, heading, other}); !errors.Is(err, ErrInvalid) {
		t.Fatal("row summary naming another container's field accepted")
	}
}

func TestFieldPresentationChecksValues(t *testing.T) {
	text := func(value string) FieldValue { return FieldValue{Kind: "text", Text: &value} }
	link := func(raw string) FieldValue { return FieldValue{Kind: "json", JSON: json.RawMessage(raw)} }
	integer := func(value int64) FieldValue { return FieldValue{Kind: "integer", Integer: &value} }
	for name, tc := range map[string]struct {
		p        FieldPresentation
		v        FieldValue
		required bool
		ok       bool
	}{
		"email":             {FieldPresentation{Format: "email"}, text("editor@example.org"), false, true},
		"bad email":         {FieldPresentation{Format: "email"}, text("not mail"), false, false},
		"empty optional":    {FieldPresentation{Format: "email"}, text(""), false, true},
		"empty required":    {FieldPresentation{Format: "url"}, text(""), true, false},
		"absolute url":      {FieldPresentation{Format: "url"}, text("https://example.org/a?b=c"), false, true},
		"relative url":      {FieldPresentation{Format: "url"}, text("/guides/start"), false, true},
		"protocol relative": {FieldPresentation{Format: "url"}, text("//evil.example"), false, false},
		"script url":        {FieldPresentation{Format: "url"}, text("javascript:alert(1)"), false, false},
		"time":              {FieldPresentation{Format: "time"}, text("09:30"), false, true},
		"bad time":          {FieldPresentation{Format: "time"}, text("25:00"), false, false},
		"link":              {FieldPresentation{Format: "link"}, link(`{"url":"https://example.org","title":"Read","target":"_blank"}`), false, true},
		"no link":           {FieldPresentation{Format: "link"}, link(`null`), false, true},
		"link extra key":    {FieldPresentation{Format: "link"}, link(`{"url":"/a","rel":"x"}`), false, false},
		"link bad target":   {FieldPresentation{Format: "link"}, link(`{"url":"/a","target":"_top"}`), false, false},
		"in range":          {FieldPresentation{Control: "range", RangeMin: "0", RangeMax: "10", RangeStep: "1"}, integer(10), false, true},
		"out of range":      {FieldPresentation{Control: "range", RangeMin: "0", RangeMax: "10", RangeStep: "1"}, integer(11), false, false},
	} {
		if got := tc.p.acceptsScalar(tc.v, tc.required); got != tc.ok {
			t.Errorf("%s: got %v", name, got)
		}
	}
	message := FieldDefinition{ID: uuid.New(), Key: "note", Kind: "text", Presentation: FieldPresentation{Control: "message", Message: "Hello"}}
	value := "x"
	if _, err := validateValues([]FieldDefinition{message}, []FieldValue{{ID: uuid.New(), FieldID: message.ID, State: "scalar", Kind: "text", Text: &value}}); !errors.Is(err, ErrInvalid) {
		t.Fatal("message field stored a value")
	}
}

func TestPresentationChangesKeepExistingValuesValid(t *testing.T) {
	id := uuid.New()
	base := []FieldDefinition{{ID: id, Key: "price", Kind: "integer"}}
	change := func(p FieldPresentation) error {
		target := []FieldDefinition{{ID: id, Key: "price", Kind: "integer", Presentation: p}}
		return compatibleSchema(base, target)
	}
	if err := change(FieldPresentation{Width: 50, Prepend: "€", Placeholder: "0"}); err != nil {
		t.Fatalf("editor-only presentation refused: %v", err)
	}
	if err := change(FieldPresentation{Control: "range", RangeMin: "0", RangeMax: "10", RangeStep: "1"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("new range bounds accepted on an existing field")
	}
	ranged := FieldPresentation{Control: "range", RangeMin: "0", RangeMax: "10", RangeStep: "1"}
	base[0].Presentation = ranged
	wider := ranged
	wider.RangeMin, wider.RangeMax = "-5", "20"
	if err := change(wider); err != nil {
		t.Fatalf("wider range refused: %v", err)
	}
	tighter := ranged
	tighter.RangeMax = "5"
	if err := change(tighter); !errors.Is(err, ErrInvalid) {
		t.Fatal("tighter range accepted")
	}
	if err := change(FieldPresentation{}); err != nil {
		t.Fatalf("removing the range refused: %v", err)
	}
	if !presentationNarrows(FieldPresentation{}, FieldPresentation{Format: "email"}) || presentationNarrows(FieldPresentation{Format: "email"}, FieldPresentation{}) ||
		!presentationNarrows(FieldPresentation{}, FieldPresentation{Control: "message"}) {
		t.Fatal("format or message narrowing misjudged")
	}
}
