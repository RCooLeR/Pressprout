package extension

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/apiversion"
)

func TestRegistryDependencyTiersAndVersions(t *testing.T) {
	builder := NewBuilder()
	for _, m := range []Manifest{
		{ID: "library.last", Order: -10, Dependencies: map[string]string{"library.first": "^1.0.0"}},
		{ID: "library.second", Order: 5, Dependencies: map[string]string{"core.content": "1.0.0"}},
		{ID: "library.first", Version: "1.2.3", Order: 1, Dependencies: map[string]string{"core.content": "^1.0.0"}},
		{ID: "library.parallel", Order: 5, Dependencies: map[string]string{"core.content": "^1.0.0"}},
	} {
		if err := builder.Module(testManifest(t, m), nil); err != nil {
			t.Fatal(err)
		}
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	manifests := registry.Manifests()
	names := make([]string, 0, len(manifests))
	for _, m := range manifests {
		names = append(names, m.ID)
	}
	want := []string{"core.content", "library.first", "library.parallel", "library.second", "library.last"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("activation order %v, want %v", names, want)
	}
	manifests[1].Dependencies["core.content"] = "tampered"
	if m := registry.Manifests()[1]; m.Dependencies["core.content"] != "^1.0.0" {
		t.Fatal("manifest inspection modified the registry")
	}
	for _, case_ := range []struct {
		range_, actual string
		ok             bool
	}{
		{"^1.2.3", "1.3.0", true}, {"^1.2.3", "2.0.0", false}, {"^1.2.3", "1.2.2", false},
		{"^1.0.0", "1.0.1", true}, {"^1.0.0", "1.5.0", true}, {"^1.0.0", "2.0.0", false},
		{"^0.2.3", "0.2.9", true}, {"^0.2.3", "0.3.0", false}, {"^0.0.3", "0.0.4", false},
		{"1.0.0", "1.0.0", true}, {"1.0.0", "1.0.1", false}, {"^01.0.0", "1.0.0", false},
		{"^1.0.0", "1.0.1-beta", false}, {"^1.0.0", "1.0.0+build", false}, {">=1.0.0", "1.0.0", false},
	} {
		if got := apiversion.Accepts(case_.range_, case_.actual); got != case_.ok {
			t.Errorf("%s with %s returned %t", case_.range_, case_.actual, got)
		}
	}
}

func TestRegistryRejectsInvalidGraphsAndBindings(t *testing.T) {
	for _, issue := range []struct {
		name    string
		graph   []Manifest
		message string
	}{
		{"missing", []Manifest{{ID: "library.first", Dependencies: map[string]string{"library.other": "1.0.0"}}}, "needs"},
		{"incompatible", []Manifest{{ID: "library.first", Dependencies: map[string]string{"core.content": "^2.0.0"}}}, "needs"},
		{"caret minimum", []Manifest{{ID: "library.first", Dependencies: map[string]string{"core.content": "^1.0.1"}}}, "needs"},
		{"exact dependency mismatch", []Manifest{
			{ID: "library.first", Version: "1.0.1"},
			{ID: "library.second", Dependencies: map[string]string{"library.first": "1.0.0"}},
		}, "needs"},
		{"cycle", []Manifest{
			{ID: "library.first", Dependencies: map[string]string{"library.second": "1.0.0"}},
			{ID: "library.second", Dependencies: map[string]string{"library.first": "1.0.0"}},
		}, "dependency cycle"},
	} {
		t.Run(issue.name, func(t *testing.T) {
			builder := NewBuilder()
			for _, m := range issue.graph {
				if err := builder.Module(testManifest(t, m), nil); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := builder.Build(); err == nil || !strings.Contains(err.Error(), issue.message) {
				t.Fatalf("want error %q, got %v", issue.message, err)
			}
		})
	}
	for _, m := range []Manifest{
		{ID: "core.forged"},
		{ID: "library.first", ExtensionAPI: "^2.0.0"},
		{ID: "library.first", ExtensionAPI: "^1.3.1"},
		{ID: "library.first", ExtensionAPI: "1.0.1"},
		{ID: "library.first", ExtensionAPI: "1.0.0+build"},
		{ID: "library.first", Capabilities: []string{"module.unrestricted"}},
		{ID: "library.first", Actions: []ActionSpec{{ID: "other.project.run", Permission: Operate}}},
		{ID: "library.first", Actions: []ActionSpec{{ID: "library.first.run", Permission: Operate}}},
	} {
		if err := NewBuilder().Module(testManifest(t, m), nil); err == nil {
			t.Errorf("accepted invalid module %+v", m)
		}
	}
}

func TestRegistryBoundsActionCallsAndOutput(t *testing.T) {
	const actionID = "library.example.run"
	manifest := Manifest{ID: "library.example", Capabilities: []string{ContentReadPublished, AuditRecord},
		Actions: []ActionSpec{{ID: actionID, Permission: Operate, ContentType: "resource"}}}
	article := Article{SiteID: uuid.New(), ActorID: uuid.New(), ContentID: uuid.New(), Revision: 1, Generation: 2, TypeKey: "resource"}
	for _, run := range []Action{
		func(context.Context, Article) (json.RawMessage, error) { panic("native private panic") },
		func(context.Context, Article) (json.RawMessage, error) { return json.RawMessage(`["array"]`), nil },
		func(context.Context, Article) (json.RawMessage, error) {
			return json.RawMessage(strings.Repeat(" ", 65<<10)), nil
		},
	} {
		builder := NewBuilder()
		if err := builder.Module(testManifest(t, manifest), map[string]Action{actionID: run}); err != nil {
			t.Fatal(err)
		}
		registry, err := builder.Build()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := registry.Run(context.Background(), actionID, article); !errors.Is(err, ErrActionFailed) {
			t.Fatalf("handler failure escaped: %v", err)
		}
		wrongType := article
		wrongType.TypeKey = "unrelated"
		if _, err := registry.Run(context.Background(), actionID, wrongType); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("accepted wrong content type: %v", err)
		}
	}
}

func TestRegistryValidatesOptionalActionLabel(t *testing.T) {
	const actionID = "library.example.run"
	manifest := Manifest{ID: "library.example", Capabilities: []string{ContentReadPublished, AuditRecord}}
	bindings := map[string]Action{actionID: func(context.Context, Article) (json.RawMessage, error) { return nil, nil }}
	for _, label := range []string{"", "Перевірити статтю", " leading space", "trailing space ", "<b>Run</b>", "Line\nbreak", strings.Repeat("a", 129)} {
		manifest.Actions = []ActionSpec{{ID: actionID, Permission: Operate, Label: label}}
		err := NewBuilder().Module(testManifest(t, manifest), bindings)
		valid := label == "" || label == "Перевірити статтю"
		if (err == nil) != valid {
			t.Errorf("label %q validity = %t, want %t (error: %v)", label, err == nil, valid, err)
		}
	}
}

func TestRegistryThemeProjectionFields(t *testing.T) {
	register := func(builder *Builder, owner string, field ProjectionFieldSpec) error {
		t.Helper()
		id := owner + ".project"
		manifest := Manifest{
			ID: owner, Capabilities: []string{ModuleStorage, ContentReadPublished},
			Consumers: []ConsumerSpec{{
				ID: id, Events: []string{ContentPublished, ContentUnpublished}, Version: 1,
				ContentType: "resource", ProjectionVersion: 1, ThemeField: &field,
			}},
		}
		return builder.ModuleWithHandlers(testManifest(t, manifest), Handlers{
			Consumers: map[string]Consumer{id: func(context.Context, Publication) (json.RawMessage, error) { return nil, nil }},
		})
	}
	field := ProjectionFieldSpec{ID: "library.reading-time", Property: "minutes", Label: "Reading time (minutes)"}
	for _, invalid := range []ProjectionFieldSpec{
		{ID: "another.reading-time", Property: field.Property, Label: field.Label},
		{ID: field.ID, Property: "nested.minutes", Label: field.Label},
		{ID: field.ID, Property: field.Property, Label: "<b>Reading time</b>"},
	} {
		if err := register(NewBuilder(), "library.first", invalid); err == nil {
			t.Fatalf("registered invalid theme projection field %+v", invalid)
		}
	}

	builder := NewBuilder()
	if err := register(builder, "library.first", field); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	consumer, ok := registry.Consumer("library.first.project")
	if !ok || consumer.ThemeField == nil || *consumer.ThemeField != field {
		t.Fatalf("unexpected theme projection consumer %+v", consumer)
	}
	consumer.ThemeField.Label = "Modified consumer"
	manifest := registry.Manifests()[1]
	manifest.Consumers[0].ThemeField.Property = "modified_property"
	fields := registry.ProjectionFields()
	fields[0].Field.ID = "library.modified"
	consumer, _ = registry.Consumer(consumer.ID)
	if *consumer.ThemeField != field || registry.ProjectionFields()[0].Field != field {
		t.Fatal("caller changed an immutable projection declaration")
	}
	if err := register(builder, "library.second", field); err != nil {
		t.Fatal(err)
	}
	if _, err := builder.Build(); err == nil {
		t.Fatal("registered one field ID under two module owners")
	}
}

func testManifest(t *testing.T, m Manifest) fstest.MapFS {
	t.Helper()
	if m.Version == "" {
		m.Version = "1.0.0"
	}
	if m.ExtensionAPI == "" {
		m.ExtensionAPI = "^1.0.0"
	}
	if m.Kind == "" {
		m.Kind = "trusted-go"
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{"module.json": &fstest.MapFile{Data: data}}
}
