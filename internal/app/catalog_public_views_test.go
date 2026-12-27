package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/modules/commerce/catalog"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

const catalogPilotLegacyManifest = `{
 "id":"commerce.catalog","version":"0.1.0","extension_api":"^1.1.0","kind":"trusted-go",
 "dependencies":{"core.content":"^1.0.0"},"capabilities":["module.storage","module.management"],
 "migrations":["001-create-products","002-create-receipts"],
 "aggregates":[{"id":"commerce.catalog.products","version":1,"table":"products","receipts":"product_receipts"}],
 "management":[
 {"id":"commerce.catalog.save-product","version":1,"aggregate":"commerce.catalog.products","permission":"site.operate"},
 {"id":"commerce.catalog.purge-product","version":1,"aggregate":"commerce.catalog.products","permission":"site.operate"}]
}`

func catalogPilotRegistry(t *testing.T) *extension.Registry {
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
	return registry
}

// The exact historical descriptor and flat writer establish a real 0.1 record
// through native transactions. Current 0.2 never treats this as approval.
func catalogPilotHistoricalRegistry(t *testing.T, current *extension.Registry) *extension.Registry {
	t.Helper()
	files := fstest.MapFS{"module.json": {Data: []byte(catalogPilotLegacyManifest)}}
	for _, plan := range current.MigrationPlans() {
		if plan.ModuleID == catalog.ModuleID {
			for _, step := range plan.Steps {
				files["migrations/"+step.ID+"/postgres.sql"] = &fstest.MapFile{Data: []byte(step.PostgreSQL)}
				files["migrations/"+step.ID+"/mysql.sql"] = &fstest.MapFile{Data: []byte(step.MySQL)}
			}
		}
	}
	save := func(_ context.Context, input extension.ManagementInput) (extension.AggregateChange, error) {
		var wire struct {
			ID       uuid.UUID         `json:"id"`
			Currency string            `json:"currency"`
			Exponent int               `json:"exponent"`
			Variants []catalog.Variant `json:"variants"`
		}
		if extension.DecodeManagementData(input.Payload, &wire) != nil || wire.ID != input.RecordID {
			return extension.AggregateChange{}, errors.New("invalid historical fixture")
		}
		private, _ := json.Marshal(wire)
		public := struct {
			ID       uuid.UUID               `json:"id"`
			Currency string                  `json:"currency"`
			Exponent int                     `json:"exponent"`
			Variants []catalog.PublicVariant `json:"variants"`
		}{ID: wire.ID, Currency: wire.Currency, Exponent: wire.Exponent}
		for _, variant := range wire.Variants {
			public.Variants = append(public.Variants, catalog.PublicVariant{ID: variant.ID, SKU: variant.SKU, SaleAmount: variant.SaleAmount})
		}
		projected, _ := json.Marshal(public)
		return extension.AggregateChange{PrivateData: private, PublicData: projected}, nil
	}
	validate := func(_ context.Context, input extension.AggregateSnapshot) error {
		record, err := catalog.RecordFromSnapshot(input)
		if err != nil || !record.Legacy {
			return errors.New("expected historical flat record")
		}
		return nil
	}
	handlers := extension.Handlers{Management: map[string]extension.ManagementCommand{catalog.SaveProduct: save, catalog.PurgeProduct: func(context.Context, extension.ManagementInput) (extension.AggregateChange, error) {
		return extension.AggregateChange{Purge: true}, nil
	}}, Aggregates: map[string]extension.AggregateValidator{catalog.Products: validate}}
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	if err := builder.ModuleWithHandlers(files, handlers); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}
func runCatalogPilot(ctx context.Context, store *storage.Store, registry *extension.Registry, authority storage.ModuleManagementAuthority, id uuid.UUID, version int64, command string, payload json.RawMessage) (storage.ModuleManagementReceipt, error) {
	binding, ok := registry.Management(command)
	if !ok {
		return storage.ModuleManagementReceipt{}, errors.New("missing catalog command")
	}
	request := storage.ModuleManagementRequest{Command: command, RecordID: id, ExpectedVersion: version, RequestID: uuid.New(), Payload: payload}
	prepared, err := store.PrepareModuleManagement(ctx, authority, request, binding.Package)
	if err != nil {
		return storage.ModuleManagementReceipt{}, err
	}
	change, err := registry.RunManagement(ctx, command, extension.ManagementInput{SiteID: authority.SiteID, ActorID: authority.ActorID, RecordID: id, Payload: payload, Current: prepared.Snapshot})
	if err != nil {
		return storage.ModuleManagementReceipt{}, err
	}
	return store.CommitModuleManagement(ctx, prepared, change)
}

