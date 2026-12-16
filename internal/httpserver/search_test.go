package httpserver

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type searchFixture struct {
	collectionFixture
	search func(storage.ArchiveQuery, string) ([]storage.PublishedItem, error)
}

func (f searchFixture) SearchPublishedPage(_ context.Context, query storage.ArchiveQuery, text string, _ bool) ([]storage.PublishedItem, bool, error) {
	items, err := f.search(query, text)
	return items, false, err
}

type profiledSearchFixture struct {
	searchFixture
	profile func(uuid.UUID, uuid.UUID, string) storage.SiteProfile
}

func (f profiledSearchFixture) PublicSiteProfile(_ context.Context, site, host uuid.UUID, locale string) (storage.SiteProfile, error) {
	return f.profile(site, host, locale), nil
}

func TestPublicSearchSiteProfile(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	reader := profiledSearchFixture{
		searchFixture: searchFixture{search: func(query storage.ArchiveQuery, _ string) ([]storage.PublishedItem, error) {
			t.Fatal("empty search form loaded result rows")
			return nil, nil
		}},
		profile: func(gotSite, gotHost uuid.UUID, locale string) storage.SiteProfile {
			if gotSite != site || gotHost != host {
				t.Fatal("search profiles queried outside the current site and host")
			}
			if locale == "uk" {
				return storage.SiteProfile{SiteTitle: "Місцеве & <видання>", Tagline: "Міські новини"}
			}
			return storage.SiteProfile{}
		},
	}
	handler := newTestPublic(t, site, host, reader)
	uk := publicRequest(handler, http.MethodGet, "/_pressprout/uk/search", nil)
	body := uk.Body.String()
	if uk.Code != http.StatusOK || uk.Header().Get("X-Robots-Tag") != "noindex" || uk.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(body, "<h1>Пошук статей</h1>") || !strings.Contains(body, "Місцеве &amp; &lt;видання&gt;") ||
		!strings.Contains(body, "Міські новини") {
		t.Fatalf("localized search branding or response policy is wrong: %d %s", uk.Code, body)
	}
	en := publicRequest(handler, http.MethodGet, "/_pressprout/en/search", nil)
	if en.Code != http.StatusOK || strings.Contains(en.Body.String(), "Місцеве") || strings.Contains(en.Body.String(), "Міські") {
		t.Fatalf("unconfigured search inherited another locale's branding: %d %s", en.Code, en.Body)
	}
}

type subjectSearchFixture struct {
	collectionFixture
	calls int
}

func (f *subjectSearchFixture) SearchPublishedPage(_ context.Context, q storage.ArchiveQuery, text string, subjectCursor bool) ([]storage.PublishedItem, bool, error) {
	f.calls++
	if text != "що таке SeedOne" || subjectCursor != (q.After != nil) {
		return nil, false, storage.ErrInvalid
	}
	if q.After != nil {
		return nil, true, nil
	}
	return []storage.PublishedItem{
		{ContentID: uuid.New(), Path: "/en/first", PublishedAt: time.Now()},
		{ContentID: uuid.New(), Path: "/en/next", PublishedAt: time.Now().Add(-time.Hour)},
	}, true, nil
}

func TestPublicSearchKeepsDefinitionSubjectAcrossPages(t *testing.T) {
	reader := &subjectSearchFixture{}
	handler := newTestPublic(t, uuid.New(), uuid.New(), reader)
	query := url.Values{"q": {"що таке SeedOne"}, "limit": {"1"}}
	first := publicRequest(handler, http.MethodGet, "/_pressprout/en/search?"+query.Encode(), nil)
	_, suffix, found := strings.Cut(first.Body.String(), `rel="next" href="`)
	href, _, _ := strings.Cut(suffix, `"`)
	next, err := url.Parse(html.UnescapeString(href))
	if first.Code != 200 || !found || err != nil || next.Query().Get("q") != query.Get("q") ||
		!strings.HasPrefix(next.Query().Get("after"), subjectCursorPrefix) {
		t.Fatal("search continuation lost the subject mode or original query")
	}
	last := publicRequest(handler, http.MethodGet, next.RequestURI(), nil)
	if last.Code != 200 || reader.calls != 2 || strings.Contains(last.Body.String(), `rel="next"`) {
		t.Fatal("reader did not follow and exhaust the subject stream")
	}
}

