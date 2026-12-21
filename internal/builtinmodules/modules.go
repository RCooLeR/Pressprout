// Package builtinmodules lists the switchable built-in modules: features that
// ship in every binary and that each site turns on or off. Their state lives in
// module_states beside compiled modules; a built-in ID is one segment ("forms"),
// a compiled module ID always has a dot ("vendor.name").
package builtinmodules

import (
	"context"
	"slices"
	"strings"
)

// The built-in module IDs. Templates read them as .Modules.<id> and theme
// manifests require them as "module:<id>".
const (
	Forms           = "forms"
	Announcements   = "announcements"
	Discussion      = "discussion"
	Downloads       = "downloads"
	Analytics       = "analytics"
	Consent         = "consent"
	HeadlessAPI     = "headless-api"
	APIKeys         = "api-keys"
	Agents          = "agents"
	AIAssistant     = "ai-assistant"
	ImageGeneration = "image-generation"
	SemanticSearch  = "semantic-search"
	Quality         = "quality"
	Import          = "import"
	Syndication     = "syndication"
	SSO             = "sso"
	Network         = "network"
	Collaboration   = "collaboration"
	Sections        = "sections"
	AegrailGate     = "aegrail-gate"
)

// Module describes one built-in module. Titles and descriptions are English;
// the desk translates its own copies.
type Module struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// Dependencies must be on while this module is on.
	Dependencies []string `json:"dependencies"`
	// Default is the state a new site starts with when site init names no list.
	Default bool `json:"default"`
	// Capability is the role capability the module owns; the role editor hides
	// it while the module is off. Empty when the module owns none.
	Capability string `json:"capability,omitempty"`
	// ServerConfig names the serve settings the module cannot work without. A
	// module that is on while one is missing reports "needs server configuration".
	ServerConfig []string `json:"server_config"`
}

var modules = []Module{
	{ID: Forms, Title: "Forms", Description: "Public forms, submissions and their notifications.", Capability: "forms"},
	{ID: Announcements, Title: "Announcements", Description: "Schedule banners, cards and dialogs for public pages."},
	{ID: Discussion, Title: "Discussion", Description: "Visitor comments, moderation and comment feeds.", Capability: "discussion"},
	{ID: Downloads, Title: "Downloads", Description: "Download packages, grants, quotas, terms and the S3 mirror.", Capability: "downloads",
		ServerConfig: []string{"private-files-dir"}},
	{ID: Analytics, Title: "Analytics", Description: "Built-in site statistics and the 404 monitor.", Default: true, Capability: "analytics"},
	{ID: Consent, Title: "Consent", Description: "The consent banner, regional policy and vendor tags such as GA4, Google Tag Manager, Google Ads, Clarity, UET, pixels and embeds."},
	{ID: HeadlessAPI, Title: "Headless API", Description: "The anonymous public content API, its CORS origins and /llms.txt."},
	{ID: APIKeys, Title: "Integration keys", Description: "Personal integration keys for scripts and frontends."},
	{ID: Agents, Title: "Agents", Description: "Remote MCP with OAuth, agent connections, the approval inbox and the editorial MCP bridge.", Dependencies: []string{APIKeys},
		Capability: "agents"},
	{ID: AIAssistant, Title: "AI assistant", Description: "Editorial AI text: suggestions, composition, insertions and writing guides.", ServerConfig: []string{"ai-text-model"}},
	{ID: ImageGeneration, Title: "Image generation", Description: "Local image generation jobs for the media library.", ServerConfig: []string{"ai-image-model-file"}},
	{ID: SemanticSearch, Title: "Semantic search", Description: "Hybrid vector search for readers; keyword search stays on.", ServerConfig: []string{"search-vector-dsn-file"}},
	{ID: Quality, Title: "Content quality", Description: "Content quality findings, assignments and sweeps."},
	{ID: Import, Title: "Import", Description: "WordPress, ACF, feed and upload imports, and WordPress feed compatibility."},
	{ID: Syndication, Title: "Syndication", Description: "Signed cross-site publication feeds."},
	{ID: SSO, Title: "Single sign-on", Description: "OpenID Connect sign-in for the desk.", ServerConfig: []string{"oidc-config-file"}},
	{ID: Network, Title: "Network", Description: "The multi-site directory and site provisioning."},
	{ID: Collaboration, Title: "Collaboration", Description: "Editing presence, held places and live merge of saves.", Default: true},
	{ID: Sections, Title: "Site sections", Description: "Section layouts, navigation and token sets inherited down the page tree; the page tree itself stays on."},
	{ID: AegrailGate, Title: "Aegrail Gate", Description: "The built-in firewall. It filters public requests once the server runs with --aegrail-gate-state; until then every request passes.", Default: true, ServerConfig: []string{"aegrail-gate-state"}},
}

