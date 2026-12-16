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

var quoteProductID = uuid.MustParse("10000000-0000-4000-8000-000000000101")
var quoteVariantID = uuid.MustParse("10000000-0000-4000-8000-000000000102")
var quoteRetainedID = uuid.MustParse("10000000-0000-4000-8000-000000000103")
var quoteRetainedRequest = uuid.MustParse("10000000-0000-4000-8000-000000000104")

const offerCatalogManifest = `{"id":"commerce.catalog","version":"0.2.0","extension_api":"^1.2.0","kind":"trusted-go","dependencies":{"core.content":"^1.0.0"},"capabilities":["module.storage","module.management","module.public-aggregate"],"migrations":["001-create-products","002-create-receipts"],"aggregates":[{"id":"commerce.catalog.products","version":1,"table":"products","receipts":"product_receipts"}],"management":[{"id":"commerce.catalog.save-product","version":1,"aggregate":"commerce.catalog.products","permission":"site.operate"},{"id":"commerce.catalog.purge-product","version":1,"aggregate":"commerce.catalog.products","permission":"site.operate"},{"id":"commerce.catalog.publish-offer","version":1,"aggregate":"commerce.catalog.products","permission":"site.operate"},{"id":"commerce.catalog.withdraw-offer","version":1,"aggregate":"commerce.catalog.products","permission":"site.operate"}],"blocks":[{"id":"commerce.product","version":1,"public_aggregate":{"aggregate":"commerce.catalog.products","attribute":"product_id"}}]}`

func quoteCatalogRegistry(t *testing.T, previous bool) *extension.Registry {
	t.Helper()
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Register(builder); err != nil {
		t.Fatal(err)
	}
	current, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	if !previous {
		return current
	}
	files := fstest.MapFS{"module.json": {Data: []byte(offerCatalogManifest)}}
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
	handlers := extension.Handlers{Management: map[string]extension.ManagementCommand{}, Aggregates: map[string]extension.AggregateValidator{catalog.Products: func(ctx context.Context, in extension.AggregateSnapshot) error {
		return current.ValidateAggregate(ctx, catalog.Products, in)
	}}, PublicAggregates: map[string]extension.PublicAggregatePresenter{catalog.ProductBlock: func(ctx context.Context, in extension.PublicAggregateInput) (extension.PublicAggregateView, error) {
		return current.PresentPublicAggregate(ctx, catalog.ProductBlock, 1, in)
	}}}
	for _, command := range []string{catalog.SaveProduct, catalog.PublishOffer, catalog.WithdrawOffer, catalog.PurgeProduct} {
		handlers.Management[command] = func(ctx context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
			return current.RunManagement(ctx, command, in)
		}
	}
	builder = extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	if err := builder.ModuleWithHandlers(files, handlers); err != nil {
		t.Fatal(err)
	}
	old, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return old
}
func retainedQuotePayload() json.RawMessage {
	raw, _ := json.Marshal(catalog.QuoteRequest{Lines: []catalog.QuoteRequestLine{{ProductID: quoteProductID, VariantID: quoteVariantID, Quantity: 2}}})
	return raw
}

func TestCommerceQuoteContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, errorType error) {
		t.Helper()
		if !errors.Is(err, errorType) {
			t.Fatalf("got %v want %v", err, errorType)
		}
	}
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC).Unix())
	store.now = func() time.Time { return time.Unix(clock.Load(), 0).UTC() }
	previous := quoteCatalogRegistry(t, true)
	registry := quoteCatalogRegistry(t, false)
	oldBinding, _ := previous.Aggregate(catalog.Products)
	quoteBinding, _ := registry.Management(catalog.CreateQuote)
	productBinding, _ := registry.Aggregate(catalog.Products)
	must(store.MigrateModuleRegistry(ctx, previous))
	must(store.UseModuleRegistry(previous))
	actor, err := store.CreateSiteUser(ctx, contractSite, "quote-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	addSuccessorAdmin(t, store, contractSite)
	authority := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	must(store.SetModulePackageEnabled(ctx, oldBinding.Package, true, []string{"core.content"}, nil))
	product := catalog.Product{ID: quoteProductID, Kind: catalog.Physical, Currency: "UAH", Exponent: 2, Variants: []catalog.Variant{{ID: quoteVariantID, SKU: "APPROVED-QUOTE", SaleAmount: 9007199254740993}}}
	cost := catalog.MinorUnits(991337)
	product.Variants[0].PrivateSupplierCost = &cost
	run := func(r *extension.Registry, command string, id uuid.UUID, version int64, payload json.RawMessage) (ModuleManagementReceipt, error) {
		return runCatalogFixture(ctx, store, r, authority, ModuleManagementRequest{Command: command, RecordID: id, ExpectedVersion: version, RequestID: uuid.New(), Payload: payload})
	}
	raw, _ := json.Marshal(product)
	oldSave := ModuleManagementRequest{Command: catalog.SaveProduct, RecordID: product.ID, RequestID: uuid.New(), Payload: raw}
	oldReceipt, err := runCatalogFixture(ctx, store, previous, authority, oldSave)
	must(err)
	_, err = run(previous, catalog.PublishOffer, product.ID, 1, json.RawMessage("{}"))
	must(err)
	before, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, product.ID, oldBinding.Package)
	must(err)
	oldPrepared, err := store.PrepareModuleManagement(ctx, authority, ModuleManagementRequest{Command: catalog.SaveProduct, RecordID: product.ID, ExpectedVersion: 2, RequestID: uuid.New(), Payload: raw}, oldBinding.Package)
	must(err)
	oldChange, err := previous.RunManagement(ctx, catalog.SaveProduct, oldPrepared.ComputationInput())
	must(err)
	must(store.MigrateModuleRegistry(ctx, registry))
	must(store.UseModuleRegistry(registry))
	after, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, product.ID, productBinding.Package)
	must(err)
	if !bytes.Equal(before.PrivateData, after.PrivateData) || !bytes.Equal(before.PublicData, after.PublicData) || after.Version != 2 {
		t.Fatal("0.2 upgrade rewrote or deactivated approved product")
	}
	_, err = store.CommitModuleManagement(ctx, oldPrepared, oldChange)
	if err == nil {
		t.Fatal("old package preparation survived upgrade")
	}
	replay, err := runCatalogFixture(ctx, store, registry, authority, oldSave)
	must(err)
	if !reflect.DeepEqual(replay, oldReceipt) {
		t.Fatal("legacy command fingerprint or original receipt changed")
	}
	prepare := func(request ModuleManagementRequest) (PreparedModuleManagement, extension.AggregateChange) {
		t.Helper()
		p, err := store.PrepareModuleManagement(ctx, authority, request, quoteBinding.Package)
		must(err)
		change, err := registry.RunManagement(ctx, catalog.CreateQuote, p.ComputationInput())
		must(err)
		return p, change
	}
	quoteRequest := func(id uuid.UUID) ModuleManagementRequest {
		return ModuleManagementRequest{Command: catalog.CreateQuote, RecordID: id, RequestID: uuid.New(), Payload: retainedQuotePayload()}
	}
	absent := func(id, request uuid.UUID) {
		t.Helper()
		binding, _ := registry.Aggregate(catalog.Quotes)
		var records, receipts int
		must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM "+aggregateTable(binding, false)+" WHERE site_id=? AND record_id=?"), store.id(contractSite), store.id(id)).Scan(&records))
		must(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM "+aggregateTable(binding, true)+" WHERE site_id=? AND request_id=?"), store.id(contractSite), store.id(request)).Scan(&receipts))
		if records != 0 || receipts != 0 {
			t.Fatal("rejected quote left data or receipt")
		}
	}
	retained := quoteRequest(quoteRetainedID)
	retained.RequestID = quoteRetainedRequest
	prepared, change := prepare(retained)
	// Private-only edits must not invalidate the exact approved source bytes.
	product.Currency, product.Exponent, product.Kind = "EUR", 0, catalog.Digital
	product.Variants[0].SaleAmount = 17
	raw, _ = json.Marshal(product)
	_, err = run(registry, catalog.SaveProduct, product.ID, 2, raw)
	must(err)
	receipt, err := store.CommitModuleManagement(ctx, prepared, change)
	must(err)
	quoteBindingRead, _ := registry.Aggregate(catalog.Quotes)
	snapshot, err := store.ReadOwnedAggregate(ctx, authority, catalog.Quotes, quoteRetainedID, quoteBindingRead.Package)
	must(err)
	quote, err := catalog.QuoteFromData(snapshot.PrivateData)
	must(err)
	if quote.Currency != "UAH" || quote.Exponent != 2 || quote.TotalAmount != 18014398509481986 || quote.Lines[0].Kind != catalog.Physical || quote.Lines[0].SourceAggregateVersion != 1 || string(snapshot.PublicData) != "{}" {
		t.Fatal("private draft changed approved quote facts")
	}
	for _, secret := range []string{"991337", "APPROVED-QUOTE", "18014398509481986"} {
		if bytes.Contains(rawPromotionValue(receipt), []byte(secret)) {
			t.Fatal("receipt retained quote or supplier data")
		}
	}
	clock.Add(901)
	replay, err = runCatalogFixture(ctx, store, registry, authority, retained)
	must(err)
	if !reflect.DeepEqual(receipt, replay) {
		t.Fatal("expired quote replay changed metadata")
	}
	replay, err = store.CommitModuleManagement(ctx, prepared, change)
	must(err)
	if !reflect.DeepEqual(receipt, replay) {
		t.Fatal("prepared replay lost original receipt after expiry")
	}
	if _, err := store.ReadOwnedAggregate(ctx, authority, catalog.Quotes, quoteRetainedID, quoteBindingRead.Package); err != nil {
		t.Fatal("expiry removed immutable quote", err)
	}
	changed := retained
	changed.Payload = json.RawMessage(strings.Replace(string(retained.Payload), "quantity\":2", "quantity\":3", 1))
	_, err = runCatalogFixture(ctx, store, registry, authority, changed)
	want(err, ErrConflict)
	// A proposal prepared against old approval cannot commit after republish.
	next := quoteRequest(uuid.New())
	p, c := prepare(next)
	_, err = run(registry, catalog.PublishOffer, product.ID, 3, json.RawMessage("{}"))
	must(err)
	_, err = store.CommitModuleManagement(ctx, p, c)
	want(err, ErrConflict)
	absent(next.RecordID, next.RequestID)
	next = quoteRequest(uuid.New())
	p, c = prepare(next)
	_, err = run(registry, catalog.WithdrawOffer, product.ID, 4, json.RawMessage("{}"))
	must(err)
	_, err = store.CommitModuleManagement(ctx, p, c)
	want(err, ErrConflict)
	absent(next.RecordID, next.RequestID)
	_, err = runCatalogFixture(ctx, store, registry, authority, quoteRequest(uuid.New()))
	if err == nil {
		t.Fatal("withdrawn offer priced a quote")
	}
	_, err = run(registry, catalog.PublishOffer, product.ID, 5, json.RawMessage("{}"))
	must(err)
	// Two independently prepared duplicates commit one immutable record/receipt.
	race := quoteRequest(uuid.New())
	a, ca := prepare(race)
	b, cb := prepare(race)
	second, err := Open(ctx, engine, dsn, WithClock(store.now))
	must(err)
	defer second.Close()
	must(second.UseModuleRegistry(registry))
	var wg sync.WaitGroup
	wg.Add(2)
	start := make(chan struct{})
	results := make(chan ModuleManagementReceipt, 2)
	failures := make(chan error, 2)
	for _, item := range []struct {
		s *Store
		p PreparedModuleManagement
		c extension.AggregateChange
	}{{store, a, ca}, {second, b, cb}} {
		go func() {
			defer wg.Done()
			<-start
			result, err := item.s.CommitModuleManagement(ctx, item.p, item.c)
			if err != nil {
				failures <- err
			} else {
				results <- result
			}
		}()
	}
	close(start)
	wg.Wait()
	close(failures)
	for err := range failures {
		must(err)
	}
	first := <-results
	secondReceipt := <-results
	if !reflect.DeepEqual(first, secondReceipt) {
		t.Fatal("concurrent duplicate changed receipt")
	}
	// Expiry after waiting for row locks is evaluated using fresh trusted time.
	late := quoteRequest(uuid.New())
	p, c = prepare(late)
	blocker, err := second.db.BeginTx(ctx, nil)
	must(err)
	var locked uuid.UUID
	must(blocker.QueryRowContext(ctx, second.bind("SELECT record_id FROM "+aggregateTable(productBinding, false)+" WHERE site_id=? AND record_id=? FOR UPDATE"), second.id(contractSite), second.id(product.ID)).Scan(&locked))
	entered := make(chan struct{})
	store.provisionHook = func(point string) error {
		if point == "module-management:before-public-locks" {
			select {
			case <-entered:
			default:
				close(entered)
			}
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { _, err := store.CommitModuleManagement(ctx, p, c); done <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("quote never reached data locks")
	}
	clock.Store(p.expiresAt.Unix())
	must(blocker.Rollback())
	want(<-done, ErrConflict)
	store.provisionHook = nil
	absent(late.RecordID, late.RequestID)
	// A failed transaction rolls back both the quote and metadata receipt.
	interrupted := quoteRequest(uuid.New())
	ip, ic := prepare(interrupted)
	store.provisionHook = func(point string) error {
		if point == "module-management:after-record" {
			return errors.New("fixture interrupted")
		}
		return nil
	}
	_, err = store.CommitModuleManagement(ctx, ip, ic)
	if err == nil {
		t.Fatal("interrupted quote committed")
	}
	store.provisionHook = nil
	absent(interrupted.RecordID, interrupted.RequestID)
	_, err = store.CommitModuleManagement(ctx, ip, ic)
	must(err)
	// Callback-supplied timestamps cannot replace retained host preparation.
	next = quoteRequest(uuid.New())
	p, c = prepare(next)
	var forged catalog.Quote
	must(json.Unmarshal(c.PrivateData, &forged))
	forged.CreatedAt = p.preparedAt.Add(time.Second).Format(time.RFC3339)
	forged.ExpiresAt = p.expiresAt.Add(time.Second).Format(time.RFC3339)
	c.PrivateData, _ = json.Marshal(forged)
	_, err = store.CommitModuleManagement(ctx, p, c)
	want(err, ErrInvalid)
	absent(next.RecordID, next.RequestID)
	next = quoteRequest(uuid.New())
	p, c = prepare(next)
	must(store.ChangeSiteUserGrant(ctx, contractSite, "quote-operator", UserGrant{Role: "editor"}))
	_, err = store.CommitModuleManagement(ctx, p, c)
	want(err, ErrModuleManagementForbidden)
	must(store.ChangeSiteUserGrant(ctx, contractSite, "quote-operator", UserGrant{Role: "admin"}))
	absent(next.RecordID, next.RequestID)
	next = quoteRequest(uuid.New())
	p, c = prepare(next)
	must(store.SetModulePackageEnabled(ctx, quoteBinding.Package, false, []string{"core.content"}, nil))
	_, err = store.CommitModuleManagement(ctx, p, c)
	if err == nil {
		t.Fatal("disabled module committed quote")
	}
	must(store.SetModulePackageEnabled(ctx, quoteBinding.Package, true, []string{"core.content"}, nil))
	_, err = store.CommitModuleManagement(ctx, p, c)
	if err == nil {
		t.Fatal("activation ABA committed quote")
	}
	absent(next.RecordID, next.RequestID)
	next = quoteRequest(uuid.New())
	p, c = prepare(next)
	_, err = store.db.ExecContext(ctx, store.bind("INSERT INTO "+store.restoreTable()+" (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES(1,?,?,?,'restoring')"), contractSite.String(), uuid.NewString(), strings.Repeat("a", 64))
	must(err)
	_, err = store.CommitModuleManagement(ctx, p, c)
	want(err, ErrRestoreMaintenance)
	_, err = store.db.ExecContext(ctx, "UPDATE "+store.restoreTable()+" SET phase='ready' WHERE singleton=1")
	must(err)
	_, err = store.CommitModuleManagement(ctx, p, c)
	want(err, ErrConflict)
	absent(next.RecordID, next.RequestID)
	next = quoteRequest(uuid.New())
	p, c = prepare(next)
	_, err = run(registry, catalog.WithdrawOffer, product.ID, 6, json.RawMessage("{}"))
	must(err)
	_, err = run(registry, catalog.PurgeProduct, product.ID, 7, json.RawMessage("{}"))
	must(err)
	_, err = store.CommitModuleManagement(ctx, p, c)
	want(err, ErrConflict)
	absent(next.RecordID, next.RequestID)
	// Historical quotes survive source withdrawal/purge and remain typed on restore.
	snapshot, err = store.ReadOwnedAggregate(ctx, authority, catalog.Quotes, quoteRetainedID, quoteBindingRead.Package)
	must(err)
	if _, err := catalog.QuoteFromData(snapshot.PrivateData); err != nil {
		t.Fatal(err)
	}
	must(store.VerifyModuleAggregates(ctx, registry))
}

func TestCommerceQuoteRestored(t *testing.T) {
	ctx, store, _, _ := contractStore(t, true)
	registry := quoteCatalogRegistry(t, false)
	if err := store.UseModuleRegistry(registry); err != nil {
		t.Fatal(err)
	}
	var actor uuid.UUID
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT user_id FROM site_users WHERE site_id=? AND username=?"), store.id(contractSite), "quote-operator").Scan(&actor); err != nil {
		t.Fatal(err)
	}
	authority := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	binding, _ := registry.Aggregate(catalog.Quotes)
	record, err := store.ReadOwnedAggregate(ctx, authority, catalog.Quotes, quoteRetainedID, binding.Package)
	if err != nil {
		t.Fatal(err)
	}
	quote, err := catalog.QuoteFromData(record.PrivateData)
	if err != nil || quote.TotalAmount != 18014398509481986 || quote.Lines[0].SourceAggregateVersion != 1 || quote.Currency != "UAH" || quote.Exponent != 2 || quote.Lines[0].Kind != catalog.Physical || string(record.PublicData) != "{}" || bytes.Contains(record.PrivateData, []byte("991337")) {
		t.Fatal("native restore changed immutable approved quote or exposed supplier data", err)
	}
	request := ModuleManagementRequest{Command: catalog.CreateQuote, RecordID: quoteRetainedID, RequestID: quoteRetainedRequest, Payload: retainedQuotePayload()}
	replay, err := runCatalogFixture(ctx, store, registry, authority, request)
	if err != nil || replay.RecordID != quoteRetainedID || replay.Version != 1 {
		t.Fatal("native restore lost expired quote receipt replay", err)
	}
	if err := store.VerifyModuleAggregates(ctx, registry); err != nil {
		t.Fatal(err)
	}
}
