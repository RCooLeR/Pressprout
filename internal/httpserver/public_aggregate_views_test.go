package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type aggregateFenceFixture struct {
	*contentAPIFixture
	fenceError error
	fences     int
}

func (f *aggregateFenceFixture) LookupPublicPage(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
	return f.page, f.err
}
func (f *aggregateFenceFixture) RecheckPublicAggregates(context.Context, *storage.PublicAggregatePage) error {
	f.fences++
	return f.fenceError
}
func TestPublicAggregateHTMLFinalFenceOwnsConditionalAndFailureHeaders(t *testing.T) {
	fixture := &aggregateFenceFixture{contentAPIFixture: &contentAPIFixture{}}
	handler := &publicHandler{lookup: fixture}
	for _, failure := range []bool{false, true} {
		fixture.fenceError = nil
		if failure {
			fixture.fenceError = storage.ErrConflict
		}
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			request := httptest.NewRequest(method, "https://example.test/page", nil)
			request.Header.Set("If-None-Match", "*")
			response := httptest.NewRecorder()
			response.Header().Set("ETag", "stale")
			response.Header().Set("Last-Modified", "stale")
			before := fixture.fences
			handler.writeArticle(response, request, representation{body: []byte("SAFE-VIEW"), language: "en", etag: "stale", aggregates: &storage.PublicAggregatePage{}}, true)
			want := 200
			if failure {
				want = 503
			}
			if response.Code != want || fixture.fences != before+1 || response.Header().Get("ETag") != "" || response.Header().Get("Last-Modified") != "" || !strings.Contains(response.Header().Get("Cache-Control"), "no-store") {
				t.Fatal("conditional/failure path bypassed final fence or retained validators")
			}
			if failure && strings.Contains(response.Body.String(), "SAFE-VIEW") || method == http.MethodHead && response.Body.Len() != 0 {
				t.Fatal("failure or HEAD emitted offered bytes")
			}
		}
	}
}
func TestPublicAggregateAPIFailureIsBufferedBeforeAnyOfferedBytes(t *testing.T) {
	fixture := &aggregateFenceFixture{contentAPIFixture: &contentAPIFixture{}, fenceError: storage.ErrConflict}
	api, err := NewContentAPI(uuid.New(), uuid.New(), "https://example.test", fixture, false, "")
	if err != nil {
		t.Fatal(err)
	}
	page := storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{Locale: "en", Title: "SAFE-VIEW", Path: "/page"}, Body: []byte("[]")}, PublicAggregates: &storage.PublicAggregatePage{}}
	for _, format := range []string{"json", "markdown"} {
		response := httptest.NewRecorder()
		response.Header().Set("ETag", "stale")
		response.Header().Set("Last-Modified", "stale")
		request := httptest.NewRequest("GET", "https://example.test/page", nil)
		request.Header.Set("If-None-Match", "*")
		api.sendPublicDetail(t.Context(), response, request, page, format, uuid.Nil)
		if response.Code != 503 || response.Header().Get("ETag") != "" || response.Header().Get("Last-Modified") != "" || strings.Contains(response.Body.String(), "SAFE-VIEW") {
			t.Fatal("buffer/fence error committed a dynamic representation")
		}
	}
	if fixture.fences != 2 {
		t.Fatal("a representation skipped its final native fence")
	}
}
