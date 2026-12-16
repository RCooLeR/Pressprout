package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/modules/commerce/catalog"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/google/uuid"
)

var orderProductID = uuid.MustParse("10000000-0000-4000-8000-000000000201")
var orderVariantID = uuid.MustParse("10000000-0000-4000-8000-000000000202")
var orderRetainedID = uuid.MustParse("10000000-0000-4000-8000-000000000203")
var orderRetainedRequest = uuid.MustParse("10000000-0000-4000-8000-000000000204")
var orderPreviousQuote = uuid.MustParse("10000000-0000-4000-8000-000000000205")
var orderPreviousQuoteRequest = uuid.MustParse("10000000-0000-4000-8000-000000000206")

// Frozen catalog 0.3 declaration: upgrades must preserve its exact quote package
// identity and receipt, without pretending the new order tables existed there.
const quoteOnlyCatalogManifest = `{"id":"commerce.catalog","version":"0.3.0","extension_api":"^1.3.0","kind":"trusted-go","dependencies":{"core.content":"^1.0.0"},"capabilities":["module.storage","module.management","module.public-aggregate"],"migrations":["001-create-products","002-create-receipts","003-create-quotes","004-create-quote-receipts"],"aggregates":[{"id":"commerce.catalog.products","version":1,"table":"products","receipts":"product_receipts"},{"id":"commerce.catalog.quotes","version":1,"table":"quotes","receipts":"quote_receipts"}],"management":[{"id":"commerce.catalog.save-product","version":1,"aggregate":"commerce.catalog.products","permission":"site.operate"},{"id":"commerce.catalog.purge-product","version":1,"aggregate":"commerce.catalog.products","permission":"site.operate"},{"id":"commerce.catalog.publish-offer","version":1,"aggregate":"commerce.catalog.products","permission":"site.operate"},{"id":"commerce.catalog.withdraw-offer","version":1,"aggregate":"commerce.catalog.products","permission":"site.operate"},{"id":"commerce.catalog.create-quote","version":1,"aggregate":"commerce.catalog.quotes","permission":"site.operate","read_public_aggregates":["commerce.catalog.products"],"proposal_lifetime_seconds":900}],"blocks":[{"id":"commerce.product","version":1,"public_aggregate":{"aggregate":"commerce.catalog.products","attribute":"product_id"}}]}`

