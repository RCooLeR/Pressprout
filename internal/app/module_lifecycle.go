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

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
	"github.com/RCooLeR/Pressprout/pkg/extension"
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

// moduleStatus is one line of module status: a built-in module (kind
// "built-in") or a compiled one ("compiled", or "host" for core.content).
type moduleStatus struct {
	ID               string `json:"id"`
	Kind             string `json:"kind"`
	CompiledVersion  string `json:"compiled_version,omitempty"`
	InstalledVersion string `json:"installed_version,omitempty"`
	Generation       int64  `json:"generation"`
	Enabled          bool   `json:"enabled"`
	ReleaseMatches   bool   `json:"release_matches"`
	// Built-in modules only.
	Title        string   `json:"title,omitempty"`
	Default      *bool    `json:"default,omitempty"`
	Dependencies []string `json:"dependencies,omitempty"`
	ServerConfig []string `json:"server_config,omitempty"`
}

func installedModuleStatus(ctx context.Context, store *storage.Store, registry *extension.Registry) ([]moduleStatus, error) {
	builtin, err := store.BuiltinModuleStates(ctx)
	if err != nil {
		return nil, err
	}
	states, err := store.InstalledModuleStates(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]moduleStatus, 0, len(builtin)+len(states))
	for _, state := range builtin {
		result = append(result, moduleStatus{ID: state.ID, Kind: "built-in", Generation: state.Generation, Enabled: state.On, ReleaseMatches: true,
			Title: state.Title, Default: &state.Default, Dependencies: state.Dependencies, ServerConfig: state.ServerConfig})
	}
	byID := make(map[string]moduleStatus, len(states))
	installed := make(map[string]extension.ModulePackage, len(states))
	for _, state := range states {
		installed[state.ID] = state.ModulePackage
		byID[state.ID] = moduleStatus{ID: state.ID, Kind: "compiled", InstalledVersion: state.Version, Generation: state.Generation, Enabled: state.Enabled}
	}
	for _, pkg := range registry.Packages() {
		s := byID[pkg.ID]
		s.ID, s.Kind, s.CompiledVersion = pkg.ID, "compiled", pkg.Version
		s.ReleaseMatches = installed[pkg.ID] == pkg
		byID[pkg.ID] = s
	}
	for _, m := range registry.Manifests() {
		if s, ok := byID[m.ID]; ok && m.Kind == "host" {
			s.Kind = "host"
			byID[m.ID] = s
		}
	}
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		result = append(result, byID[id])
	}
	return result, nil
}

// setBuiltinModule turns a built-in module on or off from the command line,
// with the theme requirement check of the installed releases.
func setBuiltinModule(ctx context.Context, c *cli.Command, store *storage.Store, id string, on bool) error {
	repo, err := themes.Open(c.String("themes-dir"))
	if err != nil {
		return err
	}
	useThemeModules(store, repo)
	_, err = store.SetModule(ctx, id, on)
	return err
}

func moduleStateCommands(output io.Writer) []*cli.Command {
	var commands []*cli.Command
	for _, sub := range []struct{ name, usage string }{
		{"inventory", "Count owned rows across all sites for a compiled module"},
		{"export", "Stream a compiled module’s owned rows across all sites including private values as JSON lines with base64 fields"},
		{"retire", "Release a disabled compiled module’s dependency claims across all sites after purging its data"},
		{"purge", "Permanently delete a disabled compiled module's owned rows across all sites, retaining schema and history"},
		{"status", "Show the state of every built-in module and the installed state of compiled modules"},
		{"enable", "Turn a built-in module on, or enable a migrated compiled module, after checking dependencies"},
		{"disable", "Turn a module off: its routes, operations, commands and jobs stop and its data stays"},
	} {
		cmd := &cli.Command{Name: sub.name, Usage: sub.usage}
		switch sub.name {
		case "inventory", "export", "purge", "retire":
			cmd.Flags = []cli.Flag{&cli.StringFlag{Name: "module", Required: true, Usage: "Exact installed compiled module ID in this binary"}}
		case "enable", "disable":
			cmd.Flags = []cli.Flag{&cli.StringFlag{Name: "module", Required: true, Usage: "Built-in module ID (such as forms) or exact compiled module ID"}, themesDirFlag()}
		}
		if sub.name == "purge" || sub.name == "retire" {
			cmd.Flags = append(cmd.Flags, &cli.StringFlag{Name: "confirm", Required: true, Usage: "Repeat the exact module ID to confirm this operation across all sites"})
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
			id := c.String("module")
			switch c.Name {
			case "inventory", "export", "purge", "retire":
				encoder := json.NewEncoder(output)
				var counts map[string]int64
				if c.Name == "purge" || c.Name == "retire" {
					if c.String("confirm") != id {
						return errors.New(c.Name + " requires --confirm matching --module")
					}
					if c.Name == "retire" {
						counts, err = store.RetireModule(ctx, registry, id)
					} else {
						counts, err = store.PurgeModuleData(ctx, registry, id)
					}
				} else {
					var visit func(storage.ModuleDataRow) error
					if c.Name == "export" {
						visit = func(row storage.ModuleDataRow) error { return encoder.Encode(row) }
					}
					counts, err = store.ReadModuleData(ctx, registry, id, visit)
				}
				if err != nil {
					return err
				}
				return encoder.Encode(struct {
					Module string           `json:"module"`
					Rows   map[string]int64 `json:"rows"`
				}{id, counts})
			}
			if builtinmodules.Known(id) {
				enable := c.Name == "enable"
				if err := setBuiltinModule(ctx, c, store, id, enable); err != nil {
					return err
				}
				return json.NewEncoder(output).Encode(struct {
					ID      string `json:"id"`
					Enabled bool   `json:"enabled"`
				}{id, enable})
			}
			if err := store.ExpectModulePackages(registry.Packages()); err != nil {
				return err
			}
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
	commands = append(commands, moduleScaffoldCommand(output))
	return commands
}
