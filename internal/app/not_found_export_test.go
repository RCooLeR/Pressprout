package app

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/httpapi"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestNotFoundCSVExportContract(t *testing.T) {
	ctx, store, _ := restoreDB(t, true)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	adminOrigin, _ := url.Parse("https://desk.example")
	publicOrigin, _ := url.Parse("https://public.example")
	handler, err := httpapi.New(httpapi.Config{SiteID: site, HostID: host, Store: store,
		AdminOrigin: adminOrigin, PublicOrigin: publicOrigin})
	check(err)

	identity := access.New(store)
	signIn := func(userSite uuid.UUID, name string, role access.Role, locale string) *http.Cookie {
		password := uuid.NewString()
		_, err := identity.CreateUser(ctx, userSite, name, password, role, locale, false)
		check(err)
		session, err := identity.SignIn(ctx, userSite, name, password)
		check(err)
		return &http.Cookie{Name: "__Host-pressprout", Value: session.Token}
	}
	operator := signIn(site, "operator-export", access.Admin, "")
	const csvURL = "/api/v1/reports/not-found.csv"
	const reportURL = "/api/v1/reports/not-found"
	request := func(origin *url.URL, method, path string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, origin.String()+path, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != want || res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s %s was %d with cache control %q, want %d and private no-store", origin, path, res.Code, res.Header().Get("Cache-Control"), want)
		}
		return res
	}
	checkCSV := func(res *httptest.ResponseRecorder) [][]string {
		t.Helper()
		if res.Header().Get("Content-Type") != "text/csv; charset=utf-8" ||
			res.Header().Get("Content-Disposition") != `attachment; filename="pressprout-404-report.csv"` ||
			res.Header().Get("Content-Length") != strconv.Itoa(res.Body.Len()) {
			t.Fatalf("unexpected CSV headers: %v", res.Header())
		}
		rows, err := csv.NewReader(res.Body).ReadAll()
		check(err)
		if len(rows) == 0 || !slices.Equal(rows[0], []string{"path", "hits", "last_seen"}) {
			t.Fatalf("incorrect CSV header: %v", rows)
		}
		return rows[1:]
	}
	if rows := checkCSV(request(adminOrigin, http.MethodGet, csvURL, operator, 200)); len(rows) != 0 {
		t.Fatalf("empty export included %d data rows", len(rows))
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	const path = `/en/café,"closed"`
	hits := []storage.NotFoundHit{
		{Path: path, Hits: 2, LastSeen: now.AddDate(0, 0, -29)},
		{Path: path, Hits: 7, LastSeen: now},
		{Path: "/en/expired", Hits: 500, LastSeen: now.AddDate(0, 0, -30)},
	}
	for i := range 105 {
		hits = append(hits, storage.NotFoundHit{Path: fmt.Sprintf("/en/old-%03d", i), Hits: 1, LastSeen: now})
	}
	check(store.RecordNotFound(ctx, site, host, hits))
	otherSite := uuid.New()
	foreign := []storage.NotFoundHit{{Path: "/en/foreign", Hits: 900, LastSeen: now}}
	check(store.RecordNotFound(ctx, otherSite, host, foreign))
	check(store.RecordNotFound(ctx, site, uuid.New(), foreign))
	// The monitor is on by default; the report and its export stay readable after it is turned off.
	_, err = store.SetAnalyticsSetting(ctx, site, 0, storage.AnalyticsSetting{NotFoundMonitor: false})
	check(err)
	request(publicOrigin, http.MethodGet, csvURL, operator, 404)
	request(adminOrigin, http.MethodGet, csvURL, nil, 401)
	request(adminOrigin, http.MethodGet, csvURL, signIn(otherSite, "operator-export", access.Admin, ""), 401)
	request(adminOrigin, http.MethodGet, csvURL, signIn(site, "publisher-export", access.Publisher, ""), 403)
	request(adminOrigin, http.MethodGet, csvURL, signIn(site, "locale-export", access.Publisher, "en"), 403)
	report := request(adminOrigin, http.MethodGet, reportURL, operator, 200)
	var overview struct {
		Enabled bool                  `json:"enabled"`
		Items   []storage.NotFoundHit `json:"items"`
	}
	check(json.Unmarshal(report.Body.Bytes(), &overview))
	if overview.Enabled || len(overview.Items) != 100 {
		t.Fatalf("disabled report returned enabled=%t with %d items", overview.Enabled, len(overview.Items))
	}
	csvResponse := request(adminOrigin, http.MethodGet, csvURL, operator, 200)
	head := request(adminOrigin, http.MethodHead, csvURL, operator, 200)
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != csvResponse.Header().Get("Content-Length") {
		t.Fatalf("unexpected HEAD response: %v, %d body bytes", head.Header(), head.Body.Len())
	}
	rows := checkCSV(csvResponse)
	if len(rows) != 106 {
		t.Fatalf("expected all 106 scoped paths, got %d", len(rows))
	}
	if !slices.Equal(rows[0], []string{path, "9", now.Format(time.RFC3339Nano)}) {
		t.Fatalf("unexpected top CSV row: %v", rows[0])
	}
	for i, row := range rows[1:] {
		if !slices.Equal(row, []string{fmt.Sprintf("/en/old-%03d", i), "1", now.Format(time.RFC3339Nano)}) {
			t.Fatalf("unexpected CSV data row: %v", row)
		}
	}
}