func preparedOrderRegistry(t *testing.T, previous bool) *extension.Registry {
	t.Helper()
	current := quoteCatalogRegistry(t, false)
	if !previous {
		return current
	}
	var manifest extension.Manifest
	if err := json.Unmarshal([]byte(quoteOnlyCatalogManifest), &manifest); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{"module.json": {Data: []byte(quoteOnlyCatalogManifest)}}
	for _, plan := range current.MigrationPlans() {
		if plan.ModuleID == catalog.ModuleID {
			for _, step := range plan.Steps {
				if strings.HasPrefix(step.ID, "005-") || strings.HasPrefix(step.ID, "006-") {
					continue
				}
				files["migrations/"+step.ID+"/postgres.sql"] = &fstest.MapFile{Data: []byte(step.PostgreSQL)}
				files["migrations/"+step.ID+"/mysql.sql"] = &fstest.MapFile{Data: []byte(step.MySQL)}
			}
		}
	}
	handlers := extension.Handlers{Management: map[string]extension.ManagementCommand{}, ManagementReferences: map[string]extension.ManagementReferenceSelector{}, Aggregates: map[string]extension.AggregateValidator{}, PublicAggregates: map[string]extension.PublicAggregatePresenter{catalog.ProductBlock: func(ctx context.Context, in extension.PublicAggregateInput) (extension.PublicAggregateView, error) {
		return current.PresentPublicAggregate(ctx, catalog.ProductBlock, 1, in)
	}}}
	for _, aggregate := range manifest.Aggregates {
		handlers.Aggregates[aggregate.ID] = func(ctx context.Context, in extension.AggregateSnapshot) error {
			return current.ValidateAggregate(ctx, aggregate.ID, in)
		}
	}
	for _, command := range manifest.Management {
		handlers.Management[command.ID] = func(ctx context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
			return current.RunManagement(ctx, command.ID, in)
		}
		if len(command.ReadPublicAggregates) > 0 {
			handlers.ManagementReferences[command.ID] = func(ctx context.Context, raw json.RawMessage) ([]extension.AggregateReference, error) {
				return current.ManagementPublicReferences(ctx, command.ID, raw)
			}
		}
	}
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	if err := builder.ModuleWithHandlers(files, handlers); err != nil {
		t.Fatal(err)
	}
	result, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func preparedOrderPayload() json.RawMessage {
	raw, _ := json.Marshal(catalog.QuoteRequest{Lines: []catalog.QuoteRequestLine{{ProductID: orderProductID, VariantID: orderVariantID, Quantity: 2}}})
	return raw
}

func TestCommercePreparedOrderContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, target error) {
		t.Helper()
		if !errors.Is(err, target) {
			t.Fatalf("got %v want %v", err, target)
		}
	}
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC).Unix())
	store.now = func() time.Time { return time.Unix(clock.Load(), 0).UTC() }
	previous, current := preparedOrderRegistry(t, true), preparedOrderRegistry(t, false)
	oldProduct, _ := previous.Aggregate(catalog.Products)
	orderBinding, _ := current.Management(catalog.CreateOrder)
	must(store.MigrateModuleRegistry(ctx, previous))
	must(store.UseModuleRegistry(previous))
	actor, err := store.CreateSiteUser(ctx, contractSite, "order-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	addSuccessorAdmin(t, store, contractSite)
	authority := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	must(store.SetModulePackageEnabled(ctx, oldProduct.Package, true, []string{"core.content"}, nil))
	run := func(registry *extension.Registry, command string, id uuid.UUID, version int64, raw json.RawMessage) (ModuleManagementReceipt, error) {
		return runCatalogFixture(ctx, store, registry, authority, ModuleManagementRequest{Command: command, RecordID: id, ExpectedVersion: version, RequestID: uuid.New(), Payload: raw})
	}
	cost := catalog.MinorUnits(441337)
	product := catalog.Product{ID: orderProductID, Kind: catalog.Physical, Currency: "UAH", Exponent: 2, Variants: []catalog.Variant{{ID: orderVariantID, SKU: "PREPARED-ORDER", SaleAmount: 9007199254740993, PrivateSupplierCost: &cost}}}
	raw, _ := json.Marshal(product)
	_, err = run(previous, catalog.SaveProduct, product.ID, 0, raw)
	must(err)
	_, err = run(previous, catalog.PublishOffer, product.ID, 1, json.RawMessage("{}"))
	must(err)
	priorRequest := ModuleManagementRequest{Command: catalog.CreateQuote, RecordID: orderPreviousQuote, RequestID: orderPreviousQuoteRequest, Payload: preparedOrderPayload()}
	priorReceipt, err := runCatalogFixture(ctx, store, previous, authority, priorRequest)
	must(err)
	oldQuote, _ := previous.Aggregate(catalog.Quotes)
	before, err := store.ReadOwnedAggregate(ctx, authority, catalog.Quotes, orderPreviousQuote, oldQuote.Package)
	must(err)
	oldPrepared, err := store.PrepareModuleManagement(ctx, authority, ModuleManagementRequest{Command: catalog.CreateQuote, RecordID: uuid.New(), RequestID: uuid.New(), Payload: preparedOrderPayload()}, oldQuote.Package)
	must(err)
	oldChange, err := previous.RunManagement(ctx, catalog.CreateQuote, oldPrepared.ComputationInput())
	must(err)
	must(store.MigrateModuleRegistry(ctx, current))
	must(store.UseModuleRegistry(current))
	currentQuote, _ := current.Aggregate(catalog.Quotes)
	after, err := store.ReadOwnedAggregate(ctx, authority, catalog.Quotes, orderPreviousQuote, currentQuote.Package)
	must(err)
	if !bytes.Equal(before.PrivateData, after.PrivateData) || !bytes.Equal(before.PublicData, after.PublicData) || before.Version != after.Version {
		t.Fatal("order upgrade rewrote historical quote")
	}
	replay, err := runCatalogFixture(ctx, store, current, authority, priorRequest)
	must(err)
	if !reflect.DeepEqual(priorReceipt, replay) {
		t.Fatal("order upgrade changed quote fingerprint/receipt")
	}
	_, err = store.CommitModuleManagement(ctx, oldPrepared, oldChange)
	if err == nil {
		t.Fatal("old prepared package committed after order upgrade")
	}
	request := func(id uuid.UUID) ModuleManagementRequest {
		return ModuleManagementRequest{Command: catalog.CreateOrder, RecordID: id, RequestID: uuid.New(), Payload: preparedOrderPayload()}
	}
	prepare := func(r ModuleManagementRequest) (PreparedModuleManagement, extension.AggregateChange) {
		t.Helper()
		p, err := store.PrepareModuleManagement(ctx, authority, r, orderBinding.Package)
		must(err)
		c, err := current.RunManagement(ctx, catalog.CreateOrder, p.ComputationInput())
		must(err)
		return p, c
	}
	absent := func(r ModuleManagementRequest) {
		t.Helper()
		binding, _ := current.Aggregate(catalog.Orders)
		for _, item := range []struct {
			receipt bool
			column  string
			id      uuid.UUID
		}{{false, "record_id", r.RecordID}, {true, "request_id", r.RequestID}} {
			var count int
			must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM "+aggregateTable(binding, item.receipt)+" WHERE site_id=? AND "+item.column+"=?"), store.id(contractSite), store.id(item.id)).Scan(&count))
			if count != 0 {
				t.Fatal("rejected order retained data or receipt")
			}
		}
	}
	retained := request(orderRetainedID)
	retained.RequestID = orderRetainedRequest
	prepared, change := prepare(retained)
	product.Currency, product.Exponent, product.Kind = "EUR", 0, catalog.Digital
	product.Variants[0].SaleAmount = 17
	raw, _ = json.Marshal(product)
	_, err = run(current, catalog.SaveProduct, product.ID, 2, raw)
	must(err)
	receipt, err := store.CommitModuleManagement(ctx, prepared, change)
	must(err)
	binding, _ := current.Aggregate(catalog.Orders)
	snapshot, err := store.ReadOwnedAggregate(ctx, authority, catalog.Orders, orderRetainedID, binding.Package)
	must(err)
	order, err := catalog.OrderFromData(snapshot.PrivateData)
	must(err)
	pricing := order.PricingSnapshots[0]
	if order.State != catalog.OrderPrepared || order.PreparedByActorID != actor || pricing.SubtotalAmount != 18014398509481986 || pricing.Currency != "UAH" || pricing.Lines[0].Kind != catalog.Physical || order.Policies.Tax != "unassessed" || order.Policies.Shipping != "unassessed" || order.Policies.Stock != "unreserved" || order.Policies.Payment != "not_started" || order.Policies.Customer != "unprovided" || string(snapshot.PublicData) != "{}" {
		t.Fatal("private draft or unresolved policies changed prepared order")
	}
	for _, value := range []string{"441337", "PREPARED-ORDER", "18014398509481986"} {
		if bytes.Contains(rawPromotionValue(receipt), []byte(value)) {
			t.Fatal("receipt exposed price or supplier facts")
		}
	}
	clock.Add(901)
	replay, err = runCatalogFixture(ctx, store, current, authority, retained)
	must(err)
	if !reflect.DeepEqual(receipt, replay) {
		t.Fatal("retained order replay changed after review expiry")
	}
	_, err = store.CommitModuleManagement(ctx, prepared, change)
	must(err)
	other := retained
	other.RequestID = uuid.New()
	_, err = runCatalogFixture(ctx, store, current, authority, other)
	want(err, ErrConflict)
	other = retained
	other.Payload = json.RawMessage(strings.Replace(string(other.Payload), "quantity\":2", "quantity\":3", 1))
	_, err = runCatalogFixture(ctx, store, current, authority, other)
	want(err, ErrConflict)
	// A new deliberate preparation reprices current approved facts, but a stale
	// proposal never silently picks up the new approval.
	stale := request(uuid.New())
	p, c := prepare(stale)
	_, err = run(current, catalog.PublishOffer, product.ID, 3, json.RawMessage("{}"))
	must(err)
	_, err = store.CommitModuleManagement(ctx, p, c)
	want(err, ErrConflict)
	absent(stale)
	fresh := request(uuid.New())
	p, c = prepare(fresh)
	freshReceipt, err := store.CommitModuleManagement(ctx, p, c)
	must(err)
	freshRecord, err := store.ReadOwnedAggregate(ctx, authority, catalog.Orders, freshReceipt.RecordID, binding.Package)
	must(err)
	freshOrder, err := catalog.OrderFromData(freshRecord.PrivateData)
	must(err)
	if freshOrder.PricingSnapshots[0].SubtotalAmount != 34 || freshOrder.PricingSnapshots[0].Currency != "EUR" {
		t.Fatal("new order did not deliberately reprice published offer")
	}
	// Independent stores race one immutable identity/receipt, never two orders.
	race := request(uuid.New())
	a, ca := prepare(race)
	b, cb := prepare(race)
	second, err := Open(ctx, engine, dsn, WithClock(store.now))
	must(err)
	defer second.Close()
	must(second.UseModuleRegistry(current))
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan ModuleManagementReceipt, 2)
	failures := make(chan error, 2)
	for _, item := range []struct {
		s *Store
		p PreparedModuleManagement
		c extension.AggregateChange
	}{{store, a, ca}, {second, b, cb}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r, err := item.s.CommitModuleManagement(ctx, item.p, item.c)
			if err != nil {
				failures <- err
			} else {
				results <- r
			}
		}()
	}
	close(start)
	wg.Wait()
	close(failures)
	for err := range failures {
		must(err)
	}
	if !reflect.DeepEqual(<-results, <-results) {
		t.Fatal("duplicate order commits changed receipt")
	}
	// Live policy/authority/deadline/recovery changes reject before writing.
	for _, scenario := range []string{"expired", "grant", "activation", "restore", "withdrawn", "interrupted"} {
		t.Run(scenario, func(t *testing.T) {
			r := request(uuid.New())
			p, c := prepare(r)
			switch scenario {
			case "expired":
				clock.Store(p.expiresAt.Unix())
			case "grant":
				must(store.ChangeSiteUserGrant(ctx, contractSite, "order-operator", UserGrant{Role: "editor"}))
			case "activation":
				must(store.SetModulePackageEnabled(ctx, orderBinding.Package, false, []string{"core.content"}, nil))
				must(store.SetModulePackageEnabled(ctx, orderBinding.Package, true, []string{"core.content"}, nil))
			case "restore":
				_, err := store.db.ExecContext(ctx, store.bind("INSERT INTO "+store.restoreTable()+" (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'restoring')"), contractSite.String(), uuid.NewString(), strings.Repeat("a", 64))
				must(err)
			case "withdrawn":
				_, err := run(current, catalog.WithdrawOffer, product.ID, 4, json.RawMessage("{}"))
				must(err)
			case "interrupted":
				store.provisionHook = func(point string) error {
					if point == "module-management:after-record" {
						return errors.New("fixture interrupted order")
					}
					return nil
				}
			}
			_, err := store.CommitModuleManagement(ctx, p, c)
			if err == nil {
				t.Fatal("stale/interrupted order committed")
			}
			absent(r)
			switch scenario {
			case "grant":
				must(store.ChangeSiteUserGrant(ctx, contractSite, "order-operator", UserGrant{Role: "admin"}))
			case "restore":
				_, err := store.db.ExecContext(ctx, "UPDATE "+store.restoreTable()+" SET phase='ready' WHERE singleton=1")
				must(err)
				_, err = store.CommitModuleManagement(ctx, p, c)
				want(err, ErrConflict)
			case "withdrawn":
				_, err := run(current, catalog.PublishOffer, product.ID, 5, json.RawMessage("{}"))
				must(err)
			case "interrupted":
				store.provisionHook = nil
				_, err = store.CommitModuleManagement(ctx, p, c)
				must(err)
			}
		})
	}
	_, err = run(current, catalog.WithdrawOffer, product.ID, 6, json.RawMessage("{}"))
	must(err)
	_, err = run(current, catalog.PurgeProduct, product.ID, 7, json.RawMessage("{}"))
	must(err)
	_, err = runCatalogFixture(ctx, store, current, authority, request(uuid.New()))
	if err == nil {
		t.Fatal("purged offer prepared order")
	}
	snapshot, err = store.ReadOwnedAggregate(ctx, authority, catalog.Orders, orderRetainedID, binding.Package)
	must(err)
	if !bytes.Equal(snapshot.PrivateData, change.PrivateData) {
		t.Fatal("history changed after later preparations or source purge")
	}
	must(store.VerifyModuleAggregates(ctx, current))
}

func TestCommercePreparedOrderRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	registry := preparedOrderRegistry(t, false)
	if err := store.UseModuleRegistry(registry); err != nil {
		t.Fatal(err)
	}
	var actor uuid.UUID
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT user_id FROM site_users WHERE site_id=? AND username=?"), store.id(contractSite), "order-operator").Scan(&actor); err != nil {
		t.Fatal(err)
	}
	authority := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	binding, _ := registry.Aggregate(catalog.Orders)
	snapshot, err := store.ReadOwnedAggregate(ctx, authority, catalog.Orders, orderRetainedID, binding.Package)
	if err != nil {
		t.Fatal(err)
	}
	order, err := catalog.OrderFromData(snapshot.PrivateData)
	if err != nil || order.State != catalog.OrderPrepared || order.PricingSnapshots[0].SubtotalAmount != 18014398509481986 || order.Policies.Tax != "unassessed" || order.Policies.Payment != "not_started" || string(snapshot.PublicData) != "{}" || bytes.Contains(snapshot.PrivateData, []byte("441337")) {
		t.Fatal("restore changed retained order or unresolved policies", err)
	}
	replay, err := runCatalogFixture(ctx, store, registry, authority, ModuleManagementRequest{Command: catalog.CreateOrder, RecordID: orderRetainedID, RequestID: orderRetainedRequest, Payload: preparedOrderPayload()})
	if err != nil || replay.Version != 1 {
		t.Fatal("restore lost original order receipt", err)
	}
	oldReplay, err := runCatalogFixture(ctx, store, registry, authority, ModuleManagementRequest{Command: catalog.CreateQuote, RecordID: orderPreviousQuote, RequestID: orderPreviousQuoteRequest, Payload: preparedOrderPayload()})
	if err != nil || oldReplay.Package.Version != "0.3.0" {
		t.Fatal("restore rewrote historical quote receipt", err)
	}
	if err := store.VerifyModuleAggregates(ctx, registry); err != nil {
		t.Fatal(err)
	}
}
