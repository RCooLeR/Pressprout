package httpapi

import (
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func testPrincipal(siteID, userID uuid.UUID, role access.Role, locale string, caps ...storage.RoleCapabilities) access.Principal {
	var c storage.RoleCapabilities
	if len(caps) > 0 {
		c = caps[0]
	}
	var acc storage.Access
	if siteID != uuid.Nil && userID != uuid.Nil {
		acc = (storage.UserGrant{Role: string(role), Locale: locale, Capabilities: c}).Access()
	}
	return access.Principal{
		SiteID: siteID, UserID: userID, Role: role, Locale: locale, Capabilities: c, Access: acc,
	}
}
