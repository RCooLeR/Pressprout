package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	publicaggregate "github.com/RCooLeR/Pressprout/pkg/extension/testdata/public-aggregate"
	"github.com/google/uuid"
)

func TestPublicAggregateSourceQueryIsPublicOnly(t *testing.T) {
	query := publicAggregateSourceSQL("module_fixture_records", 16)
	if strings.Contains(query, "private_data") || !strings.Contains(query, "CASE WHEN OCTET_LENGTH(public_data)<=? THEN public_data ELSE NULL END") || strings.Count(query, "?") != 18 {
		t.Fatal("public source query lost privacy or allocation bounds")
	}
	for _, raw := range []string{`{"product_id":"019ab080-cccc-7000-8000-000000000103"}`, `{"product_id":null}`, `{"product_id":"019AB080-CCCC-7000-8000-000000000103"}`, `{"product_id":"019ab080-cccc-7000-8000-000000000103","extra":1}`, `{"product_id":"019ab080-cccc-7000-8000-000000000103","product_id":"019ab080-cccc-7000-8000-000000000103"}`} {
		_, ok := aggregateReference(json.RawMessage(raw), "product_id")
		if ok != (raw == `{"product_id":"019ab080-cccc-7000-8000-000000000103"}`) {
			t.Fatalf("accepted ambiguous/noncanonical UUID target: %s", raw)
		}
	}
}

