package storage

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/modules/commerce/catalog"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/google/uuid"
)

func TestModuleAdminPagesContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	const prefix = "fixture.adminpages"
	for i := 1; i <= 130; i++ {
		_, err := tx.ExecContext(ctx, store.bind("INSERT INTO module_states(module_id,enabled,package_version,package_digest) VALUES (?,?,?,?)"),
			fmt.Sprintf("%s%03d", prefix, i), i <= 129, "1.0.0", strings.Repeat("a", 64))
		if err != nil {
			t.Fatal(err)
		}
		if i == 128 || i == 130 {
			states, err := store.readModuleAdminStates(ctx, tx)
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, state := range states {
				if strings.HasPrefix(state.ID, prefix) {
					count++
					if state.ID != fmt.Sprintf("%s%03d", prefix, count) {
						t.Fatalf("missing or duplicated module at %d: %s", count, state.ID)
					}
				}
			}
			if count != min(i, 129) {
				t.Fatalf("expected %d enabled fixtures, got %d", min(i, 129), count)
			}
		}
	}
}

func TestModuleAdminContextContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	conflict := func(err error) {
		t.Helper()
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("got %v, want context conflict", err)
		}
	}
	registry := catalogFixtureRegistry(t, "0.4.0")
	must(store.MigrateModuleRegistry(ctx, registry))
	must(store.UseModuleRegistry(registry))
	binding, _ := registry.Aggregate(catalog.Products)
	pkg := binding.Package
	must(store.SetModulePackageEnabled(ctx, pkg, true, []string{"core.content"}, nil))
	actor, err := store.CreateSiteUser(ctx, contractSite, "admin-context-first", "fixture-verifier", UserGrant{Role: "admin"}, true)
	must(err)
	other, err := store.CreateSiteUser(ctx, contractSite, "admin-context-second", "fixture-verifier", UserGrant{Role: "admin"}, false)
	must(err)
	authority := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	for _, partial := range []ModuleManagementAuthority{
		{SiteID: contractSite, ActorID: actor, ExpectedSiteID: contractSite},
		{SiteID: contractSite, ActorID: actor, ExpectedActorID: actor},
		{SiteID: contractSite, ActorID: actor, ExpectedGeneration: 1},
	} {
		_, err := store.ModuleAdminStates(ctx, partial)
		conflict(err)
	}
	states, err := store.ModuleAdminStates(ctx, authority)
	must(err)
	for _, state := range states {
		if state.ID == pkg.ID {
			authority.ExpectedGeneration = state.Generation
		}
	}
	if authority.ExpectedGeneration < 1 {
		t.Fatal("active catalog metadata missing")
	}
	authority.ExpectedSiteID, authority.ExpectedActorID = contractSite, actor
	id := uuid.New()
	request := ModuleManagementRequest{Command: catalog.SaveProduct, RecordID: id, RequestID: uuid.New(), Payload: catalogFixturePayload(id)}
	receipt, err := runCatalogFixture(ctx, store, registry, authority, request)
	must(err)
	if receipt.Version != 1 {
		t.Fatal("context-bound creation failed")
	}
	// Both actors are operators: changing the ambient session must not authorize
	// a draft authored under the first actor's context as the second actor.
	switched := authority
	switched.ActorID = other
	_, err = store.ReadOwnedAggregate(ctx, switched, catalog.Products, id, pkg)
	conflict(err)
	_, err = store.PrepareModuleManagement(ctx, switched, request, pkg)
	conflict(err)
	request.RequestID = uuid.New()
	request.ExpectedVersion = 1
	prepared, err := store.PrepareModuleManagement(ctx, authority, request, pkg)
	must(err)
	change, err := registry.RunManagement(ctx, request.Command, extension.ManagementInput{SiteID: authority.SiteID, ActorID: authority.ActorID, RecordID: request.RecordID, Payload: request.Payload, Current: prepared.Snapshot})
	must(err)
	// The same package disabled and re-enabled is a new activation, including
	// an otherwise idempotent replay and a previously prepared proposal.
	must(store.SetModulePackageEnabled(ctx, pkg, false, nil, nil))
	must(store.SetModulePackageEnabled(ctx, pkg, true, []string{"core.content"}, nil))
	_, err = store.ReadOwnedAggregate(ctx, authority, catalog.Products, id, pkg)
	conflict(err)
	_, err = store.PrepareModuleManagement(ctx, authority, request, pkg)
	conflict(err)
	if _, err = store.CommitModuleManagement(ctx, prepared, change); !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("late proposal: %v", err)
	}
	legacy := ModuleManagementAuthority{SiteID: contractSite, ActorID: actor}
	row, err := store.ReadOwnedAggregate(ctx, legacy, catalog.Products, id, pkg)
	must(err)
	if row.Version != 1 {
		t.Fatal("stale context wrote a record")
	}
	// Metadata permission is checked against the current grant as well.
	must(store.ChangeSiteUserGrant(ctx, contractSite, "admin-context-first", UserGrant{Role: "editor"}))
	_, err = store.ModuleAdminStates(ctx, legacy)
	if !errors.Is(err, ErrModuleManagementForbidden) {
		t.Fatal("metadata ignored live operator grant")
	}
}
