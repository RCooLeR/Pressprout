package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestModuleStateContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	const legacy = "library.resource-tools"
	const parent, child, unrelated = "contract.parent", "contract.child", "contract.unrelated"
	t.Cleanup(func() {
		for _, id := range []string{child, parent, unrelated} {
			if err := store.SetModuleEnabled(ctx, id, false, nil, nil); err != nil {
				t.Errorf("restore test module %s: %v", id, err)
			}
		}
		if err := store.SetModuleEnabled(ctx, legacy, true, nil, nil); err != nil {
			t.Errorf("restore legacy activation: %v", err)
		}
	})
	active := func(id string) bool {
		t.Helper()
		enabled, err := store.ModuleEnabled(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return enabled
	}
	ids, err := store.EnabledModules(ctx)
	if err != nil || !slices.Equal(ids, []string{hostModule, legacy}) || active(parent) {
		t.Fatalf("unexpected initial activation state: %v, %v", ids, err)
	}
	if err := store.SetModuleEnabled(ctx, hostModule, false, nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("host deactivation returned %v", err)
	}
	if err := store.SetModuleEnabled(ctx, child, true, []string{parent}, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("inactive dependency returned %v", err)
	}
	if err := store.SetModuleEnabled(ctx, parent, true, []string{hostModule}, nil); err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-start
		results <- store.SetModuleEnabled(ctx, child, true, []string{parent}, nil)
	}()
	go func() {
		<-start
		results <- store.SetModuleEnabled(ctx, parent, false, nil, []string{child})
	}()
	close(start)
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, ErrConflict)) || (second == nil && errors.Is(first, ErrConflict))) {
		t.Fatalf("activation and dependency deactivation did not serialize: %v, %v", first, second)
	}
	if active(child) != active(parent) {
		t.Fatal("activation graph committed an inconsistent dependency")
	}

	activation, err := withModuleAuthority(ctx, store, legacy, moduleActivation{}, func(_ *sql.Tx, got moduleActivation) (moduleActivation, error) {
		timeout, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		// A module callback may be committing while another module is enabled.
		// The callback's row lock must leave graph coordination available.
		return got, store.SetModuleEnabled(timeout, unrelated, true, nil, nil)
	})
	if err != nil {
		t.Fatalf("unrelated activation blocked behind module operation: %v", err)
	}
	if err := store.SetModuleEnabled(ctx, legacy, true, nil, nil); err != nil {
		t.Fatal(err)
	}
	check := func() error {
		_, err := withModuleAuthority(ctx, store, legacy, activation, func(_ *sql.Tx, _ moduleActivation) (bool, error) {
			return true, nil
		})
		return err
	}
	if err := check(); err != nil {
		t.Fatalf("idempotent activation invalidated current phase: %v", err)
	}
	for _, enabled := range []bool{false, true} {
		if err := store.SetModuleEnabled(ctx, legacy, enabled, nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := check(); !errors.Is(err, ErrModuleDisabled) {
			t.Fatalf("accepted stale phase with enabled=%v: %v", enabled, err)
		}
	}
}

func TestModulePackageIdentityContract(t *testing.T) {
	ctx, stale, engine, dsn := contractStore(t, false)
	current, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	first := ModulePackage{ID: "library.resource-tools", Version: "1.9.0", Digest: strings.Repeat("a", 64)}
	next := ModulePackage{ID: first.ID, Version: "1.10.0", Digest: strings.Repeat("b", 64)}
	retained := ModulePackage{ID: "contract.retained", Version: "2.0.0", Digest: strings.Repeat("c", 64)}
	if err := stale.CheckModulePackage(ctx, first); !errors.Is(err, ErrModulePackageMismatch) {
		t.Fatalf("legacy enabled row incorrectly matched package: %v", err)
	}
	if err := stale.RegisterModulePackages(ctx, []ModulePackage{first, retained}); err != nil {
		t.Fatal(err)
	}
	expected := []ModulePackage{first, retained}
	if err := stale.ExpectModulePackages(expected); err != nil {
		t.Fatal(err)
	}
	expected[0] = next
	observe := func(store *Store, expected moduleActivation) (moduleActivation, error) {
		return withModuleAuthority(ctx, store, first.ID, expected, func(_ *sql.Tx, actual moduleActivation) (moduleActivation, error) {
			return actual, nil
		})
	}
	original, err := observe(stale, moduleActivation{})
	if err != nil {
		t.Fatal(err)
	}
	if err := stale.RegisterModulePackages(ctx, []ModulePackage{first}); err != nil {
		t.Fatal(err)
	}
	if same, err := observe(stale, original); err != nil || same != original {
		t.Fatalf("same installed identity changed phase: %v", err)
	}
	drift := ModulePackage{ID: first.ID, Version: first.Version, Digest: next.Digest}
	if err := current.CheckModulePackageUpdate(ctx, []ModulePackage{drift}); !errors.Is(err, ErrModulePackageMismatch) {
		t.Fatalf("accepted a changed package at the same version: %v", err)
	}
	rollback := ModulePackage{ID: "contract.rollback", Version: "1.0.0", Digest: strings.Repeat("d", 64)}
	if err := current.RegisterModulePackages(ctx, []ModulePackage{rollback, drift}); !errors.Is(err, ErrModulePackageMismatch) {
		t.Fatalf("accepted a conflicting package in a batch: %v", err)
	}
	if err := current.CheckModulePackage(ctx, rollback); !errors.Is(err, ErrModulePackageMismatch) {
		t.Fatalf("registered part of a conflicting package batch: %v", err)
	}
	if err := current.RegisterModulePackages(ctx, []ModulePackage{next}); err != nil {
		t.Fatal(err)
	}
	if err := stale.SetModulePackageEnabled(ctx, first, false, nil, nil); !errors.Is(err, ErrModulePackageMismatch) {
		t.Fatalf("stale release changed activation: %v", err)
	}
	if err := stale.SetModulePackageEnabled(ctx, retained, true, []string{first.ID}, nil); !errors.Is(err, ErrModulePackageMismatch) {
		t.Fatalf("activated against a replaced dependency: %v", err)
	}
	if err := stale.RegisterModulePackages(ctx, []ModulePackage{first}); !errors.Is(err, ErrModulePackageMismatch) {
		t.Fatalf("accepted a package downgrade: %v", err)
	}
	if _, err := observe(stale, moduleActivation{}); !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("outdated process began new work: %v", err)
	}
	if err := current.ExpectModulePackages([]ModulePackage{next}); err != nil {
		t.Fatal(err)
	}
	if _, err := observe(current, original); !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("new process accepted work from an old phase: %v", err)
	}
	actual, err := observe(current, moduleActivation{})
	if err != nil || actual.generation != original.generation+1 {
		t.Fatalf("updated release did not advance the active phase: %+v, %v", actual, err)
	}
	states, err := current.InstalledModuleStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(states, func(state InstalledModuleState) bool { return state.ID == retained.ID })
	if index < 0 || states[index].Enabled || states[index].ModulePackage != retained {
		t.Fatalf("absent package's disabled installation record was not retained: %+v", states)
	}
}

