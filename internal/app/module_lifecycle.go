package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/urfave/cli/v3"

	"pressprout/internal/storage"
	"pressprout/pkg/extension"
)

// An installation can retain data for disabled packages that no longer ship
// with the binary. Every enabled package and its dependencies must be present
// before this process accepts traffic or claims work.
func activeModulePlans(ctx context.Context, store *storage.Store, registry *extension.Registry) ([]extension.ModuleMigrationPlan, error) {
	states, err := store.InstalledModuleStates(ctx)
	if err != nil {
		return nil, err
	}
	compiled := make(map[string]extension.ModulePackage)
	for _, pkg := range registry.Packages() {
		compiled[pkg.ID] = pkg
	}
	active := make(map[string]storage.InstalledModuleState, len(states))
	for _, state := range states {
		if !state.Enabled {
			continue
		}
		pkg, ok := compiled[state.ID]
		if !ok {
			return nil, fmt.Errorf("enabled module %s is missing from this binary", state.ID)
		}
		if pkg != state.ModulePackage {
			return nil, fmt.Errorf("module %s differs from the installed release; check the binary and run migrate", state.ID)
		}
		active[state.ID] = state
	}
	if _, ok := active["core.content"]; !ok {
		return nil, errors.New("required core.content registration is missing")
	}
	for _, m := range registry.Manifests() {
		state, ok := active[m.ID]
		if !ok {
			continue
		}
		if state.Dependencies == nil || !slices.Equal(state.Dependencies, slices.Sorted(maps.Keys(m.Dependencies))) {
			return nil, fmt.Errorf("installed dependency list differs from the compiled manifest for %s", m.ID)
		}
		for dep := range m.Dependencies {
			if _, ok := active[dep]; !ok {
				return nil, fmt.Errorf("enabled module %s requires enabled dependency %s", m.ID, dep)
			}
		}
	}
	plans := registry.MigrationPlans()
	return slices.DeleteFunc(plans, func(p extension.ModuleMigrationPlan) bool { return !active[p.ModuleID].Enabled }), nil
}

func checkActiveModules(ctx context.Context, store *storage.Store, registry *extension.Registry) error {
	plans, err := activeModulePlans(ctx, store, registry)
	if err != nil {
		return err
	}
	return store.CheckModuleMigrations(ctx, plans)
}

type moduleStatus struct {
	ID               string `json:"id"`
	CompiledVersion  string `json:"compiled_version,omitempty"`
	InstalledVersion string `json:"installed_version,omitempty"`
	Generation       int64  `json:"generation"`
	Enabled          bool   `json:"enabled"`
	ReleaseMatches   bool   `json:"release_matches"`
}

func installedModuleStatus(ctx context.Context, store *storage.Store, registry *extension.Registry) ([]moduleStatus, error) {
	states, err := store.InstalledModuleStates(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]moduleStatus, len(states))
	installed := make(map[string]extension.ModulePackage, len(states))
	for _, state := range states {
		installed[state.ID] = state.ModulePackage
		byID[state.ID] = moduleStatus{ID: state.ID, InstalledVersion: state.Version, Generation: state.Generation, Enabled: state.Enabled}
	}
	for _, pkg := range registry.Packages() {
		s := byID[pkg.ID]
		s.ID, s.CompiledVersion = pkg.ID, pkg.Version
		s.ReleaseMatches = installed[pkg.ID] == pkg
		byID[pkg.ID] = s
	}
	result := make([]moduleStatus, 0, len(byID))
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		result = append(result, byID[id])
	}
	return result, nil
}

func moduleStateCommands(output io.Writer) []*cli.Command {
	var commands []*cli.Command
	for _, sub := range []struct{ name, usage string }{
		{"status", "Show the installed activation state for compiled modules"},
		{"enable", "Enable a migrated module after checking its dependencies"},
		{"disable", "Stop module actions and consumers and retain their data"},
	} {
		cmd := &cli.Command{Name: sub.name, Usage: sub.usage}
		if sub.name != "status" {
			cmd.Flags = []cli.Flag{&cli.StringFlag{Name: "module", Required: true, Usage: "Exact compiled module ID"}}
		}
		cmd.Action = func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("module commands accept flags only")
			}
			registry := commandRegistry(c)
			store, err := scheduleStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			manifests := registry.Manifests()
			if c.Name == "status" {
				result, err := installedModuleStatus(ctx, store, registry)
				if err != nil {
					return err
				}
				return json.NewEncoder(output).Encode(result)
			}
			if _, err := store.RuntimeEpoch(ctx); err != nil {
				return err
			}
			if err := store.ExpectModulePackages(registry.Packages()); err != nil {
				return err
			}
			id := c.String("module")
			index := slices.IndexFunc(manifests, func(m extension.Manifest) bool { return m.ID == id })
			if index < 0 {
				return fmt.Errorf("module %q is missing from this binary", id)
			}
			m := manifests[index]
			if m.Kind == "host" {
				return errors.New("host module activation is fixed")
			}
			enable := c.Name == "enable"
			var dependents []string
			for _, candidate := range manifests {
				if _, depends := candidate.Dependencies[id]; depends {
					dependents = append(dependents, candidate.ID)
				}
			}
			pkg := registry.Packages()[index] // Same dependency order as Manifests.
			dependencies := slices.Sorted(maps.Keys(m.Dependencies))
			if enable {
				if err := checkActiveModules(ctx, store, registry); err != nil {
					return err
				}
				plans := registry.MigrationPlans()
				plans = slices.DeleteFunc(plans, func(p extension.ModuleMigrationPlan) bool { return p.ModuleID != id })
				err = store.ActivateMigratedModule(ctx, pkg, dependencies, dependents, plans)
			} else {
				err = store.SetModulePackageEnabled(ctx, pkg, false, dependencies, dependents)
			}
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(struct {
				ID      string `json:"id"`
				Enabled bool   `json:"enabled"`
			}{id, enable})
		}
		commands = append(commands, cmd)
	}
	return commands
}