type hybridSearchFixture func(storage.ArchiveQuery, string) ([]storage.PublishedItem, bool, error)

func (f hybridSearchFixture) SearchHybrid(_ context.Context, query storage.ArchiveQuery, text string) ([]storage.PublishedItem, bool, error) {
	return f(query, text)
}

func TestPublicSearchFormResultsAndPagination(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	first := storage.PublishedItem{ContentID: uuid.New(), Title: "<em>Гори</em> & стежки",
		Path: "/uk/гори & стежки", PublishedAt: time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)}
	second := storage.PublishedItem{ContentID: uuid.New(), Title: "Next match", Path: "/uk/next", PublishedAt: first.PublishedAt}
	const original = "  Пошук & «Гори»  "
	const route = "/_pressprout/uk/search"
	calls := 0
	reader := searchFixture{
		collectionFixture: collectionFixture{
			lookupPublicFunc: func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
				t.Fatal("search dispatched to an article")
				return storage.PublicPage{}, storage.ErrNotFound
			},
			list: func(storage.ArchiveQuery) ([]storage.PublishedItem, error) { return nil, nil },
		},
		search: func(query storage.ArchiveQuery, text string) ([]storage.PublishedItem, error) {
			calls++
			if query.SiteID != site || query.HostID != host || query.Locale != "uk" || query.Limit != 2 || text != original {
				t.Fatalf("unexpected public query: %+v, %q", query, text)
			}
			if query.After != nil {
				if query.After.ContentID != first.ContentID || !query.After.PublishedAt.Equal(first.PublishedAt) {
					t.Fatalf("unstable pagination cursor: %+v", query.After)
				}
				return []storage.PublishedItem{second}, nil
			}
			return []storage.PublishedItem{first, second}, nil
		},
	}
	handler := newTestPublic(t, site, host, reader)
	blank := publicRequest(handler, http.MethodGet, route+"?q=++", nil)
	if blank.Code != 200 || calls != 0 || !strings.Contains(blank.Body.String(), `name="q"`) ||
		!strings.Contains(blank.Body.String(), "Пошуковий запит") || strings.Contains(blank.Body.String(), "статей не знайдено") ||
		strings.Contains(blank.Body.String(), `name="mode"`) {
		t.Fatalf("blank search did not show just the localized form: %d %s", blank.Code, blank.Body.String())
	}
	archive := publicRequest(handler, http.MethodGet, "/_pressprout/uk/archive", nil)
	if archive.Code != 200 || !strings.Contains(archive.Body.String(), route+`">Пошук статей</a>`) {
		t.Fatal("localized archive lacks search discovery")
	}
	target := route + "?" + url.Values{"q": {original}, "limit": {"1"}}.Encode()
	page := publicRequest(handler, http.MethodGet, target, nil)
	body := page.Body.String()
	if page.Code != 200 || page.Header().Get("Content-Language") != "uk" ||
		page.Header().Get("X-Robots-Tag") != "noindex" || page.Header().Get("Cache-Control") != "no-store" ||
		page.Header().Get("Referrer-Policy") != "no-referrer" || page.Header().Get("ETag") != "" ||
		strings.Contains(body, "<em>Гори</em>") || !strings.Contains(body, "&lt;em&gt;Гори&lt;/em&gt; &amp; стежки") ||
		!strings.Contains(body, "/uk/%D0%B3%D0%BE%D1%80%D0%B8%20&amp;%20") || strings.Contains(body, "Next match") {
		t.Fatalf("invalid search response: %d %v %s", page.Code, page.Header(), body)
	}
	_, suffix, found := strings.Cut(body, `rel="next" href="`)
	next, _, _ := strings.Cut(suffix, `"`)
	continuation, err := url.Parse(html.UnescapeString(next))
	if !found || err != nil || continuation.Path != route || continuation.Query().Get("q") != original ||
		continuation.Query().Get("limit") != "1" || continuation.Query().Get("after") == "" {
		t.Fatalf("invalid search link: %q, %v", next, err)
	}
	more := publicRequest(handler, http.MethodGet, continuation.RequestURI(), nil)
	if more.Code != 200 || !strings.Contains(more.Body.String(), "Next match") || strings.Contains(more.Body.String(), `rel="next"`) {
		t.Fatalf("invalid final search page: %d %s", more.Code, more.Body.String())
	}
	head := publicRequest(handler, http.MethodHead, target, nil)
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != page.Header().Get("Content-Length") || calls != 3 {
		t.Fatalf("invalid search HEAD: %d %v, %d database lookups", head.Code, head.Header(), calls)
	}
}

