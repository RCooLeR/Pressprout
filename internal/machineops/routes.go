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
