package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/google/uuid"
)

func TestDiagnosticsReturnsRepeatedSQLToSiteOperator(t *testing.T) {
	site := uuid.New()
	traces := diagnostics.NewStore(2, time.Minute)
	for _, id := range []uuid.UUID{site, uuid.New()} {
		ctx, capture := traces.Begin(t.Context(), id, "GET", "/private-looking-path")
		for range 20 {
			diagnostics.SQL(ctx, "public_route_gate", "SELECT marker FROM test_route WHERE id=?", time.Now())
		}
		traces.Finish(capture)
	}
	api := &API{siteID: site, traces: traces}
	actor := testPrincipal(site, uuid.New(), access.Admin, "")
	request := httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics", nil)
	reply := httptest.NewRecorder()
	api.diagnostics(reply, request, actor)
	var result struct {
		Items []diagnostics.Trace `json:"items"`
	}
	if reply.Code != http.StatusOK || json.Unmarshal(reply.Body.Bytes(), &result) != nil || len(result.Items) != 1 {
		t.Fatalf("unexpected diagnostics response: %d, %d traces", reply.Code, len(result.Items))
	}
	trace := result.Items[0]
	if trace.SiteID != site || trace.SQLCalls != 20 || len(trace.Operations) != 16 || len(trace.RepeatedSQL) != 1 {
		t.Fatal("site-scoped trace lost its bounded timeline or full call count")
	}
	group := trace.RepeatedSQL[0]
	if group.Calls != trace.SQLCalls || group.Name != "public_route_gate" || group.Fingerprint != trace.Operations[0].Fingerprint ||
		strings.Contains(reply.Body.String(), "SELECT marker") || strings.Contains(reply.Body.String(), "/private-looking-path") {
		t.Fatal("invalid grouped SQL details")
	}
	summary := httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics?view=summary", nil)
	reply = httptest.NewRecorder()
	api.diagnostics(reply, summary, actor)
	var summaries struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(reply.Body.Bytes(), &summaries); err != nil || reply.Code != 200 || len(summaries.Items) != 1 {
		t.Fatal("summary list lost the site's trace")
	}
	row := summaries.Items[0]
	if len(row) != 8 || string(row["id"]) != `"`+trace.ID.String()+`"` || string(row["sql_calls"]) != "20" || string(row["repeated_sql_count"]) != "1" {
		t.Fatal("summary list included trace details or returned a different trace")
	}
	allowedSummaryKeys := map[string]bool{
		"id": true, "started_at": true, "duration_us": true, "method": true,
		"route_path": true, "status_code": true, "cache": true, "outcome": true,
		"sql_calls": true, "repeated_sql_count": true, "warnings": true, "errors": true,
		"assistant_operation": true, "module_hook": true,
	}
	if string(row["id"]) != `"`+trace.ID.String()+`"` {
		t.Fatal("summary list returned a different trace")
	}
	for k := range row {
		if !allowedSummaryKeys[k] {
			t.Fatalf("summary list included unexpected field %q", k)
		}
	}
	if strings.Contains(reply.Body.String(), "SELECT marker") || strings.Contains(reply.Body.String(), "/private-looking-path") {
		t.Fatal("summary list leaked SQL text or raw path")
	}
	for _, key := range []string{"duration_us", "started_at", "method", "cache", "outcome", "sql_calls", "repeated_sql_count"} {
		if _, ok := row[key]; !ok {
			t.Errorf("summary is missing %s", key)
		}
	}
	// Also verify an empty-SQL trace omits optional zero counters cleanly
	// (capacity is 2, so this evicts the first trace for site).
	_, emptyCap := traces.Begin(t.Context(), site, "GET", "/empty-sql-path")
	traces.Finish(emptyCap)
	reply = httptest.NewRecorder()
	api.diagnostics(reply, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics?view=summary", nil), actor)
	summaries.Items = nil
	if err := json.Unmarshal(reply.Body.Bytes(), &summaries); err != nil || reply.Code != 200 || len(summaries.Items) != 1 {
		t.Fatalf("empty-sql summary list unexpected: %d, %d", reply.Code, len(summaries.Items))
	}
	emptyRow := summaries.Items[0]
	if len(emptyRow) != 6 {
		t.Fatalf("expected 6 core fields on empty-SQL summary, got %d: %v", len(emptyRow), emptyRow)
	}
	for _, query := range []string{"view=unknown", "view=summary&view=full"} {
		reply = httptest.NewRecorder()
		api.diagnostics(reply, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics?"+query, nil), actor)
		if reply.Code != http.StatusBadRequest {
			t.Fatal("invalid diagnostics view was accepted")
		}
	}
	actor = testPrincipal(actor.SiteID, actor.UserID, access.Editor, "")
	reply = httptest.NewRecorder()
	api.diagnostics(reply, request, actor)
	if reply.Code != http.StatusForbidden || strings.Contains(reply.Body.String(), group.Fingerprint) {
		t.Fatal("editor received operator trace data")
	}
}

func TestDiagnosticTraceLinkRequiresCurrentSiteGrant(t *testing.T) {
	site, other := uuid.New(), uuid.New()
	traces := diagnostics.NewStore(2, time.Minute)
	record := func(id uuid.UUID) uuid.UUID {
		_, capture := traces.Begin(t.Context(), id, http.MethodGet, "/en/example")
		traces.Finish(capture)
		return traces.Latest(id, 1)[0].ID
	}
	local, foreign := record(site), record(other)
	api := &API{siteID: site, traces: traces}
	actor := testPrincipal(site, uuid.New(), access.Admin, "")
	get := func(id string, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics/"+id, nil)
		r.SetPathValue("id", id)
		reply := httptest.NewRecorder()
		api.diagnostics(reply, r, actor)
		if reply.Code != want {
			t.Fatalf("trace detail returned %d, want %d", reply.Code, want)
		}
		return reply.Body.String()
	}
	var found diagnostics.Trace
	if err := json.Unmarshal([]byte(get(local.String(), 200)), &found); err != nil || found.ID != local || found.SiteID != site {
		t.Fatal("trace detail returned a different sample")
	}
	absent := get(uuid.NewString(), 404)
	if get(foreign.String(), 404) != absent {
		t.Fatal("the response distinguishes another site's trace from an absent trace")
	}
	get("malformed", 400)
	get(uuid.Nil.String(), 400)
	actor = testPrincipal(actor.SiteID, actor.UserID, access.Editor, "")
	get(local.String(), 403)
	get("malformed", 403)
	actor = testPrincipal(actor.SiteID, actor.UserID, access.Admin, "")
	record(site) // Evict the first trace from the two-entry ring.
	if get(local.String(), 404) != absent {
		t.Fatal("evicted trace is distinguishable from missing trace")
	}
	api.traces = nil
	if get(local.String(), 404) != absent {
		t.Fatal("disabled sampler disclosed a former trace")
	}
}
