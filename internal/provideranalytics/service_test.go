package provideranalytics

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestProviderDestinations(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	svc := NewService(nil, nil)
	for _, client := range []*http.Client{svc.httpClient(), (&Service{}).httpClient()} {
		tr, ok := client.Transport.(*http.Transport)
		if !ok || tr.Proxy != nil || client.CheckRedirect == nil || client.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
			t.Error("expected a direct public transport with redirects disabled")
		}
	}
	for _, fetch := range []func(context.Context, string, string, string, int) (*ExternalLiveStats, error){
		svc.FetchPlausibleStats, svc.FetchMatomoStats, svc.FetchUmamiStats,
	} {
		for _, host := range []string{"http://stats.example", "https://localhost", "https://10.1.1.2", "https://[::1]", "https://stats.example/internal?x=1"} {
			if _, err := fetch(ctx, "fixture", "site", host, 7); !errors.Is(err, storage.ErrInvalid) {
				t.Errorf("expected invalid provider base for %q", host)
			}
		}
		if _, err := fetch(ctx, "fixture", "site", "https://stats.example/reports", 7); err == nil || !strings.Contains(err.Error(), "canceled") || strings.Contains(err.Error(), "stats.example") {
			t.Error("valid HTTPS base should reach the cancelled transport")
		}
	}
}

type plausibleTransport func(*http.Request) (*http.Response, error)

func (f plausibleTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestPlausibleSiteCalendarRanges(t *testing.T) {
	today := time.Date(2026, time.March, 31, 0, 0, 0, 0, time.FixedZone("site", 3*3600))
	for days, start := range map[int]string{7: "2026-03-25", 28: "2026-03-04", 90: "2026-01-01"} {
		calls := 0
		svc := &Service{client: &http.Client{Transport: plausibleTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			query := req.URL.Query()
			if query.Get("period") != "custom" || query.Get("date") != start+",2026-03-31" || query.Get("site_id") != "site.example" {
				t.Errorf("%dd %s: unexpected query %v", days, req.URL.Path, query)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		})}}
		if _, err := svc.fetchPlausibleStats(t.Context(), "fixture", "site.example", "", days, today); err != nil || calls != 3 {
			t.Fatalf("%dd made %d requests: %v", days, calls, err)
		}
	}
	for _, days := range []int{math.MinInt, 0, 30, math.MaxInt} {
		if _, err := new(Service).fetchPlausibleStats(t.Context(), "fixture", "site.example", "", days, today); !errors.Is(err, storage.ErrInvalid) {
			t.Errorf("accepted invalid day count %d: %v", days, err)
		}
	}
}

func TestSecretBoxRoundTripAndBinding(t *testing.T) {
	box, err := NewSecretBox(nil, t.TempDir())
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	siteA := uuid.New()
	siteB := uuid.New()
	in := GoogleSecrets{OAuthClientSecret: "sec-123", OAuthRefreshToken: "ref-456"}
	sealed, err := box.SealJSON(siteA, ProviderGoogle, in)
	if err != nil {
		t.Fatalf("SealJSON: %v", err)
	}
	var out GoogleSecrets
	if err := box.OpenJSON(siteA, ProviderGoogle, sealed, &out); err != nil {
		t.Fatalf("OpenJSON: %v", err)
	}
	if out.OAuthClientSecret != "sec-123" || out.OAuthRefreshToken != "ref-456" {
		t.Fatalf("unexpected decrypted payload: %+v", out)
	}
	// Wrong site or provider must fail AAD verification.
	if err := box.OpenJSON(siteB, ProviderGoogle, sealed, &out); err == nil {
		t.Fatal("expected decryption failure for different site")
	}
	if err := box.OpenJSON(siteA, ProviderMicrosoft, sealed, &out); err == nil {
		t.Fatal("expected decryption failure for different provider")
	}
}