func TestModuleReleaseUpdate(t *testing.T) {
	original := ModulePackage{ID: "contract.release", Version: "1.9.0", Digest: strings.Repeat("a", 64)}
	newDigest := strings.Repeat("b", 64)
	for _, tc := range []struct {
		version, digest string
		allowed         bool
	}{
		{"1.10.0", newDigest, true},
		{"2.0.0", newDigest, true},
		{"1.10.0", original.Digest, false},
		{"1.9.0", newDigest, false},
		{"1.8.2", newDigest, false},
		{"1.9.0-rc.1", newDigest, false},
	} {
		next := ModulePackage{ID: original.ID, Version: tc.version, Digest: tc.digest}
		if err := checkModuleReleaseUpdate(original, next); (err == nil) != tc.allowed {
			t.Errorf("transition to %s with digest changed=%v returned %v", next.Version, next.Digest != original.Digest, err)
		}
	}
}

func TestModuleRegistryGraphContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	const legacy, dependency, dependent = "library.resource-tools", "contract.requirement", "contract.dependent"
	build := func(edition string, required bool) *extension.Registry {
		t.Helper()
		builder := extension.NewBuilder()
		for _, id := range []string{legacy, dependency, dependent} {
			m := extension.Manifest{ID: id, Version: "1.0.0", Kind: "trusted-go", ExtensionAPI: "^1.0.0"}
			if id == dependent {
				if edition == "" {
					continue
				}
				m.Version = edition
				if required {
					m.Dependencies = map[string]string{dependency: "1.0.0"}
				}
			}
			body, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			if err := builder.Module(fstest.MapFS{"module.json": {Data: body}}, nil); err != nil {
				t.Fatal(err)
			}
		}
		registry, err := builder.Build()
		if err != nil {
			t.Fatal(err)
		}
		return registry
	}
	find := func(registry *extension.Registry, id string) ModulePackage {
		t.Helper()
		for _, pkg := range registry.Packages() {
			if pkg.ID == id {
				return pkg
			}
		}
		t.Fatalf("fixture package missing: %s", id)
		return ModulePackage{}
	}
	original := build("1.0.0", false)
	if err := store.MigrateModuleRegistry(ctx, original); err != nil {
		t.Fatal(err)
	}
	if err := store.ExpectModulePackages(original.Packages()); err != nil {
		t.Fatal(err)
	}
	if err := store.SetModulePackageEnabled(ctx, find(original, dependent), true, nil, nil); err != nil {
		t.Fatal(err)
	}
	update := build("2.0.0", true)
	if err := store.MigrateModuleRegistry(ctx, update); !errors.Is(err, ErrConflict) {
		t.Fatalf("migrated an enabled release with a disabled new requirement: %v", err)
	}
	if err := store.CheckModulePackage(ctx, find(original, dependent)); err != nil {
		t.Fatalf("invalid graph changed the installed release: %v", err)
	}
	base := find(original, dependency)
	if err := store.SetModulePackageEnabled(ctx, base, true, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateModuleRegistry(ctx, update); err != nil {
		t.Fatal(err)
	}
	if err := store.SetModulePackageEnabled(ctx, base, false, nil, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale operator disabled a newly required module: %v", err)
	}
	absent := build("", false)
	if err := store.MigrateModuleRegistry(ctx, absent); !errors.Is(err, ErrConflict) {
		t.Fatalf("migration dropped an enabled module: %v", err)
	}
	if err := store.SetModulePackageEnabled(ctx, find(update, dependent), false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateModuleRegistry(ctx, absent); err != nil {
		t.Fatalf("could not omit a disabled module: %v", err)
	}
	if err := store.CheckModulePackage(ctx, find(update, dependent)); err != nil {
		t.Fatalf("disabled package record was not retained: %v", err)
	}
}
