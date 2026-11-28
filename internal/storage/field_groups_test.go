package storage

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestValidateFieldGroups(t *testing.T) {
	top, child := uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: top, Key: "details", Kind: "container", Layout: "group", Group: "side-notes"},
		{ID: child, ParentID: top, Key: "isbn", Kind: "text"},
		{ID: uuid.New(), Key: "summary", Kind: "text", Instructions: "One or two sentences.\nShown in lists."},
	}
	groups := []FieldGroup{{Key: "main", Title: "Book details", Position: "after_title", LabelPlacement: "left"},
		{Key: "side-notes", Title: "Notes", Description: "For editors.\nNot public.", Position: "side", Order: -3, Collapsed: true, Style: "seamless"}}
	if err := ValidateFieldGroups(groups, fields); err != nil {
		t.Fatal(err)
	}
	if err := validateFields(fields); err != nil {
		t.Fatal(err)
	}
	if err := ValidateFieldGroups(nil, fields[1:]); err != nil {
		t.Fatalf("no groups: %v", err)
	}
	for name, invalid := range map[string][]FieldGroup{
		"key":        {{Key: "Main"}},
		"duplicate":  {{Key: "main"}, {Key: "main"}},
		"title":      {{Key: "main", Title: " Main"}},
		"long title": {{Key: "main", Title: strings.Repeat("т", 161)}},
		"position":   {{Key: "main", Position: "high"}},
		"style":      {{Key: "main", Style: "plain"}},
		"labels":     {{Key: "main", LabelPlacement: "right"}},
		"order":      {{Key: "main", Order: 10001}},
		"note":       {{Key: "main", Description: "a\x00b"}},
	} {
		if err := ValidateFieldGroups(invalid, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if err := ValidateFieldGroups(make([]FieldGroup, MaxFieldGroups+1), nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("too many groups: %v", err)
	}
	if err := ValidateFieldGroups(groups[:1], fields); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown group: %v", err)
	}
	if err := ValidateFieldGroups(nil, fields); !errors.Is(err, ErrInvalid) {
		t.Errorf("group without groups: %v", err)
	}
	nested := append([]FieldDefinition(nil), fields...)
	nested[1].Group = "main"
	if err := validateFields(nested); !errors.Is(err, ErrInvalid) {
		t.Errorf("nested field group: %v", err)
	}
	for name, text := range map[string]string{"blank": "  ", "long": strings.Repeat("i", MaxFieldInstructionRunes+1), "control": "a\x07b"} {
		invalid := append([]FieldDefinition(nil), fields...)
		invalid[2].Instructions = text
		if err := validateFields(invalid); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s instructions: %v", name, err)
		}
	}
	if err := validatePrivateFieldPolicies([]FieldDefinition{{ID: uuid.New(), Key: "x", Kind: "text", Group: "main"}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("private field group: %v", err)
	}
	// Presentation changes never conflict with stored values.
	changed := append([]FieldDefinition(nil), fields...)
	changed[0].Group, changed[2].Instructions = "main", "Changed help."
	if conflicts := fieldConflicts(fields, changed); len(conflicts) != 0 {
		t.Errorf("presentation conflicts: %+v", conflicts)
	}
}

func TestTypeFieldGroupsContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	site := uuid.New()
	isbn, notes := uuid.New(), uuid.New()
	book := TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "library", Key: "book", Label: "Book",
		Fields: []FieldDefinition{{ID: isbn, Key: "isbn", Kind: "text", Instructions: "Thirteen digits."}}}
	if err := s.CreateType(ctx, book); err != nil {
		t.Fatal(err)
	}
	status, err := s.TypeSchemaStatus(ctx, site, book.TypeID)
	if err != nil || status.Version != 1 || status.Definition.Groups != nil || status.Definition.Fields[0].Instructions != "Thirteen digits." {
		t.Fatalf("registered: %+v %v", status, err)
	}

	grouped := book
	grouped.Fields = []FieldDefinition{book.Fields[0], {ID: notes, Key: "notes", Kind: "text", Group: "editorial"}}
	grouped.Groups = []FieldGroup{{Key: "details", Title: "Book details", Position: "after_title", LabelPlacement: "left"},
		{Key: "editorial", Title: "Editorial notes", Position: "side", Order: 2, Collapsed: true, Style: "seamless"}}
	version, err := s.UpdateTypeSchema(ctx, grouped, 1)
	if err != nil || version != 2 {
		t.Fatalf("grouped schema: %d %v", version, err)
	}
	status, err = s.TypeSchemaStatus(ctx, site, book.TypeID)
	if err != nil || status.Version != 2 || !reflect.DeepEqual(status.Definition.Groups, grouped.Groups) ||
		!reflect.DeepEqual(status.Definition.Fields, grouped.Fields) {
		t.Fatalf("grouped status: %+v %v", status, err)
	}
	if same, err := s.UpdateTypeSchema(ctx, grouped, 2); err != nil || same != 2 {
		t.Fatalf("unchanged schema: %d %v", same, err)
	}

	// A change to groups or instructions alone is a new schema version without a conflict.
	moved := grouped
	moved.Groups = append([]FieldGroup(nil), grouped.Groups...)
	moved.Groups[1].Position, moved.Groups[1].Title = "normal", "Notes"
	moved.Fields = append([]FieldDefinition(nil), grouped.Fields...)
	moved.Fields[0].Instructions = ""
	moved.Fields[1].Group = ""
	if version, err = s.UpdateTypeSchema(ctx, moved, 2); err != nil || version != 3 {
		t.Fatalf("group change: %d %v", version, err)
	}
	status, err = s.TypeSchemaStatus(ctx, site, book.TypeID)
	if err != nil || status.Definition.Groups[1].Title != "Notes" || status.Definition.Fields[1].Group != "" || status.Definition.Fields[0].Instructions != "" {
		t.Fatalf("moved status: %+v %v", status, err)
	}
	// Removing every group returns to one box.
	flat := moved
	flat.Groups = []FieldGroup{}
	if version, err = s.UpdateTypeSchema(ctx, flat, 3); err != nil || version != 4 {
		t.Fatalf("flat schema: %d %v", version, err)
	}
	if status, err = s.TypeSchemaStatus(ctx, site, book.TypeID); err != nil || status.Definition.Groups != nil {
		t.Fatalf("flat status: %+v %v", status, err)
	}

	unknown := grouped
	unknown.Groups = grouped.Groups[:1]
	if _, err := s.UpdateTypeSchema(ctx, unknown, 4); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown group: %v", err)
	}
	sections := TypeDefinition{SiteID: site, TypeID: SectionTypeID(site), Namespace: "core", Key: sectionTypeKey, Label: "Reusable section",
		Groups: []FieldGroup{{Key: "main"}}}
	if err := ValidateTypeDefinition(sections); !errors.Is(err, ErrInvalid) {
		t.Fatalf("section groups: %v", err)
	}

	// Registration and transfer carry groups.
	event := TypeDefinition{SiteID: site, TypeID: uuid.New(), Namespace: "site", Key: "event", Label: "Event",
		Fields: []FieldDefinition{{ID: uuid.New(), Key: "venue", Kind: "text", Group: "where"}},
		Groups: []FieldGroup{{Key: "where", Title: "Venue", Position: "side"}}}
	if err := s.CreateType(ctx, event); err != nil {
		t.Fatal(err)
	}
	status, err = s.TypeSchemaStatus(ctx, site, event.TypeID)
	if err != nil || !reflect.DeepEqual(status.Definition.Groups, event.Groups) {
		t.Fatalf("registered groups: %+v %v", status, err)
	}
	plan, err := s.PlanSchemaImport(ctx, NewSchemaEnvelope(status).Definition)
	if err != nil || plan.Action != "unchanged" {
		t.Fatalf("unchanged import: %+v %v", plan, err)
	}
	retitled := status.Definition
	retitled.Groups = []FieldGroup{{Key: "where", Title: "Place", Position: "side"}}
	applied, err := s.ApplySchemaImport(ctx, retitled, status.Version)
	if err != nil || applied.Action != "update" || applied.Schema == nil || applied.Schema.Version != 2 {
		t.Fatalf("group import: %+v %v", applied, err)
	}
	if status, err = s.TypeSchemaStatus(ctx, site, event.TypeID); err != nil || status.Definition.Groups[0].Title != "Place" {
		t.Fatalf("imported groups: %+v %v", status, err)
	}

	// Private field definitions accept instructions but no group.
	page := []FieldDefinition{{ID: uuid.New(), Key: "phone", Kind: "text", Instructions: "Shown in the footer."}}
	if _, err := encodePrivateFieldDefinition(page); err != nil {
		t.Fatalf("private instructions: %v", err)
	}
	page[0].Group = "details"
	if _, err := encodePrivateFieldDefinition(page); !errors.Is(err, ErrInvalid) {
		t.Fatalf("private group: %v", err)
	}
}
