package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestSchemaEnvelopeDestination(t *testing.T) {
	source := TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "articles", Label: "Articles"}
	envelope := NewSchemaEnvelope(TypeSchemaStatus{Version: 7, Definition: source})
	site, target := uuid.New(), uuid.New()
	got, err := envelope.Destination(site, target)
	if err != nil || got.SiteID != site || got.TypeID != target || envelope.SourceSchemaVersion != 7 ||
		envelope.Definition.SiteID != source.SiteID || envelope.Definition.TypeID != source.TypeID {
		t.Fatalf("destination changed source metadata or ignored identity mapping: %+v, %v", got, err)
	}
	got, err = envelope.Destination(site, uuid.Nil)
	if err != nil || got.TypeID != source.TypeID {
		t.Fatalf("default target did not preserve type identity: %+v, %v", got, err)
	}
	if _, err := envelope.Destination(uuid.Nil, target); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid destination site returned %v", err)
	}
	envelope.Definition.Key = ""
	if _, err := envelope.Destination(site, target); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid definition returned %v", err)
	}
	envelope.Version = 2
	if _, err := envelope.Destination(site, target); !errors.Is(err, ErrSchemaFormat) {
		t.Fatalf("unknown format returned %v", err)
	}
}

func TestSchemaImportContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	def := TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "transfer", Key: "articles", Label: "Articles",
		Fields: []FieldDefinition{{ID: uuid.New(), Key: "summary", Kind: "text"}}}
	check := func(plan SchemaImportPlan, err error, action string, current, applied int64, want error) {
		t.Helper()
		var version int64
		if plan.Schema != nil {
			version = plan.Schema.Version
		}
		if !errors.Is(err, want) || plan.Action != action || plan.CurrentVersion != current || version != applied {
			t.Fatalf("unexpected plan %+v, %v, want %s current=%d applied=%d error=%v", plan, err, action, current, applied, want)
		}
	}
	plan, err := store.PlanSchemaImport(ctx, def)
	check(plan, err, "create", 0, 0, nil)
	plan, err = store.ApplySchemaImport(ctx, def, 1)
	check(plan, err, "create", 0, 0, ErrSchemaVersionMismatch)
	createInterrupted := errors.New("interrupt type registration")
	store.provisionHook = func(point string) error {
		if point == "provision.reserved" {
			return createInterrupted
		}
		return nil
	}
	plan, err = store.ApplySchemaImport(ctx, def, 0)
	check(plan, err, "create", 0, 0, createInterrupted)
	store.provisionHook = nil
	plan, err = store.PlanSchemaImport(ctx, def)
	check(plan, err, "create", 0, 0, nil)
	plan, err = store.ApplySchemaImport(ctx, def, 0)
	check(plan, err, "create", 0, 1, nil)
	plan, err = store.ApplySchemaImport(ctx, def, 0)
	check(plan, err, "unchanged", 1, 0, ErrSchemaVersionMismatch)
	plan, err = store.ApplySchemaImport(ctx, def, 1)
	check(plan, err, "unchanged", 1, 1, nil)

	filtered := def
	filtered.Fields = []FieldDefinition{def.Fields[0]}
	filtered.Fields[0].Filterable = true
	filtered.Groups = []FieldGroup{{Key: "details", Title: "Details"}}
	interrupted := errors.New("interrupt the projection build")
	store.provisionHook = func(point string) error {
		if point == "schema.reserved" {
			return interrupted
		}
		return nil
	}
	plan, err = store.ApplySchemaImport(ctx, filtered, 1)
	check(plan, err, "update", 1, 0, interrupted)
	store.provisionHook = nil
	changed := filtered
	changed.Groups = []FieldGroup{{Key: "details", Title: "Changed"}}
	plan, err = store.ApplySchemaImport(ctx, changed, 1)
	check(plan, err, "conflict", 1, 0, ErrConflict)
	plan, err = store.PlanSchemaImport(ctx, filtered)
	check(plan, err, "update", 1, 0, nil)
	plan, err = store.PlanSchemaImport(ctx, def)
	check(plan, err, "conflict", 1, 0, nil)
	if len(plan.Conflicts) != 1 || plan.Conflicts[0].Code != "schema_update_pending" {
		t.Fatalf("wrong pending conflict: %+v", plan)
	}
	plan, err = store.ApplySchemaImport(ctx, def, 1)
	check(plan, err, "conflict", 1, 0, ErrConflict)
	plan, err = store.ApplySchemaImport(ctx, filtered, 1)
	check(plan, err, "update", 1, 2, nil)
	plan, err = store.ApplySchemaImport(ctx, filtered, 1)
	check(plan, err, "unchanged", 2, 0, ErrSchemaVersionMismatch)

	renamed := filtered
	renamed.Fields = []FieldDefinition{filtered.Fields[0]}
	renamed.Fields[0].Key = "brief"
	type result struct {
		plan SchemaImportPlan
		err  error
	}
	start, results := make(chan struct{}), make(chan result, 2)
	for range 2 {
		go func() {
			<-start
			plan, err := store.ApplySchemaImport(ctx, renamed, 2)
			results <- result{plan, err}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	check(first.plan, first.err, "update", 2, 3, nil)
	check(second.plan, second.err, "unchanged", 3, 0, ErrSchemaVersionMismatch)

	large := TypeDefinition{SiteID: contractSite, TypeID: uuid.New(), Namespace: "transfer", Key: "large", Label: "Large schema",
		Fields: nearLimitSchemaFields(t)}
	plan, err = store.ApplySchemaImport(ctx, large, 0)
	check(plan, err, "create", 0, 1, nil)
	retained, err := store.TypeSchemaStatus(ctx, large.SiteID, large.TypeID)
	if err != nil || !slices.Equal(retained.Definition.Fields, large.Fields) {
		t.Fatalf("large schema did not survive the engine's JSON representation: %v", err)
	}
	envelope := NewSchemaEnvelope(retained)
	encoded, err := json.Marshal(envelope)
	if err != nil || len(encoded) > MaxSchemaTransferBytes {
		t.Fatalf("large retained schema exceeded transfer size: %d, %v", len(encoded), err)
	}
	if _, err := envelope.Destination(large.SiteID, large.TypeID); err != nil {
		t.Fatalf("exported large schema was not importable: %v", err)
	}
	plan, err = store.ApplySchemaImport(ctx, retained.Definition, 1)
	check(plan, err, "unchanged", 1, 1, nil)

	// A file for the sibling type can be pointed at this type's UUID. The
	// preview must identify the same destination version and problem as apply.
	wrongTarget := renamed
	wrongTarget.Key = large.Key
	preview, err := store.PlanSchemaImport(ctx, wrongTarget)
	check(preview, err, "conflict", 3, 0, nil)
	plan, err = store.ApplySchemaImport(ctx, wrongTarget, 3)
	check(plan, err, "conflict", 3, 0, ErrConflict)
	if len(plan.Conflicts) != 1 || plan.Conflicts[0].Code != "type_identity_mismatch" ||
		!slices.Equal(preview.Conflicts, plan.Conflicts) {
		t.Fatal("preview and apply disagreed on the selected destination")
	}
}

func TestDecodeExpandedRetainedSchema(t *testing.T) {
	fields := nearLimitSchemaFields(t)
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != MaxJSONBytes-8 {
		t.Fatalf("schema fixture misses the canonical limit: %d", len(raw))
	}
	var expanded bytes.Buffer
	if err := json.Indent(&expanded, raw, "", " "); err != nil {
		t.Fatal(err)
	}
	if expanded.Len() <= MaxJSONBytes {
		t.Fatal("schema fixture did not exceed the compact limit after expansion")
	}
	var conditions bytes.Buffer
	if err := json.Indent(&conditions, []byte(fields[1].Conditions), "", " "); err != nil {
		t.Fatal(err)
	}
	if conditions.Len() <= maxFieldConditionBytes {
		t.Fatal("condition fixture did not exceed its compact limit after expansion")
	}
	// PostgreSQL and MySQL can output literal HTML characters rather than
	// Go's default escapes; the comparison checks canonical Go values.
	normalized := bytes.ReplaceAll(expanded.Bytes(), []byte(`\u0026`), []byte("&"))
	if got, err := decodeSchemaDefinition(normalized); err != nil || !slices.Equal(got, fields) {
		t.Fatalf("expanded schema changed canonical fields: %v", err)
	}
	tooLarge := append(fields, FieldDefinition{ID: uuid.New(), Key: "extra", Kind: "text"})
	overflow, err := json.Marshal(tooLarge)
	if err != nil {
		t.Fatal(err)
	}
	escapeFields := []FieldDefinition{
		{ID: uuid.New(), Key: "first", Kind: "text"},
		{ID: uuid.New(), Key: "second", Kind: "text"},
	}
	options := make([]FieldChoice, 60)
	for i := range options {
		options[i] = FieldChoice{Value: fmt.Sprint(i), Label: strings.Repeat("&", 3500)}
	}
	for i := range escapeFields {
		escapeFields[i].Choices, err = NewFieldChoices(options)
		if err != nil {
			t.Fatal(err)
		}
	}
	escaped, err := json.Marshal(escapeFields)
	if err != nil {
		t.Fatal(err)
	}
	unescaped := bytes.ReplaceAll(escaped, []byte(`\u0026`), []byte("&"))
	if len(unescaped) >= MaxJSONBytes || len(escaped) <= MaxJSONBytes {
		t.Fatal("escaping fixture must exceed the canonical cap only")
	}
	for name, invalid := range map[string][]byte{
		"canonical overflow": overflow,
		"escaping overflow":  unescaped,
		"raw overflow":       append(bytes.Repeat([]byte(" "), retainedJSONExpansion*MaxJSONBytes), raw...),
		"invalid UTF-8":      bytes.Replace(raw, []byte("controller"), []byte{0xff}, 1),
		"unpaired escape":    bytes.Replace(raw, []byte("controller"), []byte(`\ud800`), 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeSchemaDefinition(invalid); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invalid retained definition returned %v", err)
			}
		})
	}
}

