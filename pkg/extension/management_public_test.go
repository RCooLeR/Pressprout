package extension

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
)

func managementPublicFixture(t *testing.T, selector ManagementReferenceSelector, change func(*Manifest, *Handlers)) (*Registry, error) {
	t.Helper()
	_, files, handlers := managementFixture(t, nil, nil)
	var m Manifest
	if err := json.Unmarshal(files["module.json"].Data, &m); err != nil {
		t.Fatal(err)
	}
	m.ExtensionAPI = "^1.3.0"
	m.Migrations = append(m.Migrations, "003-sources", "004-source-receipts")
	m.Aggregates = append(m.Aggregates, AggregateSpec{ID: "example.management.sources", Version: 1, Table: "sources", Receipts: "source_receipts"})
	m.Management[0].ReadPublicAggregates = []string{"example.management.sources"}
	m.Management[0].ProposalLifetimeSeconds = 900
	for _, family := range []string{"postgres", "mysql"} {
		files["migrations/003-sources/"+family+".sql"] = &fstest.MapFile{Data: bytes.ReplaceAll(files["migrations/001-records/"+family+".sql"].Data, []byte("{{prefix}}records"), []byte("{{prefix}}sources"))}
		files["migrations/004-source-receipts/"+family+".sql"] = &fstest.MapFile{Data: bytes.ReplaceAll(files["migrations/002-receipts/"+family+".sql"].Data, []byte("{{prefix}}receipts"), []byte("{{prefix}}source_receipts"))}
	}
	handlers.Aggregates["example.management.sources"] = func(context.Context, AggregateSnapshot) error { return nil }
	handlers.ManagementReferences = map[string]ManagementReferenceSelector{"example.management.save": selector}
	if change != nil {
		change(&m, &handlers)
	}
	raw, _ := json.Marshal(m)
	files["module.json"] = &fstest.MapFile{Data: raw}
	builder := NewBuilder()
	if err := builder.ModuleWithHandlers(files, handlers); err != nil {
		return nil, err
	}
	return builder.Build()
}
func TestManagementPublicDeclarationsAndLegacySerialization(t *testing.T) {
	old, _ := json.Marshal(ManagementSpec{ID: "example.management.save", Version: 1, Aggregate: "example.management.records", Permission: Operate})
	if string(old) != `{"id":"example.management.save","version":1,"aggregate":"example.management.records","permission":"site.operate"}` {
		t.Fatalf("legacy spec bytes changed: %s", old)
	}
	selector := func(context.Context, json.RawMessage) ([]AggregateReference, error) {
		return []AggregateReference{{"example.management.sources", uuid.New()}}, nil
	}
	registry, err := managementPublicFixture(t, selector, nil)
	if err != nil {
		t.Fatal(err)
	}
	binding, _ := registry.Management("example.management.save")
	binding.Spec.ReadPublicAggregates[0] = "poison"
	manifests := registry.Manifests()
	for index := range manifests {
		if len(manifests[index].Management) > 0 {
			manifests[index].Management[0].ReadPublicAggregates[0] = "manifest-poison"
		}
	}
	fresh, _ := registry.Management("example.management.save")
	if fresh.Spec.ReadPublicAggregates[0] != "example.management.sources" {
		t.Fatal("binding aliases frozen read declarations")
	}
	for _, change := range []func(*Manifest, *Handlers){
		func(m *Manifest, h *Handlers) { m.ExtensionAPI = "^1.2.1" }, func(m *Manifest, h *Handlers) { m.ExtensionAPI = "^1.2.999" },
		func(m *Manifest, h *Handlers) { m.Management[0].ProposalLifetimeSeconds = 0 }, func(m *Manifest, h *Handlers) { m.Management[0].ProposalLifetimeSeconds = 901 },
		func(m *Manifest, h *Handlers) {
			m.Management[0].ReadPublicAggregates = []string{m.Management[0].Aggregate}
		},
		func(m *Manifest, h *Handlers) {
			m.Management[0].ReadPublicAggregates = []string{"core.content.records"}
		},
		func(m *Manifest, h *Handlers) {
			m.Management[0].ReadPublicAggregates = append(m.Management[0].ReadPublicAggregates, "example.management.sources")
		},
		func(m *Manifest, h *Handlers) { h.ManagementReferences = nil }, func(m *Manifest, h *Handlers) { h.ManagementReferences["example.management.undeclared"] = selector },
	} {
		if _, err := managementPublicFixture(t, selector, change); err == nil {
			t.Fatal("invalid public read declaration accepted")
		}
	}
}
func TestManagementPublicSelectorBoundsAndIsolation(t *testing.T) {
	id := uuid.New()
	source := "example.management.sources"
	registry, err := managementPublicFixture(t, func(context.Context, json.RawMessage) ([]AggregateReference, error) {
		return []AggregateReference{{source, id}, {source, id}}, nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	refs, err := registry.ManagementPublicReferences(t.Context(), "example.management.save", json.RawMessage("{}"))
	if err != nil || len(refs) != 1 {
		t.Fatal("references not deduplicated", err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	input := ManagementInput{SiteID: uuid.New(), ActorID: uuid.New(), RecordID: uuid.New(), Payload: json.RawMessage("{}"), PreparedAt: now, ExpiresAt: now.Add(15 * time.Minute), PublicRecords: []ManagementPublicRecord{{source, id, json.RawMessage(`{"approved":true}`)}}}
	if _, err := registry.RunManagement(t.Context(), "example.management.save", input); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*ManagementInput){
		func(in *ManagementInput) { in.PreparedAt = time.Time{} }, func(in *ManagementInput) { in.ExpiresAt = in.ExpiresAt.Add(time.Second) },
		func(in *ManagementInput) {
			in.PreparedAt = in.PreparedAt.Add(time.Nanosecond)
			in.ExpiresAt = in.ExpiresAt.Add(time.Nanosecond)
		},
		func(in *ManagementInput) { in.PublicRecords = nil }, func(in *ManagementInput) {
			in.PublicRecords = []ManagementPublicRecord{{source, uuid.Nil, json.RawMessage("{}")}}
		},
		func(in *ManagementInput) {
			in.PublicRecords = []ManagementPublicRecord{{"other.module.records", id, json.RawMessage("{}")}}
		},
	} {
		copy := input
		mutate(&copy)
		if _, err := registry.RunManagement(t.Context(), "example.management.save", copy); err == nil {
			t.Fatal("invalid prepared input accepted")
		}
	}
	for _, selector := range []ManagementReferenceSelector{
		func(context.Context, json.RawMessage) ([]AggregateReference, error) { panic("trusted hook failure") },
		func(context.Context, json.RawMessage) ([]AggregateReference, error) {
			return []AggregateReference{{"other.module.records", id}}, nil
		},
		func(context.Context, json.RawMessage) ([]AggregateReference, error) {
			var refs []AggregateReference
			for i := 0; i < 17; i++ {
				refs = append(refs, AggregateReference{source, uuid.New()})
			}
			return refs, nil
		},
	} {
		r, err := managementPublicFixture(t, selector, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.ManagementPublicReferences(t.Context(), "example.management.save", json.RawMessage("{}")); !errors.Is(err, ErrManagementFailed) {
			t.Fatal("selector failure escaped", err)
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := registry.ManagementPublicReferences(canceled, "example.management.save", json.RawMessage("{}")); err == nil {
		t.Fatal("canceled selector ran")
	}
}
