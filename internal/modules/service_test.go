package modules

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

type fixtureActions struct {
	target   storage.ModuleTarget
	audit    uuid.UUID
	readFail error
	fail     error
	recorded bool
	packages []storage.ModulePackage
}

const fixtureModuleOwner = "library.resource-tools"

func TestCompiledPublicationConsumerIsVersionedAndBound(t *testing.T) {
	registry, err := Compile()
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := registry.Consumer(resourcetools.Projection)
	if !ok || spec.Version != 1 || spec.ProjectionVersion != 1 || spec.ContentType != "resource" {
		t.Fatalf("unexpected consumer declaration: %+v", spec)
	}
	event := extension.Publication{
		SiteID: uuid.New(), ContentID: uuid.New(), EventID: uuid.New(), Version: 1, Revision: 1, Generation: 1,
		Name: extension.ContentPublished, TypeKey: "resource", Locale: "uk", Text: "Публічні нотатки", Public: true,
	}
	data, err := registry.RunConsumer(t.Context(), spec.ID, event)
	if err != nil || string(data) != `{"words":2,"minutes":1}` {
		t.Fatalf("unexpected projection %s: %v", data, err)
	}
	event.Public = false
	event.Name = extension.ContentUnpublished
	if data, err := registry.RunConsumer(t.Context(), spec.ID, event); err != nil || len(data) != 0 {
		t.Fatalf("withdrawal revealed projection data %s: %v", data, err)
	}
	event.Version = 2
	if _, err := registry.RunConsumer(t.Context(), spec.ID, event); !errors.Is(err, extension.ErrInvalidInput) {
		t.Fatalf("accepted unsupported event payload version: %v", err)
	}
}

func (f *fixtureActions) OwnedModulePublishedTarget(_ context.Context, owner string, _ uuid.UUID, _ [32]byte, _ uuid.UUID, _ int64) (storage.ModuleTarget, error) {
	if owner != fixtureModuleOwner {
		return storage.ModuleTarget{}, storage.ErrInvalid
	}
	return f.target, f.readFail
}

func (f *fixtureActions) ModuleActionCatalog(_ context.Context, _ uuid.UUID, _ [32]byte, _ uuid.UUID, _ int64) (string, []storage.ModulePackage, error) {
	return f.target.TypeKey, f.packages, f.readFail
}

func (f *fixtureActions) RecordOwnedModuleAction(_ context.Context, owner string, _ uuid.UUID, _ [32]byte, _ storage.ModuleTarget, _ string) (uuid.UUID, error) {
	if owner != fixtureModuleOwner {
		return uuid.Nil, storage.ErrInvalid
	}
	f.recorded = true
	return f.audit, f.fail
}

func TestCompiledReadingTimeOnlyReturnsAfterAudit(t *testing.T) {
	reg, err := Compile()
	if err != nil {
		t.Fatal(err)
	}
	target := storage.ModuleTarget{
		ActorID: uuid.New(), ContentID: uuid.New(), Revision: 2, Generation: 3, TypeKey: "resource", Locale: "uk",
		Body: []byte(`[{"type":"paragraph","text":"Історії та п’ять знайомих"},{"type":"opaque","text":"ignored material"}]`),
	}
	fixture := &fixtureActions{target: target, audit: uuid.New()}
	service := newService(reg, fixture)
	session := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	siteID := uuid.New()
	request := ActionRequest{ContentID: target.ContentID, Revision: target.Revision}
	receipt, err := service.Run(t.Context(), siteID, session, resourcetools.ReadingTime, request)
	var measurement struct{ Words, Minutes int }
	if err != nil || receipt.AuditID != fixture.audit || !fixture.recorded ||
		json.Unmarshal(receipt.Data, &measurement) != nil || measurement.Words != 4 || measurement.Minutes != 1 {
		t.Fatalf("unexpected reading time receipt: %+v, %v", receipt, err)
	}
	fixture.fail = storage.ErrConflict
	receipt, err = service.Run(t.Context(), siteID, session, resourcetools.ReadingTime, request)
	if !errors.Is(err, storage.ErrConflict) || receipt.AuditID != uuid.Nil || len(receipt.Data) != 0 {
		t.Fatal("returned measurement despite rejected audit")
	}
	fixture.fail = storage.ErrModuleDisabled
	receipt, err = service.Run(t.Context(), siteID, session, resourcetools.ReadingTime, request)
	if !errors.Is(err, storage.ErrModuleDisabled) || receipt.AuditID != uuid.Nil || len(receipt.Data) != 0 {
		t.Fatal("returned measurement after deactivation blocked the audit")
	}
	fixture.readFail = storage.ErrModuleDisabled
	fixture.recorded = false
	receipt, err = service.Run(t.Context(), siteID, session, resourcetools.ReadingTime, request)
	if !errors.Is(err, storage.ErrModuleDisabled) || fixture.recorded || receipt.AuditID != uuid.Nil || len(receipt.Data) != 0 {
		t.Fatal("a disabled action reached audit or returned a receipt")
	}
	if _, err := service.Run(t.Context(), siteID, "invalid", resourcetools.ReadingTime, request); !errors.Is(err, ErrForbidden) || fixture.recorded {
		t.Fatal("invalid session reached module audit")
	}
}

func TestAvailableActionsFiltersAndSortsCompiledDeclarations(t *testing.T) {
	const owner = "custom.actions"
	run := func(context.Context, extension.Article) (json.RawMessage, error) {
		t.Fatal("catalog executed an action")
		return nil, nil
	}
	registry, err := Compile(func(builder *extension.Builder) error {
		return builder.Module(fstest.MapFS{"module.json": &fstest.MapFile{Data: []byte(`{
			"id":"custom.actions","version":"1.0.0","extension_api":"^1.0.0","kind":"trusted-go",
			"capabilities":["content.read-published","audit.record"],
			"actions":[
				{"id":"custom.actions.last","permission":"site.operate","content_type":"resource"},
				{"id":"custom.actions.first","permission":"site.operate","label":"Inspect article"},
				{"id":"custom.actions.other","permission":"site.operate","content_type":"other"}
			]
		}`)}}, map[string]extension.Action{
			owner + ".last": run, owner + ".first": run, owner + ".other": run,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	packages := registry.Packages()
	for i := range packages {
		if packages[i].ID == fixtureModuleOwner {
			packages[i].Digest = "different"
		}
	}
	fixture := &fixtureActions{target: storage.ModuleTarget{TypeKey: "resource"}, packages: packages}
	service := newService(registry, fixture)
	session := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	siteID, contentID := uuid.New(), uuid.New()
	want := []AvailableAction{
		{ID: owner + ".first", ModuleID: owner, Label: "Inspect article"},
		{ID: owner + ".last", ModuleID: owner},
	}
	if got, err := service.AvailableActions(t.Context(), siteID, session, contentID, 1); err != nil || !slices.Equal(got, want) || fixture.recorded {
		t.Fatalf("catalog = %+v, %v; want %+v and no audit", got, err, want)
	}
	fixture.packages = nil
	got, err := service.AvailableActions(t.Context(), siteID, session, contentID, 1)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("catalog without active packages = %+v, %v; want an empty slice", got, err)
	}
}
