package storage

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestArticleReferenceListValues(t *testing.T) {
	list := FieldDefinition{ID: uuid.New(), Key: "related", Kind: "reference", ReferenceEditor: "article", ReferenceList: true}
	first := FieldValue{ID: uuid.New(), FieldID: list.ID, State: "scalar", Kind: "reference", Reference: new(uuid.New())}
	second := FieldValue{ID: uuid.New(), FieldID: list.ID, State: "scalar", Kind: "reference", Reference: new(uuid.New()), Ordinal: 1}
	null := FieldValue{ID: uuid.New(), FieldID: list.ID, State: "null", Kind: "reference", Ordinal: 2}
	duplicate := second
	duplicate.Reference = first.Reference

	for _, tc := range []struct {
		name     string
		values   []FieldValue
		min, max int
		required bool
		invalid  bool
	}{
		{name: "absent"},
		{name: "null", values: []FieldValue{null}},
		{name: "ordered", values: []FieldValue{second, first}, min: 2, max: 2, required: true},
		{name: "duplicate target", values: []FieldValue{first, duplicate}, invalid: true},
		{name: "mixed null", values: []FieldValue{first, null}, invalid: true},
		{name: "too many", values: []FieldValue{first, second}, max: 1, invalid: true},
		{name: "too few", values: []FieldValue{first}, min: 2, invalid: true},
		{name: "required null", values: []FieldValue{null}, required: true, invalid: true},
		{name: "required absent", required: true, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			field := list
			field.MinRows, field.MaxRows, field.Required = tc.min, tc.max, tc.required
			values, err := validateValues([]FieldDefinition{field}, tc.values)
			if tc.invalid {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("expected invalid list, got %v", err)
				}
				return
			}
			if err != nil || !slices.EqualFunc(values, tc.values, func(got, want FieldValue) bool {
				return got.ID == want.ID && got.Ordinal == want.Ordinal
			}) {
				t.Fatalf("validation lost occurrence identity or ordinal: %v", err)
			}
		})
	}
	for _, editor := range []string{"", "file"} {
		field := list
		field.ReferenceEditor = editor
		if err := validateFields([]FieldDefinition{field}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid list picker %q accepted: %v", editor, err)
		}
	}
	single := list
	single.ReferenceList = false
	if _, err := validateValues([]FieldDefinition{single}, []FieldValue{first, second}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("single reference accepted multiple occurrences: %v", err)
	}
	if conflicts := fieldConflicts([]FieldDefinition{single}, []FieldDefinition{list}); len(conflicts) != 1 || conflicts[0].Code != "field_contract_changed" {
		t.Fatalf("changing reference cardinality should produce a schema conflict: %+v", conflicts)
	}
}

