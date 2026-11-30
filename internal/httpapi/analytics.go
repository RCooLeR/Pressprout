package httpapi

import (
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/google/uuid"

	"pressprout/internal/access"
	"pressprout/internal/analytics"
	"pressprout/internal/storage"
)

// Site statistics (desk Analytics). Reads are open to site-wide operators,
// editors and publishers; the collection setting is for operators.
func (a *API) registerAnalytics() {
	a.mux.HandleFunc("GET /api/v1/analytics/summary", a.auth(a.analyticsSummary))
	a.mux.HandleFunc("GET /api/v1/analytics/overview", a.auth(a.analyticsOverview))
	a.mux.HandleFunc("GET /api/v1/analytics/articles", a.auth(a.analyticsArticles))
	a.mux.HandleFunc("GET /api/v1/analytics/articles/{id}", a.auth(a.analyticsArticle))
	a.mux.HandleFunc("GET /api/v1/analytics/listings", a.auth(a.analyticsListings))
	a.mux.HandleFunc("GET /api/v1/analytics/referrers", a.auth(a.analyticsReferrers))
	a.mux.HandleFunc("GET /api/v1/analytics/searches", a.auth(a.analyticsSearches))
	a.mux.HandleFunc("GET /api/v1/analytics/not-found", a.auth(a.analyticsNotFound))
	a.mux.HandleFunc("GET /api/v1/analytics/export.csv", a.auth(a.analyticsExportCSV))
	a.mux.HandleFunc("GET /api/v1/analytics/settings", a.auth(a.analyticsSettings))
	a.mux.HandleFunc("PUT /api/v1/analytics/settings", a.auth(a.analyticsSettings))
}

// canViewAnalytics reports whether a principal may read site statistics:
// operators, and editors and publishers (or a custom role that edits or
// publishes) whose grant covers the whole site.
func canViewAnalytics(p access.Principal) bool {
	if p.Allows(access.Operate, "", uuid.Nil) {
		return true
	}
	if p.Locale != "" || p.ContentID != uuid.Nil || !p.Allows(access.ReadDraft, "", uuid.Nil) {
		return false
	}
	switch {
	case p.Role == access.Editor || p.Role == access.Publisher:
		return true
	case storage.IsCustomRole(string(p.Role)):
		return p.Allows(access.Edit, "", uuid.Nil) || p.Allows(access.Publish, "", uuid.Nil)
	default:
		return false
	}
}

func analyticsReader(w http.ResponseWriter, p access.Principal) bool {
	if !canViewAnalytics(p) {
		problem(w, http.StatusForbidden, "forbidden", "Site statistics require a site-wide operator, editor or publisher grant.")
		return false
	}
	return true
}

func analyticsDate(day int64) string { return time.Unix(day*86400, 0).UTC().Format(time.DateOnly) }

type analyticsPeriod struct{ from, to int64 }

func (p analyticsPeriod) days() int64 { return p.to - p.from + 1 }

func (p analyticsPeriod) previous() analyticsPeriod {
	return analyticsPeriod{from: p.from - p.days(), to: p.from - 1}
}

// analyticsToday is today's day number in the site time zone, the day the
// reports end on.
func (a *API) analyticsToday(r *http.Request) (int64, error) {
	location, err := a.store.SiteLocation(r.Context(), a.siteID)
	if err != nil {
		return 0, err
	}
	return storage.SiteDay(time.Now(), location), nil
}

