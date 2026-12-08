package importer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type nestedFixtureTarget struct {
	fakeTarget
	definition storage.TypeDefinition
}

func (f *nestedFixtureTarget) TypeSchemaStatus(context.Context, uuid.UUID, uuid.UUID) (storage.TypeSchemaStatus, error) {
	return storage.TypeSchemaStatus{Definition: f.definition}, nil
}

func nestedACFFixture(t *testing.T) ([]byte, []byte, ACFCompilation, Mapping, Options) {
	t.Helper()
	dir := os.Getenv("PRESSPROUT_TEST_ACF_FIXTURES")
	if dir == "" {
		dir = filepath.Join("..", "..", "testdata", "wordpress")
	}
	read := func(name string) []byte {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	schema, wxr := read("acf-nested.json"), read("acf-nested.xml")
	opts := Options{SiteID: uuid.New(), ActorID: uuid.New()}
	target := storage.TypeDefinition{SiteID: opts.SiteID, TypeID: uuid.New(),
		Namespace: "synthetic", Key: "nested", Label: "Nested fixture"}
	compiled, err := CompileACF(bytes.NewReader(schema), target)
	if err != nil {
		t.Fatal(err)
	}
	mapping := Mapping{SourceKey: "nested-fixture", Types: map[string]TypeMapping{
		"post": {TypeID: target.TypeID, Locale: "en", Fields: compiled.Fields},
	}}
	return schema, wxr, compiled, mapping, opts
}

func assertNestedValues(t *testing.T, fields map[string]FieldMapping, values []storage.FieldValue) {
	t.Helper()
	if len(values) != 15 {
		t.Fatalf("got %d value occurrences, want 15", len(values))
	}
	sections := fields["field_sections"]
	byID := map[uuid.UUID]storage.FieldValue{}
	var decimals []string
	var flags []bool
	var headings []string
	for _, v := range values {
		byID[v.ID] = v
		switch v.FieldID {
		case fields["field_score"].FieldID:
			decimals = append(decimals, *v.Decimal)
		case fields["field_visible"].FieldID:
			flags = append(flags, *v.Boolean)
		case fields["field_headline"].FieldID, fields["field_tone"].FieldID:
			headings = append(headings, *v.Text)
		}
	}
	if !reflect.DeepEqual(decimals, []string{"1234.567890123456", "7.5"}) ||
		!reflect.DeepEqual(flags, []bool{true, false}) || !reflect.DeepEqual(headings, []string{"Notice text", "warning"}) {
		t.Fatal("descendants did not preserve exact scalar types and values")
	}
	for _, v := range values {
		entry := byID[v.ID]
		if v.FieldID == sections.FieldID {
			continue
		}
		if entry.ParentID == nil {
			t.Fatal("nested value lost its parent occurrence")
		}
		p, ok := byID[*entry.ParentID]
		if !ok || p.RowID == nil {
			t.Fatal("nested value lost its container row")
		}
		if v.FieldID == fields["field_score"].FieldID && p.FieldID != fields["field_details"].FieldID {
			t.Fatal("nested repeater/group hierarchy was flattened")
		}
	}
	layouts := sections.Layouts
	if values[1].FieldID != layouts["feature"].FieldID || values[len(values)-3].FieldID != layouts["notice"].FieldID {
		t.Fatal("flexible layout order did not follow the WXR slots")
	}
}

func TestACFNestedApply(t *testing.T) {
	schema, wxr, compiled, mapping, opts := nestedACFFixture(t)
	target := &nestedFixtureTarget{fakeTarget: fakeTarget{items: map[int64]storage.WordPressImportInput{}}, definition: compiled.Definition}
	run := func(raw []byte, want string) Report {
		t.Helper()
		report, err := Apply(t.Context(), target, bytes.NewReader(raw), bytes.NewReader(schema), mapping, opts)
		unresolved := want == "rejected" || want == "conflict"
		if report.Outcomes[want] != 1 || (unresolved && !errors.Is(err, ErrUnreconciled)) || (!unresolved && err != nil) {
			t.Fatalf("apply outcome %v, want %s, err %v", report.Outcomes, want, err)
		}
		return report
	}
	result := run(wxr, "created")
	if result.Inventory.Unsupported["acf_unresolved_references"] != 1 {
		t.Fatalf("foreign relationship was not counted as unresolved: %v", result.Inventory.Unsupported)
	}
	original := target.items[901]
	assertNestedValues(t, compiled.Fields, original.Draft.Values)
	run(wxr, "unchanged")
	if prior := target.items[901]; prior.Fingerprint != original.Fingerprint || !reflect.DeepEqual(prior.Draft.Values, original.Draft.Values) {
		t.Fatal("unchanged import did not produce identical row identities")
	}
	edited := bytes.Replace(wxr, []byte("Feature caption"), []byte("Edited caption"), 1)
	run(edited, "updated")
	next := target.items[901]
	for i, v := range original.Draft.Values {
		got := next.Draft.Values[i]
		if got.ID != v.ID || !reflect.DeepEqual(got.RowID, v.RowID) || !reflect.DeepEqual(got.ParentID, v.ParentID) {
			t.Fatalf("editing one value changed positional identity at %d", i)
		}
	}
	remapped := compiled.Fields["field_caption"]
	for _, field := range compiled.Definition.Fields {
		if field.ID == remapped.FieldID {
			field.ID, field.Key = uuid.New(), "replacement_caption"
			target.definition.Fields = append(target.definition.Fields, field)
			remapped.FieldID = field.ID
			break
		}
	}
	mapping.Types["post"].Fields["field_caption"] = remapped
	run(edited, "updated")
	if next.Fingerprint == target.items[901].Fingerprint {
		t.Fatal("changing the mapped target retained the previous checkpoint")
	}
	target.edited = 901
	run(wxr, "conflict")
	target.edited = 0
	broken := bytes.Replace(wxr, []byte(`s:7:"feature";`), []byte(`s:7:"unknown";`), 1)
	result = run(broken, "rejected")
	if len(result.Details) != 1 || !strings.Contains(result.Details[0].Reason, "unknown layout") {
		t.Fatalf("unknown layout failure was not recorded: %+v", result.Details)
	}
	for _, corrupt := range []struct{ before, after, reason string }{
		{`<wp:meta_key>sections_0_entries</wp:meta_key><wp:meta_value>2`,
			`<wp:meta_key>sections_0_entries</wp:meta_key><wp:meta_value>1001`, "row count"},
		{`<wp:meta_key>_sections_0_entries_0_details_score</wp:meta_key><wp:meta_value>field_score`,
			`<wp:meta_key>_sections_0_entries_0_details_score</wp:meta_key><wp:meta_value>field_visible`, "inconsistent"},
		{`<wp:meta_value>warning</wp:meta_value>`, `<wp:meta_value>Warning</wp:meta_value>`, "declared key"},
	} {
		modified := bytes.Replace(wxr, []byte(corrupt.before), []byte(corrupt.after), 1)
		report := run(modified, "rejected")
		if len(report.Details) != 1 || !strings.Contains(report.Details[0].Reason, corrupt.reason) {
			t.Fatalf("invalid positional metadata failure missing %q", corrupt.reason)
		}
	}
}

func TestACFLayoutNamesRejectGeneralPHPSerialization(t *testing.T) {
	for _, input := range []string{
		`O:8:"stdClass":0:{}`, `a:1:{i:0;r:1;}`, `a:1:{i:1;s:1:"x";}`, `a:1:{i:0;s:3:"x";}`,
		`a:2:{i:0;s:1:"x";}`, `a:1:{i:0;s:1:"x";}garbage`, `a:1001:{}`,
	} {
		if _, err := readACFLayoutNames(input); err == nil {
			t.Errorf("accepted a non-layout serialization %q", input)
		}
	}
}

func TestACFNestedDatabaseContract(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" || os.Getenv("PRESSPROUT_TEST_ENGINE") == "" ||
		os.Getenv("PRESSPROUT_TEST_DSN") == "" {
		t.Skip("nested round-trip requires a configured disposable database")
	}
	schema, wxr, compiled, mapping, opts := nestedACFFixture(t)
	ctx := t.Context()
	db, err := storage.Open(ctx, storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.ProvisionType(ctx, compiled.Definition); err != nil {
		t.Fatal(err)
	}
	// The schema carries editor hints. Their presence on a field must never
	// manufacture an occurrence or replace a saved WXR value during import.
	status, err := db.TypeSchemaStatus(ctx, opts.SiteID, compiled.Definition.TypeID)
	if err != nil {
		t.Fatal(err)
	}
	var tabs []storage.FieldTab
	seenTabs := make(map[uuid.UUID]bool)
	storedDefaults := make(map[uuid.UUID]storage.FieldDefault)
	for _, field := range status.Definition.Fields {
		if field.EditorTab.ID != uuid.Nil && !seenTabs[field.EditorTab.ID] {
			tabs = append(tabs, field.EditorTab)
			seenTabs[field.EditorTab.ID] = true
		}
		if field.EditorDefault != "" {
			storedDefaults[field.ID] = field.EditorDefault
		}
	}
	if len(storedDefaults) == 0 {
		t.Fatal("imported editor defaults are missing from the registered type")
	}
	for _, field := range compiled.Definition.Fields {
		if storedDefaults[field.ID] != field.EditorDefault {
			t.Fatalf("editor default changed during registration for field %s", field.Key)
		}
	}
	if len(tabs) != 3 || tabs[0].Label != "Measurement" || tabs[1].Label != "Display" || tabs[2].Label != "Field notes" ||
		tabs[0].GroupID != tabs[1].GroupID || tabs[1].GroupID != tabs[2].GroupID || tabs[2].Placement != "left" {
		t.Fatal("the imported editor tab group did not survive type registration")
	}
	report, err := Apply(ctx, db, bytes.NewReader(wxr), bytes.NewReader(schema), mapping, opts)
	if err != nil || report.Outcomes["created"] != 1 || len(report.Details) != 1 || report.Details[0].Result == nil {
		t.Fatalf("nested import failed: %v, %v", report.Outcomes, err)
	}
	result := report.Details[0].Result
	draft, err := db.GetRevision(ctx, result.ContentID, compiled.Definition.TypeID, result.Revision)
	if err != nil {
		t.Fatal(err)
	}
	assertNestedValues(t, compiled.Fields, draft.Values)
	// Submit well-formed rows through the same draft writer as the API. Both
	// failures must leave the imported version available for the real edit.
	sections := compiled.Fields["field_sections"]
	for _, selection := range [][]string{{"feature"}, {"feature", "feature", "notice"}} {
		var values []storage.FieldValue
		for index, name := range selection {
			rowID, choiceID := uuid.New(), uuid.New()
			rowIdentity, choiceIdentity := uuid.New(), uuid.New()
			choice := sections.Layouts[name]
			values = append(values,
				storage.FieldValue{ID: rowID, FieldID: sections.FieldID, Kind: "container", State: "container",
					Layout: &sections.Layout, RowID: &rowIdentity, Ordinal: int64(index)},
				storage.FieldValue{ID: choiceID, ParentID: &rowID, FieldID: choice.FieldID, Kind: "container", State: "container",
					Layout: &choice.Layout, RowID: &choiceIdentity})
		}
		_, err := db.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: draft.TypeID, EditorID: opts.ActorID,
			ExpectedVersion: result.Version, Title: draft.Title, Slug: draft.Slug, Body: draft.Body, Values: values})
		if !errors.Is(err, storage.ErrInvalid) {
			t.Fatalf("layout counts accepted or unexpected error for %v: %v", selection, err)
		}
	}
	saved, err := db.SaveDraft(ctx, storage.SaveDraftInput{ContentID: draft.ContentID, TypeID: draft.TypeID,
		EditorID: opts.ActorID, ExpectedVersion: result.Version, Title: "Editorial revision", Slug: draft.Slug,
		Body: draft.Body, Values: draft.Values})
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := db.GetRevision(ctx, draft.ContentID, draft.TypeID, saved.Revision)
	if err != nil || !reflect.DeepEqual(reopened.Values, draft.Values) {
		t.Fatalf("editorial save changed nested identities or typed values: %v", err)
	}
	report, err = Apply(ctx, db, bytes.NewReader(wxr), bytes.NewReader(schema), mapping, opts)
	if !errors.Is(err, ErrUnreconciled) || report.Outcomes["conflict"] != 1 {
		t.Fatalf("reimport replaced an editorial revision: %v, %v", report.Outcomes, err)
	}
	// Changing a starting value on a populated type creates a new schema
	// version. Reopening the existing revision must recover the saved values.
	next := compiled.Definition
	next.Fields = slices.Clone(next.Fields)
	for i := range next.Fields {
		if next.Fields[i].ID == compiled.Fields["field_caption"].FieldID {
			next.Fields[i].EditorDefault, err = storage.NewFieldDefault([]byte(`"New caption for future entries"`))
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if version, err := db.UpdateTypeSchema(ctx, next, 1); err != nil || version != 2 {
		t.Fatalf("change an editor default on a populated type: version=%d err=%v", version, err)
	}
	reopened, err = db.GetRevision(ctx, draft.ContentID, draft.TypeID, saved.Revision)
	if err != nil || reopened.SchemaVersion != 1 || !reflect.DeepEqual(reopened.Values, draft.Values) {
		t.Fatalf("changed editor default affected a retained revision: %v", err)
	}
}
