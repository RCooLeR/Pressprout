package storage_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestModuleProjectionContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("module projection contract requires a configured disposable database")
	}
	ctx := t.Context()
	if err := storage.Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	registry, err := modules.Compile()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateModulePackages(ctx, registry.MigrationPlans(), registry.Packages()); err != nil {
		t.Fatal(err)
	}
	if err := store.ExpectModulePackages(registry.Packages()); err != nil {
		t.Fatal(err)
	}
	consumers := modules.JobConsumers(registry, store)
	if len(consumers) != 1 || consumers[0].Name != resourcetools.Projection {
		t.Fatalf("unexpected compiled consumers: %+v", consumers)
	}
	owner := consumers[0].ModuleOwner
	setEnabled := func(enabled bool) {
		t.Helper()
		if err := store.SetModuleEnabled(ctx, owner, enabled, []string{"core.content"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	// The core upgrade preserves the sample module's historical availability.
	// Establish the disabled phase explicitly before publishing the first job.
	setEnabled(false)
	site, host, typ, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if err := store.ProvisionType(ctx, storage.TypeDefinition{
		SiteID: site, TypeID: typ, Namespace: "library", Key: "resource", Label: "Resource",
	}); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{
		SiteID: site, TypeID: typ, EditorID: actor, OwnerID: actor, Locale: "en", Title: "One", Slug: "guide",
		Body: []byte(`[{"type":"paragraph","text":"One word"}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	publish := func(expected, revision int64) {
		t.Helper()
		if _, err := store.Publish(ctx, storage.PublishInput{
			PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: expected},
			HostID:            host, Revision: revision, Path: "/en/guide", Visibility: "public",
		}); err != nil {
			t.Fatal(err)
		}
	}
	project := func() {
		t.Helper()
		value, err := jobs.RunOutbox(ctx, store, site, uuid.New(), consumers[0])
		if err != nil || value.State != "completed" {
			t.Fatalf("module worker did not complete: %+v, %v", value, err)
		}
	}
	claim := func() storage.OutboxDelivery {
		t.Helper()
		value, err := store.ClaimOwnedPublicationOutboxDelivery(ctx, owner, site, uuid.New(), consumers[0].Name)
		if err != nil || value.State != "leased" {
			t.Fatalf("could not hold an old attempt: %+v, %v", value, err)
		}
		return value
	}
	check := func(generation int64, words int) {
		t.Helper()
		value, err := store.ReadOwnedModuleProjection(ctx, owner, true, site, draft.ContentID, consumers[0].Name, "resource", 1)
		var data struct{ Words, Minutes int }
		if err != nil || value.PublicationGeneration != generation || json.Unmarshal(value.Data, &data) != nil || data.Words != words || data.Minutes != 1 {
			t.Fatalf("incorrect live projection: %+v, %v", value, err)
		}
	}
	absent := func() {
		t.Helper()
		if _, err := store.ReadOwnedModuleProjection(ctx, owner, true, site, draft.ContentID, consumers[0].Name, "resource", 1); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("served stale public data: %v", err)
		}
	}
	publish(1, 1)
	consumer := consumers[0]
	probe := consumer
	probe.Handle = func(context.Context, storage.OutboxDelivery) (storage.OutboxDelivery, error) {
		t.Fatal("inactive work reached the module handler")
		return storage.OutboxDelivery{}, nil
	}
	if _, err := jobs.RunOutbox(ctx, store, site, uuid.New(), probe); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("inactive module prevented worker polling or claimed work: %v", err)
	}
	journaled, err := jobs.RunOutbox(ctx, store, site, uuid.New(), jobs.PublicationJournal(store))
	if err != nil || journaled.State != "completed" {
		t.Fatalf("core journal stopped when the module was disabled: %+v, %v", journaled, err)
	}
	if _, err := store.OutboxDeliveryStatus(ctx, site, journaled.EventID, consumer.Name); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("inactive consumer created delivery state: %v", err)
	}
	if _, err := modules.Rebuild(ctx, store, registry, consumer.Name, site, uuid.Nil, 1); !errors.Is(err, storage.ErrModuleDisabled) {
		t.Fatalf("inactive module accepted a rebuild: %v", err)
	}
	setEnabled(true)
	probe.Handle = func(ctx context.Context, delivery storage.OutboxDelivery) (storage.OutboxDelivery, error) {
		setEnabled(false)
		setEnabled(true)
		return consumer.Handle(ctx, delivery)
	}
	if _, err := jobs.RunOutbox(ctx, store, site, uuid.New(), probe); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("attempt from a previous activation phase was not surrendered: %v", err)
	}
	probe.Handle = func(ctx context.Context, delivery storage.OutboxDelivery) (storage.OutboxDelivery, error) {
		event, err := store.OwnedModulePublicationEvent(ctx, owner, delivery, "resource")
		if err != nil {
			return storage.OutboxDelivery{}, err
		}
		setEnabled(false)
		setEnabled(true)
		return store.CompleteOwnedModuleProjection(ctx, owner, true, delivery, event, "resource", 1, json.RawMessage(`{"words":2,"minutes":1}`))
	}
	if _, err := jobs.RunOutbox(ctx, store, site, uuid.New(), probe); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("projection completion from a previous activation phase was accepted: %v", err)
	}
	absent()
	probe.Handle = func(context.Context, storage.OutboxDelivery) (storage.OutboxDelivery, error) {
		setEnabled(false)
		setEnabled(true)
		return storage.OutboxDelivery{}, errors.New("synthetic handler error")
	}
	if _, err := jobs.RunOutbox(ctx, store, site, uuid.New(), probe); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("handler failure from a previous activation phase was recorded: %v", err)
	}
	reset, err := store.OutboxDeliveryStatus(ctx, site, journaled.EventID, consumer.Name)
	if err != nil || reset.Attempts != 0 || reset.LeaseToken != uuid.Nil {
		t.Fatalf("deactivation consumed an attempt or retained a lease: %+v, %v", reset, err)
	}
	old := claim()
	if old.EventID != journaled.EventID || old.Attempts != 1 {
		t.Fatalf("re-enabled worker did not pick up the pending first attempt: %+v", old)
	}
	saved, err := store.SaveDraft(ctx, storage.SaveDraftInput{
		ContentID: draft.ContentID, TypeID: typ, ExpectedVersion: 2, EditorID: actor, Title: "Two", Slug: "guide",
		Body: []byte(`[{"type":"paragraph","text":"Now three words"}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	publish(saved.Version, saved.Revision)
	project()
	check(2, 3)
	if _, err := consumers[0].Handle(ctx, old); err != nil {
		t.Fatal(err)
	}
	if _, err := consumers[0].Handle(ctx, old); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("duplicate attempt wrote again: %v", err)
	}
	check(2, 3)
	setEnabled(false)
	if _, err := store.ReadOwnedModuleProjection(ctx, owner, true, site, draft.ContentID, consumer.Name, "resource", 1); !errors.Is(err, storage.ErrModuleDisabled) {
		t.Fatalf("disabled module exposed its stored projection: %v", err)
	}
	setEnabled(true)
	check(2, 3)
	if _, err := store.ReadOwnedModuleProjection(ctx, owner, true, uuid.New(), draft.ContentID, consumers[0].Name, "resource", 1); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("projection crossed its site boundary: %v", err)
	}
	if err := store.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: 4}); err != nil {
		t.Fatal(err)
	}
	absent()
	unpublished := claim()
	publish(5, 1)
	absent()
	repair, err := modules.Rebuild(ctx, store, registry, consumers[0].Name, site, uuid.Nil, 1)
	if err != nil || repair.Processed != 1 || repair.Recorded != 1 || repair.NextAfter != nil {
		t.Fatalf("rebuild failed: %+v, %v", repair, err)
	}
	check(4, 2)
	if _, err := consumers[0].Handle(ctx, unpublished); err != nil {
		t.Fatal(err)
	}
	project()
	check(4, 2)

	// Install a newer package on this disposable database. The worker already
	// bound to the previous release must stay idle without a process restart.
	packages := registry.Packages()
	for i := range packages {
		if packages[i].ID == owner {
			packages[i].Version = "9.0.0"
			packages[i].Digest = strings.Repeat("a", 64)
		}
	}
	if err := store.RegisterModulePackages(ctx, packages); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadOwnedModuleProjection(ctx, owner, true, site, draft.ContentID, consumer.Name, "resource", 1); !errors.Is(err, storage.ErrModuleDisabled) {
		t.Fatalf("previous package presented a projection after replacement: %v", err)
	}
	publish(6, 2)
	probe.Handle = func(context.Context, storage.OutboxDelivery) (storage.OutboxDelivery, error) {
		t.Fatal("previous package reached the worker handler after replacement")
		return storage.OutboxDelivery{}, nil
	}
	if _, err := jobs.RunOutbox(ctx, store, site, uuid.New(), probe); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("previous package did not let worker polling continue: %v", err)
	}
	reloaded, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	if err := reloaded.ExpectModulePackages(packages); err != nil {
		t.Fatal(err)
	}
	currentConsumer := modules.JobConsumers(registry, reloaded)[0]
	delivery, err := jobs.RunOutbox(ctx, reloaded, site, uuid.New(), currentConsumer)
	if err != nil || delivery.State != "completed" || delivery.Attempts != 1 {
		t.Fatalf("compatible package did not resume on its first attempt: %+v, %v", delivery, err)
	}
	value, err := reloaded.ReadOwnedModuleProjection(ctx, owner, true, site, draft.ContentID, consumer.Name, "resource", 1)
	if err != nil || value.PublicationGeneration != 5 {
		t.Fatalf("compatible package did not publish the latest projection: %+v, %v", value, err)
	}
	t.Run("consumer without a projection migration", func(t *testing.T) {
		const id = "test.shared"
		const consumerID = id + ".project"
		manifest := `{"id":"test.shared","version":"1.0.0","extension_api":"^1.0.0","kind":"trusted-go",
			"dependencies":{"core.content":"^1.0.0"},"capabilities":["content.read-published","module.storage"],
			"consumers":[{"id":"test.shared.project","events":["content.published","content.unpublished"],
			"version":1,"content_type":"resource","projection_version":1}]}`
		handlers := extension.Handlers{Consumers: map[string]extension.Consumer{
			consumerID: func(context.Context, extension.Publication) (json.RawMessage, error) {
				return json.RawMessage(`{"shared":true}`), nil
			},
		}}
		builder := extension.NewBuilder()
		invalid := strings.Replace(manifest, `"projection_version":1`, `"projection_version":1,"projection_storage":"owned"`, 1)
		if err := builder.ModuleWithHandlers(fstest.MapFS{"module.json": {Data: []byte(invalid)}}, handlers); err == nil {
			t.Fatal("owned projection was accepted without a table declaration")
		}
		if err := builder.ModuleWithHandlers(fstest.MapFS{"module.json": {Data: []byte(manifest)}}, handlers); err != nil {
			t.Fatal(err)
		}
		custom, err := builder.Build()
		if err != nil {
			t.Fatal(err)
		}
		shared, err := storage.Open(ctx, engine, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer shared.Close()
		if err := shared.MigrateModulePackages(ctx, custom.MigrationPlans(), custom.Packages()); err != nil {
			t.Fatal(err)
		}
		if err := shared.ExpectModulePackages(custom.Packages()); err != nil {
			t.Fatal(err)
		}
		work := modules.JobConsumers(custom, shared)[0]
		run := func() error {
			_, err := jobs.RunOutbox(ctx, shared, site, uuid.New(), work)
			return err
		}
		change := func(enabled bool) {
			t.Helper()
			if err := shared.SetModuleEnabled(ctx, id, enabled, []string{"core.content"}, nil); err != nil {
				t.Fatal(err)
			}
		}
		change(true)
		change(false)
		if err := run(); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("disabled shared projection consumer claimed pending work: %v", err)
		}
		change(true)
		for range 5 { // The site's five publication transitions remain pending for this new consumer.
			if err := run(); err != nil {
				t.Fatal(err)
			}
		}
		record, err := shared.ReadOwnedModuleProjection(ctx, id, false, site, draft.ContentID, consumerID, "resource", 1)
		var payload struct{ Shared bool }
		if err != nil || record.PublicationGeneration != 5 || json.Unmarshal(record.Data, &payload) != nil || !payload.Shared {
			t.Fatalf("unmigrated consumer did not write its live projection: %+v, %v", record, err)
		}
		legacy, err := shared.ReadModuleProjection(ctx, site, draft.ContentID, consumerID, "resource", 1)
		if err != nil || legacy.PublicationGeneration != record.PublicationGeneration {
			t.Fatal("unmigrated consumer did not use the host projection table")
		}
		if receipt, err := modules.Rebuild(ctx, shared, custom, consumerID, site, uuid.Nil, 1); err != nil || receipt.Recorded != 1 {
			t.Fatalf("unmigrated consumer could not rebuild: %+v, %v", receipt, err)
		}
	})
}