// analyticsRange reads from and to (YYYY-MM-DD, days in the site time zone,
// inclusive). The default is the last 30 days; dates are clamped to the
// retained window.
func (a *API) analyticsRange(w http.ResponseWriter, r *http.Request) (analyticsPeriod, int64, bool) {
	today, err := a.analyticsToday(r)
	if err != nil {
		failure(w, err)
		return analyticsPeriod{}, 0, false
	}
	period := analyticsPeriod{from: today - 29, to: today}
	query := r.URL.Query()
	parse := func(name string, target *int64) bool {
		if !query.Has(name) {
			return true
		}
		value, err := time.Parse(time.DateOnly, query.Get(name))
		if err != nil || len(query[name]) != 1 {
			return false
		}
		*target = storage.SiteDay(value, time.UTC)
		return true
	}
	if !parse("to", &period.to) {
		problem(w, http.StatusUnprocessableEntity, "invalid-range", "Enter the dates as YYYY-MM-DD.")
		return period, today, false
	}
	if !query.Has("from") {
		period.from = period.to - 29
	}
	if !parse("from", &period.from) {
		problem(w, http.StatusUnprocessableEntity, "invalid-range", "Enter the dates as YYYY-MM-DD.")
		return period, today, false
	}
	period.to = min(period.to, today)
	period.from = max(period.from, today-storage.AnalyticsRetentionDays+1)
	if period.from > period.to {
		problem(w, http.StatusUnprocessableEntity, "invalid-range", "Choose dates within the last two years, with the start on or before the end.")
		return period, today, false
	}
	return period, today, true
}

func analyticsPage(r *http.Request, perPageDefault int) (page, perPage int) {
	page, perPage = 1, perPageDefault
	if value, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && value > 0 && value <= 100000 {
		page = value
	}
	if value, err := strconv.Atoi(r.URL.Query().Get("per_page")); err == nil && value > 0 && value <= 100 {
		perPage = value
	}
	return page, perPage
}

type analyticsDayJSON struct {
	Date string `json:"date"`
	storage.AnalyticsTotals
	Entrances int64 `json:"entrances"`
	NotFound  int64 `json:"not_found"`
}

type analyticsTotalsJSON struct {
	storage.AnalyticsTotals
	Entrances int64 `json:"entrances"`
	NotFound  int64 `json:"not_found"`
}

// analyticsDays returns every day of the period, zero-filled, and the sums.
func (a *API) analyticsDays(r *http.Request, period analyticsPeriod) ([]analyticsDayJSON, analyticsTotalsJSON, error) {
	stored, err := a.store.AnalyticsDays(r.Context(), a.siteID, period.from, period.to)
	if err != nil {
		return nil, analyticsTotalsJSON{}, err
	}
	missing, err := a.store.AnalyticsNotFoundDays(r.Context(), a.siteID, a.hostID, period.from, period.to)
	if err != nil {
		return nil, analyticsTotalsJSON{}, err
	}
	byDay := make(map[int64]storage.AnalyticsTotals, len(stored))
	for _, day := range stored {
		byDay[day.Day] = day.AnalyticsTotals
	}
	days := make([]analyticsDayJSON, 0, period.days())
	var totals analyticsTotalsJSON
	for day := period.from; day <= period.to; day++ {
		entry := analyticsDayJSON{Date: analyticsDate(day), AnalyticsTotals: byDay[day], NotFound: missing[day]}
		entry.Entrances = entry.AnalyticsTotals.Entrances()
		totals.AnalyticsTotals = totals.Add(entry.AnalyticsTotals)
		totals.Entrances += entry.Entrances
		totals.NotFound += entry.NotFound
		days = append(days, entry)
	}
	return days, totals, nil
}

func (a *API) analyticsSummary(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !analyticsReader(w, p) {
		return
	}
	setting, err := a.store.GetAnalyticsSetting(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	today, err := a.analyticsToday(r)
	if err != nil {
		failure(w, err)
		return
	}
	period := analyticsPeriod{from: today - 6, to: today}
	days, totals, err := a.analyticsDays(r, period)
	if err != nil {
		failure(w, err)
		return
	}
	_, previous, err := a.analyticsDays(r, period.previous())
	if err != nil {
		failure(w, err)
		return
	}
	top, _, err := a.store.AnalyticsArticles(r.Context(), a.siteID, period.from, period.to, "", 3, 0)
	if err != nil {
		failure(w, err)
		return
	}
	type day struct {
		Date  string `json:"date"`
		Views int64  `json:"views"`
	}
	series := make([]day, len(days))
	for i, entry := range days {
		series[i] = day{entry.Date, entry.Views}
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": setting.Enabled, "from": analyticsDate(period.from), "to": analyticsDate(period.to),
		"views": totals.Views, "previous_views": previous.Views, "listing_views": totals.ListingViews, "entrances": totals.Entrances,
		"days": series, "top_articles": nonNil(top)})
}

func nonNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func (a *API) analyticsOverview(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !analyticsReader(w, p) {
		return
	}
	period, today, ok := a.analyticsRange(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	setting, err := a.store.GetAnalyticsSetting(ctx, a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	days, totals, err := a.analyticsDays(r, period)
	if err != nil {
		failure(w, err)
		return
	}
	before := period.previous()
	var previous analyticsTotalsJSON
	if oldest := today - storage.AnalyticsRetentionDays + 1; before.to >= oldest {
		before.from = max(before.from, oldest)
		if _, previous, err = a.analyticsDays(r, before); err != nil {
			failure(w, err)
			return
		}
	}
	articles, _, err := a.store.AnalyticsArticles(ctx, a.siteID, period.from, period.to, "", 5, 0)
	if err != nil {
		failure(w, err)
		return
	}
	referrers, _, err := a.store.AnalyticsReferrers(ctx, a.siteID, period.from, period.to, 5, 0)
	if err != nil {
		failure(w, err)
		return
	}
	searches, err := a.store.AnalyticsSearches(ctx, a.siteID, period.from, period.to, false, 5, 0)
	if err != nil {
		failure(w, err)
		return
	}
	listings, _, err := a.store.AnalyticsListings(ctx, a.siteID, period.from, period.to, 5, 0)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": setting.Enabled, "not_found_monitor": setting.NotFoundMonitor,
		"from": analyticsDate(period.from), "to": analyticsDate(period.to),
		"previous_from": analyticsDate(before.from), "previous_to": analyticsDate(before.to),
		"totals": totals, "previous": previous, "days": days,
		"top_articles": nonNil(articles), "top_referrers": categorized(referrers), "top_searches": searches.Items,
		"top_listings": nonNil(listings),
		"hidden_terms": searches.HiddenTerms, "hidden_searches": searches.HiddenSearches,
		"retention": map[string]int{"days": storage.AnalyticsRetentionDays, "search_days": storage.AnalyticsSearchRetentionDays,
			"not_found_days": 30, "term_threshold": storage.AnalyticsTermThreshold},
	})
}

func (a *API) analyticsArticles(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !analyticsReader(w, p) {
		return
	}
	period, _, ok := a.analyticsRange(w, r)
	if !ok {
		return
	}
	locale := r.URL.Query().Get("locale")
	if locale != "" {
		if canonical, err := storage.CanonicalLocale(locale); err != nil || canonical != locale {
			problem(w, http.StatusUnprocessableEntity, "invalid-locale", "Choose a language from the list.")
			return
		}
	}
	page, perPage := analyticsPage(r, 20)
	items, total, err := a.store.AnalyticsArticles(r.Context(), a.siteID, period.from, period.to, locale, perPage, (page-1)*perPage)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": analyticsDate(period.from), "to": analyticsDate(period.to),
		"page": page, "per_page": perPage, "total": total, "items": nonNil(items)})
}

func (a *API) analyticsArticle(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !analyticsReader(w, p) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failure(w, storage.ErrNotFound)
		return
	}
	period, today, ok := a.analyticsRange(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	items, err := a.store.AnalyticsArticleGroup(ctx, a.siteID, id)
	if err != nil {
		failure(w, err)
		return
	}
	ids := make([]uuid.UUID, len(items))
	position := make(map[uuid.UUID]int, len(items))
	for i, item := range items {
		ids[i], position[item.ContentID] = item.ContentID, i
	}
	daily, err := a.store.AnalyticsArticleDays(ctx, a.siteID, ids, period.from, period.to)
	if err != nil {
		failure(w, err)
		return
	}
	type day struct {
		Date   string  `json:"date"`
		Views  int64   `json:"views"`
		ByItem []int64 `json:"by_item"`
	}
	days := make([]day, period.days())
	for i := range days {
		days[i] = day{Date: analyticsDate(period.from + int64(i)), ByItem: make([]int64, len(items))}
	}
	for _, entry := range daily {
		slot, index := &days[entry.Day-period.from], position[entry.ContentID]
		slot.Views += entry.Views
		slot.ByItem[index] += entry.Views
		items[index].Views += entry.Views
	}
	var previousViews int64
	if before := period.previous(); before.to >= today-storage.AnalyticsRetentionDays+1 {
		before.from = max(before.from, today-storage.AnalyticsRetentionDays+1)
		earlier, err := a.store.AnalyticsArticleDays(ctx, a.siteID, ids, before.from, before.to)
		if err != nil {
			failure(w, err)
			return
		}
		for _, entry := range earlier {
			previousViews += entry.Views
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"content_id": id, "from": analyticsDate(period.from), "to": analyticsDate(period.to),
		"items": items, "days": days, "previous_views": previousViews})
}

