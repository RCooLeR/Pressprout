package storage

import (
	"pressprout/internal/machineops"
)

// siteOperationCapabilities names the one capability each site-wide machine
// operation needs.
var siteOperationCapabilities = map[string]string{
	"listAccountActivity": "users", "listManagedUserGrantHistory": "users", "listManagedUsers": "users", "countManagedUsers": "users",
	"getManagedUser": "users", "createManagedUserRole": "users", "updateManagedUserRole": "users", "deleteManagedUserRole": "users",
	"listGrantCapabilities": "users", "listManagedUserRoles": "users",
	"getTypeSettings": "settings", "getFieldGroup": "settings", "getSiteHealth": "settings", "getCrawlerReadiness": "settings",
	"getMeasurementSettings": "settings", "setMeasurementSettings": "settings", "getConsentSettings": "settings",
	"setConsentSettings": "settings", "getConsentPolicies": "settings", "getConsentReceipts": "settings",
	"getGeneralSettings": "settings", "setGeneralSettings": "settings", "getReadingSettings": "settings",
	"setReadingSettings": "settings", "listReadingTargets": "settings", "getSearchSettings": "settings", "setSearchSettings": "settings",
	"listSiteRedirects": "seo", "listPrefixRedirects": "seo", "setSiteSEOSettings": "seo", "getSiteSEOSettings": "seo",
	"taxonomyTermUsage": "taxonomy", "listTaxonomyTranslations": "taxonomy", "listTaxonomyAliases": "taxonomy",
	"createTaxonomyTerm": "taxonomy", "updateTaxonomyTerm": "taxonomy", "deleteTaxonomyTerm": "taxonomy",
	"setMediaTexts": "media", "setImageDescription": "media", "saveMediaRights": "media", "listMediaMonths": "media",
	"getImageDescription": "media", "getMediaRights": "media", "listMediaRightsHistory": "media", "listMedia": "media",
	"listMediaVersions":      "media",
	"getNavigationLocations": "menus", "assignNavigationLocations": "menus", "deleteNavigationMenu": "menus",
	"listNavigationMenus": "menus", "getNavigationMenu": "menus", "saveNavigationMenu": "menus",
	"getDiscussionSettings": "discussion", "setDiscussionSettings": "discussion",
}

// AllowsSiteOperation reports whether a site-wide grant may run a site-wide
// machine operation. Analytics operations need the analytics capability.
func AllowsSiteOperation(grant UserGrant, id string) bool {
	definition, ok := machineops.Lookup(id)
	if !ok || definition.ScopeKind != "site" {
		return false
	}
	switch id {
	case "getMediaTexts", "listMediaSelections", "mediaSelectionSummaries":
		// Editors pick images while they write: reading drafts is enough.
		return CanReadMediaTexts(grant)
	}
	if capability, ok := siteOperationCapabilities[id]; ok {
		return grant.Allows(capability, "")
	}
	return definition.Domain == "analytics" && grant.Allows("analytics", "")
}

// AllowsPerCallOperation is eligibility only. Article operations must also
// intersect the actual target and credential selectors inside the transaction.
func AllowsPerCallOperation(grant UserGrant, id string) bool {
	if id == "listFormSubmissions" || id == "getFormSubmission" || id == "createDraftFromFormSubmission" {
		return grant.Allows("forms", grant.Locale) && (id != "createDraftFromFormSubmission" || grant.Allows("content", grant.Locale))
	}
	definition, ok := machineops.Lookup(id)
	if !ok || definition.BindingKind != "per_call" {
		return false
	}
	if id == "listLayouts" {
		return grant.Allows("content.read_draft", grant.Locale)
	}
	if id == "listTaxonomyTerms" {
		return grant.Allows("content.read_draft", grant.Locale)
	}
	if id == "listEditorialReviews" {
		return grant.Allows("content.read_draft", grant.Locale)
	}
	if id == "appendEditorialReviewComment" {
		return grant.Allows("content.read_draft", grant.Locale) && (grant.Allows("content", grant.Locale) || grant.AllowsPublication(grant.Locale))
	}
	if definition.Domain == "reviews" && definition.ScopeKind == "article" {
		return grant.Allows("content.read_draft", grant.Locale) &&
			(id != "listEligibleEditorialReviewers" && id != "requestEditorialReview" || grant.Allows("content", grant.Locale)) &&
			(id != "decideEditorialReview" || grant.AllowsPublication(grant.Locale))
	}
	if id == "trashArticle" || id == "restoreTrashedArticle" || id == "publish" || id == "unpublish" || id == "getSchedule" || id == "schedule" || id == "cancelSchedule" {
		return grant.Allows("content.read_draft", grant.Locale) && grant.Allows("publish", grant.Locale)
	}
	if id == "restoreRevision" {
		return grant.Allows("content.read_draft", grant.Locale) && grant.Allows("content", grant.Locale)
	}
	if id == "createTranslation" {
		return grant.Locale == "" && grant.Allows("content.read_draft", "") && grant.Allows("content", "")
	}
	if id == "createDraft" {
		return grant.Allows("content", grant.Locale) && grant.Allows("content.read_draft", grant.Locale)
	}
	if definition.Domain == "seo" && definition.ScopeKind != "site" {
		return grant.Allows("content.read_draft", grant.Locale) && (id == "getArticleSEOFocus" || grant.Allows("seo", grant.Locale))
	}
	if id == "listTranslations" {
		return grant.Allows("content.read_draft", grant.Locale)
	}
	if definition.ScopeKind == "site" {
		return AllowsSiteOperation(grant, id)
	}
	if (definition.Domain == "schemas" || definition.Domain == "modules") && definition.ScopeKind == "editorial" {
		return grant.Allows("content.read_draft", grant.Locale) && (id != "listEditorialModuleFields" || grant.Allows("content", grant.Locale))
	}
	if definition.Domain == "content" && definition.ScopeKind == "editorial" {
		return grant.Allows("content.read_draft", grant.Locale)
	}
	return definition.Domain == "discussion" && grant.Allows("discussion", grant.Locale)
}
