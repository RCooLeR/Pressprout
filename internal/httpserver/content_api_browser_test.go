package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type browserContentReader struct {
	contentAPIFixture
	withdrawn atomic.Bool
}

func (f *browserContentReader) ReadPublicContent(ctx context.Context, site, host uuid.UUID, path string) (storage.PublicRenderGate, storage.PublicPage, error) {
	if f.withdrawn.Load() {
		return storage.PublicRenderGate{}, storage.PublicPage{}, storage.ErrNotFound
	}
	return f.contentAPIFixture.ReadPublicContent(ctx, site, host, path)
}

// Run explicitly with PRESSPROUT_PUBLIC_API_BROWSER=1 after installing the
// admin's Playwright dependency and Chromium. This exercises the real Go HTTP
// handler through browser CORS enforcement, not a mocked JavaScript response.
func TestContentAPIBrowserContract(t *testing.T) {
	if os.Getenv("PRESSPROUT_PUBLIC_API_BROWSER") != "1" {
		t.Skip("set PRESSPROUT_PUBLIC_API_BROWSER=1 for the Chromium CORS contract")
	}
	frontend := func() *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!doctype html><title>Public API client</title>"))
		}))
	}
	allowed, denied := frontend(), frontend()
	defer allowed.Close()
	defer denied.Close()
	reader := &browserContentReader{contentAPIFixture: contentAPIFixture{page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{
		PublishedItem: storage.PublishedItem{ContentID: uuid.New(), Path: "/guide", Locale: "en", Title: "Public guide"},
		Body:          json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`),
	}}}}
	var api *ContentAPI
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fixture/withdraw" && r.Method == http.MethodPost {
			reader.withdrawn.Store(true)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		api.ServeHTTP(w, r)
	}))
	apiOrigin := "http://" + server.Listener.Addr().String()
	var err error
	api, err = NewContentAPI(uuid.New(), uuid.New(), apiOrigin, reader, false, "", allowed.URL)
	if err != nil {
		t.Fatal(err)
	}
	server.Start()
	defer server.Close()
	command := exec.CommandContext(t.Context(), "node", filepath.Join("..", "..", "scripts", "test-public-content-cors.mjs"), apiOrigin, allowed.URL, denied.URL)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("browser CORS contract: %v\n%s", err, output)
	} else {
		t.Log(string(output))
	}
}