func (a *API) analyticsReferrers(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !analyticsReader(w, p) {
		return
	}
	period, _, ok := a.analyticsRange(w, r)
	if !ok {
		return
	}
	page, perPage := analyticsPage(r, 50)
	items, total, err := a.store.AnalyticsReferrers(r.Context(), a.siteID, period.from, period.to, perPage, (page-1)*perPage)
	if err != nil {
		failure(w, err)
		return
	}
	stored, err := a.store.AnalyticsDays(r.Context(), a.siteID, period.from, period.to)
	if err != nil {
		failure(w, err)
		return
	}
	var totals storage.AnalyticsTotals
	for _, day := range stored {
		totals = totals.Add(day.AnalyticsTotals)
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": analyticsDate(period.from), "to": analyticsDate(period.to),
		"page": page, "per_page": perPage, "total": total, "items": categorized(items), "totals": totals,
		"categories": map[string]int64{"search": totals.SearchViews, "social": totals.SocialViews, "direct": totals.DirectViews,
			"other": totals.ReferredViews - totals.SearchViews - totals.SocialViews}, "entrances": totals.Entrances()})
}

// categorizedReferrer is a referrer host with its category: search, social or other.
type categorizedReferrer struct {
	storage.AnalyticsReferrerCount
	Category string `json:"category"`
}

func categorized(items []storage.AnalyticsReferrerCount) []categorizedReferrer {
	result := make([]categorizedReferrer, len(items))
	for i, item := range items {
		result[i] = categorizedReferrer{item, analytics.ReferrerCategory(item.Host)}
	}
	return result
}

// analyticsListings ranks listing pages (home pages, archives, the posts page,
// type and term archives) by views in the range.
func (a *API) analyticsListings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !analyticsReader(w, p) {
		return
	}
	period, _, ok := a.analyticsRange(w, r)
	if !ok {
		return
	}
	page, perPage := analyticsPage(r, 50)
	items, total, err := a.store.AnalyticsListings(r.Context(), a.siteID, period.from, period.to, perPage, (page-1)*perPage)
	if err != nil {
		failure(w, err)
		return
	}
	stored, err := a.store.AnalyticsDays(r.Context(), a.siteID, period.from, period.to)
	if err != nil {
		failure(w, err)
		return
	}
	var views int64
	for _, day := range stored {
		views += day.ListingViews
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": analyticsDate(period.from), "to": analyticsDate(period.to),
		"page": page, "per_page": perPage, "total": total, "items": nonNil(items), "listing_views": views})
}

func (a *API) analyticsSearches(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !analyticsReader(w, p) {
		return
	}
	period, _, ok := a.analyticsRange(w, r)
	if !ok {
		return
	}
	page, perPage := analyticsPage(r, 50)
	report, err := a.store.AnalyticsSearches(r.Context(), a.siteID, period.from, period.to, r.URL.Query().Get("sort") == "empty", perPage, (page-1)*perPage)
	if err != nil {
		failure(w, err)
		return
	}
	stored, err := a.store.AnalyticsDays(r.Context(), a.siteID, period.from, period.to)
	if err != nil {
		failure(w, err)
		return
	}
	var totals storage.AnalyticsTotals
	for _, day := range stored {
		totals = totals.Add(day.AnalyticsTotals)
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": analyticsDate(period.from), "to": analyticsDate(period.to),
		"page": page, "per_page": perPage, "total": report.Total, "items": report.Items, "hidden_terms": report.HiddenTerms,
		"hidden_searches": report.HiddenSearches, "searches": totals.Searches, "empty_searches": totals.EmptySearches,
		"other_searches": totals.OtherSearches, "threshold": storage.AnalyticsTermThreshold,
		"search_days": storage.AnalyticsSearchRetentionDays})
}

