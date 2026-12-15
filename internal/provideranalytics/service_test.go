package provideranalytics

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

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
			Requests []any `json:"requests"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Requests) == 5 {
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
					map[string]any{"rows": []any{
						map[string]any{"dimensionValues": []any{map[string]string{"value": "Organic Search"}}, "metricValues": []any{map[string]string{"value": "700"}, map[string]string{"value": "500"}, map[string]string{"value": "30"}}},
						map[string]any{"dimensionValues": []any{map[string]string{"value": "Direct"}}, "metricValues": []any{map[string]string{"value": "500"}, map[string]string{"value": "320"}, map[string]string{"value": "15"}}},
					}},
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

	svc := NewService(nil, nil).WithEndpoints(Endpoints{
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

	svc := NewService(nil, nil).WithEndpoints(Endpoints{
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
