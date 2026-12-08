package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"testing"
	"testing/fstest"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestModuleFieldBatchContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const contentType, path = "resource", "/en/batch"
	const fieldsPerOwner = 32
	builder := extension.NewBuilder()
	for _, namespace := range []string{"primary", "secondary"} {
		manifest := extension.Manifest{
			ID: namespace + ".fields", Version: "1.0.0", ExtensionAPI: "^1.0.0", Kind: "trusted-go",
			Capabilities: []string{extension.ContentReadPublished, extension.ModuleStorage},
		}
		handlers := extension.Handlers{Consumers: map[string]extension.Consumer{}}
		for ordinal := 1; ordinal <= fieldsPerOwner; ordinal++ {
			id := fmt.Sprintf("%s.project-%02d", manifest.ID, ordinal)
			manifest.Consumers = append(manifest.Consumers, extension.ConsumerSpec{
				ID: id, Events: []string{extension.ContentPublished, extension.ContentUnpublished},
				Version: 1, ContentType: contentType, ProjectionVersion: 1,
				ThemeField: &extension.ProjectionFieldSpec{
					ID: fmt.Sprintf("%s.metric-%02d", namespace, ordinal), Property: fmt.Sprintf("metric_%02d", ordinal),
					Label: fmt.Sprintf("Metric %02d", ordinal),
				},
			})
			handlers.Consumers[id] = func(context.Context, extension.Publication) (json.RawMessage, error) { return nil, nil }
		}
		raw, err := json.Marshal(manifest)
		must(err)
		must(builder.ModuleWithHandlers(fstest.MapFS{"module.json": {Data: raw}}, handlers))
	}
	registry, err := builder.Build()
	must(err)
	must(store.SetModuleEnabled(ctx, "library.resource-tools", false, nil, nil))
	must(store.MigrateModuleRegistry(ctx, registry))
	must(store.UseModuleRegistry(registry))
	packages := registry.Packages()
	primary, secondary := packages[1], packages[2]
	for _, pkg := range []ModulePackage{primary, secondary} {
		must(store.SetModulePackageEnabled(ctx, pkg, true, nil, nil))
	}
	bindings := registry.ProjectionFields()
	if len(bindings) != extension.MaxProjectionFieldsPerType {
		t.Fatalf("registered %d projected fields, want %d", len(bindings), extension.MaxProjectionFieldsPerType)
	}
	must(store.ProvisionType(ctx, TypeDefinition{
		SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: contentType, Label: "Resource",
	}))
	draft, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
		Locale: "en", Title: "Batch", Slug: "batch", Body: []byte("[]"),
	})
	must(err)
	publish := func(draft Snapshot) {
		t.Helper()
		_, err := store.Publish(ctx, PublishInput{
			PublicationChange: PublicationChange{
				SiteID: contractSite, ContentID: draft.ContentID, ActorID: contractActor, ExpectedVersion: draft.Version,
			},
			HostID: contractHost, Revision: draft.Revision, Path: path, Visibility: "public",
		})
		must(err)
	}
	publish(draft)
	seed := func(pkg ModulePackage) map[string]int64 {
		t.Helper()
		event, err := store.CurrentOwnedModulePublication(ctx, pkg.ID, contractSite, draft.ContentID, contentType)
		must(err)
		want := make(map[string]int64, fieldsPerOwner)
		for index, binding := range bindings {
			if binding.Package != pkg {
				continue
			}
			value := int64(index + 1)
			raw, err := json.Marshal(map[string]int64{binding.Field.Property: value, "private_value": -value})
			must(err)
			must(store.RebuildOwnedModuleProjection(ctx, pkg.ID, false, binding.ConsumerID, contentType, binding.ProjectionVersion, event, raw))
			want[binding.Field.ID] = value
		}
		return want
	}
	wantBoth, wantSecondary := seed(primary), seed(secondary)
	maps.Copy(wantBoth, wantSecondary)
	traces := diagnostics.NewStore(1, 0)
	read := func(want map[string]int64) PublicRenderGate {
		t.Helper()
		request, capture := traces.Begin(ctx, contractSite, "GET", path)
		gate, page, err := store.ReadPublicRender(request, contractSite, contractHost, path)
		must(err)
		traces.Finish(capture)
		if !maps.Equal(page.ModuleFields, want) {
			t.Fatalf("module fields = %v, want %v", page.ModuleFields, want)
		}
		trace := traces.Latest(contractSite, 1)[0]
		var calls int
		for _, operation := range trace.Operations {
			if operation.Name == "module_projection_fields" {
				calls++
			}
		}
		if calls != 1 {
			t.Fatalf("module projection read used %d SQL operations, want 1", calls)
		}
		return gate
	}
	before := read(wantBoth)
	must(store.SetModulePackageEnabled(ctx, primary, false, nil, nil))
	after := read(wantSecondary)
	if after.Item != before.Item || after.ModuleFieldPackages == before.ModuleFieldPackages {
		t.Fatal("disabling one owner did not change the package cache gate for the same publication")
	}

	override := int64(200)
	const overrideID = "secondary.metric-07"
	edited, err := store.SaveDraft(ctx, SaveDraftInput{
		ContentID: draft.ContentID, TypeID: contractType, EditorID: contractActor, ExpectedVersion: draft.Version + 1,
		Title: draft.Title, Slug: draft.Slug, Body: draft.Body, ModuleOverrides: map[string]*int64{overrideID: &override},
	})
	must(err)
	publish(edited)
	wantSecondary = seed(secondary)
	wantSecondary[overrideID] = override
	read(wantSecondary)
}
