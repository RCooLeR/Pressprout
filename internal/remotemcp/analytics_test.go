package remotemcp

import "testing"

func TestAnalyticsToolArgumentsStayOperationSpecific(t *testing.T) {
	for _, tc := range []struct{ operation, arguments string }{
		{"getAnalyticsSummary", `{}`}, {"getAnalyticsOverview", `{"from":"2026-01-01","to":"2026-01-31"}`}, {"listAnalyticsArticles", `{"locale":"uk","page":2,"per_page":20}`}, {"getAnalyticsArticle", `{"content_id":"2e1db650-118b-43e0-8da1-22e703d19482"}`}, {"exportAnalytics", `{"cursor":"opaque","limit":10}`}, {"setAnalyticsSettings", `{"if_match":"\"0\"","not_found_monitor":true}`},
	} {
		if _, _, err := parseAnalyticsInput(tc.operation, []byte(tc.arguments)); err != nil {
			t.Fatalf("valid %s rejected: %v", tc.operation, err)
		}
	}
	for _, tc := range []struct{ operation, arguments string }{
		{"getAnalyticsSummary", `null`}, {"getAnalyticsSummary", `{"site_id":"other"}`}, {"getAnalyticsSummary", `{"from":"2026-01-01"}`}, {"getAnalyticsOverview", `{"from":null}`}, {"getAnalyticsOverview", `{"from":"2026-01-01","from":"2026-02-01"}`}, {"getAnalyticsOverview", `{"before":1}`}, {"getAnalyticsArticle", `{}`}, {"getAnalyticsArticle", `{"content_id":null}`}, {"getAnalyticsSettings", `{"content_id":"other"}`}, {"listAnalyticsReferrers", `{"locale":"uk"}`}, {"exportAnalytics", `{"limit":0}`}, {"exportAnalytics", `{"limit":null}`}, {"setAnalyticsSettings", `{"if_match":"\"0\""}`}, {"setAnalyticsSettings", `{"if_match":"\"0\"","not_found_monitor":null}`}, {"setAnalyticsSettings", `{"if_match":"\"0\"","enabled":true,"not_found_monitor":true}`},
	} {
		if _, _, err := parseAnalyticsInput(tc.operation, []byte(tc.arguments)); err == nil {
			t.Fatalf("invalid %s accepted %s", tc.operation, tc.arguments)
		}
	}
	_, q, err := parseAnalyticsInput("getAnalyticsOverview", []byte(`{"from":""}`))
	if err != nil || !q.FromPresent {
		t.Fatal("explicit empty date lost its native invalid-range semantics")
	}
}

func TestAnalyticsDateGuidance(t *testing.T) {
	for _, tc := range []struct{ raw, field string }{
		{`{"from":"today"}`, "/from"}, {`{"to":"2026-02-30"}`, "/to"}, {`{"from":"2026-05-01","to":"2026-04-10"}`, "/to"},
	} {
		_, q, err := parseAnalyticsInput("getAnalyticsOverview", []byte(tc.raw))
		if err != nil {
			t.Fatal(err)
		}
		if p := analyticsDateProblem(q); p == nil || p.Field != tc.field || p.Code != "invalid_input" {
			t.Errorf("%s got %+v", tc.raw, p)
		}
	}
}
