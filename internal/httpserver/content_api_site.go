package httpserver

import (
	"context"
	"net/http"
	"net/url"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type publicSitePresentationReader interface {
	ReadPublicSitePresentation(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicSitePresentation, error)
}

type contentAPISite struct {
	HomepageDetailURL string `json:"homepage_detail_url,omitempty"`
	LatestArticles    bool   `json:"latest_articles"`
	Locale            string `json:"locale"`
	PublicOrigin      string `json:"public_origin"`
	SiteTitle         string `json:"site_title"`
	Tagline           string `json:"tagline"`
	TimeZone          string `json:"time_zone"`
	DateFormat        string `json:"date_format"`
	TimeFormat        string `json:"time_format"`
	WeekStart         int    `json:"week_start"`
}

func (a *ContentAPI) serveSite(ctx context.Context, w http.ResponseWriter, r *http.Request, values url.Values, epoch uuid.UUID) {
	locale := values.Get("locale")
	canonical, err := storage.CanonicalLocale(locale)
	if err != nil || canonical != locale {
		a.problem(w, r, 400)
		return
	}
	reader, ok := a.reader.(publicSitePresentationReader)
	if !ok {
		a.problem(w, r, 404)
		return
	}
	site, err := reader.ReadPublicSitePresentation(ctx, a.site, a.host, locale)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	var detail string
	if site.HomepagePath != "" {
		policy, _ := a.addressPolicy(ctx)
		detail = a.detailURLWithPolicy(policy, site.HomepagePath)
	}
	a.send(w, r, contentAPISite{HomepageDetailURL: detail, LatestArticles: site.LatestArticles, Locale: locale, PublicOrigin: a.origin.String(),
		SiteTitle: site.SiteTitle, Tagline: site.Tagline, TimeZone: site.TimeZone,
		DateFormat: site.DateFormat, TimeFormat: site.TimeFormat, WeekStart: site.WeekStart}, locale, epoch)
}
