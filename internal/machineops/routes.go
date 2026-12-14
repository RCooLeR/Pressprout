package machineops

type Route struct{ ID, Method, Pattern, Tool string }

// Exact executable bindings, independent of descriptive catalog permissions.
func AnalyticsRoutes() []Route {
	return []Route{
		{"getAnalyticsSummary", "GET", "GET /api/v1/analytics/summary", "getAnalyticsSummary"},
		{"getAnalyticsOverview", "GET", "GET /api/v1/analytics/overview", "getAnalyticsOverview"},
		{"listAnalyticsArticles", "GET", "GET /api/v1/analytics/articles", "listAnalyticsArticles"},
		{"getAnalyticsArticle", "GET", "GET /api/v1/analytics/articles/{id}", "getAnalyticsArticle"},
		{"listAnalyticsListings", "GET", "GET /api/v1/analytics/listings", "listAnalyticsListings"},
		{"listAnalyticsReferrers", "GET", "GET /api/v1/analytics/referrers", "listAnalyticsReferrers"},
		{"listAnalyticsSearches", "GET", "GET /api/v1/analytics/searches", "listAnalyticsSearches"},
		{"getAnalyticsNotFound", "GET", "GET /api/v1/analytics/not-found", "getAnalyticsNotFound"},
		{"getAnalyticsSettings", "GET", "GET /api/v1/analytics/settings", "getAnalyticsSettings"},
		{"setAnalyticsSettings", "PUT", "PUT /api/v1/analytics/settings", "setAnalyticsSettings"},
		{"exportAnalytics", "GET", "GET /api/v1/analytics/export.csv", "exportAnalytics"},
	}
}
func AnalyticsOperation(method, pattern string) string {
	for _, route := range AnalyticsRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}

// DiscussionRoutes bind existing native moderation paths, never visitor submission.
func DiscussionRoutes() []Route {
	return []Route{
		{"listDiscussion", "GET", "GET /api/v1/content/{id}/discussion", "listDiscussion"},
		{"getDiscussionPolicy", "GET", "GET /api/v1/content/{id}/discussion/policy", "getDiscussionPolicy"},
		{"setDiscussionPolicy", "PUT", "PUT /api/v1/content/{id}/discussion/policy", "setDiscussionPolicy"},
		{"moderateDiscussion", "PUT", "PUT /api/v1/content/{id}/discussion/{comment}", "moderateDiscussion"},
		{"getDiscussionSettings", "GET", "GET /api/v1/site/discussion", "getDiscussionSettings"},
		{"setDiscussionSettings", "PUT", "PUT /api/v1/site/discussion", "setDiscussionSettings"},
	}
}
func DiscussionOperation(method, pattern string) string {
	for _, route := range DiscussionRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}
func ConsentRoutes() []Route {
	return []Route{
		{"getConsentSettings", "GET", "GET /api/v1/consent/settings", "getConsentSettings"},
		{"setConsentSettings", "PUT", "PUT /api/v1/consent/settings", "setConsentSettings"},
		{"getConsentPolicies", "GET", "GET /api/v1/consent/policies", "getConsentPolicies"},
		{"getConsentReceipts", "GET", "GET /api/v1/consent/receipts", "getConsentReceipts"},
	}
}
func ConsentOperation(method, pattern string) string {
	for _, route := range ConsentRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}
func MeasurementRoutes() []Route {
	return []Route{
		{"getMeasurementSettings", "GET", "GET /api/v1/measurement/settings", "getMeasurementSettings"},
		{"setMeasurementSettings", "PUT", "PUT /api/v1/measurement/settings", "setMeasurementSettings"},
	}
}
func MeasurementOperation(method, pattern string) string {
	for _, route := range MeasurementRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}
func GeneralSettingsRoutes() []Route {
	return []Route{
		{"getGeneralSettings", "GET", "GET /api/v1/site/general", "getGeneralSettings"},
		{"setGeneralSettings", "PUT", "PUT /api/v1/site/general", "setGeneralSettings"},
	}
}
func GeneralSettingsOperation(method, pattern string) string {
	for _, route := range GeneralSettingsRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}
