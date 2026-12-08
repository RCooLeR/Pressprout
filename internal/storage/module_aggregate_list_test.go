package storage

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/modules/commerce/catalog"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestAggregateListingContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	registry := catalogFixtureRegistry(t, "0.2.0")
	must(s.MigrateModuleRegistry(ctx, registry))
	must(s.UseModuleRegistry(registry))
	var pkg extension.ModulePackage
	for _, p := range registry.Packages() {
		if p.ID == catalog.ModuleID {
			pkg = p
		}
	}
	actor, err := s.CreateSiteUser(ctx, contractSite, "list-operator", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	auth := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	must(s.SetModulePackageEnabled(ctx, pkg, true, []string{"core.content"}, nil))
	ids := make([]uuid.UUID, 4)
	for i := range ids {
		ids[i] = uuid.MustParse(fmt.Sprintf("019ab080-0000-7000-8000-%012d", i+1))
		_, err := runCatalogFixture(context.Background(), s, registry, auth, ModuleManagementRequest{Command: catalog.SaveProduct, RecordID: ids[i], RequestID: uuid.New(), Payload: catalogFixturePayload(ids[i])})
		must(err)
	}
	for _, id := range ids[:2] {
		_, err := runCatalogFixture(ctx, s, registry, auth, ModuleManagementRequest{Command: catalog.PurgeProduct, RecordID: id, RequestID: uuid.New(), ExpectedVersion: 1, Payload: []byte(`{}`)})
		must(err)
	}
	first, err := s.ListOwnedAggregates(ctx, auth, catalog.Products, uuid.Nil, 2, pkg)
	must(err)
	if len(first.Records) != 0 || !first.More || first.After != ids[1] {
		t.Fatalf("empty page did not advance: %+v", first)
	}
	next, err := s.ListOwnedAggregates(ctx, auth, catalog.Products, first.After, 2, pkg)
	must(err)
	if len(next.Records) != 2 || next.More || next.Records[0].RecordID != ids[2] || next.Records[1].RecordID != ids[3] {
		t.Fatalf("unexpected next page: %+v", next)
	}
	if strings.Contains(string(next.Records[0].PublicData), "991337") {
		t.Fatal("private cost in projection")
	}
	table := extension.ModuleStoragePrefix(catalog.ModuleID) + "products"
	_, err = s.db.ExecContext(ctx, s.bind("UPDATE "+table+" SET public_data=? WHERE site_id=? AND record_id=?"), `{"private_supplier_cost_minor":"991337"}`, s.id(contractSite), s.id(ids[2]))
	must(err)
	if _, err = s.ListOwnedAggregates(ctx, auth, catalog.Products, first.After, 2, pkg); err == nil {
		t.Fatal("corrupt projection accepted")
	}
}