type multilingualSearchFixture struct {
	searchFixture
	languageSearchReader
}

func (multilingualSearchFixture) LanguageLayout(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error) {
	return storage.LanguageLayout{Default: "en", Locales: []string{"en", "uk"}}, nil
}

func TestSearchCorrectionKeepsOptions(t *testing.T) {
	handler := newTestPublic(t, uuid.New(), uuid.New(), multilingualSearchFixture{})
	res := publicRequest(handler, http.MethodGet, "/_pressprout/en/search?q=a+b+c+d+e+f+g+h+i&scope=all&limit=6", nil)
	if res.Code != 400 || !strings.Contains(res.Body.String(), `name="scope" value="all" checked`) ||
		!strings.Contains(res.Body.String(), `name="limit" value="6"`) {
		t.Fatalf("search controls lost: %s", res.Body.String())
	}
}

func TestPublicSearchRejectsInvalidQueryWithoutStorage(t *testing.T) {
	reader := searchFixture{search: func(storage.ArchiveQuery, string) ([]storage.PublishedItem, error) {
		t.Fatal("invalid search reached the reader")
		return nil, nil
	}}
	handler := newTestPublic(t, uuid.New(), uuid.New(), reader)
	cursor := encodeArchiveCursor(storage.PublishedItem{ContentID: uuid.New(), PublishedAt: time.Now()})
	for _, query := range []string{"", "q=x&q=y", "q=x&%71=y", "q=%FF", "q=%00", "q=%", "q", "q=x&", "q=x;limit=2",
		"q=x&unknown=1", "q=x&mode=unrecognized", "q=x&limit=0", "q=x&limit=51", "q=x&limit=01", "q=x&limit=1&limit=1", "q=x&after=invalid",
		"q=x&after=" + cursor + "&after=" + cursor, "after=" + cursor, "q=" + strings.Repeat("я", 129),
		"q=one+two+three+four+five+six+seven+eight+nine", "q=..."} {
		res := publicRequest(handler, http.MethodGet, "/_pressprout/en/search?"+query, nil)
		if res.Code != 400 {
			t.Errorf("invalid query %q: got %d", query, res.Code)
		}
	}
	for value, hint := range map[string]string{
		"一二三四五六七八九十百千万億兆零天地玄黄宇宙洪荒日月":                                      "Try a shorter phrase",
		"one two three four five six seven eight <nine>":                  "Enter up to eight search words",
		strings.TrimSpace(strings.Repeat(strings.Repeat("я", 17)+" ", 8)): "Shorten your search to 256 bytes or fewer.",
		strings.Repeat("漢", 256):                                          "Shorten your search to 256 bytes or fewer.",
	} {
		res := publicRequest(handler, http.MethodGet, "/_pressprout/en/search?q="+url.QueryEscape(value), nil)
		if res.Code != 400 || !strings.Contains(res.Body.String(), hint) || !strings.Contains(res.Body.String(), `value="`+html.EscapeString(value)+`"`) {
			t.Errorf("rejected query %q missing editable text or correction: %s", value, res.Body.String())
		}
	}
	localized := publicRequest(handler, http.MethodGet, "/_pressprout/uk/search?q=x&q=y", nil)
	if localized.Code != 400 || !strings.Contains(localized.Body.String(), "Уведіть до восьми пошукових слів") ||
		!strings.Contains(localized.Body.String(), `role="search"`) {
		t.Fatal("invalid search did not keep the localized form")
	}
}

