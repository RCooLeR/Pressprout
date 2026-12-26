package analyticsservice

import (
	"context"
	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type SummaryDay struct {
	Date  string `json:"date"`
	Views int64  `json:"views"`
}
type Summary struct {
	From          string                          `json:"from"`
	To            string                          `json:"to"`
	Views         int64                           `json:"views"`
	PreviousViews int64                           `json:"previous_views"`
	ListingViews  int64                           `json:"listing_views"`
	Entrances     int64                           `json:"entrances"`
	Days          []SummaryDay                    `json:"days"`
	TopArticles   []storage.AnalyticsArticleTotal `json:"top_articles"`
}

func (s Service) Summary(ctx context.Context, a storage.OperationAuthority) (Result[Summary], error) {
	return prepare(ctx, s, a, "getAnalyticsSummary", func() (Summary, error) {
		today, err := s.today(ctx, a.SiteID)
		if err != nil {
			return Summary{}, err
		}
		p := period{today - 6, today}
		days, totals, err := s.days(ctx, a.SiteID, p, today)
		if err != nil {
			return Summary{}, err
		}
		_, previous, err := s.days(ctx, a.SiteID, p.previous(), today)
		if err != nil {
			return Summary{}, err
		}
		top, _, err := s.Store.AnalyticsArticles(ctx, a.SiteID, p.from, p.to, "", 3, 0)
		if err != nil {
			return Summary{}, err
		}
		series := make([]SummaryDay, len(days))
		for i, day := range days {
			series[i] = SummaryDay{day.Date, day.Views}
		}
		return Summary{date(p.from), date(p.to), totals.Views, previous.Views, totals.ListingViews, totals.Entrances, series, nonNil(top)}, nil
	})
}

type Referrer struct {
	storage.AnalyticsReferrerCount
	Category string `json:"category"`
}

func categorized(values []storage.AnalyticsReferrerCount) []Referrer {
	result := make([]Referrer, len(values))
	for i, value := range values {
		result[i] = Referrer{value, analytics.ReferrerCategory(value.Host)}
	}
	return result
}

type Retention struct {
	SearchFrom    string `json:"search_from"`
	NotFoundFrom  string `json:"not_found_from"`
	Days          int    `json:"days"`
	SearchDays    int    `json:"search_days"`
	NotFoundDays  int    `json:"not_found_days"`
	TermThreshold int    `json:"term_threshold"`
}
type Overview struct {
	ComparisonAvailable bool                            `json:"comparison_available"`
	NotFoundMonitor     bool                            `json:"not_found_monitor"`
	From                string                          `json:"from"`
	To                  string                          `json:"to"`
	PreviousFrom        string                          `json:"previous_from"`
	PreviousTo          string                          `json:"previous_to"`
	Totals              Totals                          `json:"totals"`
	Previous            Totals                          `json:"previous"`
	Days                []Day                           `json:"days"`
	TopArticles         []storage.AnalyticsArticleTotal `json:"top_articles"`
	TopReferrers        []Referrer                      `json:"top_referrers"`
	TopSearches         []storage.AnalyticsSearchCount  `json:"top_searches"`
	TopListings         []storage.AnalyticsListingTotal `json:"top_listings"`
	HiddenTerms         int                             `json:"hidden_terms"`
	HiddenSearches      int64                           `json:"hidden_searches"`
	Retention           Retention                       `json:"retention"`
}

func (s Service) Overview(ctx context.Context, a storage.OperationAuthority, q Query) (Result[Overview], error) {
	return prepare(ctx, s, a, "getAnalyticsOverview", func() (Overview, error) {
		p, today, err := s.dateRange(ctx, a.SiteID, q)
		if err != nil {
			return Overview{}, err
		}
		setting, err := s.Store.GetAnalyticsSetting(ctx, a.SiteID)
		if err != nil {
			return Overview{}, err
		}
		days, totals, err := s.days(ctx, a.SiteID, p, today)
		if err != nil {
			return Overview{}, err
		}
		before := p.previous()
		var previous Totals
		available := before.from >= today-storage.AnalyticsRetentionDays+1
		if available {
			_, previous, err = s.days(ctx, a.SiteID, before, today)
			if err != nil {
				return Overview{}, err
			}
		}
		articles, _, err := s.Store.AnalyticsArticles(ctx, a.SiteID, p.from, p.to, "", 5, 0)
		if err != nil {
			return Overview{}, err
		}
		referrers, _, err := s.Store.AnalyticsReferrers(ctx, a.SiteID, p.from, p.to, 5, 0)
		if err != nil {
			return Overview{}, err
		}
		searches, err := s.searchTerms(ctx, a.SiteID, p.searchTerms(today), false, 5, 0)
		if err != nil {
			return Overview{}, err
		}
		listings, _, err := s.Store.AnalyticsListings(ctx, a.SiteID, p.from, p.to, 5, 0)
		if err != nil {
			return Overview{}, err
		}
		return Overview{available, setting.NotFoundMonitor, date(p.from), date(p.to), date(before.from), date(before.to), totals, previous, days, nonNil(articles), categorized(referrers), searches.Items, nonNil(listings), searches.HiddenTerms, searches.HiddenSearches, Retention{date(today - storage.AnalyticsSearchRetentionDays + 1), date(today - storage.NotFoundRetentionDays + 1), storage.AnalyticsRetentionDays, storage.AnalyticsSearchRetentionDays, storage.NotFoundRetentionDays, storage.AnalyticsTermThreshold}}, nil
	})
}

type Page[T any] struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Page    int    `json:"page"`
	PerPage int    `json:"per_page"`
	Total   int    `json:"total"`
	Items   []T    `json:"items"`
}

