package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/access"
)

func TestCrawlerReadinessRuntimeProjection(t *testing.T) {
	origin, _ := url.Parse("https://public.example:8443")
	unknown, err := prepareCrawlerReadiness(nil, origin)
	if err != nil || unknown.Runtime != nil {
		t.Fatalf("unknown report: %+v %v", unknown, err)
	}
	raw, _ := json.Marshal(unknown)
	if !strings.Contains(string(raw), `"runtime":null`) {
		t.Fatal("unknown configuration was inferred disabled")
	}
	disabled, err := prepareCrawlerReadiness(&CrawlerReadinessConfig{}, origin)
	if err != nil || disabled.Runtime == nil || disabled.Runtime.PublicContentAPI || disabled.Runtime.LLMSTXT || disabled.Runtime.SchemaURL != "" || disabled.Runtime.LLMSTXTURL != "" || disabled.Runtime.ConfiguredRoutes == nil {
		t.Fatalf("disabled report: %+v %v", disabled, err)
	}
	paths := []string{"/uk/Україна", "/ar/العربية", "/spaced%20path", "/alias"}
	config := &CrawlerReadinessConfig{PublicContentAPI: true, LLMSTXT: true, SelectedPaths: paths}
	report, err := prepareCrawlerReadiness(config, origin)
	if err != nil {
		t.Fatal(err)
	}
	paths[0] = "/changed"
	if report.Runtime.ConfiguredRoutes[0].Path != "/uk/Україна" || report.Runtime.SchemaURL != "https://public.example:8443/_pressprout/api/v1/openapi.json" || report.Runtime.LLMSTXTURL != "https://public.example:8443/llms.txt" {
		t.Fatalf("runtime report: %+v", report)
	}
	for _, route := range report.Runtime.ConfiguredRoutes {
		html, err := url.Parse(route.HTMLURL)
		if err != nil {
			t.Fatal(err)
		}
		markdown, err := url.Parse(route.MarkdownURL)
		if err != nil {
			t.Fatal(err)
		}
		if html.Host != origin.Host || markdown.Host != origin.Host || markdown.Query().Get("path") != html.EscapedPath() || markdown.Query().Get("format") != "markdown" {
			t.Fatalf("incorrect canonical query encoding: %+v", route)
		}
	}
	if report.Runtime.ConfiguredRoutes[3].Path != "/alias" {
		t.Fatal("configuration was replaced with an eligibility claim")
	}
	unsafe, _ := url.Parse("https://user:SECRET@public.example/private-config?token=SECRET#SECRET")
	sanitized, err := prepareCrawlerReadiness(config, unsafe)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(sanitized)
	if strings.Contains(string(raw), "SECRET") || strings.Contains(string(raw), "private-config") || sanitized.PublicOrigin != "https://public.example" {
		t.Fatal("custom host configuration escaped the explicit origin projection")
	}
	maximum := &CrawlerReadinessConfig{PublicContentAPI: true, LLMSTXT: true}
	for i := 0; i < 32; i++ {
		maximum.SelectedPaths = append(maximum.SelectedPaths, fmt.Sprintf("/selected-%d", i))
	}
	bounded, err := prepareCrawlerReadiness(maximum, origin)
	if err != nil || len(bounded.Runtime.ConfiguredRoutes) != 32 {
		t.Fatalf("maximum route selection: %+v %v", bounded, err)
	}
	for _, config := range []*CrawlerReadinessConfig{
		{LLMSTXT: true}, {PublicContentAPI: true, SelectedPaths: []string{"/guide"}}, {PublicContentAPI: true, LLMSTXT: true, SelectedPaths: []string{"https://private.test/secret"}},
		{PublicContentAPI: true, LLMSTXT: true, SelectedPaths: []string{"/a", "/a/"}}, {PublicContentAPI: true, LLMSTXT: true, SelectedPaths: make([]string, 33)},
	} {
		if _, err := prepareCrawlerReadiness(config, origin); err == nil {
			t.Fatalf("accepted invalid runtime config %+v", config)
		}
	}
}

func TestCrawlerReadinessScopeAndQuery(t *testing.T) {
	origin, _ := url.Parse("https://public.example")
	report, err := prepareCrawlerReadiness(nil, origin)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{crawlerReadinessInfo: report}
	principal := access.Principal{SiteID: uuid.New(), UserID: uuid.New(), Role: access.Admin}
	for _, test := range []struct {
		locale string
		item   uuid.UUID
		role   access.Role
		query  string
		want   int
	}{
		{role: access.Admin, want: 200}, {role: access.Admin, locale: "uk", want: 403}, {role: access.Admin, item: uuid.New(), want: 403},
		{role: access.Editor, want: 403}, {role: access.Publisher, want: 403}, {role: access.Admin, query: "?probe=yes", want: 400}, {role: access.Admin, query: "?", want: 400},
	} {
		p := principal
		p.Locale = test.locale
		p.ContentID = test.item
		p.Role = test.role
		w := httptest.NewRecorder()
		api.crawlerReadiness(w, httptest.NewRequest("GET", "https://desk.example/api/v1/site/crawler-readiness"+test.query, nil), p)
		if w.Code != test.want {
			t.Fatalf("scope %+v: %d %s", test, w.Code, w.Body)
		}
	}
}
