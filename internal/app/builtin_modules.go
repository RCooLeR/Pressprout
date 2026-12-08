package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

// moduleOffError is the refusal of a command or request whose built-in module is off.
func moduleOffError(id string) error {
	return fmt.Errorf("the %s module is off on this site; turn it on with: pressprout module enable --module %s", id, id)
}

// requireModule refuses while a built-in module is off on the command's
// database. A command run without a database (an offline file preview) touches
// no site and is not checked.
func requireModule(ctx context.Context, c *cli.Command, id string) error {
	if _, _, err := databaseConfig(c); err != nil {
		return nil
	}
	store, err := openCommandStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	set, err := store.ReadModules(ctx)
	if err != nil {
		return err
	}
	if !set.On(id) {
		return moduleOffError(id)
	}
	return nil
}

// forModule makes a command and its subcommands refuse while the module is off.
func forModule(id string, command *cli.Command) *cli.Command {
	next := command.Before
	command.Before = func(ctx context.Context, c *cli.Command) (context.Context, error) {
		if err := requireModule(ctx, c, id); err != nil {
			return ctx, err
		}
		if next != nil {
			return next(ctx, c)
		}
		return ctx, nil
	}
	return command
}

// useThemeModules lets the store check the modules a theme requires when a
// theme is activated or a module turned off.
func useThemeModules(store *storage.Store, repo *themes.Repository) {
	if repo != nil {
		store.UseThemeModules(repo.RequiredModules)
	}
}

// moduleServerConfig reports which built-in modules have the serve settings
// they need in this process; a module that is on without them reports "needs
// server configuration" on the desk's Modules screen.
type moduleServerConfig map[string]bool

func (c moduleServerConfig) configured(id string) bool {
	module, ok := builtinmodules.Lookup(id)
	if !ok {
		return false
	}
	for _, setting := range module.ServerConfig {
		if !c[setting] {
			return false
		}
	}
	return true
}

// publicModuleDisabled answers a public, MCP or OAuth request for a built-in
// module that is off: 404 with the module_disabled problem.
func publicModuleDisabled(w http.ResponseWriter, id string) {
	title := id
	if module, ok := builtinmodules.Lookup(id); ok {
		title = module.Title
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "urn:pressprout:problem:module_disabled", "status": http.StatusNotFound, "title": "The " + title + " module is off on this site."})
}

// gateWhileOn routes requests through Aegrail Gate inspection while the
// aegrail-gate module is on, and around it while the module is off.
func gateWhileOn(store *storage.Store, gate siteGate, inspected, direct http.Handler) http.Handler {
	if gate == nil {
		return direct
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if store.ModuleOn(r.Context(), builtinmodules.AegrailGate) {
			inspected.ServeHTTP(w, r)
			return
		}
		direct.ServeHTTP(w, r)
	})
}