func (s Service) Articles(ctx context.Context, a storage.OperationAuthority, q Query) (Result[Page[storage.AnalyticsArticleTotal]], error) {
	return prepare(ctx, s, a, "listAnalyticsArticles", func() (Page[storage.AnalyticsArticleTotal], error) {
		p, _, err := s.dateRange(ctx, a.SiteID, q)
		if err != nil {
			return Page[storage.AnalyticsArticleTotal]{}, err
		}
		if q.Locale != "" {
			locale, err := storage.CanonicalLocale(q.Locale)
			if err != nil || locale != q.Locale {
				return Page[storage.AnalyticsArticleTotal]{}, ErrLocale
			}
		}
		page, size := q.pagination(20)
		items, total, err := s.Store.AnalyticsArticles(ctx, a.SiteID, p.from, p.to, q.Locale, size, (page-1)*size)
		return Page[storage.AnalyticsArticleTotal]{date(p.from), date(p.to), page, size, total, nonNil(items)}, err
	})
}

type ArticleDay struct {
	Date   string  `json:"date"`
	Views  int64   `json:"views"`
	ByItem []int64 `json:"by_item"`
}
type Article struct {
	ComparisonAvailable bool                            `json:"comparison_available"`
	ContentID           uuid.UUID                       `json:"content_id"`
	From                string                          `json:"from"`
	To                  string                          `json:"to"`
	Items               []storage.AnalyticsArticleTotal `json:"items"`
	Days                []ArticleDay                    `json:"days"`
	PreviousViews       int64                           `json:"previous_views"`
}

func (s Service) Article(ctx context.Context, a storage.OperationAuthority, id uuid.UUID, q Query) (Result[Article], error) {
	return prepare(ctx, s, a, "getAnalyticsArticle", func() (Article, error) {
		if id == uuid.Nil {
			return Article{}, storage.ErrNotFound
		}
		p, today, err := s.dateRange(ctx, a.SiteID, q)
		if err != nil {
			return Article{}, err
		}
		items, err := s.Store.AnalyticsArticleGroup(ctx, a.SiteID, id)
		if err != nil {
			return Article{}, err
		}
		if len(items) > MaxTranslationItems {
			return Article{}, storage.ErrInvalid
		}
		ids := make([]uuid.UUID, len(items))
		positions := make(map[uuid.UUID]int, len(items))
		for i, item := range items {
			ids[i] = item.ContentID
			positions[item.ContentID] = i
		}
		daily, err := s.Store.AnalyticsArticleDays(ctx, a.SiteID, ids, p.from, p.to)
		if err != nil {
			return Article{}, err
		}
		days := make([]ArticleDay, p.days())
		for i := range days {
			days[i] = ArticleDay{Date: date(p.from + int64(i)), ByItem: make([]int64, len(items))}
		}
		for _, entry := range daily {
			slot, index := &days[entry.Day-p.from], positions[entry.ContentID]
			slot.Views += entry.Views
			slot.ByItem[index] += entry.Views
			items[index].Views += entry.Views
		}
		var previous int64
		before := p.previous()
		available := before.from >= today-storage.AnalyticsRetentionDays+1
		if available {
			earlier, err := s.Store.AnalyticsArticleDays(ctx, a.SiteID, ids, before.from, before.to)
			if err != nil {
				return Article{}, err
			}
			for _, entry := range earlier {
				previous += entry.Views
			}
		}
		return Article{available, id, date(p.from), date(p.to), items, days, previous}, nil
	})
}