func TestPublicSearchAlternateEdition(t *testing.T) {
	const original = "  Пошук & «SeedOne»  "
	for _, scenario := range []struct {
		from, to, label string
	}{
		{"uk", "en", "Шукати мовою: англійська"},
		{"en", "uk", "Search in Ukrainian"},
		{"en", "fr-CA", "Search in Canadian French"},
	} {
		t.Run(scenario.from+"-"+scenario.to, func(t *testing.T) {
			site, host := uuid.New(), uuid.New()
			var locales []string
			reader := searchFixture{search: func(q storage.ArchiveQuery, text string) ([]storage.PublishedItem, error) {
				locales = append(locales, q.Locale)
				if q.SiteID != site || q.HostID != host || q.Limit != 4 || q.After != nil || text != original {
					t.Fatalf("unexpected query scope: %+v %q", q, text)
				}
				if q.Locale == scenario.to {
					return []storage.PublishedItem{{Title: "Alternate result", Path: "/" + scenario.to + "/match"}}, nil
				}
				return nil, nil
			}}
			handler := newAlternateSearchTestHandler(t, site, host, reader, scenario.to)
			query := url.Values{"q": {original}, "limit": {"3"}, "mode": {"hybrid"}}
			first := publicRequest(handler, http.MethodGet, "/_pressprout/"+scenario.from+"/search?"+query.Encode(), nil)
			_, rest, found := strings.Cut(first.Body.String(), `<a hreflang="`+scenario.to+`" href="`)
			raw, suffix, _ := strings.Cut(rest, `"`)
			target, err := url.Parse(html.UnescapeString(raw))
			if first.Code != http.StatusOK || !found || err != nil || target.Scheme != "https" ||
				target.Host != "public.example:8443" || target.Path != "/_pressprout/"+scenario.to+"/search" ||
				target.RawQuery != query.Encode() || !strings.HasPrefix(suffix, ">"+scenario.label+"</a>") ||
				len(locales) != 1 || locales[0] != scenario.from {
				t.Fatalf("empty first page had wrong alternate or dispatched another search: %d, %q, %v", first.Code, raw, locales)
			}
			followed := publicRequest(handler, http.MethodGet, target.RequestURI(), nil)
			if followed.Code != http.StatusOK || followed.Header().Get("Content-Language") != scenario.to ||
				!strings.Contains(followed.Body.String(), "Alternate result") || strings.Contains(followed.Body.String(), `hreflang="`) ||
				len(locales) != 2 || locales[1] != scenario.to {
				t.Fatalf("following the link did not issue just the target locale search: %d, %v", followed.Code, locales)
			}
		})
	}
}

func TestPublicSearchAlternateEditionSuppression(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	reader := searchFixture{search: func(query storage.ArchiveQuery, text string) ([]storage.PublishedItem, error) {
		if text == "match" {
			return []storage.PublishedItem{{Title: "Found match", Path: "/uk/match"}}, nil
		}
		return nil, nil
	}}
	alternate := newAlternateSearchTestHandler(t, site, host, reader, "en")
	currentOnly := newAlternateSearchTestHandler(t, site, host, reader, "")
	const route = "/_pressprout/uk/search"
	cursor := encodeArchiveCursor(storage.PublishedItem{ContentID: uuid.New(), PublishedAt: time.Now()})
	for _, test := range []struct {
		name   string
		target string
		status int
	}{
		{"unsubmitted", route, 200},
		{"space only", route + "?q=++", 200},
		{"invalid", route + "?q=x&q=y", 400},
		{"match", route + "?q=match", 200},
		{"empty later page", route + "?q=empty&after=" + cursor, 200},
		{"same locale", "/_pressprout/en/search?q=empty", 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := publicRequest(alternate, http.MethodGet, test.target, nil)
			if req.Code != test.status || strings.Contains(req.Body.String(), `hreflang="`) {
				t.Fatalf("unexpected alternate link: %d %s", req.Code, req.Body.String())
			}
		})
	}
	disabled := publicRequest(currentOnly, http.MethodGet, route+"?q=empty", nil)
	head := publicRequest(alternate, http.MethodHead, route+"?q=empty", nil)
	if disabled.Code != http.StatusOK || strings.Contains(disabled.Body.String(), `hreflang="`) || head.Code != http.StatusOK ||
		head.Body.Len() != 0 || head.Header().Get("Content-Length") != disabled.Header().Get("Content-Length") {
		t.Fatalf("disabled or HEAD response included an alternate link: %d, %d", disabled.Code, head.Code)
	}
	for _, invalid := range []string{"EN", "en-us", " en", "https://other.example"} {
		if _, err := newPublicHandler(site, host, "https://public.example:8443", reader, PublicPageOptions{SearchFallbackLocale: invalid}); err == nil {
			t.Fatalf("accepted noncanonical fallback locale %q", invalid)
		}
	}
}

