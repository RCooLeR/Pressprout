// Package diagnosticsservice shares bounded native operational reports.
package diagnosticsservice

import (
	"net/url"
	"pressprout/internal/httpserver"
	"pressprout/internal/storage"
)

// CrawlerReadinessConfig reports this process's public reading configuration.
// A nil Config.CrawlerReadiness means the host has not reported this information;
// it must not be interpreted as disabled. SelectedPaths are configuration only,
// not claims that the routes are currently anonymously readable or indexable.
type CrawlerReadinessConfig struct {
	PublicContentAPI bool
	LLMSTXT          bool
	SelectedPaths    []string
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
	if err := httpserver.ValidateAgentDiscovery(config.LLMSTXT, config.PublicContentAPI, config.SelectedPaths); err != nil {
		return CrawlerReadinessReport{}, err
	}
	runtime := &CrawlerReadinessRuntime{
		PublicContentAPI: config.PublicContentAPI,
		PublicAPIPath:    httpserver.ContentAPIPath,
		LLMSTXT:          config.LLMSTXT,
		ConfiguredRoutes: []ConfiguredCrawlerRoute{},
	}
	if config.PublicContentAPI {
		runtime.SchemaURL = link(httpserver.ContentAPIPath + "/openapi.json")
	}
	if config.LLMSTXT {
		runtime.LLMSTXTURL = link(httpserver.AgentDiscoveryPath)
	}
	for _, selected := range config.SelectedPaths {
		path, _ := storage.NormalizeArticleRedirectPath(selected)
		route := ConfiguredCrawlerRoute{Path: path, HTMLURL: link(path)}
		if config.PublicContentAPI {
			target := origin.ResolveReference(&url.URL{Path: httpserver.ContentAPIPath + "/content/resolve"})
			target.RawQuery = url.Values{"path": {(&url.URL{Path: path}).EscapedPath()}, "format": {"markdown"}}.Encode()
			route.MarkdownURL = target.String()
		}
		runtime.ConfiguredRoutes = append(runtime.ConfiguredRoutes, route)
	}
	result.Runtime = runtime
	return result, nil
}