type Referrers struct {
	Page[Referrer]
	Totals     storage.AnalyticsTotals `json:"totals"`
	Categories map[string]int64        `json:"categories"`
	Entrances  int64                   `json:"entrances"`
}

func (s Service) Referrers(ctx context.Context, a storage.OperationAuthority, q Query) (Result[Referrers], error) {
	return prepare(ctx, s, a, "listAnalyticsReferrers", func() (Referrers, error) {
		p, _, err := s.dateRange(ctx, a.SiteID, q)
		if err != nil {
			return Referrers{}, err
		}
		page, size := q.pagination(50)
		items, total, err := s.Store.AnalyticsReferrers(ctx, a.SiteID, p.from, p.to, size, (page-1)*size)
		if err != nil {
			return Referrers{}, err
		}
		stored, err := s.Store.AnalyticsDays(ctx, a.SiteID, p.from, p.to)
		if err != nil {
			return Referrers{}, err
		}
		var totals storage.AnalyticsTotals
		for _, day := range stored {
			totals = totals.Add(day.AnalyticsTotals)
		}
		return Referrers{Page: Page[Referrer]{date(p.from), date(p.to), page, size, total, categorized(items)}, Totals: totals, Categories: map[string]int64{"search": totals.SearchViews, "social": totals.SocialViews, "direct": totals.DirectViews, "other": totals.ReferredViews - totals.SearchViews - totals.SocialViews}, Entrances: totals.Entrances()}, nil
	})
}

type AnnouncementReport struct {
	From  string                        `json:"from"`
	To    string                        `json:"to"`
	Items []storage.AnnouncementHistory `json:"items"`
}

func (s Service) Announcements(ctx context.Context, a storage.EditorialAuthority, q Query) (AnnouncementReport, error) {
	p, _, err := s.dateRange(ctx, a.SiteID, q)
	if err != nil {
		return AnnouncementReport{}, err
	}
	items, err := s.Store.AnalyticsAnnouncements(ctx, a, p.from, p.to)
	if err != nil {
		return AnnouncementReport{}, err
	}
	return AnnouncementReport{From: date(p.from), To: date(p.to), Items: items}, nil
}

type Listings struct {
	Page[storage.AnalyticsListingTotal]
	ListingViews int64 `json:"listing_views"`
}

func (s Service) Listings(ctx context.Context, a storage.OperationAuthority, q Query) (Result[Listings], error) {
	return prepare(ctx, s, a, "listAnalyticsListings", func() (Listings, error) {
		p, _, err := s.dateRange(ctx, a.SiteID, q)
		if err != nil {
			return Listings{}, err
		}
		page, size := q.pagination(50)
		items, total, err := s.Store.AnalyticsListings(ctx, a.SiteID, p.from, p.to, size, (page-1)*size)
		if err != nil {
			return Listings{}, err
		}
		stored, err := s.Store.AnalyticsDays(ctx, a.SiteID, p.from, p.to)
		if err != nil {
			return Listings{}, err
		}
		var views int64
		for _, day := range stored {
			views += day.ListingViews
		}
		return Listings{Page[storage.AnalyticsListingTotal]{date(p.from), date(p.to), page, size, total, nonNil(items)}, views}, nil
	})
}