// All returns every built-in module in registry order.
func All() []Module {
	result := make([]Module, len(modules))
	for i, m := range modules {
		m.Dependencies = slices.Clone(m.Dependencies)
		m.ServerConfig = slices.Clone(m.ServerConfig)
		if m.Dependencies == nil {
			m.Dependencies = []string{}
		}
		if m.ServerConfig == nil {
			m.ServerConfig = []string{}
		}
		result[i] = m
	}
	return result
}

// Lookup returns the built-in module with this ID.
func Lookup(id string) (Module, bool) {
	for _, m := range All() {
		if m.ID == id {
			return m, true
		}
	}
	return Module{}, false
}

// Known reports whether id names a built-in module.
func Known(id string) bool { return index(id) >= 0 }

// Dependents lists the modules that depend on id.
func Dependents(id string) []string {
	var result []string
	for _, m := range modules {
		if slices.Contains(m.Dependencies, id) {
			result = append(result, m.ID)
		}
	}
	return result
}

// ForCapability returns the module that owns a role capability.
func ForCapability(capability string) (string, bool) {
	for _, m := range modules {
		if m.Capability != "" && m.Capability == capability {
			return m.ID, true
		}
	}
	return "", false
}

func index(id string) int {
	return slices.IndexFunc(modules, func(m Module) bool { return m.ID == id })
}

// Set is a comparable set of built-in modules that are on.
type Set struct{ bits uint32 }

// Defaults is the set a new site starts with.
func Defaults() Set {
	var s Set
	for _, m := range modules {
		if m.Default {
			s = s.With(m.ID, true)
		}
	}
	return s
}

// Everything turns every built-in module on, as the demo site does.
func Everything() Set {
	var s Set
	for _, m := range modules {
		s = s.With(m.ID, true)
	}
	return s
}

// On reports whether the module is on. An unknown ID is never on.
func (s Set) On(id string) bool {
	i := index(id)
	return i >= 0 && s.bits&(1<<i) != 0
}

// With returns the set with one module turned on or off; an unknown ID is ignored.
func (s Set) With(id string, on bool) Set {
	i := index(id)
	if i < 0 {
		return s
	}
	if on {
		s.bits |= 1 << i
	} else {
		s.bits &^= 1 << i
	}
	return s
}

// IDs lists the modules that are on, sorted.
func (s Set) IDs() []string {
	result := []string{}
	for _, m := range modules {
		if s.On(m.ID) {
			result = append(result, m.ID)
		}
	}
	slices.Sort(result)
	return result
}

// Flags maps every built-in module ID to its state, as templates read .Modules.
func (s Set) Flags() map[string]bool {
	result := make(map[string]bool, len(modules))
	for _, m := range modules {
		result[m.ID] = s.On(m.ID)
	}
	return result
}

// String lists the modules that are on, comma-separated.
func (s Set) String() string { return strings.Join(s.IDs(), ",") }

// Missing returns the first dependency that is off for a module that is on.
func (s Set) Missing() (module, dependency string, ok bool) {
	for _, m := range modules {
		if !s.On(m.ID) {
			continue
		}
		for _, dep := range m.Dependencies {
			if !s.On(dep) {
				return m.ID, dep, true
			}
		}
	}
	return "", "", false
}

// Parse reads a comma-separated list of built-in module IDs. An empty list
// turns everything off; an unknown ID or a missing dependency is an error.
func Parse(list string) (Set, error) {
	var s Set
	for _, id := range strings.Split(list, ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if !Known(id) {
			return Set{}, &UnknownError{ID: id}
		}
		s = s.With(id, true)
	}
	if module, dependency, ok := s.Missing(); ok {
		return Set{}, &DependencyError{Module: module, Dependency: dependency}
	}
	return s, nil
}

// UnknownError names an ID that is not a built-in module.
type UnknownError struct{ ID string }

func (e *UnknownError) Error() string { return "unknown built-in module " + e.ID }

// DependencyError names a module whose dependency is off.
type DependencyError struct{ Module, Dependency string }

func (e *DependencyError) Error() string {
	return "module " + e.Module + " needs module " + e.Dependency
}

type contextKey struct{}

// NewContext carries the module set of one public request to its renderers.
func NewContext(ctx context.Context, s Set) context.Context {
	return context.WithValue(ctx, contextKey{}, s)
}

// FromContext returns the request's module set. The site dispatcher sets it
// on every public request; a handler used without it (a test, a tool) sees
// every module on.
func FromContext(ctx context.Context) Set {
	if s, ok := ctx.Value(contextKey{}).(Set); ok {
		return s
	}
	return Everything()
}