type catalogPilotDetail struct {
	ID           uuid.UUID                      `json:"id"`
	Locale       string                         `json:"locale"`
	Title        string                         `json:"title"`
	CanonicalURL string                         `json:"canonical_url"`
	Translations []struct{ Locale, URL string } `json:"translations"`
	Body         struct {
		Blocks []struct {
			Type, Text string
			Aggregate  *content.PublicAggregatePresentation
		}
	} `json:"body"`
}

func TestCatalogPublicViewsHTTPContract(t *testing.T) {
	engine, dsn := ManagedTestDatabase(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	current := catalogPilotRegistry(t)
	historical := catalogPilotHistoricalRegistry(t, current)
	must(store.MigrateModuleRegistry(ctx, historical))
	must(store.UseModuleRegistry(historical))
	oldBinding, _ := historical.Aggregate(catalog.Products)
	must(store.SetModulePackageEnabled(ctx, oldBinding.Package, true, []string{"core.content"}, nil))
	site, host, kind, productID, legacyID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	withoutClosingSlash(t, store, site)
	actor, err := store.CreateSiteUser(ctx, site, "catalog-native-publisher", "fixture-verifier", storage.UserGrant{Role: "admin"}, true)
	must(err)
	authority := storage.ModuleManagementAuthority{SiteID: site, ActorID: actor}
	cost := catalog.MinorUnits(991337)
	legacyProduct := catalog.Product{ID: legacyID, Currency: "USD", Exponent: 2, Variants: []catalog.Variant{{ID: uuid.New(), SKU: "LEGACY-UNAPPROVED", SaleAmount: 99, PrivateSupplierCost: &cost}}}
	legacyPayload, err := json.Marshal(legacyProduct)
	must(err)
	legacyReceipt, err := runCatalogPilot(ctx, store, historical, authority, legacyID, 0, catalog.SaveProduct, legacyPayload)
	must(err)
	legacyBefore, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, legacyID, oldBinding.Package)
	must(err)
	if _, err := catalog.PublicOfferFromData(legacyBefore.PublicData); err == nil {
		t.Fatal("historical public projection was already approval")
	}
	must(store.MigrateModuleRegistry(ctx, current))
	must(store.UseModuleRegistry(current))
	binding, _ := current.Aggregate(catalog.Products)
	states, err := store.InstalledModuleStates(ctx)
	must(err)
	var state storage.InstalledModuleState
	for _, candidate := range states {
		if candidate.ID == catalog.ModuleID {
			state = candidate
		}
	}
	if !state.Enabled || state.ModulePackage != binding.Package {
		t.Fatal("upgrade lost exact active catalog package")
	}
	legacyAfter, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, legacyID, binding.Package)
	must(err)
	if !bytes.Equal(legacyBefore.PrivateData, legacyAfter.PrivateData) || !bytes.Equal(legacyBefore.PublicData, legacyAfter.PublicData) {
		t.Fatal("upgrade rewrote historical values")
	}
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "shop", Key: "product", Label: "Product"}))
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	settings.Locales = []storage.HomepageLocale{{Locale: "en"}, {Locale: "uk"}, {Locale: "ar"}}
	_, err = store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	titles := map[string]string{"en": "Printed poster", "uk": "Друкований плакат", "ar": "ملصق مطبوع"}
	descriptions := map[string]string{"en": "A native article describes this poster.", "uk": "Цей плакат описано у звичайній статті.", "ar": "تصف هذه المقالة الملصق."}
	articles := map[string]storage.Snapshot{}
	articleVersions := map[string]int64{}
	publishArticle := func(snapshot storage.Snapshot, path string) {
		t.Helper()
		_, err := store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: snapshot.ContentID, ActorID: actor, ExpectedVersion: snapshot.Version}, Revision: snapshot.Revision, HostID: host, Path: path, Visibility: "public"})
		must(err)
	}
	body := func(id uuid.UUID, description string) json.RawMessage {
		raw, _ := json.Marshal(map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []any{map[string]any{"id": uuid.New(), "type": "core.paragraph", "version": 1, "attrs": map[string]any{"text": description}}, map[string]any{"id": uuid.New(), "type": catalog.ProductBlock, "version": 1, "attrs": map[string]any{"product_id": id}}}})
		return raw
	}
	group := uuid.Nil
	for _, locale := range []string{"en", "uk", "ar"} {
		snapshot, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, TranslationGroupID: group, OwnerID: actor, EditorID: actor, Locale: locale, Title: titles[locale], Slug: "poster", Body: body(productID, descriptions[locale])})
		must(err)
		if group == uuid.Nil {
			group = snapshot.TranslationGroupID
		}
		publishArticle(snapshot, "/"+locale+"/poster")
		articles[locale] = snapshot
		status, err := store.ContentStatus(ctx, site, snapshot.ContentID)
		must(err)
		articleVersions[locale] = status.Version
	}
	legacyArticle, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: "Historical draft offer", Slug: "legacy", Body: body(legacyID, "Historical values require explicit approval.")})
	must(err)
	publishArticle(legacyArticle, "/en/legacy")
	turnOnModules(t, store, builtinmodules.HeadlessAPI)
	handler, err := newSiteHandler(ctx, site, host, store, current, siteConfig{public: "https://catalog-pilot.example", themesDir: t.TempDir(), cacheEpoch: "catalog-pilot"})
	must(err)
	request := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://catalog-pilot.example"+path, nil)
		r.Header.Set("If-None-Match", "*")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	apiPath := func(path string) string {
		return httpserver.ContentAPIPath + "/content/resolve?path=" + url.QueryEscape(path)
	}
	detail := func(path string) (catalogPilotDetail, []byte) {
		t.Helper()
		w := request(http.MethodGet, apiPath(path))
		if w.Code != 200 || w.Header().Get("ETag") != "" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("catalog projection status/headers: %d", w.Code)
		}
		raw := w.Body.Bytes()
		if bytes.Contains(raw, []byte("private_data")) || bytes.Contains(raw, []byte("private_supplier_cost_minor")) || bytes.Contains(raw, []byte(`"991337"`)) || bytes.Contains(raw, []byte(`"991338"`)) {
			t.Fatal("private catalog data entered native DTO")
		}
		var result catalogPilotDetail
		must(json.Unmarshal(raw, &result))
		return result, append([]byte(nil), raw...)
	}
	aggregate := func(result catalogPilotDetail) *content.PublicAggregatePresentation {
		t.Helper()
		var found *content.PublicAggregatePresentation
		for _, block := range result.Body.Blocks {
			if block.Type == "public-aggregate" {
				if found != nil {
					t.Fatal("unexpected duplicate catalog block")
				}
				found = block.Aggregate
			}
		}
		if found == nil || found.BlockType != catalog.ProductBlock {
			t.Fatal("missing real catalog block")
		}
		return found
	}
	unavailable := func(path string) string {
		t.Helper()
		result, _ := detail(path)
		view := aggregate(result)
		if view.Status != "unavailable" || view.RecordID != nil || view.View != nil {
			t.Fatal("unavailable catalog record exposed an offer")
		}
		raw, _ := json.Marshal(view)
		return string(raw)
	}
	unavailableShape := unavailable("/en/poster")
	if unavailable("/en/legacy") != unavailableShape {
		t.Fatal("legacy0.1 projection was implicitly approved")
	}
	version := int64(0)
	apply := func(command string, payload json.RawMessage) storage.ModuleManagementReceipt {
		t.Helper()
		receipt, err := runCatalogPilot(ctx, store, current, authority, productID, version, command, payload)
		must(err)
		version = receipt.Version
		return receipt
	}
	product := catalog.Product{Kind: catalog.Physical, ID: productID, Currency: "UAH", Exponent: 2, Variants: []catalog.Variant{{ID: uuid.New(), SKU: "SKU-ORIGINAL", SaleAmount: 9007199254740993, PrivateSupplierCost: &cost}, {ID: uuid.New(), SKU: "SKU-FREE", SaleAmount: 0}}}
	payload, err := json.Marshal(product)
	must(err)
	apply(catalog.SaveProduct, payload)
	for _, locale := range []string{"en", "uk", "ar"} {
		if unavailable("/"+locale+"/poster") != unavailableShape {
			t.Fatal("private save published an offer")
		}
	}
	sourceVersion := version
	apply(catalog.PublishOffer, json.RawMessage("{}"))
	assertApproved := func(revision, source int64, kind catalog.ProductKind, currency string, exponent int, amount, sku string) map[string][]byte {
		t.Helper()
		snapshots := map[string][]byte{}
		for _, locale := range []string{"en", "uk", "ar"} {
			path := "/" + locale + "/poster"
			result, raw := detail(path)
			view := aggregate(result)
			if result.ID != articles[locale].ContentID || result.ID == productID || result.Locale != locale || result.Title != titles[locale] || result.CanonicalURL != "https://catalog-pilot.example"+path || len(result.Translations) != 3 {
				t.Fatal("catalog replaced native article identity/language authority")
			}
			if view.Status != "available" || view.RecordID == nil || *view.RecordID != productID || view.View == nil || view.View.ApprovedRevision != strconv.FormatInt(revision, 10) || view.View.SourceAggregateVersion != strconv.FormatInt(source, 10) || view.View.Text != string(kind) || len(view.View.Rows) != 2 {
				t.Fatal("wrong real approved catalog identity")
			}
			row := view.View.Rows[0]
			if row.ID != product.Variants[0].ID || row.Text != sku || row.Money == nil || row.Money.Currency != currency || row.Money.AmountMinor != amount || row.Money.Exponent != exponent {
				t.Fatal("catalog variant identity or exact money changed")
			}
			free := view.View.Rows[1]
			if free.ID != product.Variants[1].ID || free.Text != "SKU-FREE" || free.Money == nil || free.Money.AmountMinor != "0" || free.Money.Currency != currency || free.Money.Exponent != exponent {
				t.Fatal("zero-priced variant lost its explicit amount or identity")
			}
			html := request(http.MethodGet, path)
			if html.Code != 200 || html.Header().Get("ETag") != "" || !strings.Contains(html.Body.String(), sku) || !strings.Contains(html.Body.String(), descriptions[locale]) || !strings.Contains(html.Body.String(), `data-approved-revision="`+strconv.FormatInt(revision, 10)+`"`) {
				t.Fatal("real catalog view did not reach native HTML")
			}
			if currency == "UAH" && !strings.Contains(html.Body.String(), "90071992547409.93 UAH") || currency == "EUR" && !strings.Contains(html.Body.String(), ">17 EUR<") {
				t.Fatal("HTML used inexact or draft price")
			}
			if currency == "UAH" && !strings.Contains(html.Body.String(), ">0.00 UAH<") || currency == "EUR" && !strings.Contains(html.Body.String(), ">0 EUR<") {
				t.Fatal("HTML omitted the explicit zero price")
			}
			head := request(http.MethodHead, apiPath(path))
			if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("ETag") != "" {
				t.Fatal("real catalog HEAD/conditional path bypassed revalidation")
			}
			snapshots[locale] = raw
		}
		return snapshots
	}
	baseline := assertApproved(1, sourceVersion, catalog.Physical, "UAH", 2, "9007199254740993", "SKU-ORIGINAL")
	before, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, productID, binding.Package)
	must(err)
	newCost := catalog.MinorUnits(991338)
	product.Kind, product.Currency, product.Exponent = catalog.Digital, "EUR", 0
	product.Variants[0].SKU, product.Variants[0].SaleAmount, product.Variants[0].PrivateSupplierCost = "SKU-NEXT", 17, &newCost
	payload, err = json.Marshal(product)
	must(err)
	apply(catalog.SaveProduct, payload)
	after, err := store.ReadOwnedAggregate(ctx, authority, catalog.Products, productID, binding.Package)
	must(err)
	if !bytes.Equal(before.PublicData, after.PublicData) {
		t.Fatal("private draft changed approved offer bytes")
	}
	unchanged := assertApproved(1, sourceVersion, catalog.Physical, "UAH", 2, "9007199254740993", "SKU-ORIGINAL")
	for locale, raw := range baseline {
		if !bytes.Equal(raw, unchanged[locale]) {
			t.Fatal("private kind/currency/price save changed public payload")
		}
	}
	sourceVersion = version
	apply(catalog.PublishOffer, json.RawMessage("{}"))
	assertApproved(2, sourceVersion, catalog.Digital, "EUR", 0, "17", "SKU-NEXT")
	apply(catalog.WithdrawOffer, json.RawMessage("{}"))
	for _, locale := range []string{"en", "uk", "ar"} {
		if unavailable("/"+locale+"/poster") != unavailableShape {
			t.Fatal("withdraw did not remove every language's offer")
		}
	}
	sourceVersion = version
	apply(catalog.PublishOffer, json.RawMessage("{}"))
	assertApproved(4, sourceVersion, catalog.Digital, "EUR", 0, "17", "SKU-NEXT")
	if _, err := runCatalogPilot(ctx, store, current, authority, productID, version, catalog.PurgeProduct, json.RawMessage("{}")); err == nil {
		t.Fatal("active offer was purged without withdrawal")
	}
	assertApproved(4, sourceVersion, catalog.Digital, "EUR", 0, "17", "SKU-NEXT")
	apply(catalog.WithdrawOffer, json.RawMessage("{}"))
	apply(catalog.PurgeProduct, json.RawMessage("{}"))
	for _, locale := range []string{"en", "uk", "ar"} {
		if unavailable("/"+locale+"/poster") != unavailableShape {
			t.Fatal("purged offer differs from generic unavailable")
		}
		status, err := store.ContentStatus(ctx, site, articles[locale].ContentID)
		must(err)
		if status.Version != articleVersions[locale] {
			t.Fatal("catalog actions rewrote native article revisions")
		}
	}
	if unavailable("/en/legacy") != unavailableShape {
		t.Fatal("another product's publication approved legacy data")
	}
	// A legacy owner must explicitly classify/save and publish before it appears.
	if _, err := runCatalogPilot(ctx, store, current, authority, legacyID, legacyReceipt.Version, catalog.PublishOffer, json.RawMessage("{}")); err == nil {
		t.Fatal("legacy/unclassified offer was implicitly publishable")
	}
	legacyProduct.Kind = catalog.Physical
	legacyPayload, err = json.Marshal(legacyProduct)
	must(err)
	legacyReceipt, err = runCatalogPilot(ctx, store, current, authority, legacyID, legacyReceipt.Version, catalog.SaveProduct, legacyPayload)
	must(err)
	if unavailable("/en/legacy") != unavailableShape {
		t.Fatal("legacy classification save was publication")
	}
	approvedLegacySource := legacyReceipt.Version
	legacyReceipt, err = runCatalogPilot(ctx, store, current, authority, legacyID, legacyReceipt.Version, catalog.PublishOffer, json.RawMessage("{}"))
	must(err)
	legacyResult, _ := detail("/en/legacy")
	legacyView := aggregate(legacyResult)
	if legacyView.Status != "available" || legacyView.View == nil || legacyView.View.ApprovedRevision != "1" || legacyView.View.SourceAggregateVersion != strconv.FormatInt(approvedLegacySource, 10) || legacyView.RecordID == nil || *legacyView.RecordID != legacyID {
		t.Fatal("explicit legacy approval did not select its own stable identity")
	}
	must(store.VerifyModuleAggregates(ctx, current))
}
