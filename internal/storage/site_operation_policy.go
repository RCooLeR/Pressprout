package storage

import (
	"github.com/google/uuid"
	"pressprout/internal/machineops"
)

// CanReadSiteAnalytics preserves Desk's site-wide operator/editor/publisher
// policy. A generic draft reader or scoped account does not gain site reports.
func CanReadSiteAnalytics(grant UserGrant) bool {
	if grant.Allows("site.operate", "", uuid.Nil) {
		return true
	}
	if grant.Locale != "" || grant.ObjectID != uuid.Nil || !grant.Allows("content.read_draft", "", uuid.Nil) {
		return false
	}
	return grant.Role == "editor" || grant.Role == "publisher" || IsCustomRole(grant.Role) && (grant.Allows("content.edit", "", uuid.Nil) || grant.Allows("content.publish", "", uuid.Nil))
}

func AllowsSiteOperation(grant UserGrant, id string) bool {
	definition, ok := machineops.Lookup(id)
	if !ok || definition.ScopeKind != "site" {
		return false
	}
	switch id {
	case "getAnalyticsSettings", "setAnalyticsSettings":
		return grant.Allows("site.operate", "", uuid.Nil)
	default:
		return definition.Domain == "analytics" && CanReadSiteAnalytics(grant)
	}
}