func ReadingSettingsRoutes() []Route {
	return []Route{
		{"getReadingSettings", "GET", "GET /api/v1/site/reading", "getReadingSettings"},
		{"setReadingSettings", "PUT", "PUT /api/v1/site/reading", "setReadingSettings"},
		{"listReadingTargets", "GET", "GET /api/v1/site/reading/targets", "listReadingTargets"},
	}
}
func ReadingSettingsOperation(method, pattern string) string {
	for _, route := range ReadingSettingsRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}
func MediaRoutes() []Route {
	return []Route{
		{"listMediaMonths", "GET", "GET /api/v1/media/files/months", "listMediaMonths"},
		{"getImageDescription", "GET", "GET /api/v1/media/versions/{id}/description", "getImageDescription"},
		{"getMediaTexts", "GET", "GET /api/v1/media/versions/{id}/texts", "getMediaTexts"},
		{"getMediaRights", "GET", "GET /api/v1/media/versions/{id}/rights", "getMediaRights"},
		{"listMediaRightsHistory", "GET", "GET /api/v1/media/versions/{id}/rights/history", "listMediaRightsHistory"},
		{"listMedia", "GET", "GET /api/v1/media/files", "listMedia"},
		{"listMediaVersions", "GET", "GET /api/v1/media/files/{id}/versions", "listMediaVersions"},
	}
}
func MediaOperation(method, pattern string) string {
	for _, route := range MediaRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}
func ContentCollectionRoutes() []Route {
	return []Route{
		{"listArticles", "GET", "GET /api/v1/content", "listArticles"},
		{"listArticleFilters", "GET", "GET /api/v1/content/filters", "listArticleFilters"},
		{"listTaxonomyTerms", "GET", "GET /api/v1/taxonomy/terms", "listTaxonomyTerms"},
	}
}
func ContentCollectionOperation(method, pattern string) string {
	for _, route := range ContentCollectionRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}
