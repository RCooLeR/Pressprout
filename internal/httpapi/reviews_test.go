package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

func TestReviewQueueFilters(t *testing.T) {
	id := uuid.New()
	r := httptest.NewRequest(http.MethodGet, "/?after="+id.String()+"&limit=2&locale=uk-ua&pending=true&assigned_to_me=false", nil)
	query, ok := reviewQuery(httptest.NewRecorder(), r, true)
	if !ok || query.After != id || query.Limit != 2 || query.Locale != "uk-UA" || !query.PendingOnly || query.AssignedToMe {
		t.Fatalf("invalid parsed review filters: %+v", query)
	}
	for _, raw := range []string{
		"/?pending=1", "/?assigned_to_me", "/?locale=!!!", "/?after=nope", "/?limit=0",
		"/?unexpected=true", "/?pending=false&pending=true", "/?locale=%ZZ",
	} {
		t.Run(raw, func(t *testing.T) {
			w := httptest.NewRecorder()
			if _, ok := reviewQuery(w, httptest.NewRequest(http.MethodGet, raw, nil), true); ok || w.Code != http.StatusBadRequest {
				t.Fatalf("invalid filter accepted: HTTP %d", w.Code)
			}
		})
	}
	w := httptest.NewRecorder()
	if _, ok := reviewQuery(w, httptest.NewRequest(http.MethodGet, "/?pending=true", nil), false); ok || w.Code != http.StatusBadRequest {
		t.Fatalf("article history accepted a queue-only filter: HTTP %d", w.Code)
	}
}

func TestReviewDecisionRequiresOneStrongVersion(t *testing.T) {
	for _, test := range []struct {
		name   string
		tokens []string
		status int
	}{
		{name: "missing", status: http.StatusPreconditionRequired},
		{name: "strong", tokens: []string{`"7"`}, status: http.StatusOK},
		{name: "weak", tokens: []string{`W/"7"`}, status: http.StatusPreconditionFailed},
		{name: "multiple", tokens: []string{`"7"`, `"8"`}, status: http.StatusPreconditionFailed},
		{name: "wildcard", tokens: []string{"*"}, status: http.StatusPreconditionFailed},
		{name: "noncanonical", tokens: []string{`"07"`}, status: http.StatusPreconditionFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/", nil)
			for _, tag := range test.tokens {
				r.Header.Add("If-Match", tag)
			}
			w := httptest.NewRecorder()
			version, ok := reviewCondition(w, r)
			if w.Code != test.status || ok != (test.status == http.StatusOK) || ok && version != 7 {
				t.Fatalf("invalid precondition result: HTTP %d, version %d, accepted %t", w.Code, version, ok)
			}
		})
	}
}

func TestReviewPageCursorAndEmptyShape(t *testing.T) {
	ids := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	for _, test := range []struct {
		name  string
		items []uuid.UUID
		count int
		next  uuid.UUID
	}{
		{name: "empty"},
		{name: "complete", items: ids[:2], count: 2},
		{name: "continues after second emitted item", items: ids, count: 2, next: ids[1]},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			writeUUIDPage(w, test.items, 2, func(id uuid.UUID) uuid.UUID { return id })
			var page struct {
				Items []uuid.UUID
				Next  uuid.UUID
			}
			if err := json.NewDecoder(w.Body).Decode(&page); err != nil {
				t.Fatal(err)
			}
			if w.Code != http.StatusOK || page.Items == nil || len(page.Items) != test.count || page.Next != test.next {
				t.Fatalf("unexpected page: HTTP %d, %+v", w.Code, page)
			}
		})
	}
}