func TestGoogleServiceAccountJWTAndReports(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
	saJSON, _ := json.Marshal(map[string]string{
		"client_email": "analytics@demo.iam.gserviceaccount.com",
		"private_key":  string(pemBytes),
	})

	email, err := ValidateServiceAccountJSON(string(saJSON))
	if err != nil || email != "analytics@demo.iam.gserviceaccount.com" {
		t.Fatalf("ValidateServiceAccountJSON: email=%q err=%v", email, err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || !strings.Contains(r.Form.Get("assertion"), ".") {
			http.Error(w, "bad assertion", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-sa-1", "expires_in": 3600})
	})
	mux.HandleFunc("POST /ga4/properties/123456:batchRunReports", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Requests []map[string]any `json:"requests"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Requests) == 5 {
			if _, limited := body.Requests[2]["limit"]; limited {
				t.Error("channel rankings require all default channel groups")
			}
			var extra []any
			for i := 1; i <= 6; i++ {
				extra = append(extra, map[string]any{
					"dimensionValues": []any{map[string]string{"value": "Other " + strconv.Itoa(i)}},
					"metricValues":    []any{map[string]string{"value": strconv.Itoa(50 - i*5)}, map[string]string{"value": "10"}, map[string]string{"value": "0"}},
				})
			}
			extra = append(extra, map[string]any{
				"dimensionValues": []any{map[string]string{"value": "Email"}},
				"metricValues":    []any{map[string]string{"value": "5"}, map[string]string{"value": "1300"}, map[string]string{"value": "45"}},
			})
			today := time.Now().UTC().AddDate(0, 0, -1).Format("20060102")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"reports": []any{
					map[string]any{"rows": []any{
						map[string]any{"dimensionValues": []any{map[string]string{"value": "date_range_0"}}, "metricValues": []any{
							map[string]string{"value": "1200"}, map[string]string{"value": "900"}, map[string]string{"value": "1500"},
							map[string]string{"value": "4200"}, map[string]string{"value": "0.62"}, map[string]string{"value": "135"}, map[string]string{"value": "45"},
						}},
						map[string]any{"dimensionValues": []any{map[string]string{"value": "date_range_1"}}, "metricValues": []any{
							map[string]string{"value": "1000"}, map[string]string{"value": "800"}, map[string]string{"value": "1200"},
							map[string]string{"value": "3500"}, map[string]string{"value": "0.58"}, map[string]string{"value": "120"}, map[string]string{"value": "30"},
						}},
					}},
					map[string]any{"rows": []any{
						map[string]any{"dimensionValues": []any{map[string]string{"value": today}, map[string]string{"value": "date_range_0"}}, "metricValues": []any{map[string]string{"value": "120"}, map[string]string{"value": "340"}}},
					}},
					map[string]any{"rows": append([]any{
						map[string]any{"dimensionValues": []any{map[string]string{"value": "Organic Search"}}, "metricValues": []any{map[string]string{"value": "700"}, map[string]string{"value": "500"}, map[string]string{"value": "30"}}},
						map[string]any{"dimensionValues": []any{map[string]string{"value": "Direct"}}, "metricValues": []any{map[string]string{"value": "500"}, map[string]string{"value": "320"}, map[string]string{"value": "15"}}},
					}, extra...)},
					map[string]any{"rows": []any{
						map[string]any{"dimensionValues": []any{map[string]string{"value": "United States"}}, "metricValues": []any{map[string]string{"value": "800"}}},
					}},
					map[string]any{"rows": []any{
						map[string]any{"dimensionValues": []any{map[string]string{"value": "desktop"}}, "metricValues": []any{map[string]string{"value": "900"}}},
					}},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"reports": []any{
				map[string]any{"rows": []any{
					map[string]any{"dimensionValues": []any{map[string]string{"value": "/docs"}, map[string]string{"value": "Documentation"}}, "metricValues": []any{map[string]string{"value": "1800"}, map[string]string{"value": "600"}, map[string]string{"value": "0.75"}}},
				}},
				map[string]any{"rows": []any{
					map[string]any{"dimensionValues": []any{map[string]string{"value": "new"}, map[string]string{"value": "date_range_0"}}, "metricValues": []any{map[string]string{"value": "900"}, map[string]string{"value": "1000"}, map[string]string{"value": "2600"}}},
					map[string]any{"dimensionValues": []any{map[string]string{"value": "returning"}, map[string]string{"value": "date_range_0"}}, "metricValues": []any{map[string]string{"value": "300"}, map[string]string{"value": "500"}, map[string]string{"value": "1600"}}},
				}},
				map[string]any{"rows": []any{
					map[string]any{"dimensionValues": []any{map[string]string{"value": "Kyiv"}}, "metricValues": []any{map[string]string{"value": "240"}}},
				}},
			},
		})
	})
	mux.HandleFunc("POST /gsc/sites/", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Dimensions []string `json:"dimensions"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body.Dimensions[0] {
		case "query":
			_ = json.NewEncoder(w).Encode(map[string]any{"rows": []any{
				map[string]any{"keys": []string{"pressprout cms"}, "clicks": 180, "impressions": 2000, "ctr": 0.09, "position": 3.4},
			}})
		case "page":
			_ = json.NewEncoder(w).Encode(map[string]any{"rows": []any{
				map[string]any{"keys": []string{"https://pressprout.org/"}, "clicks": 320, "impressions": 4500, "ctr": 0.071, "position": 4.2},
			}})
		case "device":
			_ = json.NewEncoder(w).Encode(map[string]any{"rows": []any{
				map[string]any{"keys": []string{"DESKTOP"}, "clicks": 260, "impressions": 3000, "ctr": 0.086, "position": 3.8},
			}})
		default:
			d := time.Now().UTC().AddDate(0, 0, -2).Format("2006-01-02")
			_ = json.NewEncoder(w).Encode(map[string]any{"rows": []any{
				map[string]any{"keys": []string{d}, "clicks": 50, "impressions": 800, "ctr": 0.0625, "position": 4.1},
			}})
		}
	})
	mux.HandleFunc("GET /pagespeed", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"lighthouseResult": map[string]any{
				"categories": map[string]any{
					"performance":    map[string]any{"score": 0.96},
					"accessibility":  map[string]any{"score": 0.98},
					"best-practices": map[string]any{"score": 1.0},
					"seo":            map[string]any{"score": 0.99},
				},
				"audits": map[string]any{
					"largest-contentful-paint": map[string]any{"id": "largest-contentful-paint", "title": "LCP", "displayValue": "1.2 s", "numericValue": 1200, "score": 0.98},
					"cumulative-layout-shift":  map[string]any{"id": "cumulative-layout-shift", "title": "CLS", "displayValue": "0.01", "numericValue": 0.01, "score": 1.0},
				},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc := NewService(nil, nil).WithEndpoints(srv.Client(), Endpoints{
		GoogleTokenURL:    srv.URL + "/token",
		GA4DataBase:       srv.URL + "/ga4",
		SearchConsoleBase: srv.URL + "/gsc",
		PageSpeedBase:     srv.URL + "/pagespeed",
	})

	tok, _, err := svc.ServiceAccountToken(context.Background(), string(saJSON), []string{googleAnalyticsScope})
	if err != nil || tok != "tok-sa-1" {
		t.Fatalf("ServiceAccountToken: tok=%q err=%v", tok, err)
	}

	ga4, err := svc.FetchGA4Report(context.Background(), tok, "123456", "Pressprout", 28)
	if err != nil {
		t.Fatalf("FetchGA4Report: %v", err)
	}
	if ga4.Visitors.Current != 1200 || ga4.TopTrafficSource == nil || ga4.TopTrafficSource.Label != "Organic Search" || len(ga4.VisitorGroups) != 2 {
		t.Fatalf("unexpected GA4 report: %+v", ga4)
	}

	if len(ga4.Channels) != 8 || ga4.TopTrafficSource.Share != 50 || ga4.TopConvertingSource == nil || ga4.TopConvertingSource.Label != "Email" || ga4.TopConvertingSource.Share != 50 || ga4.MostEngagedSource == nil || ga4.MostEngagedSource.Label != "Email" {
		t.Fatal("channel shares or highlights excluded the ninth channel")
	}

	gsc, err := svc.FetchSearchConsoleReport(context.Background(), tok, "https://pressprout.org/", 28)
	if err != nil {
		t.Fatalf("FetchSearchConsoleReport: %v", err)
	}
	if len(gsc.TopQueries) != 1 || gsc.TopQueries[0].Query != "pressprout cms" {
		t.Fatalf("unexpected GSC report: %+v", gsc)
	}

	ps, err := svc.FetchPageSpeed(context.Background(), "https://pressprout.org/", "mobile", "")
	if err != nil {
		t.Fatalf("FetchPageSpeed: %v", err)
	}
	if ps.Performance != 96 || len(ps.Vitals) != 2 {
		t.Fatalf("unexpected PageSpeed report: %+v", ps)
	}
}

func TestMicrosoftClarityAndBingReports(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /clarity", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer clarity-tok" {
			http.Error(w, "unauthorized", 401)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"metricName": "Traffic", "information": []map[string]any{
				{"totalSessionCount": "320", "distinctUserCount": "240", "pagesPerSessionPercentage": 2.5, "Device": "Desktop"},
				{"totalSessionCount": "80", "distinctUserCount": "70", "pagesPerSessionPercentage": 1.8, "Device": "Mobile"},
			}},
			{"metricName": "EngagementTime", "information": []map[string]any{
				{"totalTime": "140", "activeTime": "65"},
			}},
			{"metricName": "ScrollDepth", "information": []map[string]any{
				{"averageScrollDepth": 68.4},
			}},
			{"metricName": "DeadClickCount", "information": []map[string]any{
				{"subTotal": "19", "sessionsWithMetricPercentage": 4.75},
			}},
			{"metricName": "PopularPages", "information": []map[string]any{
				{"url": "https://pressprout.org/", "visitsCount": "210"},
			}},
		})
	})
	mux.HandleFunc("GET /bing/GetRankAndTrafficStats", func(w http.ResponseWriter, r *http.Request) {
		ms := time.Now().UTC().AddDate(0, 0, -2).UnixMilli()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"d": []map[string]any{
				{"Date": "/Date(" + strings.TrimSpace(time.UnixMilli(ms).Format("2006")) + ")/", "Clicks": 10, "Impressions": 100},
				{"Date": time.Now().UTC().AddDate(0, 0, -2).Format(time.RFC3339), "Clicks": 42, "Impressions": 950},
			},
		})
	})
	mux.HandleFunc("GET /bing/GetQueryStats", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"d": []map[string]any{{"Query": "go cms", "Clicks": 25, "Impressions": 400, "AvgImpressionPosition": 3.2}},
		})
	})
	mux.HandleFunc("GET /bing/GetPageStats", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"d": []any{}})
	})
	mux.HandleFunc("GET /bing/GetCrawlStats", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"d": []map[string]any{{"CrawlErrors": 1, "InIndex": 54}},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc := NewService(nil, nil).WithEndpoints(srv.Client(), Endpoints{
		ClarityBase: srv.URL + "/clarity",
		BingBase:    srv.URL + "/bing",
	})

	cl, err := svc.FetchClarityReport(context.Background(), "clarity-tok", "zpeodjd9ml", 3)
	if err != nil {
		t.Fatalf("FetchClarityReport: %v", err)
	}
	if cl.Sessions != 400 || cl.DistinctUsers != 310 || len(cl.UXSignals) != 1 || len(cl.TopPages) != 1 {
		t.Fatalf("unexpected Clarity report: %+v", cl)
	}

	bing, err := svc.FetchBingWebmasterReport(context.Background(), "bing-key", "https://pressprout.org/", 28)
	if err != nil {
		t.Fatalf("FetchBingWebmasterReport: %v", err)
	}
	if bing.Clicks.Current != 42 || bing.IndexedPages != 54 || len(bing.TopQueries) != 1 {
		t.Fatalf("unexpected Bing report: %+v", bing)
	}
}