func newAlternateSearchTestHandler(t *testing.T, site, host uuid.UUID, reader searchFixture, alternate string) http.Handler {
	t.Helper()
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewPublicWithThemes(site, host, "https://public.example:8443", reader,
		func(context.Context) (*rendering.Renderer, error) { return theme, nil }, PublicPageOptions{SearchFallbackLocale: alternate})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func TestBookmarkedHybridSearchAfterDisablingService(t *testing.T) {
	reader := searchFixture{search: func(q storage.ArchiveQuery, text string) ([]storage.PublishedItem, error) {
		if text != "shade" || q.Limit != 2 || q.After != nil {
			t.Fatalf("unexpected fallback query %q %+v", text, q)
		}
		return []storage.PublishedItem{
			{ContentID: uuid.New(), PublishedAt: time.Now(), Title: "Canopy shade", Path: "/en/canopy"},
			{ContentID: uuid.New(), PublishedAt: time.Now().Add(-time.Hour), Title: "Orchard shade", Path: "/en/orchard"},
		}, nil
	}}
	handler := newTestPublic(t, uuid.New(), uuid.New(), reader)
	response := publicRequest(handler, http.MethodGet, "/_pressprout/en/search?mode=hybrid&q=shade&limit=1", nil)
	body := response.Body.String()
	if response.Code != 200 || !strings.Contains(body, "Canopy shade") || strings.Contains(body, "Orchard shade") ||
		!strings.Contains(body, searchFallbackLabel("en")) || !strings.Contains(body, `rel="next"`) || strings.Contains(body, `name="mode"`) {
		t.Fatalf("disabled service lost bookmarked query or normal pagination: %d %s", response.Code, body)
	}
}

func TestPublicHybridSearchOptInAndKeywordPagination(t *testing.T) {
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	for _, cached := range []bool{false, true} {
		name := "uncached"
		if cached {
			name = "cached"
		}
		t.Run(name, func(t *testing.T) {
			site, host := uuid.New(), uuid.New()
			const origin = "https://public.example:8443"
			const route = "/_pressprout/uk-UA/search"
			const query = "  Пошук & «Гори»  "
			older := storage.PublishedItem{ContentID: uuid.New(), Title: "Ranked first", Path: "/uk/older", PublishedAt: time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC)}
			newer := storage.PublishedItem{ContentID: uuid.New(), Title: "Ranked second", Path: "/uk/newer", PublishedAt: older.PublishedAt.Add(time.Hour)}
			extra := storage.PublishedItem{ContentID: uuid.New(), Title: "Outside result limit", Path: "/uk/extra", PublishedAt: older.PublishedAt.Add(-time.Hour)}
			checkQuery := func(q storage.ArchiveQuery, text string, limit int) {
				t.Helper()
				if q.SiteID != site || q.HostID != host || q.Locale != "uk-UA" || q.Limit != limit || text != query {
					t.Fatalf("incorrect public search scope, query or limit: %+v %q", q, text)
				}
			}
			var hybridCalls, keywordCalls int
			degraded := false
			reader := &cachedSearchFixture{searchFixture: searchFixture{
				search: func(q storage.ArchiveQuery, text string) ([]storage.PublishedItem, error) {
					keywordCalls++
					checkQuery(q, text, 3)
					if q.After == nil {
						return []storage.PublishedItem{newer, older, extra}, nil
					}
					if q.After.ContentID != older.ContentID || !q.After.PublishedAt.Equal(older.PublishedAt) {
						t.Fatalf("invalid keyword cursor after opting out: %+v", q.After)
					}
					return []storage.PublishedItem{extra}, nil
				},
			}}
			options := PublicPageOptions{HybridSearch: hybridSearchFixture(func(q storage.ArchiveQuery, text string) ([]storage.PublishedItem, bool, error) {
				hybridCalls++
				checkQuery(q, text, 2)
				if q.After != nil {
					t.Fatal("ranked request used an archive cursor")
				}
				if degraded {
					return []storage.PublishedItem{newer, older}, false, nil
				}
				return []storage.PublishedItem{older, newer, extra}, true, nil
			})}
			current := func(context.Context) (*rendering.Renderer, error) { return theme, nil }
			var handler http.Handler
			var err error
			if cached {
				handler, err = newCachedPublic(site, host, origin, reader, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil },
					PublicCacheOptions{PublicPageOptions: options, CurrentTheme: current})
			} else {
				handler, err = NewPublicWithThemes(site, host, origin, reader, current, options)
			}
			if err != nil {
				t.Fatal(err)
			}
			link := func(markup, anchor string) *url.URL {
				t.Helper()
				_, suffix, found := strings.Cut(markup, anchor)
				href, _, _ := strings.Cut(suffix, `"`)
				decoded, err := url.Parse(html.UnescapeString(href))
				if !found || err != nil || decoded.Path != route {
					t.Fatalf("expected a search link, got %q", href)
				}
				return decoded
			}
			for _, path := range []string{route, "/_pressprout/en/search"} {
				form := publicRequest(handler, http.MethodGet, path, nil)
				if form.Code != 200 || !strings.Contains(form.Body.String(), `name="mode" value="hybrid">`) {
					t.Fatal("ranked search was not discoverable on the empty form")
				}
				if strings.HasSuffix(path, "/en/search") && !strings.Contains(form.Body.String(), "Rank results by relevance") {
					t.Fatal("missing English search mode label")
				}
			}
			values := url.Values{"q": {query}, "mode": {"hybrid"}, "limit": {"2"}}
			ranked := route + "?" + values.Encode()
			for _, invalid := range []string{ranked + "&after=" + encodeArchiveCursor(older), ranked + "&mode=hybrid",
				route + "?q=search&mode=keyword", route + "?q=%FF&mode=hybrid", route + "?mode=hybrid&q=" + strings.Repeat("я", 129)} {
				if res := publicRequest(handler, http.MethodGet, invalid, nil); res.Code != 400 {
					t.Fatalf("invalid ranked search returned %d", res.Code)
				}
			}
			head := publicRequest(handler, http.MethodHead, ranked, nil)
			if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != "" || hybridCalls != 0 || keywordCalls != 0 {
				t.Fatal("ranked HEAD fetched results or returned an invalid response")
			}
			page := publicRequest(handler, http.MethodGet, ranked, nil)
			body := page.Body.String()
			if page.Code != 200 || page.Header().Get("Content-Language") != "uk-UA" || page.Header().Get("Cache-Control") != "no-store" ||
				page.Header().Get("Referrer-Policy") != "no-referrer" || page.Header().Get("X-Robots-Tag") != "noindex" ||
				!strings.Contains(body, `name="mode" value="hybrid" checked`) || !strings.Contains(body, `name="limit" value="2"`) ||
				!strings.Contains(body, "Упорядкувати результати за релевантністю") || !strings.Contains(body, "Переглянути результати за ключовими словами") ||
				strings.Contains(body, `rel="next"`) || strings.Contains(body, extra.Title) ||
				strings.Index(body, older.Title) == -1 || strings.Index(body, older.Title) >= strings.Index(body, newer.Title) {
				t.Fatalf("unexpected ranked search response: %d %v %s", page.Code, page.Header(), body)
			}
			values.Del("mode")
			keyword := link(body, `<p><a href="`)
			if keyword.RawQuery != values.Encode() {
				t.Fatalf("lost query or limit when leaving ranked search: %s", keyword.RawQuery)
			}
			ordinary := publicRequest(handler, http.MethodGet, keyword.RequestURI(), nil)
			next := link(ordinary.Body.String(), `rel="next" href="`)
			if ordinary.Code != 200 || next.Query().Get("q") != query || next.Query().Get("limit") != "2" || next.Query().Has("mode") ||
				strings.Index(ordinary.Body.String(), newer.Title) >= strings.Index(ordinary.Body.String(), older.Title) {
				t.Fatal("keyword search did not retain its ordering or pagination")
			}
			last := publicRequest(handler, http.MethodGet, next.RequestURI(), nil)
			if last.Code != 200 || !strings.Contains(last.Body.String(), extra.Title) || hybridCalls != 1 || keywordCalls != 2 {
				t.Fatal("search modes dispatched to unexpected readers")
			}
			degraded = true
			fallback := publicRequest(handler, http.MethodGet, ranked, nil)
			markup := fallback.Body.String()
			if fallback.Code != 200 || !strings.Contains(markup, `role="status">Поки пошук за релевантністю недоступний`) ||
				strings.Index(markup, newer.Title) == -1 || strings.Index(markup, newer.Title) >= strings.Index(markup, older.Title) ||
				strings.Contains(markup, `rel="next"`) || link(markup, `<p><a href="`).RawQuery != keyword.RawQuery ||
				hybridCalls != 2 || keywordCalls != 2 {
				t.Fatal("ranked fallback did not render the service's lexical results and an ordinary search link")
			}
		})
	}
}

