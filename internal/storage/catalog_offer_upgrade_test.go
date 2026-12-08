package storage

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/modules/commerce/catalog"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// Exact historical 0.1 descriptor from 84b8bf0, not the 0.2 manifest relabelled.
const legacyCatalogManifest = `{
 "id":"commerce.catalog","version":"0.1.0","extension_api":"^1.1.0","kind":"trusted-go",
 "dependencies":{"core.content":"^1.0.0"},"capabilities":["module.storage","module.management"],
 "migrations":["001-create-products","002-create-receipts"],
 "aggregates":[{"id":"commerce.catalog.products","version":1,"table":"products","receipts":"product_receipts"}],
 "management":[
 {"id":"commerce.catalog.save-product","version":1,"aggregate":"commerce.catalog.products","permission":"site.operate"},
 {"id":"commerce.catalog.purge-product","version":1,"aggregate":"commerce.catalog.products","permission":"site.operate"}]
}`

var legacyCatalogIDs = []uuid.UUID{
	uuid.MustParse("019ab080-0000-7000-8000-000000000111"),
	uuid.MustParse("019ab080-0000-7000-8000-000000000112"),
	uuid.MustParse("019ab080-0000-7000-8000-000000000113"),
	uuid.MustParse("019ab080-0000-7000-8000-000000000114"),
}
var legacyOfferRequest = uuid.MustParse("019ab080-0000-7000-8000-000000000115")