func TestArticleReferenceListLimitsPerParent(t *testing.T) {
	rows := FieldDefinition{ID: uuid.New(), Key: "rows", Kind: "container", Layout: "repeater"}
	show := FieldDefinition{ID: uuid.New(), ParentID: rows.ID, Key: "show", Kind: "boolean"}
	condition, err := NewFieldConditions([][]FieldPredicate{{{Controller: show.ID, Operator: FieldEqual, Value: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	list := FieldDefinition{ID: uuid.New(), ParentID: rows.ID, Key: "related", Kind: "reference", ReferenceEditor: "article",
		ReferenceList: true, Conditions: condition, Required: true, MinRows: 1, MaxRows: 1}
	fields := []FieldDefinition{rows, show, list}
	first := FieldValue{ID: uuid.New(), FieldID: rows.ID, State: "container", Kind: "container", Layout: &rows.Layout, RowID: new(uuid.New())}
	second := FieldValue{ID: uuid.New(), FieldID: rows.ID, State: "container", Kind: "container", Layout: &rows.Layout, RowID: new(uuid.New()), Ordinal: 1}
	visible := FieldValue{ID: uuid.New(), FieldID: show.ID, ParentID: &first.ID, State: "scalar", Kind: "boolean", Boolean: new(true)}
	selected := FieldValue{ID: uuid.New(), FieldID: list.ID, ParentID: &first.ID, State: "scalar", Kind: "reference", Reference: new(uuid.New()), Ordinal: 1}
	hidden := selected
	hidden.ID, hidden.ParentID = uuid.New(), &second.ID
	values := []FieldValue{first, second, visible, selected}
	if _, err := validateValues(fields, values[:3]); !errors.Is(err, ErrInvalid) {
		t.Fatalf("visible parent waived its requirement: %v", err)
	}
	if _, err := validateValues(fields, values); err != nil {
		t.Fatalf("hidden parent enforced its minimum: %v", err)
	}
	values = append(values, hidden)
	if _, err := validateValues(fields, values); err != nil {
		t.Fatalf("selection in a separate parent consumed another parent's quota: %v", err)
	}
	other := hidden
	other.ID, other.Reference, other.Ordinal = uuid.New(), new(uuid.New()), 2
	if _, err := validateValues(fields, append(values, other)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("hidden parent waived its maximum: %v", err)
	}
}

func TestArticleReferenceListSchemaTransfer(t *testing.T) {
	list := FieldDefinition{ID: uuid.New(), Key: "related", Kind: "reference", ReferenceEditor: "article",
		ReferenceList: true, Required: true, MinRows: 2, MaxRows: 5}
	def := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "related", Label: "Related", Fields: []FieldDefinition{list}}
	raw, err := json.Marshal(NewSchemaEnvelope(TypeSchemaStatus{Version: 1, Definition: def}))
	if err != nil {
		t.Fatal(err)
	}
	var envelope SchemaEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	target, err := envelope.Destination(uuid.New(), uuid.New())
	if err != nil || !slices.Equal(target.Fields, def.Fields) {
		t.Fatalf("schema transfer lost the reference list definition: %+v (%v)", target.Fields, err)
	}
}

func TestArticleReferenceListContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	list := FieldDefinition{ID: uuid.New(), Key: "related", Kind: "reference", ReferenceEditor: "article", ReferenceList: true, Filterable: true}
	def := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "related", Label: "Related", Fields: []FieldDefinition{list}}
	if err := store.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}
	create := func(locale, slug string, values []FieldValue) Snapshot {
		t.Helper()
		got, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: contractActor,
			EditorID: contractActor, Locale: locale, Title: slug, Slug: slug, Body: []byte("[]"), Values: values})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := create("en", "first", nil)
	second := create("en", "second", nil)
	otherLocale := create("uk", "other", nil)
	selection := func(target uuid.UUID, ordinal int64) FieldValue {
		return FieldValue{ID: uuid.New(), FieldID: list.ID, State: "scalar", Kind: "reference", Reference: &target, Ordinal: ordinal}
	}
	source := create("en", "source", []FieldValue{selection(first.ContentID, 0), selection(second.ContentID, 1)})
	if _, err := store.Trash(ctx, PublicationChange{SiteID: contractSite, ContentID: first.ContentID, ActorID: contractActor, ExpectedVersion: first.Version}); err != nil {
		t.Fatal(err)
	}
	reordered := slices.Clone(source.Values)
	reordered[0].Ordinal, reordered[1].Ordinal = reordered[1].Ordinal, reordered[0].Ordinal
	in := SaveDraftInput{ContentID: source.ContentID, TypeID: contractType, EditorID: contractActor, ExpectedVersion: source.Version,
		Title: source.Title, Slug: source.Slug, Body: source.Body, ReferenceScope: &EditorialScope{SiteID: contractSite, Reach: LocaleReach("en")}}
	in.Values = append(slices.Clone(reordered), selection(otherLocale.ContentID, 2))
	if _, err := store.SaveDraft(ctx, in); !errors.Is(err, ErrArticleReferenceUnavailable) {
		t.Fatalf("new selection outside the editorial scope was accepted: %v", err)
	}
	in.Values = reordered
	saved, err := store.SaveDraft(ctx, in)
	if err != nil {
		t.Fatalf("an existing selection was rejected during reorder: %v", err)
	}
	if _, err := store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: source.ContentID, ActorID: contractActor, ExpectedVersion: saved.Version},
		HostID:            contractHost, Path: "/en/source", Revision: saved.Revision, Visibility: "public",
	}); err != nil {
		t.Fatal(err)
	}
	selectSQL := store.bind("SELECT value_id,ordinal FROM published_field_values WHERE content_id=? AND field_id=? ORDER BY ordinal")
	rows, err := store.db.QueryContext(ctx, selectSQL, store.id(source.ContentID), store.id(list.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for _, want := range []FieldValue{reordered[1], reordered[0]} {
		var id uuid.UUID
		var ordinal int64
		if !rows.Next() {
			t.Fatalf("missing published occurrence: %v", rows.Err())
		}
		if err := rows.Scan(&id, &ordinal); err != nil || id != want.ID || ordinal != want.Ordinal {
			t.Fatalf("published occurrence = %s at %d, want %s at %d (%v)", id, ordinal, want.ID, want.Ordinal, err)
		}
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatalf("unexpected published occurrence or query error: %v", rows.Err())
	}
}
