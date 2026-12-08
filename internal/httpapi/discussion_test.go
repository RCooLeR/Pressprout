package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestDiscussionPolicyRoutesRequireSession(t *testing.T) {
	origin := &url.URL{Scheme: "https", Host: "editor.example"}
	api, err := New(Config{SiteID: uuid.New(), HostID: uuid.New(), Store: &storage.Store{},
		AdminOrigin: origin, PublicOrigin: origin})
	if err != nil {
		t.Fatal(err)
	}
	path := origin.String() + "/api/v1/content/" + uuid.NewString() + "/discussion/policy"
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		t.Run(method, func(t *testing.T) {
			r := httptest.NewRequest(method, path, nil)
			r.Header.Set("Origin", origin.String())
			w := httptest.NewRecorder()
			api.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("policy route returned %d for an unauthenticated request", w.Code)
			}
		})
	}
}

func TestDiscussionQuery(t *testing.T) {
	created := time.Date(2020, 2, 2, 9, 10, 0, 123456000, time.FixedZone("test", 3600))
	cursor := storage.DiscussionCursor{CreatedAt: created, ID: uuid.New()}
	token := discussionCursor(cursor)
	query, err := discussionQuery("status=post_trashed&limit=100&after=" + url.QueryEscape(token))
	if err != nil || query.Status != storage.DiscussionPostTrashed || query.Limit != 100 || query.After == nil ||
		!query.After.CreatedAt.Equal(created) || query.After.ID != cursor.ID {
		t.Fatalf("cursor query = %+v, %v", query, err)
	}
	query, err = discussionQuery("")
	if err != nil || query.Status != "" || query.Limit != 20 || query.After != nil {
		t.Fatalf("default query = %+v, %v", query, err)
	}
	for _, invalid := range []string{
		"status=", "status=bogus", "status=approved&status=pending", "limit=0", "limit=101",
		"limit=01", "limit=1&limit=2", "after=", "after=garbage", "after=%ZZ",
		"after=" + token + "=", "after=" + strings.Repeat("a", 101), "after=" + token + "&after=" + token,
	} {
		if query, err := discussionQuery(invalid); err == nil {
			t.Errorf("accepted invalid query %q: %+v", invalid, query)
		}
	}
}
