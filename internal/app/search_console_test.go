package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

type googleQueryTransport func(*http.Request) (*http.Response, error)

func (f googleQueryTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// A synthetic response avoids disclosing real Search Console credentials and
// lets the contract assert the exact property, canonical URL and date window.
func searchConsoleFixture(t *testing.T, page string, status int, payload string) http.RoundTripper {
	t.Helper()
	return googleQueryTransport(func(req *http.Request) (*http.Response, error) {
		var query struct {
			StartDate, EndDate, Type, AggregationType, DataState string
			Dimensions                                           []string
			RowLimit                                             int
			DimensionFilterGroups                                []struct {
				Filters []struct{ Dimension, Operator, Expression string }
			}
		}
		if err := json.NewDecoder(req.Body).Decode(&query); err != nil {
			t.Fatal(err)
		}
		if req.Method != "POST" || req.URL.String() != "https://www.googleapis.com/webmasters/v3/sites/https%3A%2F%2Fnews.example%2F/searchAnalytics/query" ||
			req.Header.Get("Authorization") != "Bearer fixture" || len(query.Dimensions) != 1 || query.Dimensions[0] != "query" ||
			query.AggregationType != "byPage" || query.Type != "web" || query.DataState != "final" || query.RowLimit != 5 ||
			query.StartDate != "2026-03-01" || query.EndDate != "2026-03-31" || len(query.DimensionFilterGroups) != 1 || len(query.DimensionFilterGroups[0].Filters) != 1 {
			t.Fatalf("unexpected Google request or dimensions: %s, %+v", req.URL, query)
		}
		filter := query.DimensionFilterGroups[0].Filters[0]
		if filter.Dimension != "page" || filter.Operator != "equals" || filter.Expression != page {
			t.Fatalf("unexpected page filter: %+v", filter)
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Location": []string{"https://elsewhere.example/"}}, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})
}

func TestGoogleSearchConsoleQueryReport(t *testing.T) {
	public, err := url.Parse("https://news.example")
	if err != nil {
		t.Fatal(err)
	}
	report, err := newSearchConsoleReport(*public, storage.PublishedItem{ContentID: uuid.New(), Path: "/uk/пошук"}, "2026-03-01", "2026-03-31")
	if err != nil {
		t.Fatal(err)
	}
	if report.Property != "https://news.example/" || report.Page != "https://news.example/uk/%D0%BF%D0%BE%D1%88%D1%83%D0%BA" {
		t.Fatalf("bad site and page: %+v", report)
	}
	for _, tc := range []struct {
		name     string
		code     int
		body     string
		wantRows int
	}{
		{"data", 200, `{"rows":[{"keys":["що таке SeedOne"],"clicks":3,"impressions":12,"ctr":0.25,"position":4.5}],"responseAggregationType":"byPage"}`, 1},
		{"empty", 200, `{"responseAggregationType":"byPage"}`, 0},
		{"unexpected property aggregation", 200, `{"responseAggregationType":"byProperty"}`, -1},
		{"missing metrics", 200, `{"rows":[{"keys":["q"],"clicks":1}],"responseAggregationType":"byPage"}`, -1},
		{"denied", 403, "recipient fixture", -1},
		{"redirect", 307, "", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := report
			err := readSearchConsoleQueries(context.Background(), searchConsoleFixture(t, report.Page, tc.code, tc.body), "fixture", 5, &current)
			if tc.wantRows < 0 {
				if err == nil || strings.Contains(err.Error(), "fixture") {
					t.Fatalf("expected a sanitized error, got %v", err)
				}
				return
			}
			if err != nil || current.Queries == nil || len(current.Queries) != tc.wantRows {
				t.Fatalf("unexpected report: %+v, %v", current, err)
			}
			if tc.wantRows > 0 && current.Queries[0] != (searchConsoleRow{"що таке SeedOne", 3, 12, 0.25, 4.5}) {
				t.Fatalf("bad metrics: %+v", current.Queries)
			}
		})
	}
}
