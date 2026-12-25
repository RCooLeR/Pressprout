package httpapi

import (
	"errors"
	"net/http"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// moduleDisabled answers a request for a built-in module that is off, as if
// its route did not exist.
func moduleDisabled(w http.ResponseWriter, id string) {
	if module, ok := builtinmodules.Lookup(id); ok {
		problem(w, http.StatusNotFound, "module_disabled", "The "+module.Title+" module is off on this site.")
		return
	}
	problem(w, http.StatusNotFound, "module_disabled", "This module is off on this site.")
}

// gateModule wraps the handler of an operation that belongs to a built-in
// module (its OpenAPI classification names it) so it answers 404
// module_disabled while the module is off.
func (m *operationMux) gateModule(pattern string, handler func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request) {
	if m.catalog == nil || m.modules == nil {
		return handler
	}
	operation, ok := m.catalog.ByRoute(pattern)
	if !ok || operation.Metadata.Module == "" {
		return handler
	}
	module, modules := operation.Metadata.Module, m.modules
	return func(w http.ResponseWriter, r *http.Request) {
		if !modules.ModuleOn(r.Context(), module) {
			moduleDisabled(w, module)
			return
		}
		handler(w, r)
	}
}

type siteModule struct {
	builtinmodules.Module
	On         bool `json:"on"`
	Configured bool `json:"configured"`
}

type compiledModule struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Version string `json:"version,omitempty"`
	Enabled bool   `json:"enabled"`
}

func (a *API) registerModules() {
	a.mux.HandleFunc("GET /api/v1/site/modules", a.auth(a.listSiteModules))
	a.mux.HandleFunc("PUT /api/v1/site/modules/{id}", a.auth(a.setSiteModule))
}

func (a *API) siteModules(w http.ResponseWriter, r *http.Request) {
	states, err := a.store.BuiltinModuleStates(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	modules := make([]siteModule, 0, len(states))
	for _, state := range states {
		configured := a.moduleConfigured == nil || a.moduleConfigured(state.ID)
		modules = append(modules, siteModule{Module: state.Module, On: state.On, Configured: configured})
	}
	compiled := []compiledModule{}
	installed, err := a.store.InstalledModuleStates(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	hosts := map[string]bool{"core.content": true}
	if a.modules != nil {
		for _, m := range a.modules.Manifests() {
			hosts[m.ID] = m.Kind == "host"
		}
	}
	for _, state := range installed {
		kind := "compiled"
		if hosts[state.ID] {
			kind = "host"
		}
		compiled = append(compiled, compiledModule{ID: state.ID, Kind: kind, Version: state.Version, Enabled: state.Enabled})
	}
	writeJSON(w, http.StatusOK, map[string]any{"modules": modules, "compiled": compiled})
}

func (a *API) listSiteModules(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		failure(w, storage.ErrForbidden)
		return
	}
	a.siteModules(w, r)
}

func (a *API) setSiteModule(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Access.Site(access.Settings) {
		failure(w, storage.ErrForbidden)
		return
	}
	id := r.PathValue("id")
	if !builtinmodules.Known(id) {
		problem(w, http.StatusNotFound, "not-found", "No built-in module has this ID.")
		return
	}
	var in struct {
		On *bool `json:"on"`
	}
	if !decode(w, r, &in, 1<<10) {
		return
	}
	if in.On == nil {
		problem(w, http.StatusUnprocessableEntity, "on", "Choose whether the module is on.")
		return
	}
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return
	}
	digest, err := sessionDigest(cookie.Value)
	if err != nil {
		failure(w, err)
		return
	}
	if _, err := a.store.SetModuleForUser(r.Context(), a.siteID, p.UserID, digest, id, *in.On); err != nil {
		moduleFailure(w, err)
		return
	}
	a.siteModules(w, r)
}

func moduleFailure(w http.ResponseWriter, err error) {
	var required *storage.ModuleRequiredError
	if errors.As(err, &required) {
		module, _ := builtinmodules.Lookup(required.Module)
		switch {
		case required.Theme != nil:
			problem(w, http.StatusConflict, "module-required", "The active theme requires the "+module.Title+" module. Activate another theme first.")
		default:
			by, _ := builtinmodules.Lookup(required.By)
			problem(w, http.StatusConflict, "module-required", "The "+by.Title+" module needs the "+module.Title+" module.")
		}
		return
	}
	failure(w, err)
}
