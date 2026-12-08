package httpapi

import (
	"net/http"
	"net/url"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/diagnosticsservice"
)

// CrawlerReadinessConfig preserves the native host configuration contract.
type CrawlerReadinessConfig = diagnosticsservice.CrawlerReadinessConfig
type configuredCrawlerRoute = diagnosticsservice.ConfiguredCrawlerRoute
type crawlerReadinessRuntime = diagnosticsservice.CrawlerReadinessRuntime
type crawlerReadinessResponse = diagnosticsservice.CrawlerReadinessReport

func prepareCrawlerReadiness(config *CrawlerReadinessConfig, origin *url.URL) (crawlerReadinessResponse, error) {
	return diagnosticsservice.PrepareCrawlerReadiness(config, origin)
}
func (a *API) crawlerReadiness(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.nativeDiagnosticRead(w, r, p, "getCrawlerReadiness")
}