func NavigationRoutes() []Route {
	return []Route{
		{"getNavigationLocations", "GET", "GET /api/v1/navigation-locations/{locale}", "getNavigationLocations"},
		{"assignNavigationLocations", "PUT", "PUT /api/v1/navigation-locations/{locale}", "assignNavigationLocations"},
		{"deleteNavigationMenu", "DELETE", "DELETE /api/v1/navigation/{locale}/{key}", "deleteNavigationMenu"},
		{"listNavigationMenus", "GET", "GET /api/v1/navigation/{locale}", "listNavigationMenus"},
		{"getNavigationMenu", "GET", "GET /api/v1/navigation/{locale}/{key}", "getNavigationMenu"},
		{"saveNavigationMenu", "PUT", "PUT /api/v1/navigation/{locale}/{key}", "saveNavigationMenu"},
	}
}
func NavigationOperation(method, pattern string) string {
	for _, route := range NavigationRoutes() {
		if route.Pattern == pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}
func DraftCreationRoutes() []Route {
	return []Route{{"createDraft", "POST", "POST /api/v1/content", "createDraft"}}
}
func DraftCreationOperation(method, pattern string) string {
	if method == "POST" && pattern == "POST /api/v1/content" {
		return "createDraft"
	}
	return ""
}

// HTMLConversionRoutes bind the stateless conversion. It saves nothing; the
// result is stored through createDraft or a draft save.
func HTMLConversionRoutes() []Route {
	return []Route{{"convertHTMLFragment", "POST", "POST /api/v1/content/html-conversion", "convertHTMLFragment"}}
}
func HTMLConversionOperation(method, pattern string) string {
	if method == "POST" && pattern == "POST /api/v1/content/html-conversion" {
		return "convertHTMLFragment"
	}
	return ""
}
func SchemaDiscoveryRoutes() []Route {
	return []Route{
		{"listLayouts", "GET", "GET /api/v1/layouts", "listLayouts"},
		{"listTypes", "GET", "GET /api/v1/types", "listTypes"},
		{"typeSchema", "GET", "GET /api/v1/types/{id}", "typeSchema"},
		{"listEditorialModuleFields", "GET", "GET /api/v1/types/{id}/module-fields", "listEditorialModuleFields"},
	}
}
func SchemaDiscoveryOperation(method, pattern string) string {
	for _, route := range SchemaDiscoveryRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}
func TranslationRoutes() []Route {
	return []Route{{"listTranslations", "GET", "GET /api/v1/content/{id}/translations", "listTranslations"},
		{"createTranslation", "POST", "POST /api/v1/content/{id}/translations", "createTranslation"}}
}
func TranslationOperation(method, pattern string) string {
	for _, route := range TranslationRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}
func PublicationRoutes() []Route {
	return []Route{
		{"publish", "POST", "POST /api/v1/content/{id}/publication", "publish"},
		{"unpublish", "DELETE", "DELETE /api/v1/content/{id}/publication", "unpublish"},
	}
}
func PublicationOperation(method, pattern string) string {
	for _, route := range PublicationRoutes() {
		if route.Method == method && route.Pattern == pattern {
			return route.ID
		}
	}
	return ""
}
func ScheduleRoutes() []Route {
	return []Route{
		{"getSchedule", "GET", "GET /api/v1/content/{id}/schedule", "getSchedule"},
		{"schedule", "PUT", "PUT /api/v1/content/{id}/schedule", "schedule"},
		{"cancelSchedule", "DELETE", "DELETE /api/v1/content/{id}/schedule", "cancelSchedule"},
	}
}
func ScheduleOperation(method, pattern string) string {
	for _, route := range ScheduleRoutes() {
		if route.Pattern == pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}
func PerCallRoutes() []Route {
	result := append(AnalyticsRoutes(), DiscussionRoutes()...)
	result = append(result, FormSubmissionRoutes()...)
	result = append(result, RevisionRestorationRoutes()...)
	result = append(result, SEOReadRoutes()...)
	result = append(result, SEOWriteRoutes()...)
	result = append(result, ConsentRoutes()...)
	result = append(result, MeasurementRoutes()...)
	result = append(result, GeneralSettingsRoutes()...)
	result = append(result, ReadingSettingsRoutes()...)
	result = append(result, SearchSettingsRoutes()...)
	result = append(result, MediaSelectionRoutes()...)
	result = append(result, AccountAuditRoutes()...)
	result = append(result, ManagedAccountRoutes()...)
	result = append(result, RoleDiscoveryRoutes()...)
	result = append(result, RoleWriteRoutes()...)
	result = append(result, TaxonomyInspectionRoutes()...)
	result = append(result, RedirectReadRoutes()...)
	result = append(result, DiagnosticReadRoutes()...)
	result = append(result, SchemaConfigurationRoutes()...)
	result = append(result, MediaRoutes()...)
	result = append(result, MediaMetadataWriteRoutes()...)
	result = append(result, ContentCollectionRoutes()...)
	result = append(result, TaxonomyWriteRoutes()...)
	result = append(result, NavigationRoutes()...)
	result = append(result, DraftCreationRoutes()...)
	result = append(result, HTMLConversionRoutes()...)
	result = append(result, SchemaDiscoveryRoutes()...)
	result = append(result, TranslationRoutes()...)
	result = append(result, PublicationRoutes()...)
	result = append(result, LifecycleRoutes()...)
	result = append(result, ScheduleRoutes()...)
	return append(result, EditorialReviewRoutes()...)
}

func FormSubmissionRoutes() []Route {
	return []Route{
		{"listFormSubmissions", "GET", "GET /api/v1/form-submissions", "listFormSubmissions"},
		{"getFormSubmission", "GET", "GET /api/v1/form-submissions/{key}/{id}", "getFormSubmission"},
		{"createDraftFromFormSubmission", "POST", "POST /api/v1/form-submissions/{key}/{id}/draft", "createDraftFromFormSubmission"},
	}
}

func FormSubmissionOperation(method, pattern string) string {
	for _, route := range FormSubmissionRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}

func SearchSettingsRoutes() []Route {
	return []Route{
		{"getSearchSettings", "GET", "GET /api/v1/site/search", "getSearchSettings"},
		{"setSearchSettings", "PUT", "PUT /api/v1/site/search", "setSearchSettings"},
	}
}
func SearchSettingsOperation(method, pattern string) string {
	for _, route := range SearchSettingsRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}

func SEOReadRoutes() []Route {
	return []Route{
		{"listEditorialSEODrafts", "GET", "GET /api/v1/seo/drafts", "listEditorialSEODrafts"},
		{"getSEOOverview", "GET", "GET /api/v1/seo/overview", "getSEOOverview"},
		{"getArticleSEOFocus", "GET", "GET /api/v1/content/{id}/seo-focus", "getArticleSEOFocus"},
		{"getSiteSEOSettings", "GET", "GET /api/v1/site/seo", "getSiteSEOSettings"},
	}
}
func SEOReadOperation(method, pattern string) string {
	for _, route := range SEOReadRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD") {
			return route.ID
		}
	}
	return ""
}