func TestPageSpeedReportMatchesTargetAndDevice(t *testing.T) {
	report := PageSpeedStrategyReport{URL: "https://example.org/guide", Strategy: "desktop"}
	if !report.matches(report.URL, "desktop") || report.matches(report.URL, "mobile") || report.matches("https://example.org/", "desktop") {
		t.Fatal("dashboard must use a report for its configured URL and device")
	}
}

func TestProviderKeyFirstStartAndInvalidFile(t *testing.T) {
	dir := t.TempDir()
	results := make(chan *SecretBox, 8)
	for range cap(results) {
		go func() {
			box, err := NewSecretBox(nil, dir)
			if err != nil {
				t.Errorf("initialization: %v", err)
			}
			results <- box
		}()
	}
	site := uuid.New()
	first := <-results
	sealed, err := first.SealJSON(site, ProviderGoogle, true)
	if err != nil {
		t.Error(err)
	}
	for i := 1; i < cap(results); i++ {
		var ok bool
		if err := (<-results).OpenJSON(site, ProviderGoogle, sealed, &ok); err != nil || !ok {
			t.Error("concurrent instances disagree on the provider key")
		}
	}
	path := filepath.Join(dir, "analytics-secrets.key")
	if err := os.WriteFile(path, []byte("malformed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSecretBox(nil, dir); err == nil {
		t.Fatal("accepted a malformed key")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "malformed" {
		t.Fatal("changed a malformed key file")
	}
}

func TestLiveRangeKey(t *testing.T) {
	c := storage.AnalyticsProviderConnection{Version: 1}
	key := liveRangeKey(c, 28, "A", "host")
	if len(key) > 64 || key == liveRangeKey(c, 28, "B", "host") || key == liveRangeKey(c, 28, "A", "different") || key == liveRangeKey(c, 7, "A", "host") {
		t.Fatal("report cache identities overlap")
	}
	c.Version++
	if key == liveRangeKey(c, 28, "A", "host") {
		t.Fatal("report cache reused after property change")
	}
}

func TestGoogleDashboardContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("requires a disposable storage contract database")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	site := uuid.New()
	_, err = store.SetMeasurementSetting(ctx, site, 0, true, "G-TEST123")
	must(err)
	box, err := NewSecretBox(nil, t.TempDir())
	must(err)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("grant_type") == "refresh_token" {
			http.Error(w, "private refresh failure", 400)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"new","refresh_token":"replacement","expires_in":3600}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	svc := NewService(store, box).WithEndpoints(srv.Client(), Endpoints{
		GoogleTokenURL: srv.URL + "/token", GoogleUserInfoURL: srv.URL + "/userinfo",
		GA4DataBase: srv.URL + "/ga4", SearchConsoleBase: srv.URL + "/search", PageSpeedBase: srv.URL + "/speed",
	})
	dashboard := func() GoogleDashboard {
		t.Helper()
		d, err := svc.GoogleDashboard(ctx, site, "", 28, false)
		must(err)
		return d
	}
	host := uuid.New()
	for i := range 2 {
		refs := []storage.AnalyticsReferrerCount{{Host: "google.com", Views: 1}}
		for n := range 200 - i {
			refs = append(refs, storage.AnalyticsReferrerCount{Host: "news" + strconv.Itoa(n) + ".example.com", Views: 2})
		}
		views := int64(401 - 2*i)
		must(store.RecordAnalyticsDay(ctx, site, host, storage.AnalyticsDayBatch{At: time.Now().UTC().AddDate(0, 0, -28*i), Totals: storage.AnalyticsTotals{Views: views, ReferredViews: views}, Referrers: refs}))
	}
	if stats := dashboard().FirstParty; stats.ReferredViews != 1 || stats.PreviousViews != 1 || len(stats.MatchedHosts) != 1 {
		t.Fatalf("ranked referrals: %+v", stats)
	}
	if dashboard().AuthFailed {
		t.Fatal("unconfigured account should show setup")
	}
	sealed, err := box.SealJSON(site, ProviderGoogle, GoogleSecrets{
		OAuthClientSecret: "example", OAuthRefreshToken: "old", OAuthAccessToken: "expired", OAuthTokenExpiry: time.Now().Add(-time.Hour),
	})
	must(err)
	const target = "https://example.org/home"
	config, err := json.Marshal(GoogleConfig{OAuthClientID: "client", GA4PropertyID: "123", SearchConsoleSite: "https://example.org/", PageSpeedEnabled: true, PageSpeedURL: target})
	must(err)
	conn, err := store.SaveAnalyticsProviderConnection(ctx, site, 0, storage.AnalyticsProviderConnection{Provider: ProviderGoogle, Enabled: true, ConfigJSON: config, SecretsEnc: sealed})
	must(err)
	d := dashboard()
	payload, err := json.Marshal(d)
	must(err)
	if !d.AuthFailed || strings.Contains(string(payload), "private refresh failure") || d.PageSpeed == nil || d.PageSpeed.Mobile == nil || d.PageSpeed.Mobile.Error != "" {
		t.Fatal("expected sanitized authentication failure with independent PageSpeed")
	}
	_, err = svc.RunPageSpeed(ctx, site, "https://example.org/article")
	must(err)
	_, err = svc.SaveConnection(ctx, site, ProviderGoogle, conn.Version, SaveProviderInput{Config: map[string]any{"ga4_property_id": "456"}})
	must(err)
	_, err = svc.CompleteGoogleOAuth(ctx, site, "code", "https://example.org/callback")
	must(err)
	d = dashboard()
	if d.AuthFailed || d.GA4 == nil || d.GA4.PropertyID != "456" || d.GA4.Error != "" || d.SearchConsole == nil || d.SearchConsole.Error != "" || d.PageSpeed == nil || d.PageSpeed.URL != target {
		t.Fatal("expected restored reports and original PageSpeed target")
	}
	_, err = store.ReadAnalyticsProviderCache(ctx, site, ProviderGoogle, "pagespeed_mobile", "default")
	must(err)
	must(store.DeleteAnalyticsProviderConnection(ctx, site, ProviderGoogle))
	if _, err = store.ReadAnalyticsProviderCache(ctx, site, ProviderGoogle, "pagespeed_mobile", "default"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("cache after disconnect: %v", err)
	}
	if view := dashboard().Connection; view.Connected || len(view.LinkedServices) != 1 || view.LinkedServices[0].TagID != "G-TEST123" {
		t.Fatal("disconnect must preserve the site tag")
	}
	_, err = svc.SaveConnection(ctx, site, ProviderGoogle, 0, SaveProviderInput{Config: map[string]any{"oauth_client_id": "next"}, Secrets: map[string]string{"oauth_client_secret": "example"}})
	must(err)
	next, err := svc.CompleteGoogleOAuth(ctx, site, "code", "https://example.org/callback")
	must(err)
	if !next.Connected {
		t.Fatal("new owner could not connect")
	}
}

func TestRefreshMetricsCacheContract(t *testing.T) {
	engine, dsn := storage.Engine(os.Getenv("PRESSPROUT_TEST_ENGINE")), os.Getenv("PRESSPROUT_TEST_DSN")
	if engine == "" || dsn == "" || os.Getenv("PRESSPROUT_TEST_DISPOSABLE") != "1" {
		t.Skip("requires a disposable storage contract database")
	}
	ctx := t.Context()
	if err := storage.Migrate(ctx, engine, dsn); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	site := uuid.New()
	box, err := NewSecretBox(nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	var ga4Calls, gscCalls, bingCalls, clarityCalls int
	mux := http.NewServeMux()
	mux.HandleFunc("/ga4/", func(w http.ResponseWriter, r *http.Request) {
		ga4Calls++
		_, _ = w.Write([]byte(`{"reports":[]}`))
	})
	mux.HandleFunc("/search/", func(w http.ResponseWriter, r *http.Request) {
		gscCalls++
		_, _ = w.Write([]byte(`{"rows":[]}`))
	})
	mux.HandleFunc("/bing/", func(w http.ResponseWriter, r *http.Request) {
		bingCalls++
		_, _ = w.Write([]byte(`{"d":[]}`))
	})
	mux.HandleFunc("/clarity/", func(w http.ResponseWriter, r *http.Request) {
		clarityCalls++
		http.Error(w, "clarity must not be auto-refreshed", 500)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc := NewService(store, box).WithEndpoints(srv.Client(), Endpoints{
		GA4DataBase:       srv.URL + "/ga4",
		SearchConsoleBase: srv.URL + "/search",
		BingBase:          srv.URL + "/bing",
		ClarityBase:       srv.URL + "/clarity",
	})

	gSec, err := box.SealJSON(site, ProviderGoogle, GoogleSecrets{
		OAuthClientSecret: "s", OAuthRefreshToken: "r", OAuthAccessToken: "live-token", OAuthTokenExpiry: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	gCfg, _ := json.Marshal(GoogleConfig{OAuthClientID: "c", GA4PropertyID: "123", SearchConsoleSite: "https://example.org/"})
	if _, err := store.SaveAnalyticsProviderConnection(ctx, site, 0, storage.AnalyticsProviderConnection{
		Provider: ProviderGoogle, Enabled: true, ConfigJSON: gCfg, SecretsEnc: gSec,
	}); err != nil {
		t.Fatal(err)
	}

	mSec, err := box.SealJSON(site, ProviderMicrosoft, MicrosoftSecrets{ClarityAPIToken: "clarity-tok", BingAPIKey: "bing-key"})
	if err != nil {
		t.Fatal(err)
	}
	mCfg, _ := json.Marshal(MicrosoftConfig{ClarityProjectID: "proj1", BingEnabled: true, BingSiteURL: "https://example.org/"})
	if _, err := store.SaveAnalyticsProviderConnection(ctx, site, 0, storage.AnalyticsProviderConnection{
		Provider: ProviderMicrosoft, Enabled: true, ConfigJSON: mCfg, SecretsEnc: mSec,
	}); err != nil {
		t.Fatal(err)
	}

	// First refresh populates GA4, Search Console, and Bing caches without touching Clarity.
	svc.RefreshMetricsCache(ctx, site, "https://example.org", 2*time.Hour)
	if ga4Calls == 0 || gscCalls == 0 || bingCalls == 0 || clarityCalls != 0 {
		t.Fatalf("unexpected call counts after first refresh: ga4=%d gsc=%d bing=%d clarity=%d", ga4Calls, gscCalls, bingCalls, clarityCalls)
	}
	for _, want := range [][3]string{
		{ProviderGoogle, "ga4", "28d"},
		{ProviderGoogle, "search_console", "28d"},
		{ProviderMicrosoft, "bing", "28d"},
	} {
		if _, err := store.ReadAnalyticsProviderCache(ctx, site, want[0], want[1], want[2]); err != nil {
			t.Fatalf("missing cached report %v: %v", want, err)
		}
	}

	// Second refresh within maxAge must skip all providers.
	prevGA4, prevGSC, prevBing := ga4Calls, gscCalls, bingCalls
	svc.RefreshMetricsCache(ctx, site, "https://example.org", 2*time.Hour)
	if ga4Calls != prevGA4 || gscCalls != prevGSC || bingCalls != prevBing || clarityCalls != 0 {
		t.Fatalf("fresh caches should not re-fetch: ga4 %d->%d gsc %d->%d bing %d->%d clarity=%d",
			prevGA4, ga4Calls, prevGSC, gscCalls, prevBing, bingCalls, clarityCalls)
	}
}
