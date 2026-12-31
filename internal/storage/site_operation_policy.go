package storage

import (
	"github.com/RCooLeR/Pressprout/internal/machineops"
)

// mediaSelectionOperations serve choosing images while writing: the media
// capability or draft reading (including own_content) is enough.
var mediaSelectionOperations = map[string]bool{"getMediaTexts": true, "listMediaSelections": true, "mediaSelectionSummaries": true}

// trashOperations require trash (which publish implies); trashing a live
// published article additionally enforces publish inside lockLifecycleAccess.
var trashOperations = map[string]bool{"trashArticle": true, "restoreTrashedArticle": true}

// reviewDecisionOperations require review (which publish implies).
var reviewDecisionOperations = map[string]bool{"decideEditorialReview": true}

// reviewCommentOperations require comment alongside draft read access.
var reviewCommentOperations = map[string]bool{"appendEditorialReviewComment": true}

// holdsOperation reports whether capability bits cover an operation's
// capability. Language and target checks are separate.
func holdsOperation(bits RoleCapabilities, definition machineops.Definition) bool {
	eff := effectiveCapabilities(bits)
	switch {
	case mediaSelectionOperations[definition.ID]:
		return eff&(capMedia|draftReaders|capOwnContent) != 0
	case trashOperations[definition.ID]:
		return eff&capTrash != 0
	case reviewDecisionOperations[definition.ID]:
		return eff&capReview != 0
	case reviewCommentOperations[definition.ID]:
		return eff&capComment != 0 && eff&(draftReaders|capOwnContent) != 0
	case definition.Capability == "content" || definition.Capability == "content.read_draft" || definition.Capability == "content.preview":
		return eff.holds(definition.Capability) || eff&capOwnContent != 0
	default:
		return eff.holds(definition.Capability)
	}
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
		return acc.AnyMedia() || acc.Anywhere(CapReadDraft)
	}
	if reviewCommentOperations[id] {
		return acc.Anywhere(CapReadDraft) && acc.Anywhere(CapComment)
	}
	need := Capability(definition.Capability)
	if trashOperations[id] {
		need = CapTrash
	} else if reviewDecisionOperations[id] {
		need = CapReview
	}
	if definition.ScopeKind == "site" {
		switch definition.Domain {
		case "media":
			if id == "saveMediaRights" {
				return acc.AnyPlace(CapMedia)
			}
			return acc.AnyMedia()
		case "redirects", "taxonomy":
			// The operation checks the garden of the redirect or term itself.
			return acc.AnyPlace(need)
		case "navigation", "analytics":
			return acc.Place(need, WholeSite)
		default:
			if id == "getReadingSettings" || id == "setReadingSettings" || id == "listReadingTargets" {
				// Reading settings are per-garden; callers check Place(CapSettings, PlaceIn(host)).
				return acc.AnyPlace(need)
			}
			return acc.Site(need)
		}
	}
	return acc.Anywhere(need)
}
