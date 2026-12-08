// Package diagnosticsservice shares bounded native operational reports.
package diagnosticsservice

import (
	"net/url"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// CrawlerReadinessConfig reports this process's public reading configuration.
// A nil Config.CrawlerReadiness means the host has not reported this information;
// it must not be interpreted as disabled. SelectedPaths are configuration only,
// not claims that the routes are currently anonymously readable or indexable.
type CrawlerReadinessConfig struct {
	SelectedPaths []string
}

type ConfiguredCrawlerRoute struct {
	Path        string `json:"path"`
	HTMLURL     string `json:"html_url"`
	MarkdownURL string `json:"markdown_url,omitempty"`
}

type CrawlerReadinessRuntime struct {
	PublicContentAPI bool                     `json:"public_content_api"`
	PublicAPIPath    string                   `json:"public_api_path"`
	SchemaURL        string                   `json:"schema_url,omitempty"`
	LLMSTXT          bool                     `json:"llms_txt"`
	LLMSTXTURL       string                   `json:"llms_txt_url,omitempty"`
	ConfiguredRoutes []ConfiguredCrawlerRoute `json:"configured_routes"`
}

type CrawlerReadinessReport struct {
	PublicOrigin string                   `json:"public_origin"`
	RobotsURL    string                   `json:"robots_url"`
	SitemapURL   string                   `json:"sitemap_url"`
	Runtime      *CrawlerReadinessRuntime `json:"runtime"`
}

// PrepareCrawlerReadiness snapshots only bounded nonsecret runtime facts. It
// performs no HTTP requests or publication lookups and retains no caller slice.
func PrepareCrawlerReadiness(config *CrawlerReadinessConfig, origin *url.URL) (CrawlerReadinessReport, error) {
	if origin == nil || origin.Host == "" || (origin.Scheme != "http" && origin.Scheme != "https") {
		return CrawlerReadinessReport{}, storage.ErrInvalid
	}
	// Report only origin authority, even if a custom host accidentally supplies
	// user information or unrelated path/query configuration in its URL.
	origin = &url.URL{Scheme: origin.Scheme, Host: origin.Host}
	link := func(path string) string { return origin.ResolveReference(&url.URL{Path: path}).String() }
	result := CrawlerReadinessReport{
		PublicOrigin: origin.String(),
		RobotsURL:    link("/robots.txt"),
		SitemapURL:   link("/sitemap.xml"),
	}
	if config == nil {
		return result, nil
	}
	if err := httpserver.ValidateAgentDiscovery(config.SelectedPaths); err != nil {
		return CrawlerReadinessReport{}, err
	}
	// The report assumes the headless-api module is on; ForHeadlessAPI removes
	// its links at read time while the module is off.
	runtime := &CrawlerReadinessRuntime{
		PublicContentAPI: true,
		PublicAPIPath:    httpserver.ContentAPIPath,
		LLMSTXT:          true,
		SchemaURL:        link(httpserver.ContentAPIPath + "/openapi.json"),
		LLMSTXTURL:       link(httpserver.AgentDiscoveryPath),
		ConfiguredRoutes: []ConfiguredCrawlerRoute{},
	}
	for _, selected := range config.SelectedPaths {
		path, _ := storage.NormalizeArticleRedirectPath(selected)
		target := origin.ResolveReference(&url.URL{Path: httpserver.ContentAPIPath + "/content/resolve"})
		target.RawQuery = url.Values{"path": {(&url.URL{Path: path}).EscapedPath()}, "format": {"markdown"}}.Encode()
		runtime.ConfiguredRoutes = append(runtime.ConfiguredRoutes, ConfiguredCrawlerRoute{Path: path, HTMLURL: link(path), MarkdownURL: target.String()})
	}
	result.Runtime = runtime
	return result, nil
}

// ForHeadlessAPI returns a copy of the report for the headless-api module's
// current state: while it is off the public API and /llms.txt links go.
func (r CrawlerReadinessReport) ForHeadlessAPI(on bool) CrawlerReadinessReport {
	if r.Runtime == nil {
		return r
	}
	runtime := *r.Runtime
	runtime.ConfiguredRoutes = append([]ConfiguredCrawlerRoute{}, runtime.ConfiguredRoutes...)
	if !on {
		runtime.PublicContentAPI, runtime.LLMSTXT, runtime.SchemaURL, runtime.LLMSTXTURL = false, false, "", ""
		for i := range runtime.ConfiguredRoutes {
			runtime.ConfiguredRoutes[i].MarkdownURL = ""
		}
	}
	r.Runtime = &runtime
	return r
}