func (p period) searchTerms(today int64) period {
	p.from = max(p.from, today-storage.AnalyticsSearchRetentionDays+1)
	return p
}

func (s Service) searchTerms(ctx context.Context, site uuid.UUID, p period, emptyFirst bool, limit, offset int) (storage.AnalyticsSearchReport, error) {
	if p.from > p.to {
		return storage.AnalyticsSearchReport{Items: []storage.AnalyticsSearchCount{}}, nil
	}
	return s.Store.AnalyticsSearches(ctx, site, p.from, p.to, emptyFirst, limit, offset)
}

type Searches struct {
	Page[storage.AnalyticsSearchCount]
	HiddenTerms    int    `json:"hidden_terms"`
	HiddenSearches int64  `json:"hidden_searches"`
	Searches       int64  `json:"searches"`
	EmptySearches  int64  `json:"empty_searches"`
	OtherSearches  int64  `json:"other_searches"`
	Threshold      int    `json:"threshold"`
	SearchDays     int    `json:"search_days"`
	SearchFrom     string `json:"search_from"`
}

func (s Service) Searches(ctx context.Context, a storage.OperationAuthority, q Query) (Result[Searches], error) {
	return prepare(ctx, s, a, "listAnalyticsSearches", func() (Searches, error) {
		p, today, err := s.dateRange(ctx, a.SiteID, q)
		if err != nil {
			return Searches{}, err
		}
		page, size := q.pagination(50)
		report, err := s.searchTerms(ctx, a.SiteID, p.searchTerms(today), q.Sort == "empty", size, (page-1)*size)
		if err != nil {
			return Searches{}, err
		}
		stored, err := s.Store.AnalyticsDays(ctx, a.SiteID, p.from, p.to)
		if err != nil {
			return Searches{}, err
		}
		var totals storage.AnalyticsTotals
		for _, day := range stored {
			totals = totals.Add(day.AnalyticsTotals)
		}
		return Searches{Page[storage.AnalyticsSearchCount]{date(p.from), date(p.to), page, size, report.Total, report.Items}, report.HiddenTerms, report.HiddenSearches, totals.Searches, totals.EmptySearches, totals.OtherSearches, storage.AnalyticsTermThreshold, storage.AnalyticsSearchRetentionDays, date(today - storage.AnalyticsSearchRetentionDays + 1)}, nil
	})
}

type MissingDay struct {
	Date string `json:"date"`
	Hits int64  `json:"hits"`
}
type NotFound struct {
	Enabled     bool                  `json:"enabled"`
	From        string                `json:"from"`
	To          string                `json:"to"`
	Total       int64                 `json:"total"`
	Days        []MissingDay          `json:"days"`
	Items       []storage.NotFoundHit `json:"items"`
	CanRedirect bool                  `json:"can_redirect"`
}

func (s Service) NotFound(ctx context.Context, a storage.OperationAuthority) (Result[NotFound], error) {
	result, err := prepare(ctx, s, a, "getAnalyticsNotFound", func() (NotFound, error) {
		setting, err := s.Store.GetAnalyticsSetting(ctx, a.SiteID)
		if err != nil {
			return NotFound{}, err
		}
		today, err := s.today(ctx, a.SiteID)
		if err != nil {
			return NotFound{}, err
		}
		p := period{today - 29, today}
		missing, err := s.Store.AnalyticsNotFoundDays(ctx, a.SiteID, s.HostID, p.from, p.to)
		if err != nil {
			return NotFound{}, err
		}
		items, err := s.Store.NotFoundReport(ctx, a.SiteID, s.HostID, 100)
		if err != nil {
			return NotFound{}, err
		}
		days := make([]MissingDay, 0, p.days())
		var total int64
		for day := p.from; day <= p.to; day++ {
			days = append(days, MissingDay{date(day), missing[day]})
			total += missing[day]
		}
		return NotFound{setting.NotFoundMonitor, date(p.from), date(p.to), total, days, nonNil(items), false}, nil
	})
	if err != nil {
		return Result[NotFound]{}, err
	}
	result.Data.CanRedirect = result.Release.CanEditSEOSession(s.HostID)
	return result, nil
}
