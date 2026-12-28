package remotemcp

import (
	"net/http"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/machineops"
)

// mcpProfile narrows the advertised MCP tool list on demand via the optional
// profile URL parameter or X-Pressprout-MCP-Profile header. Clients can
// focus on editorial, site-building, or operational tasks.
type mcpProfile string

const (
	profileAll       mcpProfile = "all"
	profileEditorial mcpProfile = "editorial"
	profileBuilder   mcpProfile = "builder"
	profileOps       mcpProfile = "ops"
	// profileStart lists a few tools and finds all others; see startTools.
	profileStart mcpProfile = "start"
)

// A profile is a presentation choice. The OAuth resource stays at /mcp.
// Keep rejecting unrelated, repeated and malformed request parameters.
func validProfileQuery(r *http.Request) bool {
	switch r.URL.RawQuery {
	case "":
		return !r.URL.ForceQuery
	case "profile=all", "profile=editorial", "profile=ops", "profile=builder", "profile=start":
		return true
	}
	return false
}

func parseMCPProfile(r *http.Request) mcpProfile {
	if r == nil {
		return profileAll
	}
	if r.URL != nil && r.URL.RawQuery != "" && validProfileQuery(r) {
		return mcpProfile(strings.TrimPrefix(r.URL.RawQuery, "profile="))
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("X-Pressprout-MCP-Profile"))) {
	case "editorial":
		return profileEditorial
	case "builder":
		return profileBuilder
	case "ops":
		return profileOps
	case "start":
		return profileStart
	default:
		return profileAll
	}
}

func (p mcpProfile) allowsMachineOp(def machineops.Definition) bool {
	if p == profileAll || p == profileStart {
		return true
	}
	switch p {
	case profileEditorial:
		switch def.Domain {
		case "content", "seo", "media", "taxonomy", "reviews", "discussion", "redirects":
			return true
		case "schemas":
			return def.ScopeKind == "editorial"
		}
		return def.ID == "listLayouts"
	case profileBuilder:
		switch def.Domain {
		case "schemas", "modules", "navigation", "forms":
			return true
		}
		return def.ID == "listLayouts"
	case profileOps:
		switch def.Domain {
		case "analytics", "diagnostics", "settings", "users", "roles", "redirects":
			return true
		}
		return false
	default:
		return true
	}
}

func (p mcpProfile) includesEditorial() bool { return p == profileAll || p == profileStart || p == profileEditorial }
func (p mcpProfile) includesBuilder() bool   { return p == profileAll || p == profileStart || p == profileBuilder }
func (p mcpProfile) includesOps() bool       { return p == profileAll || p == profileStart || p == profileOps }