func historicalCatalogRegistry(t *testing.T) *extension.Registry {
	t.Helper()
	current := catalogFixtureRegistry(t, "0.4.0")
	files := fstest.MapFS{"module.json": {Data: []byte(legacyCatalogManifest)}}
	for _, plan := range current.MigrationPlans() {
		if plan.ModuleID == catalog.ModuleID {
			for _, step := range plan.Steps {
				if step.ID != "001-create-products" && step.ID != "002-create-receipts" {
					continue
				}
				files["migrations/"+step.ID+"/postgres.sql"] = &fstest.MapFile{Data: []byte(step.PostgreSQL)}
				files["migrations/"+step.ID+"/mysql.sql"] = &fstest.MapFile{Data: []byte(step.MySQL)}
			}
		}
	}
	// Historical save semantics wrote a flat private Product and immediately
	// derived flat PublicProduct. Neither constituted native publication.
	save := func(ctx context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
		if err := ctx.Err(); err != nil {
			return extension.AggregateChange{}, err
		}
		var wire struct {
			ID       uuid.UUID         `json:"id"`
			Currency string            `json:"currency"`
			Exponent *int              `json:"exponent"`
			Variants []catalog.Variant `json:"variants"`
		}
		if extension.DecodeManagementData(in.Payload, &wire) != nil || wire.Exponent == nil {
			return extension.AggregateChange{}, errors.New("invalid legacy product")
		}
		product := catalog.Product{ID: wire.ID, Currency: wire.Currency, Exponent: *wire.Exponent, Variants: wire.Variants}
		if product.ID != in.RecordID || catalog.Validate(product) != nil {
			return extension.AggregateChange{}, errors.New("invalid legacy product")
		}
		private, _ := json.Marshal(product)
		public := catalog.PublicProduct{ID: product.ID, Currency: product.Currency, Exponent: product.Exponent, Variants: make([]catalog.PublicVariant, len(product.Variants))}
		for i, variant := range product.Variants {
			public.Variants[i] = catalog.PublicVariant{ID: variant.ID, SKU: variant.SKU, SaleAmount: variant.SaleAmount}
		}
		projected, _ := json.Marshal(public)
		return extension.AggregateChange{PrivateData: private, PublicData: projected}, nil
	}
	validate := func(ctx context.Context, in extension.AggregateSnapshot) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		record, err := catalog.RecordFromSnapshot(in)
		if err != nil || !record.Legacy {
			return errors.New("not a historical flat record")
		}
		return nil
	}
	purge := func(ctx context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
		var empty struct{}
		if err := ctx.Err(); err != nil {
			return extension.AggregateChange{}, err
		}
		if extension.DecodeManagementData(in.Payload, &empty) != nil || in.Current.Version < 1 {
			return extension.AggregateChange{}, errors.New("invalid legacy purge")
		}
		return extension.AggregateChange{Purge: true}, nil
	}
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	if err := builder.ModuleWithHandlers(files, extension.Handlers{Management: map[string]extension.ManagementCommand{catalog.SaveProduct: save, catalog.PurgeProduct: purge}, Aggregates: map[string]extension.AggregateValidator{catalog.Products: validate}}); err != nil {
		t.Fatal(err)
	}
	result, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestCatalogOfferLegacyUpgradeContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	old := historicalCatalogRegistry(t)
	must(store.MigrateModuleRegistry(ctx, old))
	must(store.UseModuleRegistry(old))
	oldBinding, _ := old.Aggregate(catalog.Products)
	must(store.SetModulePackageEnabled(ctx, oldBinding.Package, true, []string{"core.content"}, nil))
	actor, err := store.CreateSiteUser(ctx, contractSite, "catalog-legacy-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	authority := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	run := func(registry *extension.Registry, id uuid.UUID, version int64, command string, payload json.RawMessage, request uuid.UUID) ModuleManagementReceipt {
		t.Helper()
		receipt, err := runCatalogFixture(ctx, store, registry, authority, ModuleManagementRequest{Command: command, RecordID: id, ExpectedVersion: version, RequestID: request, Payload: payload})
		must(err)
		return receipt
	}
	before := map[uuid.UUID]extension.AggregateSnapshot{}
	beforeBytes := map[uuid.UUID][2]string{}
	rawRecord := func(id uuid.UUID) [2]string {
		t.Helper()
		var raw [2]string
		must(store.db.QueryRowContext(ctx, store.bind("SELECT private_data,public_data FROM "+extension.ModuleStoragePrefix(catalog.ModuleID)+"products WHERE site_id=? AND record_id=?"), store.id(contractSite), store.id(id)).Scan(&raw[0], &raw[1]))
		return raw
	}
	for i, id := range legacyCatalogIDs {
		request := uuid.New()
		if i == 0 {
			request = legacyOfferRequest
		}
		run(old, id, 0, catalog.SaveProduct, catalogFixturePayload(id), request)
		record, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, id, oldBinding.Package)
		must(err)
		before[id] = record
		beforeBytes[id] = rawRecord(id)
	}
	stale := ModuleManagementRequest{Command: catalog.SaveProduct, RecordID: legacyCatalogIDs[0], ExpectedVersion: 1, RequestID: uuid.New(), Payload: catalogFixturePayload(legacyCatalogIDs[0])}
	prepared, err := store.PrepareModuleManagement(ctx, authority, stale, oldBinding.Package)
	must(err)
	change, err := old.RunManagement(ctx, stale.Command, extension.ManagementInput{SiteID: contractSite, ActorID: actor, RecordID: stale.RecordID, Current: prepared.Snapshot, Payload: stale.Payload})
	must(err)
	current := catalogFixtureRegistry(t, "0.4.0")
	must(store.MigrateModuleRegistry(ctx, current))
	must(store.UseModuleRegistry(current))
	must(store.VerifyModuleAggregates(ctx, current))
	binding, _ := current.Aggregate(catalog.Products)
	if _, err := store.CommitModuleManagement(ctx, prepared, change); !errors.Is(err, ErrModulePackageMismatch) {
		t.Fatalf("old prepared writer survived upgrade: %v", err)
	}
	if _, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, stale.RecordID, oldBinding.Package); !errors.Is(err, ErrModulePackageMismatch) {
		t.Fatalf("old package read accepted: %v", err)
	}
	for _, id := range legacyCatalogIDs {
		record, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, id, binding.Package)
		must(err)
		if rawRecord(id) != beforeBytes[id] || !reflect.DeepEqual(record, before[id]) {
			t.Fatal("module upgrade rewrote legacy record bytes or version")
		}
		if _, err := catalog.PublicOfferFromData(record.PublicData); err == nil {
			t.Fatal("upgrade silently approved legacy public_data")
		}
	}
	read := func(id uuid.UUID) extension.AggregateSnapshot {
		t.Helper()
		record, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, id, binding.Package)
		must(err)
		return record
	}
	classify := func(id uuid.UUID) extension.AggregateSnapshot {
		t.Helper()
		record := read(id)
		product, err := catalog.ProductFromRecord(record)
		must(err)
		product.Kind = catalog.Physical
		payload, _ := json.Marshal(product)
		run(current, id, record.Version, catalog.SaveProduct, payload, uuid.New())
		return read(id)
	}
	active := classify(legacyCatalogIDs[0])
	publishRequest := uuid.New()
	publishedReceipt := run(current, active.RecordID, active.Version, catalog.PublishOffer, json.RawMessage(`{}`), publishRequest)
	active = read(active.RecordID)
	approved := string(active.PublicData)
	product, err := catalog.ProductFromRecord(active)
	must(err)
	product.Currency = "EUR"
	product.Exponent = 0
	product.Kind = catalog.Digital
	product.Variants[0].SaleAmount = 17
	payload, _ := json.Marshal(product)
	run(current, active.RecordID, active.Version, catalog.SaveProduct, payload, uuid.New())
	active = read(active.RecordID)
	if string(active.PublicData) != approved {
		t.Fatal("saved private draft replaced published price/currency/kind")
	}
	replay := run(current, active.RecordID, 2, catalog.PublishOffer, json.RawMessage(`{}`), publishRequest)
	if !reflect.DeepEqual(replay, publishedReceipt) {
		t.Fatal("publish request replay created another approval")
	}
	withdrawn := classify(legacyCatalogIDs[1])
	run(current, withdrawn.RecordID, withdrawn.Version, catalog.PublishOffer, json.RawMessage(`{}`), uuid.New())
	withdrawn = read(withdrawn.RecordID)
	run(current, withdrawn.RecordID, withdrawn.Version, catalog.WithdrawOffer, json.RawMessage(`{}`), uuid.New())
	purged := classify(legacyCatalogIDs[2])
	run(current, purged.RecordID, purged.Version, catalog.PublishOffer, json.RawMessage(`{}`), uuid.New())
	purged = read(purged.RecordID)
	if _, err := runCatalogFixture(ctx, store, current, authority, ModuleManagementRequest{Command: catalog.PurgeProduct, RecordID: purged.RecordID, ExpectedVersion: purged.Version, RequestID: uuid.New(), Payload: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("published offer bypassed withdrawal before purge")
	}
	run(current, purged.RecordID, purged.Version, catalog.WithdrawOffer, json.RawMessage(`{}`), uuid.New())
	purged = read(purged.RecordID)
	purgeRequest := uuid.New()
	receipt := run(current, purged.RecordID, purged.Version, catalog.PurgeProduct, json.RawMessage(`{}`), purgeRequest)
	if !receipt.Purged {
		t.Fatal("purge did not retain a tombstone")
	}
	if _, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, purged.RecordID, binding.Package); !errors.Is(err, ErrAggregatePurged) {
		t.Fatalf("purged data readable: %v", err)
	}
	if _, err := runCatalogFixture(ctx, store, current, authority, ModuleManagementRequest{Command: catalog.SaveProduct, RecordID: purged.RecordID, ExpectedVersion: receipt.Version, RequestID: uuid.New(), Payload: catalogFixturePayload(purged.RecordID)}); !errors.Is(err, ErrAggregatePurged) {
		t.Fatalf("purged identity reused: %v", err)
	}
	must(store.VerifyModuleAggregates(ctx, current))
}

func TestCatalogOfferLegacyRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	registry := catalogFixtureRegistry(t, "0.4.0")
	if err := store.UseModuleRegistry(registry); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyModuleAggregates(ctx, registry); err != nil {
		t.Fatal(err)
	}
	binding, _ := registry.Aggregate(catalog.Products)
	var actor uuid.UUID
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT user_id FROM site_users WHERE site_id=? AND username=?"), store.id(contractSite), "catalog-legacy-operator").Scan(&actor); err != nil {
		t.Fatal(err)
	}
	authority := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	read := func(id uuid.UUID) extension.AggregateSnapshot {
		t.Helper()
		record, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, id, binding.Package)
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	active := read(legacyCatalogIDs[0])
	decoded, err := catalog.RecordFromSnapshot(active)
	if err != nil || decoded.Draft.Currency != "EUR" || decoded.Offer.ApprovedSource.Currency != "UAH" || decoded.Draft.Kind != catalog.Digital || decoded.Offer.ApprovedSource.Kind != catalog.Physical {
		t.Fatalf("restore mixed draft and approval: %+v %v", decoded, err)
	}
	offer, err := catalog.PublicOfferFromData(active.PublicData)
	if err != nil || offer.State != catalog.Published || offer.OfferRevision != 1 || offer.SourceAggregateVersion != 2 || offer.Product.Variants[0].SaleAmount != 9007199254740993 || strings.Contains(string(active.PublicData), "991337") {
		t.Fatalf("restored approval: %+v %v", offer, err)
	}
	withdrawn, err := catalog.PublicOfferFromData(read(legacyCatalogIDs[1]).PublicData)
	if err != nil || withdrawn.State != catalog.Withdrawn || withdrawn.Product != nil {
		t.Fatalf("withdrawal lost after restore: %+v %v", withdrawn, err)
	}
	if _, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, legacyCatalogIDs[2], binding.Package); !errors.Is(err, ErrAggregatePurged) {
		t.Fatal("restore lost product purge tombstone")
	}
	untouched := read(legacyCatalogIDs[3])
	legacy, err := catalog.RecordFromSnapshot(untouched)
	if err != nil || !legacy.Legacy || untouched.Version != 1 {
		t.Fatalf("untouched legacy meaning changed: %+v %v", legacy, err)
	}
	replay, err := runCatalogFixture(ctx, store, registry, authority, ModuleManagementRequest{Command: catalog.SaveProduct, RecordID: legacyCatalogIDs[0], RequestID: legacyOfferRequest, Payload: catalogFixturePayload(legacyCatalogIDs[0])})
	if err != nil || replay.Package.Version != "0.1.0" || replay.Version != 1 {
		t.Fatalf("historical receipt was rewritten: %+v %v", replay, err)
	}
}
