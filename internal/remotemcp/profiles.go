package remotemcp

import (
	"net/http"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/machineops"
)

// mcpProfile narrows the advertised MCP tool list on demand via the optional
// X-Pressprout-MCP-Profile header so LLM clients with tight tool budgets can
// focus on editorial, site-building, or operational tasks.
type mcpProfile string

const (
	profileAll       mcpProfile = "all"
	profileEditorial mcpProfile = "editorial"
	profileBuilder   mcpProfile = "builder"
	profileOps       mcpProfile = "ops"
)

func parseMCPProfile(r *http.Request) mcpProfile {
	if r == nil {
		return profileAll
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("X-Pressprout-MCP-Profile"))) {
	case "editorial":
		return profileEditorial
	case "builder":
		return profileBuilder
	case "ops":
		return profileOps
	default:
		return profileAll
	}
}

func (p mcpProfile) allowsMachineOp(def machineops.Definition) bool {
	if p == profileAll {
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

func (p mcpProfile) includesEditorial() bool { return p == profileAll || p == profileEditorial }
func (p mcpProfile) includesBuilder() bool   { return p == profileAll || p == profileBuilder }
func (p mcpProfile) includesOps() bool       { return p == profileAll || p == profileOps }
