package storage

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/modules/commerce/catalog"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/google/uuid"
)

var catalogProductID = uuid.MustParse("019ab080-0000-7000-8000-000000000081")
var catalogRequestID = uuid.MustParse("019ab080-0000-7000-8000-000000000082")
var catalogPurgedID = uuid.MustParse("019ab080-0000-7000-8000-000000000083")

func catalogFixturePayload(id uuid.UUID) json.RawMessage {
	cost := catalog.MinorUnits(991337)
	data, _ := json.Marshal(catalog.Product{ID: id, Currency: "UAH", Exponent: 2, Variants: []catalog.Variant{{ID: uuid.NewSHA1(id, []byte("first")), SKU: "FIRST", SaleAmount: 9007199254740993, PrivateSupplierCost: &cost}, {ID: uuid.NewSHA1(id, []byte("second")), SKU: "SECOND", SaleAmount: 0}}})
	return data
}

func catalogFixtureRegistry(t *testing.T, version string, validators ...extension.AggregateValidator) *extension.Registry {
	t.Helper()
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Register(builder); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	if version == "0.4.0" && len(validators) == 0 {
		return registry
	}
	var manifest extension.Manifest
	for _, m := range registry.Manifests() {
		if m.ID == catalog.ModuleID {
			manifest = m
		}
	}
	manifest.Version = version
	raw, _ := json.Marshal(manifest)
	files := fstest.MapFS{"module.json": {Data: raw}}
	for _, plan := range registry.MigrationPlans() {
		if plan.ModuleID == catalog.ModuleID {
			for _, step := range plan.Steps {
				files["migrations/"+step.ID+"/postgres.sql"] = &fstest.MapFile{Data: []byte(step.PostgreSQL)}
				files["migrations/"+step.ID+"/mysql.sql"] = &fstest.MapFile{Data: []byte(step.MySQL)}
			}
		}
	}
	handlers := extension.Handlers{PublicAggregates: map[string]extension.PublicAggregatePresenter{}, Management: map[string]extension.ManagementCommand{}, Aggregates: map[string]extension.AggregateValidator{catalog.Products: func(ctx context.Context, in extension.AggregateSnapshot) error {
		return registry.ValidateAggregate(ctx, catalog.Products, in)
	}}}
	for _, aggregate := range manifest.Aggregates {
		handlers.Aggregates[aggregate.ID] = func(ctx context.Context, in extension.AggregateSnapshot) error {
			return registry.ValidateAggregate(ctx, aggregate.ID, in)
		}
	}
	handlers.ManagementReferences = map[string]extension.ManagementReferenceSelector{}
	for _, spec := range manifest.Management {
		if len(spec.ReadPublicAggregates) > 0 {
			handlers.ManagementReferences[spec.ID] = func(ctx context.Context, payload json.RawMessage) ([]extension.AggregateReference, error) {
				return registry.ManagementPublicReferences(ctx, spec.ID, payload)
			}
		}
	}
	for _, block := range manifest.Blocks {
		if block.PublicAggregate != nil {
			handlers.PublicAggregates[block.ID] = func(ctx context.Context, in extension.PublicAggregateInput) (extension.PublicAggregateView, error) {
				return registry.PresentPublicAggregate(ctx, block.ID, block.Version, in)
			}
		}
	}
	if len(validators) > 0 {
		handlers.Aggregates[catalog.Products] = validators[0]
	}
	for _, spec := range manifest.Management {
		handlers.Management[spec.ID] = func(ctx context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
			return registry.RunManagement(ctx, spec.ID, in)
		}
	}
	builder = extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	if err := builder.ModuleWithHandlers(files, handlers); err != nil {
		t.Fatal(err)
	}
	upgraded, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return upgraded
}

func runCatalogFixture(ctx context.Context, store *Store, registry *extension.Registry, authority ModuleManagementAuthority, in ModuleManagementRequest) (ModuleManagementReceipt, error) {
	binding, _ := registry.Management(in.Command)
	prepared, err := store.PrepareModuleManagement(ctx, authority, in, binding.Package)
	if err != nil {
		return ModuleManagementReceipt{}, err
	}
	if prepared.Receipt != nil {
		return *prepared.Receipt, nil
	}
	change, err := registry.RunManagement(ctx, in.Command, prepared.ComputationInput())
	if err != nil {
		return ModuleManagementReceipt{}, err
	}
	return store.CommitModuleManagement(ctx, prepared, change)
}

func TestModuleManagementContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v want %v", err, expected)
		}
	}
	registry := catalogFixtureRegistry(t, "0.4.0")
	must(store.VerifyModuleAggregates(ctx, registry)) // compiled optional owner has not been installed
	must(store.MigrateModuleRegistry(ctx, registry))
	must(store.UseModuleRegistry(registry))
	var pkg extension.ModulePackage
	for _, p := range registry.Packages() {
		if p.ID == catalog.ModuleID {
			pkg = p
		}
	}
	actor, err := store.CreateSiteUser(ctx, contractSite, "catalog-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	addSuccessorAdmin(t, store, contractSite)
	authority := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	in := ModuleManagementRequest{Command: catalog.SaveProduct, RecordID: catalogProductID, RequestID: catalogRequestID, Payload: catalogFixturePayload(catalogProductID)}
	_, err = runCatalogFixture(ctx, store, registry, authority, in)
	want(err, ErrModuleDisabled)
	must(store.SetModulePackageEnabled(ctx, pkg, true, []string{"core.content"}, nil))
	binding, _ := registry.Management(in.Command)
	prepared, err := store.PrepareModuleManagement(ctx, authority, in, binding.Package)
	must(err)
	if prepared.Snapshot.Version != 0 {
		t.Fatal("first preparation created aggregate data")
	}
	first, err := runCatalogFixture(ctx, store, registry, authority, in)
	must(err)
	if first.Version != 1 || first.Purged {
		t.Fatal("invalid initial management receipt")
	}
	replay, err := runCatalogFixture(ctx, store, registry, authority, in)
	must(err)
	if !reflect.DeepEqual(first, replay) {
		t.Fatal("request replay changed metadata")
	}
	read, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, in.RecordID, pkg)
	must(err)
	product, err := catalog.ProductFromRecord(read)
	must(err)
	if len(product.Variants) != 2 || product.Variants[0].SaleAmount != 9007199254740993 || product.Variants[0].PrivateSupplierCost == nil {
		t.Fatal("typed aggregate lost exact variant or private amounts")
	}
	if strings.Contains(string(read.PublicData), "supplier") || strings.Contains(string(read.PublicData), "991337") || strings.Contains(string(rawPromotionValue(first)), "991337") {
		t.Fatal("private cost escaped public data or receipt")
	}
	changed := in
	changed.Payload = json.RawMessage(strings.Replace(string(in.Payload), "FIRST", "MODIFIED", 1))
	_, err = runCatalogFixture(ctx, store, registry, authority, changed)
	want(err, ErrConflict)
	changed.RequestID = uuid.New()
	changed.ExpectedVersion = 1
	stale, err := store.PrepareModuleManagement(ctx, authority, changed, pkg)
	must(err)
	second, err := runCatalogFixture(ctx, store, registry, authority, changed)
	must(err)
	change, err := registry.RunManagement(ctx, changed.Command, extension.ManagementInput{SiteID: authority.SiteID, ActorID: actor, RecordID: in.RecordID, Payload: changed.Payload, Current: stale.Snapshot})
	must(err)
	_, err = store.CommitModuleManagement(ctx, stale, change)
	must(err) // same committed request wins over stale version
	stale.request.RequestID = uuid.New()
	stale.fingerprint, err = managementFingerprint(authority, stale.binding, stale.request)
	must(err)
	_, err = store.CommitModuleManagement(ctx, stale, change)
	want(err, ErrConflict)
	// A fresh session is rechecked at commit rather than trusting preparation.
	digest := [32]byte{41}
	must(store.CreateUserSession(ctx, contractSite, actor, 1, digest, time.Now().Add(time.Hour)))
	sessionAuthority := authority
	sessionAuthority.SessionDigest = &digest
	late := changed
	late.ExpectedVersion = second.Version
	late.RequestID = uuid.New()
	latePrepared, err := store.PrepareModuleManagement(ctx, sessionAuthority, late, pkg)
	must(err)
	must(store.RevokeUserSession(ctx, contractSite, digest))
	_, err = store.CommitModuleManagement(ctx, latePrepared, change)
	want(err, ErrModuleManagementForbidden)
	latePrepared, err = store.PrepareModuleManagement(ctx, authority, late, pkg)
	must(err)
	must(store.ChangeSiteUserGrant(ctx, contractSite, "catalog-operator", UserGrant{Role: "editor"}))
	_, err = store.CommitModuleManagement(ctx, latePrepared, change)
	want(err, ErrModuleManagementForbidden)
	_, err = runCatalogFixture(ctx, store, registry, authority, in)
	want(err, ErrModuleManagementForbidden)
	must(store.ChangeSiteUserGrant(ctx, contractSite, "catalog-operator", UserGrant{Role: "admin"}))
	latePrepared, err = store.PrepareModuleManagement(ctx, authority, late, pkg)
	must(err)
	must(store.SetModulePackageEnabled(ctx, pkg, false, nil, nil))
	_, err = store.CommitModuleManagement(ctx, latePrepared, change)
	want(err, ErrModuleDisabled)
	must(store.SetModulePackageEnabled(ctx, pkg, true, []string{"core.content"}, nil))
	_, err = store.CommitModuleManagement(ctx, latePrepared, change)
	want(err, ErrModuleDisabled)
	// Native transaction interruption leaves neither a record update nor receipt.
	failure := errors.New("interrupt module record transaction")
	store.provisionHook = func(stage string) error {
		if stage == "module-management:after-record" {
			return failure
		}
		return nil
	}
	_, err = runCatalogFixture(ctx, store, registry, authority, late)
	want(err, failure)
	store.provisionHook = nil
	read, err = store.ReadOwnedAggregate(ctx, authority, catalog.Products, in.RecordID, pkg)
	must(err)
	if read.Version != second.Version {
		t.Fatal("failed transaction retained record mutation")
	}
	third, err := runCatalogFixture(ctx, store, registry, authority, late)
	must(err)
	// Site and declared-repository ownership cannot be supplied by module payload.
	otherSite := uuid.New()
	otherActor, err := store.CreateSiteUser(ctx, otherSite, "catalog-other", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	otherAuthority := ModuleManagementAuthority{SiteID: otherSite, ActorID: otherActor}
	_, err = store.ReadOwnedAggregate(ctx, otherAuthority, catalog.Products, in.RecordID, pkg)
	want(err, ErrNotFound)
	_, err = store.ReadOwnedAggregate(ctx, authority, "core.content.products", in.RecordID, pkg)
	want(err, ErrNotFound)
	otherInput := in
	otherInput.RequestID = uuid.New()
	_, err = runCatalogFixture(ctx, store, registry, otherAuthority, otherInput)
	must(err)
	// Two instances cannot both win the same expected version.
	other, err := Open(ctx, engine, dsn)
	must(err)
	defer other.Close()
	must(other.UseModuleRegistry(registry))
	race := late
	race.ExpectedVersion = third.Version
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, instance := range []*Store{store, other} {
		wg.Go(func() {
			request := race
			request.RequestID = uuid.New()
			_, err := runCatalogFixture(ctx, instance, registry, authority, request)
			results <- err
		})
	}
	wg.Wait()
	close(results)
	wins, conflicts := 0, 0
	for err := range results {
		if err == nil {
			wins++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatal("concurrent CAS did not have exactly one winner")
	}
	// Concurrent first delivery of the same request has one durable receipt.
	newRecord := uuid.New()
	same := in
	same.RecordID = newRecord
	same.Payload = catalogFixturePayload(newRecord)
	same.RequestID = uuid.New()
	receipts := make(chan ModuleManagementReceipt, 2)
	results = make(chan error, 2)
	for _, instance := range []*Store{store, other} {
		wg.Go(func() {
			r, err := runCatalogFixture(ctx, instance, registry, authority, same)
			receipts <- r
			results <- err
		})
	}
	wg.Wait()
	must(<-results)
	must(<-results)
	if !reflect.DeepEqual(<-receipts, <-receipts) {
		t.Fatal("concurrent request replay changed receipt")
	}
	// Purge clears every retained product/variant/cost value and reserves its ID.
	deleted := in
	deleted.RecordID = catalogPurgedID
	deleted.Payload = catalogFixturePayload(catalogPurgedID)
	deleted.RequestID = uuid.New()
	created, err := runCatalogFixture(ctx, store, registry, authority, deleted)
	must(err)
	deleted.Command = catalog.PurgeProduct
	deleted.Payload = json.RawMessage(`{}`)
	deleted.ExpectedVersion = created.Version
	deleted.RequestID = uuid.New()
	purged, err := runCatalogFixture(ctx, store, registry, authority, deleted)
	must(err)
	if !purged.Purged {
		t.Fatal("purge receipt lost tombstone state")
	}
	_, err = store.ReadOwnedAggregate(ctx, authority, catalog.Products, catalogPurgedID, pkg)
	want(err, ErrAggregatePurged)
	deleted.Command = catalog.SaveProduct
	deleted.Payload = catalogFixturePayload(catalogPurgedID)
	deleted.ExpectedVersion = 0
	deleted.RequestID = uuid.New()
	_, err = runCatalogFixture(ctx, store, registry, authority, deleted)
	want(err, ErrAggregatePurged)
	prefix := extension.ModuleStoragePrefix(catalog.ModuleID)
	var private, public []byte
	must(store.db.QueryRowContext(ctx, store.bind("SELECT private_data,public_data FROM "+prefix+"products WHERE site_id=? AND record_id=?"), store.id(contractSite), store.id(catalogPurgedID)).Scan(&private, &public))
	if private != nil || public != nil {
		t.Fatal("purged aggregate retained private data")
	}
	must(store.VerifyModuleAggregates(ctx, registry))
	// Even a structurally valid resurrected product cannot replace the latest
	// committed purge tombstone during recovery.
	resurrection, err := registry.RunManagement(ctx, catalog.SaveProduct, extension.ManagementInput{SiteID: authority.SiteID, ActorID: actor, RecordID: catalogPurgedID, Payload: catalogFixturePayload(catalogPurgedID)})
	must(err)
	forgedRequest := uuid.New()
	forged := purged
	forged.RequestID = forgedRequest
	forged.Version++
	forged.Purged = false
	forged.Command = catalog.SaveProduct
	_, err = store.db.ExecContext(ctx, store.bind("INSERT INTO "+prefix+"product_receipts (site_id,request_id,record_id,actor_id,fingerprint,receipt) VALUES (?,?,?,?,?,?)"), store.id(contractSite), store.id(forgedRequest), store.id(catalogPurgedID), store.id(actor), strings.Repeat("a", 64), string(rawPromotionValue(forged)))
	must(err)
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE "+prefix+"products SET version=?,last_request_id=?,private_data=?,public_data=?,purged=FALSE WHERE site_id=? AND record_id=?"), forged.Version, store.id(forgedRequest), string(resurrection.PrivateData), string(resurrection.PublicData), store.id(contractSite), store.id(catalogPurgedID))
	must(err)
	if store.VerifyModuleAggregates(ctx, registry) == nil {
		t.Fatal("restore verifier accepted a resurrected aggregate tombstone")
	}
	_, err = store.db.ExecContext(ctx, store.bind("DELETE FROM "+prefix+"product_receipts WHERE site_id=? AND request_id=?"), store.id(contractSite), store.id(forgedRequest))
	must(err)
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE "+prefix+"products SET version=?,last_request_id=?,private_data=NULL,public_data=NULL,purged=TRUE WHERE site_id=? AND record_id=?"), purged.Version, store.id(purged.RequestID), store.id(contractSite), store.id(catalogPurgedID))
	must(err)
	var originalReceipt []byte
	must(store.db.QueryRowContext(ctx, store.bind("SELECT receipt FROM "+prefix+"product_receipts WHERE site_id=? AND request_id=?"), store.id(contractSite), store.id(catalogRequestID)).Scan(&originalReceipt))
	badReceipt := strings.TrimSuffix(string(originalReceipt), "}") + `,"private_supplier_cost_minor":"991337"}`
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE "+prefix+"product_receipts SET receipt=? WHERE site_id=? AND request_id=?"), badReceipt, store.id(contractSite), store.id(catalogRequestID))
	must(err)
	if store.VerifyModuleAggregates(ctx, registry) == nil {
		t.Fatal("restore verifier accepted hidden private receipt data")
	}
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE "+prefix+"product_receipts SET receipt=? WHERE site_id=? AND request_id=?"), string(originalReceipt), store.id(contractSite), store.id(catalogRequestID))
	must(err)
	read, err = store.ReadOwnedAggregate(ctx, authority, catalog.Products, in.RecordID, pkg)
	must(err)
	malformed := strings.TrimSuffix(string(read.PublicData), "}") + `,"private_supplier_cost_minor":"991337"}`
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE "+prefix+"products SET public_data=? WHERE site_id=? AND record_id=?"), malformed, store.id(contractSite), store.id(in.RecordID))
	must(err)
	if store.VerifyModuleAggregates(ctx, registry) == nil {
		t.Fatal("restore verifier accepted private data in public projection")
	}
	_, err = store.db.ExecContext(ctx, store.bind("UPDATE "+prefix+"products SET public_data=? WHERE site_id=? AND record_id=?"), string(read.PublicData), store.id(contractSite), store.id(in.RecordID))
	must(err)
	// A compatible module upgrade preserves activation and rejects old proposals.
	for index := 0; index < moduleAggregateVerificationPage+2; index++ {
		id := uuid.New()
		pageInput := ModuleManagementRequest{Command: catalog.SaveProduct, RecordID: id, RequestID: uuid.New(), Payload: catalogFixturePayload(id)}
		_, err := runCatalogFixture(ctx, store, registry, authority, pageInput)
		must(err)
	}
	previousMax := store.db.Stats().MaxOpenConnections
	store.db.SetMaxOpenConns(1)
	probeRegistry := catalogFixtureRegistry(t, "0.4.0", func(ctx context.Context, record extension.AggregateSnapshot) error {
		var value int
		if err := store.db.QueryRowContext(ctx, "SELECT 1").Scan(&value); err != nil {
			return err
		}
		return registry.ValidateAggregate(ctx, catalog.Products, record)
	})
	probeContext, cancelProbe := context.WithTimeout(ctx, 10*time.Second)
	probeErr := store.VerifyModuleAggregates(probeContext, probeRegistry)
	cancelProbe()
	store.db.SetMaxOpenConns(previousMax)
	must(probeErr)
	upgradeInput := race
	upgradeInput.RequestID = uuid.New()
	upgradeInput.ExpectedVersion = read.Version
	oldPrepared, err := store.PrepareModuleManagement(ctx, authority, upgradeInput, pkg)
	must(err)
	upgraded := catalogFixtureRegistry(t, "0.4.1")
	store.provisionHook = func(stage string) error {
		if stage != "module-management:before-authority" {
			return nil
		}
		store.provisionHook = nil
		if err := store.MigrateModuleRegistry(ctx, upgraded); err != nil {
			return err
		}
		return store.UseModuleRegistry(upgraded)
	}
	_, err = store.PrepareModuleManagement(ctx, authority, upgradeInput, pkg)
	want(err, ErrModulePackageMismatch)
	want(store.VerifyModuleAggregates(ctx, registry), ErrModulePackageMismatch)
	upgradedBinding, _ := upgraded.Aggregate(catalog.Products)
	finalRegistry := catalogFixtureRegistry(t, "0.4.2")
	store.provisionHook = func(stage string) error {
		if stage != "module-management:before-authority" {
			return nil
		}
		store.provisionHook = nil
		if err := store.MigrateModuleRegistry(ctx, finalRegistry); err != nil {
			return err
		}
		return store.UseModuleRegistry(finalRegistry)
	}
	_, err = store.ReadOwnedAggregate(ctx, authority, catalog.Products, in.RecordID, upgradedBinding.Package)
	want(err, ErrModulePackageMismatch)
	upgraded = finalRegistry
	_, err = store.ReadOwnedAggregate(ctx, authority, catalog.Products, in.RecordID, pkg)
	want(err, ErrModulePackageMismatch)
	if enabled, err := store.ModuleEnabled(ctx, catalog.ModuleID); err != nil || !enabled {
		t.Fatal("compatible module upgrade silently deactivated catalog")
	}
	_, err = store.CommitModuleManagement(ctx, oldPrepared, change)
	want(err, ErrModulePackageMismatch)
	replay, err = runCatalogFixture(ctx, store, upgraded, authority, in)
	must(err)
	if !reflect.DeepEqual(first, replay) {
		t.Fatal("compatible package upgrade lost completed request metadata")
	}
	must(store.VerifyModuleAggregates(ctx, upgraded))
}

func TestModuleManagementRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	var pkg extension.ModulePackage
	registry := catalogFixtureRegistry(t, "0.4.2")
	binding, _ := registry.Aggregate(catalog.Products)
	pkg = binding.Package
	if err := store.UseModuleRegistry(registry); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyModuleAggregates(ctx, registry); err != nil {
		t.Fatal(err)
	}
	var actor uuid.UUID
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT user_id FROM site_users WHERE site_id=? AND username=?"), store.id(contractSite), "catalog-operator").Scan(&actor); err != nil {
		t.Fatal(err)
	}
	authority := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	in := ModuleManagementRequest{Command: catalog.SaveProduct, RecordID: catalogProductID, RequestID: catalogRequestID, Payload: catalogFixturePayload(catalogProductID)}
	receipt, err := runCatalogFixture(ctx, store, registry, authority, in)
	if err != nil || receipt.Version != 1 || receipt.Package.Version != "0.4.0" {
		t.Fatalf("restored request replay lost historical identity: %v", err)
	}
	record, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, catalogProductID, pkg)
	if err != nil {
		t.Fatal(err)
	}
	in.ExpectedVersion = record.Version
	in.RequestID = uuid.New()
	product, err := catalog.ProductFromRecord(record)
	if err != nil {
		t.Fatal(err)
	}
	in.Payload, _ = json.Marshal(product)
	if _, err := runCatalogFixture(ctx, store, registry, authority, in); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, catalogPurgedID, pkg); !errors.Is(err, ErrAggregatePurged) {
		t.Fatal("native restore lost purge tombstone")
	}
}