func nearLimitSchemaFields(t *testing.T) []FieldDefinition {
	t.Helper()
	fields := []FieldDefinition{
		{ID: uuid.New(), Key: "controller", Kind: "text"},
		{ID: uuid.New(), Key: "options", Kind: "text"},
	}
	rules := make([][]FieldPredicate, 16)
	for i := range rules {
		rules[i] = make([]FieldPredicate, 8)
		for j := range rules[i] {
			rules[i][j] = FieldPredicate{Controller: fields[0].ID, Operator: FieldEqual, Value: strings.Repeat("x", 380)}
		}
	}
	rawRules, err := json.Marshal(rules)
	if err != nil {
		t.Fatal(err)
	}
	left := maxFieldConditionBytes - 8 - len(rawRules)
	for _, group := range rules {
		for j := range group {
			add := min(left, 512-len(group[j].Value))
			group[j].Value += strings.Repeat("x", add)
			left -= add
		}
	}
	fields[1].Conditions, err = NewFieldConditions(rules)
	if err != nil {
		t.Fatal(err)
	}
	fields[1].EditorDefault, err = NewFieldDefault([]byte(`"c000"`))
	if err != nil {
		t.Fatal(err)
	}

	options := make([]FieldChoice, 500)
	label := "Label detail  " + strings.Repeat("z", 3900)
	for i := range options {
		options[i] = FieldChoice{Value: fmt.Sprintf("c%03d", i), Label: label}
	}
	options[0].Label = "& " + options[0].Label
	fields[1].Choices, err = NewFieldChoices(options)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	left = MaxJSONBytes - 8 - len(body)
	for i := range options {
		add := min(left, 4096-len(options[i].Label))
		options[i].Label += strings.Repeat("z", add)
		left -= add
	}
	if left != 0 {
		t.Fatalf("could not construct a schema near the write limit: %d bytes left", left)
	}
	fields[1].Choices, err = NewFieldChoices(options)
	if err != nil {
		t.Fatal(err)
	}
	return fields
}