func (a *API) analyticsNotFound(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !analyticsReader(w, p) {
		return
	}
	setting, err := a.store.GetAnalyticsSetting(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	today, err := a.analyticsToday(r)
	if err != nil {
		failure(w, err)
		return
	}
	period := analyticsPeriod{from: today - 29, to: today}
	missing, err := a.store.AnalyticsNotFoundDays(r.Context(), a.siteID, a.hostID, period.from, period.to)
	if err != nil {
		failure(w, err)
		return
	}
	items, err := a.store.NotFoundReport(r.Context(), a.siteID, a.hostID, 100)
	if err != nil {
		failure(w, err)
		return
	}
	type day struct {
		Date string `json:"date"`
		Hits int64  `json:"hits"`
	}
	days := make([]day, 0, period.days())
	var total int64
	for d := period.from; d <= period.to; d++ {
		days = append(days, day{analyticsDate(d), missing[d]})
		total += missing[d]
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": setting.NotFoundMonitor, "from": analyticsDate(period.from), "to": analyticsDate(period.to),
		"total": total, "days": days, "items": nonNil(items), "can_redirect": p.Allows(access.Operate, "", uuid.Nil)})
}

func (a *API) analyticsSettings(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !p.Allows(access.Operate, "", uuid.Nil) {
		problem(w, http.StatusForbidden, "forbidden", "Statistics settings require a site-wide operator grant.")
		return
	}
	ctx := r.Context()
	if r.Method != http.MethodPut {
		setting, err := a.store.GetAnalyticsSetting(ctx, a.siteID)
		if err != nil {
			failure(w, err)
			return
		}
		w.Header().Set("ETag", versionTag(setting.Version))
		writeJSON(w, http.StatusOK, setting)
		return
	}
	expected, ok := requiredVersion(w, r, 0, "statistics settings")
	if !ok {
		return
	}
	var input struct {
		Enabled         *bool `json:"enabled"`
		NotFoundMonitor *bool `json:"not_found_monitor"`
	}
	if !decode(w, r, &input, 1<<10) {
		return
	}
	if input.Enabled == nil || input.NotFoundMonitor == nil {
		problem(w, http.StatusUnprocessableEntity, "enabled", "Choose whether to collect statistics and whether to run the 404 monitor.")
		return
	}
	setting, err := a.store.SetAnalyticsSetting(ctx, a.siteID, expected, storage.AnalyticsSetting{Enabled: *input.Enabled, NotFoundMonitor: *input.NotFoundMonitor})
	if errors.Is(err, storage.ErrConflict) {
		if current, readErr := a.store.GetAnalyticsSetting(ctx, a.siteID); readErr == nil {
			w.Header().Set("ETag", versionTag(current.Version))
		}
		problem(w, http.StatusConflict, "stale", "Statistics settings have changed. Reload them before saving again.")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(setting.Version))
	writeJSON(w, http.StatusOK, setting)
}