func aggregateSnapshotRegistry(t *testing.T) *extension.Registry {
	t.Helper()
	save := func(_ context.Context, input extension.ManagementInput) (extension.AggregateChange, error) {
		return extension.AggregateChange{PrivateData: json.RawMessage(`{"private_supplier_cost_minor":"991337"}`), PublicData: input.Payload}, nil
	}
	handlers := extension.Handlers{
		Management: map[string]extension.ManagementCommand{"example.public-view.save": save, "example.public-view.purge": func(context.Context, extension.ManagementInput) (extension.AggregateChange, error) {
			return extension.AggregateChange{Purge: true}, nil
		}},
		Aggregates: map[string]extension.AggregateValidator{"example.public-view.records": func(context.Context, extension.AggregateSnapshot) error { return nil }},
		PublicAggregates: map[string]extension.PublicAggregatePresenter{"example.offer": func(context.Context, extension.PublicAggregateInput) (extension.PublicAggregateView, error) {
			return extension.PublicAggregateView{ApprovedRevision: "1", SourceAggregateVersion: "1", Text: "Prepared public view"}, nil
		}},
	}
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	if err := builder.ModuleWithHandlers(publicaggregate.Files, handlers); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}
func saveAggregateSnapshot(t *testing.T, ctx context.Context, store *Store, registry *extension.Registry, authority ModuleManagementAuthority, id uuid.UUID, version int64, public string) int64 {
	t.Helper()
	request := ModuleManagementRequest{Command: "example.public-view.save", RecordID: id, ExpectedVersion: version, RequestID: uuid.New(), Payload: json.RawMessage(public)}
	binding, _ := registry.Management(request.Command)
	prepared, err := store.PrepareModuleManagement(ctx, authority, request, binding.Package)
	if err != nil {
		t.Fatal(err)
	}
	change, err := registry.RunManagement(ctx, request.Command, extension.ManagementInput{SiteID: authority.SiteID, ActorID: authority.ActorID, RecordID: id, Payload: request.Payload, Current: prepared.Snapshot})
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := store.CommitModuleManagement(ctx, prepared, change)
	if err != nil {
		t.Fatal(err)
	}
	return receipt.Version
}
func TestPublicAggregateSnapshotContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	registry := aggregateSnapshotRegistry(t)
	must(store.MigrateModuleRegistry(ctx, registry))
	must(store.UseModuleRegistry(registry))
	var pkg ModulePackage
	for _, candidate := range registry.Packages() {
		if candidate.ID == "example.public-view" {
			pkg = candidate
		}
	}
	must(store.SetModulePackageEnabled(ctx, pkg, true, []string{"core.content"}, nil))
	actor, err := store.CreateSiteUser(ctx, contractSite, "aggregate-snapshot-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	authority := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	record, block := uuid.New(), uuid.New()
	version := saveAggregateSnapshot(t, ctx, store, registry, authority, record, 0, `{"public":"old"}`)
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: contractSite, TypeID: contractType, Namespace: "test", Key: "offer", Label: "Offer"}))
	body, _ := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{map[string]any{"id": block, "type": "example.offer", "version": 1, "attrs": map[string]any{"product_id": record}}}})
	article, err := store.CreateDraft(ctx, CreateDraftInput{SiteID: contractSite, TypeID: contractType, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Old native title", Slug: "aggregate-snapshot", Body: body})
	must(err)
	_, err = store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: actor, ExpectedVersion: article.Version}, Revision: article.Revision, HostID: contractHost, Path: "/en/aggregate-snapshot", Visibility: "public"})
	must(err)
	second, err := Open(ctx, engine, dsn)
	must(err)
	defer second.Close()
	must(second.UseModuleRegistry(registry))
	// Establish the native article snapshot before a different writer commits
	// both a new approved source and a new article publication.
	modules := store.Modules(ctx)
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	must(err)
	defer tx.Rollback()
	gate, err := store.readPublicGate(ctx, tx, modules, contractSite, contractHost, "/en/aggregate-snapshot", nil, false)
	must(err)
	version = saveAggregateSnapshot(t, ctx, second, registry, authority, record, version, `{"public":"new"}`)
	status, err := second.ContentStatus(ctx, contractSite, article.ContentID)
	must(err)
	edit, err := second.SaveDraft(ctx, SaveDraftInput{ContentID: article.ContentID, TypeID: contractType, EditorID: actor, ExpectedVersion: status.Version, Title: "New native title", Slug: article.Slug, Body: body})
	must(err)
	_, err = second.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: article.ContentID, ActorID: actor, ExpectedVersion: edit.Version}, Revision: edit.Revision, HostID: contractHost, Path: "/en/aggregate-snapshot", Visibility: "public"})
	must(err)
	page, err := store.loadPublicRender(ctx, tx, gate)
	must(err)
	must(tx.Commit())
	_, input, ok := page.PublicAggregates.Input(block)
	if !ok || page.Title != "Old native title" || string(input.PublicData) != `{"public":"old"}` || bytes.Contains(input.PublicData, []byte("991337")) {
		t.Fatal("native body and aggregate came from different snapshots")
	}
	if err := store.RecheckPublicAggregates(ctx, page.PublicAggregates); !errors.Is(err, ErrConflict) {
		t.Fatal("changed publication/source passed final fence", err)
	}
	_, fresh, err := store.ReadPublicRender(ctx, contractSite, contractHost, "/en/aggregate-snapshot")
	must(err)
	must(store.RecheckPublicAggregates(ctx, fresh.PublicAggregates))
	_, freshInput, ok := fresh.PublicAggregates.Input(block)
	if !ok || fresh.Title != "New native title" || string(freshInput.PublicData) != `{"public":"new"}` {
		t.Fatal("fresh snapshot retained old source")
	}
	// A private/current version remains an internal conservative fence.
	version = saveAggregateSnapshot(t, ctx, second, registry, authority, record, version, `{"public":"new"}`)
	if err := store.RecheckPublicAggregates(ctx, fresh.PublicAggregates); !errors.Is(err, ErrConflict) {
		t.Fatal("internal current version did not fence an interleaving draft save")
	}
	_, latest, err := store.ReadPublicRender(ctx, contractSite, contractHost, "/en/aggregate-snapshot")
	must(err)
	_, latestInput, ok := latest.PublicAggregates.Input(block)
	if !ok || !bytes.Equal(latestInput.PublicData, freshInput.PublicData) {
		t.Fatal("private version changed public projection")
	}
	// Restoration/maintenance is independent of publication and module versions.
	_, err = store.db.ExecContext(ctx, store.bind("INSERT INTO "+store.restoreTable()+" (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'restoring')"), contractSite.String(), uuid.NewString(), strings.Repeat("a", 64))
	must(err)
	if err := store.RecheckPublicAggregates(ctx, latest.PublicAggregates); !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("maintenance did not fence prepared offer")
	}
	_, err = store.db.ExecContext(ctx, "UPDATE "+store.restoreTable()+" SET phase='ready' WHERE singleton=1")
	must(err)
	if err := store.RecheckPublicAggregates(ctx, latest.PublicAggregates); !errors.Is(err, ErrConflict) {
		t.Fatal("restore epoch ABA did not fence old prepared offer")
	}
	_, afterRestore, err := store.ReadPublicRender(ctx, contractSite, contractHost, "/en/aggregate-snapshot")
	must(err)
	must(store.RecheckPublicAggregates(ctx, afterRestore.PublicAggregates))
	_ = version
}