func EditorialReviewRoutes() []Route {
	return []Route{
		{"listEditorialReviews", "GET", "GET /api/v1/reviews", "listEditorialReviews"},
		{"listEditorialReviewComments", "GET", "GET /api/v1/content/{id}/reviews/{revision}/comments", "listEditorialReviewComments"},
		{"appendEditorialReviewComment", "POST", "POST /api/v1/content/{id}/reviews/{revision}/comments", "appendEditorialReviewComment"},
		{"listArticleEditorialReviews", "GET", "GET /api/v1/content/{id}/reviews", "listArticleEditorialReviews"},
		{"listEligibleEditorialReviewers", "GET", "GET /api/v1/content/{id}/reviewers", "listEligibleEditorialReviewers"},
		{"requestEditorialReview", "POST", "POST /api/v1/content/{id}/reviews", "requestEditorialReview"},
		{"decideEditorialReview", "POST", "POST /api/v1/content/{id}/reviews/{revision}/decision", "decideEditorialReview"},
	}
}
func EditorialReviewOperation(method, pattern string) string {
	for _, route := range EditorialReviewRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}

func SEOWriteRoutes() []Route {
	return []Route{
		{"saveEditorialSEO", "PATCH", "PATCH /api/v1/content/{id}/seo", "saveEditorialSEO"},
		{"setArticleSEOFocus", "PUT", "PUT /api/v1/content/{id}/seo-focus", "setArticleSEOFocus"},
		{"setSiteSEOSettings", "PUT", "PUT /api/v1/site/seo", "setSiteSEOSettings"},
	}
}
func SEOWriteOperation(method, pattern string) string {
	for _, route := range SEOWriteRoutes() {
		if method == route.Method && pattern == route.Pattern {
			return route.ID
		}
	}
	return ""
}

func LifecycleRoutes() []Route {
	return []Route{
		{"trashArticle", "PUT", "PUT /api/v1/content/{id}/trash", "trashArticle"},
		{"restoreTrashedArticle", "DELETE", "DELETE /api/v1/content/{id}/trash", "restoreTrashedArticle"},
	}
}
func LifecycleOperation(method, pattern string) string {
	for _, route := range LifecycleRoutes() {
		if method == route.Method && pattern == route.Pattern {
			return route.ID
		}
	}
	return ""
}

func RevisionRestorationRoutes() []Route {
	return []Route{{"restoreRevision", "POST", "POST /api/v1/content/{id}/revisions/{revision}/restore", "restoreRevision"}}
}
func RevisionRestorationOperation(method, pattern string) string {
	for _, route := range RevisionRestorationRoutes() {
		if method == route.Method && pattern == route.Pattern {
			return route.ID
		}
	}
	return ""
}

func TaxonomyWriteRoutes() []Route {
	return []Route{
		{"createTaxonomyTerm", "POST", "POST /api/v1/taxonomy/terms", "createTaxonomyTerm"},
		{"updateTaxonomyTerm", "PUT", "PUT /api/v1/taxonomy/terms/{id}", "updateTaxonomyTerm"},
		{"deleteTaxonomyTerm", "DELETE", "DELETE /api/v1/taxonomy/terms/{id}", "deleteTaxonomyTerm"},
	}
}
func TaxonomyWriteOperation(method, pattern string) string {
	for _, route := range TaxonomyWriteRoutes() {
		if method == route.Method && pattern == route.Pattern {
			return route.ID
		}
	}
	return ""
}

func MediaMetadataWriteRoutes() []Route {
	return []Route{
		{"setMediaTexts", "PUT", "PUT /api/v1/media/versions/{id}/texts", "setMediaTexts"},
		{"setImageDescription", "PUT", "PUT /api/v1/media/versions/{id}/description", "setImageDescription"},
		{"saveMediaRights", "PUT", "PUT /api/v1/media/versions/{id}/rights", "saveMediaRights"},
	}
}
func MediaMetadataWriteOperation(method, pattern string) string {
	for _, route := range MediaMetadataWriteRoutes() {
		if method == route.Method && pattern == route.Pattern {
			return route.ID
		}
	}
	return ""
}

