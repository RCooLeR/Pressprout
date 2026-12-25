package storage

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestFieldValueBudget(t *testing.T) {
	outer := FieldDefinition{ID: uuid.New(), Key: "outer", Kind: "container", Layout: "outer", MinRows: 100}
	inner := FieldDefinition{ID: uuid.New(), Key: "inner", ParentID: outer.ID, Kind: "container", Layout: "inner", MinRows: 99}
	check := func(want bool, fields ...FieldDefinition) {
		t.Helper()
		err := ValidateTypeDefinition(TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "article", Label: "Article", Fields: fields})
		if want && err != nil || !want && !errors.Is(err, ErrInvalid) {
			t.Fatalf("want feasible=%v, got %v", want, err)
		}
	}
	check(true, outer, inner) // 100 parents and 9,900 children
	inner.MinRows = 100
	check(false, outer, inner)
	outer.MinRows = 0
	check(true, outer, inner)
	outer.MinRows = MaxFieldValues
	toggle := FieldDefinition{ID: uuid.New(), Key: "enabled", Kind: "boolean"}
	outer.Conditions, _ = NewFieldConditions([][]FieldPredicate{{{Controller: toggle.ID, Operator: FieldEqual, Value: "1"}}})
	check(true, toggle, outer, inner)
	outer.Conditions = ""
	chain := []FieldDefinition{outer}
	for range MaxNestingDepth {
		next := outer
		next.ID, next.ParentID = uuid.New(), chain[len(chain)-1].ID
		chain = append(chain, next)
	}
	check(false, chain...)

	outer.OneLayout, outer.MinRows, inner.MinRows = true, MaxFieldValues/2, 0
	check(true, outer, inner)
	outer.MinRows++
	check(false, outer, inner)
	outer.MinRows--
	other := FieldDefinition{ID: uuid.New(), Key: "other", ParentID: outer.ID, Kind: "container", Layout: "other"}
	child := FieldDefinition{ID: uuid.New(), Key: "label", ParentID: other.ID, Kind: "text", Required: true}
	check(true, outer, inner, other, child)
	inner.LayoutMaxRows = outer.MinRows - 1
	check(false, outer, inner, other, child)
	inner.LayoutMaxRows, other.LayoutMinRows = 0, 1
	check(false, outer, inner, other, child)
}