func (a *API) analyticsExportCSV(w http.ResponseWriter, r *http.Request, p access.Principal) {
	if !analyticsReader(w, p) {
		return
	}
	period, _, ok := a.analyticsRange(w, r)
	if !ok {
		return
	}
	report := r.URL.Query().Get("report")
	switch report {
	case "days", "articles", "listings", "referrers", "searches":
	default:
		problem(w, http.StatusUnprocessableEntity, "report", "Choose the days, articles, listings, referrers or searches report.")
		return
	}
	if !a.analyticsExport.CompareAndSwap(false, true) {
		w.Header().Set("Retry-After", "1")
		problem(w, http.StatusServiceUnavailable, "export-busy", "A statistics download is already in progress. Try again shortly.")
		return
	}
	defer a.analyticsExport.Store(false)

	// Finish the export before sending headers, as the 404 report does: a
	// failure returns a problem response and a slow client holds no rows.
	file, err := os.CreateTemp("", "pressprout-analytics-*.csv")
	if err != nil {
		failure(w, err)
		return
	}
	if err := os.Remove(file.Name()); err != nil {
		defer os.Remove(file.Name())
	}
	defer file.Close()
	rows := csv.NewWriter(file)
	rows.UseCRLF = true
	err = a.writeAnalyticsCSV(r, rows, report, period)
	rows.Flush()
	if err == nil {
		err = rows.Error()
	}
	if err != nil {
		failure(w, err)
		return
	}
	size, err := file.Seek(0, io.SeekCurrent)
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		failure(w, err)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	name := "pressprout-analytics-" + report + "-" + analyticsDate(period.from) + "-" + analyticsDate(period.to) + ".csv"
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, file)
	}
}

func (a *API) writeAnalyticsCSV(r *http.Request, rows *csv.Writer, report string, period analyticsPeriod) error {
	ctx := r.Context()
	number := func(value int64) string { return strconv.FormatInt(value, 10) }
	switch report {
	case "days":
		days, _, err := a.analyticsDays(r, period)
		if err != nil {
			return err
		}
		if err := rows.Write([]string{"date", "views", "listing_views", "entrances", "views_from_other_sites", "views_from_search_engines",
			"views_from_social_networks", "direct_views", "internal_views", "searches", "searches_without_results", "bot_requests_filtered", "not_found"}); err != nil {
			return err
		}
		for _, day := range days {
			if err := rows.Write([]string{day.Date, number(day.Views), number(day.ListingViews), number(day.Entrances), number(day.ReferredViews),
				number(day.SearchViews), number(day.SocialViews), number(day.DirectViews), number(day.InternalViews),
				number(day.Searches), number(day.EmptySearches), number(day.BotRequests), number(day.NotFound)}); err != nil {
				return err
			}
		}
		return nil
	case "articles":
		if err := rows.Write([]string{"date", "content_id", "locale", "title", "path", "views"}); err != nil {
			return err
		}
		return a.store.VisitAnalyticsArticleDays(ctx, a.siteID, period.from, period.to, func(row storage.AnalyticsArticleDayRow) error {
			return rows.Write([]string{analyticsDate(row.Day), row.ContentID.String(), row.Locale, csvText(row.Title), csvText(row.Path), number(row.Views)})
		})
	case "listings":
		if err := rows.Write([]string{"date", "listing", "reference", "locale", "views"}); err != nil {
			return err
		}
		return a.store.VisitAnalyticsListingDays(ctx, a.siteID, period.from, period.to, func(row storage.AnalyticsListingDayRow) error {
			return rows.Write([]string{analyticsDate(row.Day), row.Kind, csvText(row.Ref), row.Locale, number(row.Views)})
		})
	case "referrers":
		if err := rows.Write([]string{"date", "referrer_host", "category", "views"}); err != nil {
			return err
		}
		return a.store.VisitAnalyticsReferrerDays(ctx, a.siteID, period.from, period.to, func(row storage.AnalyticsReferrerDayRow) error {
			return rows.Write([]string{analyticsDate(row.Day), row.Host, analytics.ReferrerCategory(row.Host), number(row.Views)})
		})
	default:
		searches, err := a.store.AnalyticsSearches(ctx, a.siteID, period.from, period.to, false, 0, 0)
		if err != nil {
			return err
		}
		if err := rows.Write([]string{"locale", "term", "searches", "searches_without_results"}); err != nil {
			return err
		}
		for _, item := range searches.Items {
			if err := rows.Write([]string{item.Locale, csvText(item.Term), number(item.Searches), number(item.Empty)}); err != nil {
				return err
			}
		}
		return nil
	}
}
