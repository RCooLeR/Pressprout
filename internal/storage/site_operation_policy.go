package storage

import (
	"github.com/RCooLeR/Pressprout/internal/machineops"
)

// mediaSelectionOperations serve choosing images while writing: the media
// capability or draft reading is enough.
var mediaSelectionOperations = map[string]bool{"getMediaTexts": true, "listMediaSelections": true, "mediaSelectionSummaries": true}

// holdsOperation reports whether capability bits cover an operation's
// capability. Language and target checks are separate.
func holdsOperation(bits RoleCapabilities, definition machineops.Definition) bool {
	if mediaSelectionOperations[definition.ID] {
		return bits&(capMedia|draftReaders) != 0
	}
	return bits.holds(definition.Capability)
}

// AllowsOperation reports whether a grant may run a machine operation: it holds
// the operation's capability, and a site-wide operation needs a grant without
// a language. Article operations also check the actual target and credential
// inside their transaction.
func AllowsOperation(grant UserGrant, id string) bool {
	return allowsOperationAccess(grant.Access(), id)
}

func allowsOperationAccess(acc Access, id string) bool {
	definition, ok := machineops.Lookup(id)
	if !ok {
		return false
	}
	if mediaSelectionOperations[id] {
		return acc.Place(CapMedia, Place{}) || acc.Anywhere(CapReadDraft)
	}
	need := Capability(definition.Capability)
	if definition.ScopeKind == "site" {
		switch definition.Domain {
		case "navigation", "media", "redirects", "analytics":
			return acc.Place(need, Place{})
		default:
			return acc.Site(need)
		}
	}
	return acc.Anywhere(need)
}
