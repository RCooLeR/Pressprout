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
	case "getMediaTexts", "listMediaSelections", "mediaSelectionSummaries":
		return CanReadMediaTexts(grant)
	case "listAccountActivity", "listManagedUserGrantHistory", "getTypeSettings", "getFieldGroup", "getSiteHealth", "getCrawlerReadiness", "listManagedUsers", "countManagedUsers", "getManagedUser", "listSiteRedirects", "listPrefixRedirects", "taxonomyTermUsage", "listTaxonomyTranslations", "listTaxonomyAliases", "createManagedUserRole", "updateManagedUserRole", "deleteManagedUserRole", "listGrantCapabilities", "listManagedUserRoles", "setMediaTexts", "setImageDescription", "saveMediaRights", "getMeasurementSettings", "setMeasurementSettings", "createTaxonomyTerm", "updateTaxonomyTerm", "deleteTaxonomyTerm", "getConsentSettings", "setConsentSettings", "getConsentPolicies", "getConsentReceipts", "setSiteSEOSettings", "getSiteSEOSettings", "getNavigationLocations", "assignNavigationLocations", "deleteNavigationMenu", "listNavigationMenus", "getNavigationMenu", "saveNavigationMenu", "listMediaMonths", "getImageDescription", "getMediaRights", "listMediaRightsHistory", "listMedia", "listMediaVersions", "getAnalyticsSettings", "setAnalyticsSettings", "getDiscussionSettings", "setDiscussionSettings", "getGeneralSettings", "setGeneralSettings", "getReadingSettings", "setReadingSettings", "listReadingTargets", "getSearchSettings", "setSearchSettings":
		return grant.Allows("site.operate", "", uuid.Nil)
	default:
		return definition.Domain == "analytics" && CanReadSiteAnalytics(grant)
	}
}

// AllowsPerCallOperation is eligibility only. Article operations must also
// intersect the actual target and credential selectors inside the transaction.
func AllowsPerCallOperation(grant UserGrant, id string) bool {
	if id == "listFormSubmissions" || id == "getFormSubmission" || id == "createDraftFromFormSubmission" {
		return grant.ObjectID == uuid.Nil && grant.Allows("forms.review", grant.Locale, uuid.Nil) && (id != "createDraftFromFormSubmission" || grant.Allows("content.edit", grant.Locale, uuid.Nil))
	}
	definition, ok := machineops.Lookup(id)
	if !ok || definition.BindingKind != "per_call" {
		return false
	}
	if id == "listLayouts" {
		return grant.Allows("content.read_draft", grant.Locale, grant.ObjectID)
	}
	if id == "listTaxonomyTerms" {
		return grant.ObjectID == uuid.Nil && grant.Allows("content.read_draft", grant.Locale, uuid.Nil)
	}
	if id == "listEditorialReviews" {
		return grant.Allows("content.read_draft", grant.Locale, grant.ObjectID)
	}
	if id == "appendEditorialReviewComment" {
		return grant.Allows("content.read_draft", grant.Locale, grant.ObjectID) && (grant.Allows("content.edit", grant.Locale, grant.ObjectID) || grant.AllowsPublication(grant.Locale, grant.ObjectID))
	}
	if definition.Domain == "reviews" && definition.ScopeKind == "article" {
		return grant.Allows("content.read_draft", grant.Locale, grant.ObjectID) &&
			(id != "listEligibleEditorialReviewers" && id != "requestEditorialReview" || grant.Allows("content.edit", grant.Locale, grant.ObjectID)) &&
			(id != "decideEditorialReview" || grant.AllowsPublication(grant.Locale, grant.ObjectID))
	}
	if id == "trashArticle" || id == "restoreTrashedArticle" || id == "publish" || id == "unpublish" || id == "getSchedule" || id == "schedule" || id == "cancelSchedule" {
		return grant.Allows("content.read_draft", grant.Locale, grant.ObjectID) && grant.Allows("content.publish", grant.Locale, grant.ObjectID)
	}
	if id == "restoreRevision" {
		return grant.Allows("content.read_draft", grant.Locale, grant.ObjectID) && grant.Allows("content.edit", grant.Locale, grant.ObjectID)
	}
	if id == "createTranslation" {
		return grant.Locale == "" && grant.ObjectID == uuid.Nil && grant.Allows("content.read_draft", "", uuid.Nil) && grant.Allows("content.edit", "", uuid.Nil)
	}
	if id == "createDraft" {
		return grant.ObjectID == uuid.Nil && grant.Allows("content.edit", grant.Locale, uuid.Nil) && grant.Allows("content.read_draft", grant.Locale, uuid.Nil)
	}
	if definition.Domain == "seo" && definition.ScopeKind != "site" {
		return grant.Allows("content.read_draft", grant.Locale, grant.ObjectID) && (id == "getArticleSEOFocus" || grant.Allows("content.edit", grant.Locale, grant.ObjectID))
	}
	if id == "listTranslations" {
		return grant.Allows("content.read_draft", grant.Locale, grant.ObjectID)
	}
	if definition.ScopeKind == "site" {
		return AllowsSiteOperation(grant, id)
	}
	if (definition.Domain == "schemas" || definition.Domain == "modules") && definition.ScopeKind == "editorial" {
		return grant.Allows("content.read_draft", grant.Locale, grant.ObjectID) && (id != "listEditorialModuleFields" || grant.Allows("content.edit", grant.Locale, grant.ObjectID))
	}
	if definition.Domain == "content" && definition.ScopeKind == "editorial" {
		return grant.Allows("content.read_draft", grant.Locale, grant.ObjectID)
	}
	return definition.Domain == "discussion" && grant.Allows("content.read_draft", grant.Locale, grant.ObjectID) && grant.Allows("discussion.moderate", grant.Locale, grant.ObjectID)
}