type cachedSearchFixture struct {
	cachedReaderFixture
	searchFixture
}

func (f cachedSearchFixture) LookupPublicPage(ctx context.Context, site, host uuid.UUID, path string) (storage.PublicPage, error) {
	return f.cachedReaderFixture.LookupPublicPage(ctx, site, host, path)
}

func TestPublicSearchUsesCustomThemeWithoutArticleTracing(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	theme, err := rendering.LoadEntries(map[string]string{
		"search.html": `{{with .Search}}<form method="get" action="{{.Action}}"><input name="q" value="{{.Query}}">
			{{if .HybridAvailable}}<label><input type="checkbox" name="mode" value="hybrid"{{if .Hybrid}} checked{{end}}> {{.HybridLabel}}</label>{{end}}</form>
			{{if .Submitted}}<p>{{.EmptyLabel}}</p>{{end}}{{if .KeywordURL}}<a href="{{.KeywordURL}}">{{.KeywordLabel}}</a>{{end}}
			{{if .AlternateURL}}<a hreflang="{{.AlternateLocale}}" href="{{.AlternateURL}}">{{.AlternateLabel}}</a>{{end}}
			{{if .HybridFallback}}<p role="status">{{.HybridFallback}}</p>{{end}}{{end}}`,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	reader := &cachedSearchFixture{
		searchFixture: searchFixture{search: func(storage.ArchiveQuery, string) ([]storage.PublishedItem, error) { return nil, nil }},
	}
	traces := diagnostics.NewStore(8, time.Minute)
	hybrid := hybridSearchFixture(func(storage.ArchiveQuery, string) ([]storage.PublishedItem, bool, error) { return nil, false, nil })
	handler, err := newCachedPublic(site, host, "https://public.example:8443", reader,
		func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil },
		PublicCacheOptions{PublicPageOptions: PublicPageOptions{TraceStore: traces, HybridSearch: hybrid, SearchFallbackLocale: "uk"}, CurrentTheme: func(context.Context) (*rendering.Renderer, error) { return theme, nil }})
	if err != nil {
		t.Fatal(err)
	}
	result := publicRequest(TraceArchives(site, traces, 1, handler), http.MethodGet,
		"/_pressprout/en/search?q=%22private%3Cterm%3E", nil)
	if result.Code != 200 || !strings.Contains(result.Body.String(), "No articles match your search.") ||
		!strings.Contains(result.Body.String(), `value="&#34;private&lt;term&gt;"`) ||
		!strings.Contains(result.Body.String(), `hreflang="uk" href="https://public.example:8443/_pressprout/uk/search?q=%22private%3Cterm%3E">Search in Ukrainian`) ||
		result.Header().Get("X-Robots-Tag") != "noindex" || len(traces.Latest(site, 8)) != 0 || reader.gates != 0 {
		t.Fatalf("invalid private-query handling: %d %v %s", result.Code, result.Header(), result.Body.String())
	}
	ranked := publicRequest(TraceArchives(site, traces, 1, handler), http.MethodGet,
		"/_pressprout/en/search?mode=hybrid&q=%22private%3Cterm%3E", nil)
	if ranked.Code != 200 || !strings.Contains(ranked.Body.String(), `name="mode" value="hybrid" checked`) ||
		!strings.Contains(ranked.Body.String(), `?q=%22private%3Cterm%3E">Browse keyword results`) ||
		!strings.Contains(ranked.Body.String(), `role="status">Keyword results are shown while ranked search is unavailable.`) ||
		!strings.Contains(ranked.Body.String(), `hreflang="uk" href="https://public.example:8443/_pressprout/uk/search?mode=hybrid&amp;q=%22private%3Cterm%3E">Search in Ukrainian`) ||
		len(traces.Latest(site, 8)) != 0 || reader.gates != 0 {
		t.Fatalf("invalid private ranked-query handling: %d %v %s", ranked.Code, ranked.Header(), ranked.Body.String())
	}
}