func RoleDiscoveryRoutes() []Route {
	return []Route{{"listGrantCapabilities", "GET", "GET /api/v1/users/capabilities", "listGrantCapabilities"}, {"listManagedUserRoles", "GET", "GET /api/v1/users/roles", "listManagedUserRoles"}}
}
func RoleDiscoveryOperation(method, pattern string) string {
	for _, route := range RoleDiscoveryRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}

func RoleWriteRoutes() []Route {
	return []Route{{"createManagedUserRole", "POST", "POST /api/v1/users/roles", "createManagedUserRole"}, {"updateManagedUserRole", "PUT", "PUT /api/v1/roles/{role}", "updateManagedUserRole"}, {"deleteManagedUserRole", "DELETE", "DELETE /api/v1/roles/{role}", "deleteManagedUserRole"}}
}
func RoleWriteOperation(method, pattern string) string {
	for _, route := range RoleWriteRoutes() {
		if method == route.Method && pattern == route.Pattern {
			return route.ID
		}
	}
	return ""
}

func TaxonomyInspectionRoutes() []Route {
	return []Route{
		{"taxonomyTermUsage", "GET", "GET /api/v1/taxonomy/terms/{id}/usage", "taxonomyTermUsage"},
		{"listTaxonomyTranslations", "GET", "GET /api/v1/taxonomy/terms/{id}/translations", "listTaxonomyTranslations"},
		{"listTaxonomyAliases", "GET", "GET /api/v1/taxonomy/terms/{id}/aliases", "listTaxonomyAliases"},
	}
}
func TaxonomyInspectionOperation(method, pattern string) string {
	for _, route := range TaxonomyInspectionRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD") {
			return route.ID
		}
	}
	return ""
}

func MediaSelectionRoutes() []Route {
	return []Route{{"listMediaSelections", "GET", "GET /api/v1/media/selections", "listMediaSelections"}, {"mediaSelectionSummaries", "GET", "GET /api/v1/media/selections/summaries", "mediaSelectionSummaries"}}
}
func MediaSelectionOperation(method, pattern string) string {
	for _, route := range MediaSelectionRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}

func RedirectReadRoutes() []Route {
	return []Route{{"listSiteRedirects", "GET", "GET /api/v1/redirects", "listSiteRedirects"}, {"listPrefixRedirects", "GET", "GET /api/v1/redirects/patterns", "listPrefixRedirects"}}
}
func RedirectReadOperation(method, pattern string) string {
	for _, route := range RedirectReadRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD") {
			return route.ID
		}
	}
	return ""
}

func ManagedAccountRoutes() []Route {
	return []Route{{"listManagedUsers", "GET", "GET /api/v1/users", "listManagedUsers"}, {"countManagedUsers", "GET", "GET /api/v1/users/counts", "countManagedUsers"}, {"getManagedUser", "GET", "GET /api/v1/users/{id}", "getManagedUser"}}
}
func ManagedAccountOperation(method, pattern string) string {
	for _, route := range ManagedAccountRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}

func DiagnosticReadRoutes() []Route {
	return []Route{{"getSiteHealth", "GET", "GET /api/v1/site/health", "getSiteHealth"}, {"getCrawlerReadiness", "GET", "GET /api/v1/site/crawler-readiness", "getCrawlerReadiness"}}
}
func DiagnosticReadOperation(method, pattern string) string {
	for _, route := range DiagnosticReadRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD") {
			return route.ID
		}
	}
	return ""
}

func AccountAuditRoutes() []Route {
	return []Route{{"listAccountActivity", "GET", "GET /api/v1/users/activity", "listAccountActivity"}, {"listManagedUserGrantHistory", "GET", "GET /api/v1/users/{id}/grant-history", "listManagedUserGrantHistory"}}
}
func AccountAuditOperation(method, pattern string) string {
	for _, route := range AccountAuditRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD" && route.Method == "GET") {
			return route.ID
		}
	}
	return ""
}

func SchemaConfigurationRoutes() []Route {
	return []Route{{"getTypeSettings", "GET", "GET /api/v1/types/{id}/settings", "getTypeSettings"}, {"getFieldGroup", "GET", "GET /api/v1/field-groups/{location}/{key}", "getFieldGroup"}}
}
func SchemaConfigurationOperation(method, pattern string) string {
	for _, route := range SchemaConfigurationRoutes() {
		if pattern == route.Pattern && (method == route.Method || method == "HEAD") {
			return route.ID
		}
	}
	return ""
}
