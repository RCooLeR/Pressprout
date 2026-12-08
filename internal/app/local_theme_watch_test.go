package app

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestLocalThemeWatchRetainsValidHTTPPresentation(t *testing.T) {
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, "templates"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(directory, "templates", "single.html")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		// A same-size edit with the old timestamp must still be discovered.
		if err := os.Chtimes(file, time.Unix(100, 0), time.Unix(100, 0)); err != nil {
			t.Fatal(err)
		}
	}
	markup := `<html lang="{{.Locale}}"{{if rtl .Locale}} dir="rtl"{{end}}><body>First {{.Content.Title}}{{range .Content.Translations}}<a href="{{.URL}}">{{.Label}}</a>{{end}}</body></html>`
	write(markup)
	initial, err := rendering.Load(directory)
	if err != nil {
		t.Fatal(err)
	}
	watch := newLocalThemeWatch(directory, initial)
	var seconds atomic.Int64
	base := time.Now()
	watch.now = func() time.Time { return base.Add(time.Duration(seconds.Load()) * time.Second) }
	watch.next = base.Add(time.Second)
	rejections := 0
	watch.rejected = func(context.Context, error) { rejections++ }
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		theme, err := watch.theme(r.Context())
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		if err := theme.Render(w, rendering.Page{Locale: "ar", Title: "Guide", Translations: []rendering.ArticleTranslation{{Locale: "uk", URL: "/uk/guide", Label: "Українська"}}}); err != nil {
			t.Error(err)
		}
	})
	request := func(want string) {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest("GET", "/guide", nil))
		for _, part := range []string{want, `dir="rtl"`, `href="/uk/guide"`} {
			if response.Code != 200 || !strings.Contains(response.Body.String(), part) {
				t.Fatalf("theme response lacks %s: %s", part, response.Body)
			}
		}
	}
	request("First")
	write(strings.Replace(markup, "First", "Later", 1))
	request("First") // Requests in the same poll window retain the prior snapshot.
	seconds.Add(2)
	request("Later")
	write("{{")
	seconds.Add(2)
	request("Later")
	seconds.Add(2)
	request("Later")
	if rejections != 1 {
		t.Fatalf("identical invalid source was reported %d times", rejections)
	}
	write(strings.Replace(markup, "First", "Fixed", 1))
	seconds.Add(2)
	request("Fixed")
	if err := os.Rename(directory, directory+"-moved"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Rename(directory+"-moved", directory) })
	seconds.Add(2)
	request("Fixed")
	if rejections != 2 {
		t.Fatal("missing source directory did not retain and report the last valid renderer")
	}
}

func TestLocalThemeWatchConcurrentReadersAndCancellation(t *testing.T) {
	initial, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := rendering.LoadEntries(map[string]string{"single.html": "Updated"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	watch := newLocalThemeWatch("fixture", initial)
	watch.next = time.Time{}
	started, release := make(chan struct{}), make(chan struct{})
	var loads atomic.Int32
	watch.load = func() (*rendering.Renderer, error) {
		loads.Add(1)
		close(started)
		<-release
		return candidate, nil
	}
	finished := make(chan *rendering.Renderer, 1)
	go func() { value, _ := watch.theme(t.Context()); finished <- value }()
	<-started
	for range 10 {
		current, err := watch.theme(t.Context())
		if err != nil || current != initial {
			t.Fatal("concurrent reader did not retain the previous snapshot")
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := watch.theme(canceled); !errors.Is(err, context.Canceled) {
		t.Fatal("watcher ignored canceled request")
	}
	close(release)
	if current := <-finished; current != candidate || loads.Load() != 1 {
		t.Fatal("candidate was not atomically selected once")
	}
}

func TestLocalThemeWatchRequiresLocalDirectory(t *testing.T) {
	var output bytes.Buffer
	err := Run(t.Context(), []string{"pressprout", "serve", "--watch-theme"}, &output)
	if err == nil || err.Error() != "watch-theme requires theme-dir or theme-source" {
		t.Fatalf("watch flag validation ran after database access: %v", err)
	}
}