func TestFlexibleLayoutQuotas(t *testing.T) {
	group, list, toggle, gated := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	plain, limited, conditional := uuid.New(), uuid.New(), uuid.New()
	show, err := NewFieldConditions([][]FieldPredicate{{{Controller: toggle, Operator: FieldEqual, Value: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	enable, err := NewFieldConditions([][]FieldPredicate{{{Controller: gated, Operator: FieldEqual, Value: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	fields := []FieldDefinition{
		{ID: group, Key: "rows", Kind: "container", Layout: "group"},
		{ID: list, ParentID: group, Key: "list", Kind: "container", Layout: "flexible", OneLayout: true, Conditions: enable},
		{ID: toggle, ParentID: group, Key: "toggle", Kind: "boolean"},
		{ID: gated, ParentID: group, Key: "gated", Kind: "boolean"},
		{ID: plain, ParentID: list, Key: "plain", Kind: "container", Layout: "plain"},
		{ID: limited, ParentID: list, Key: "limited", Kind: "container", Layout: "limited", LayoutMinRows: 1, LayoutMaxRows: 1},
		{ID: conditional, ParentID: list, Key: "conditional", Kind: "container", Layout: "conditional", LayoutMinRows: 1, Conditions: show},
	}
	row := func(field uuid.UUID, parent *uuid.UUID, ordinal int64, layout string) FieldValue {
		id := uuid.New()
		return FieldValue{ID: uuid.New(), FieldID: field, ParentID: parent, Ordinal: ordinal, Kind: "container", State: "container", RowID: &id, Layout: &layout}
	}
	scope := func(ordinal int64, visible, active bool, variants ...uuid.UUID) []FieldValue {
		groupRow := row(group, nil, ordinal, "group")
		values := []FieldValue{groupRow,
			{ID: uuid.New(), FieldID: toggle, ParentID: &groupRow.ID, Kind: "boolean", State: "scalar", Boolean: &active},
			{ID: uuid.New(), FieldID: gated, ParentID: &groupRow.ID, Ordinal: 1, Kind: "boolean", State: "scalar", Boolean: &visible}}
		labels := map[uuid.UUID]string{plain: "plain", limited: "limited", conditional: "conditional"}
		for i, variant := range variants {
			flexible := row(list, &groupRow.ID, int64(i+2), "flexible")
			values = append(values, flexible)
			if variant != uuid.Nil {
				values = append(values, row(variant, &flexible.ID, 0, labels[variant]))
			}
		}
		return values
	}
	for _, tc := range []struct {
		name string
		rows []FieldValue
		want bool
	}{
		{"missing parent", nil, true},
		{"optional empty", scope(0, true, true), true},
		{"incomplete flexible row", scope(0, true, false, uuid.Nil), false},
		{"unconditional minimum", scope(0, true, false, plain), false},
		{"inactive conditional minimum", scope(0, true, false, limited), true},
		{"active conditional minimum", scope(0, true, true, limited), false},
		{"both minima satisfied", scope(0, true, true, limited, conditional), true},
		{"hidden list waives minima", scope(0, false, true, plain), true},
		{"hidden list retains maximum", scope(0, false, true, limited, limited), false},
		{"each parent has its own maximum", append(scope(0, true, false, limited), scope(1, true, false, limited)...), true},
		{"each parent has its own minimum", append(scope(0, true, false, limited), scope(1, true, false, plain)...), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validateValues(fields, tc.rows)
			if tc.want && err != nil || !tc.want && !errors.Is(err, ErrInvalid) {
				t.Fatalf("quota wanted valid=%t, got %v", tc.want, err)
			}
		})
	}
	null := scope(0, true, true)
	null = append(null, FieldValue{ID: uuid.New(), FieldID: list, ParentID: &null[0].ID, Ordinal: 2, Kind: "container", State: "null"})
	if _, err := validateValues(fields, null); err != nil {
		t.Fatalf("explicit null optional list did not waive its minima: %v", err)
	}
	required := slices.Clone(fields)
	required[1].Required = true
	if _, err := validateValues(required, null); !errors.Is(err, ErrInvalid) {
		t.Fatalf("required active list accepted null: %v", err)
	}
}

func TestFlexibleLayoutQuotaDefinitions(t *testing.T) {
	list := FieldDefinition{ID: uuid.New(), Key: "list", Kind: "container", Layout: "flexible", OneLayout: true}
	choice := func(name string) FieldDefinition {
		return FieldDefinition{ID: uuid.New(), ParentID: list.ID, Key: name, Layout: name, Kind: "container", LayoutMinRows: 1, LayoutMaxRows: 1}
	}
	base := []FieldDefinition{list, choice("one"), choice("two")}
	for _, tc := range []struct {
		name  string
		alter func([]FieldDefinition)
	}{
		{"direct choice only", func(f []FieldDefinition) { f[0].LayoutMinRows = 1 }},
		{"parent must be flexible", func(f []FieldDefinition) { f[0].OneLayout = false }},
		{"positive bounds", func(f []FieldDefinition) { f[1].LayoutMinRows = -1 }},
		{"bounded capacity", func(f []FieldDefinition) { f[1].LayoutMaxRows = MaxFieldValues + 1 }},
		{"individual bound contradiction", func(f []FieldDefinition) { f[1].LayoutMinRows = 2 }},
		{"choice minima exceed list maximum", func(f []FieldDefinition) { f[0].MaxRows = 1 }},
		{"choice capacity below list minimum", func(f []FieldDefinition) { f[0].MinRows = 3 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := slices.Clone(base)
			tc.alter(fields)
			if err := validateFields(fields); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invalid flexible quotas accepted: %v", err)
			}
		})
	}
	existing := TypeDefinition{Fields: base}
	added := TypeDefinition{Fields: append(slices.Clone(base), choice("added"))}
	if conflicts := CompareTypeDefinitions(existing, added); len(conflicts) != 1 || conflicts[0].Code != "required_field_added" {
		t.Fatalf("a new mandatory choice was not reported: %+v", conflicts)
	}
	added.Fields[3].LayoutMinRows = 0
	if conflicts := CompareTypeDefinitions(existing, added); len(conflicts) != 0 {
		t.Fatalf("a new optional layout was rejected: %+v", conflicts)
	}
	added.Fields[1].LayoutMaxRows = 2
	if conflicts := CompareTypeDefinitions(existing, added); len(conflicts) != 1 || conflicts[0].Code != "field_contract_changed" {
		t.Fatalf("changing existing quota bounds was not reported: %+v", conflicts)
	}

	// Required fields and row minima are allowed inside a newly added optional
	// container, and still refused at the top level or inside existing containers.
	optList := FieldDefinition{ID: uuid.New(), Key: "blocks", Kind: "container", OneLayout: true}
	existingBlock := FieldDefinition{ID: uuid.New(), ParentID: optList.ID, Key: "hero", Layout: "hero", Kind: "container"}
	baseDef := TypeDefinition{Fields: []FieldDefinition{optList, existingBlock}}
	with := func(extra ...FieldDefinition) TypeDefinition {
		return TypeDefinition{Fields: append(slices.Clone(baseDef.Fields), extra...)}
	}
	// New optional block with optional field -> accepted.
	optBlock := FieldDefinition{ID: uuid.New(), ParentID: optList.ID, Key: "quote", Layout: "quote", Kind: "container"}
	optText := FieldDefinition{ID: uuid.New(), ParentID: optBlock.ID, Key: "note", Kind: "text"}
	if conflicts := CompareTypeDefinitions(baseDef, with(optBlock, optText)); len(conflicts) != 0 {
		t.Fatalf("new optional block with optional field rejected: %+v", conflicts)
	}
	// New optional block with required field and nested min-rows repeater -> accepted.
	reqText := FieldDefinition{ID: uuid.New(), ParentID: optBlock.ID, Key: "words", Kind: "text", Required: true}
	minEntries := FieldDefinition{ID: uuid.New(), ParentID: optBlock.ID, Key: "entries", Kind: "container", MinRows: 3}
	if conflicts := CompareTypeDefinitions(baseDef, with(optBlock, reqText, minEntries)); len(conflicts) != 0 {
		t.Fatalf("new optional block with required/min_rows child rejected: %+v", conflicts)
	}
	// New optional repeater at top level with required member -> accepted.
	topRepeater := FieldDefinition{ID: uuid.New(), Key: "items", Kind: "container"}
	repMember := FieldDefinition{ID: uuid.New(), ParentID: topRepeater.ID, Key: "title", Kind: "text", Required: true}
	if conflicts := CompareTypeDefinitions(baseDef, with(topRepeater, repMember)); len(conflicts) != 0 {
		t.Fatalf("new optional repeater with required member rejected: %+v", conflicts)
	}
	// Required field in an existing block -> refused.
	inExisting := FieldDefinition{ID: uuid.New(), ParentID: existingBlock.ID, Key: "req", Kind: "text", Required: true}
	if conflicts := CompareTypeDefinitions(baseDef, with(inExisting)); len(conflicts) != 1 || conflicts[0].Code != "required_field_added" {
		t.Fatalf("required field in existing block = %+v, want required_field_added", conflicts)
	}
	// Required field at the top -> refused.
	topReq := FieldDefinition{ID: uuid.New(), Key: "req_top", Kind: "text", Required: true}
	if conflicts := CompareTypeDefinitions(baseDef, with(topReq)); len(conflicts) != 1 || conflicts[0].Code != "required_field_added" {
		t.Fatalf("required field at top = %+v, want required_field_added", conflicts)
	}
	// New required block -> refused.
	reqBlock := FieldDefinition{ID: uuid.New(), ParentID: optList.ID, Key: "banner", Layout: "banner", Kind: "container", LayoutMinRows: 1}
	if conflicts := CompareTypeDefinitions(baseDef, with(reqBlock)); len(conflicts) != 1 || conflicts[0].Code != "required_field_added" {
		t.Fatalf("new required block = %+v, want required_field_added", conflicts)
	}
	// New group with a minimum of rows at the top -> refused.
	minGroup := FieldDefinition{ID: uuid.New(), Key: "min_group", Kind: "container", MinRows: 1}
	if conflicts := CompareTypeDefinitions(baseDef, with(minGroup)); len(conflicts) != 1 || conflicts[0].Code != "required_field_added" {
		t.Fatalf("new group with min_rows = %+v, want required_field_added", conflicts)
	}
	// New optional group inside a new required group inside a new optional list -> accepted.
	newOptList := FieldDefinition{ID: uuid.New(), Key: "new_list", Kind: "container"}
	newReqGroup := FieldDefinition{ID: uuid.New(), ParentID: newOptList.ID, Key: "req_group", Kind: "container", Required: true}
	newOptInner := FieldDefinition{ID: uuid.New(), ParentID: newReqGroup.ID, Key: "opt_inner", Kind: "container"}
	innerReq := FieldDefinition{ID: uuid.New(), ParentID: newOptInner.ID, Key: "leaf", Kind: "text", Required: true}
	if conflicts := CompareTypeDefinitions(baseDef, with(newOptList, newReqGroup, newOptInner, innerReq)); len(conflicts) != 0 {
		t.Fatalf("new optional group inside new required group inside new optional list rejected: %+v", conflicts)
	}
	// New optional group inside a new required group inside an EXISTING optional list -> refused on the new required group.
	reqInExistingList := FieldDefinition{ID: uuid.New(), ParentID: optList.ID, Key: "req_in_existing", Layout: "req_in_existing", Kind: "container", Required: true}
	optInsideReq := FieldDefinition{ID: uuid.New(), ParentID: reqInExistingList.ID, Key: "opt_in_req", Kind: "container"}
	reqInsideOpt := FieldDefinition{ID: uuid.New(), ParentID: optInsideReq.ID, Key: "leaf_in_opt", Kind: "text", Required: true}
	if conflicts := CompareTypeDefinitions(baseDef, with(reqInExistingList, optInsideReq, reqInsideOpt)); len(conflicts) != 1 || conflicts[0].Code != "required_field_added" || *conflicts[0].FieldID != reqInExistingList.ID {
		t.Fatalf("new required group inside existing list = %+v, want required_field_added on req_in_existing", conflicts)
	}
}
