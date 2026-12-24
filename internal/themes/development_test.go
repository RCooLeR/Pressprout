package themes

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

const developmentManifest = `{"id":"studio.preview","version":"1.0.0","theme_api":"1.0.0","entrypoints":["single"],"assets":{"site":"assets/site.css"}}`
const developmentTemplate = `<html><head><link rel="stylesheet" href="{{asset "site"}}"></head><body>{{.Content.Title}}</body></html>`

func developmentWrite(t *testing.T, source, file, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(source, filepath.FromSlash(file)), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func developmentLinks(t *testing.T, renderer *rendering.Renderer) []string {
	t.Helper()
	var output bytes.Buffer
	if err := renderer.Render(&output, rendering.Page{Locale: "en", Title: "Preview article"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "Preview article") {
		t.Fatalf("missing article: %s", &output)
	}
	matches := regexp.MustCompile(`href="([^"]+)"`).FindAllStringSubmatch(output.String(), -1)
	links := make([]string, len(matches))
	for i, match := range matches {
		links[i] = match[1]
	}
	if len(links) == 0 {
		t.Fatalf("no asset links: %s", &output)
	}
	return links
}

func developmentResponse(t *testing.T, handler http.Handler, method, target, tag string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	if tag != "" {
		req.Header.Set("If-None-Match", tag)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response
}

func developmentTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		files[relative] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestPreparedThemeDevelopmentHTTPAndRejectedCandidate(t *testing.T) {
	repo := newTestRepository(t)
	source := writePackage(t, map[string]string{"theme.json": developmentManifest, "templates/single.html": developmentTemplate, "assets/site.css": "body{color:red}"})
	installed, err := repo.Install(source)
	if err != nil {
		t.Fatal(err)
	}
	installedBytes := developmentTree(t, repo.dir)
	development, err := repo.NewDevelopment(source)
	if err != nil {
		t.Fatal(err)
	}
	initial := development.Renderer()
	unchanged, err := development.Reload()
	if err != nil || unchanged != initial {
		t.Fatal("identical bytes did not reuse renderer", err)
	}
	first := developmentLinks(t, initial)[0]
	if first != assetURL(installed.Reference, "site") {
		t.Fatal("preview does not use fingerprinted package URL")
	}
	server := httptest.NewServer(development)
	defer server.Close()
	fetch := func(target, want string) {
		t.Helper()
		response, err := server.Client().Get(server.URL + target)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != 200 || string(body) != want {
			t.Fatalf("asset: %d %s %v", response.StatusCode, body, err)
		}
	}
	fetch(first, "body{color:red}")
	developmentWrite(t, source, "assets/site.css", "body{color:blue}")
	later, err := development.Reload()
	if err != nil || later == initial {
		t.Fatal("valid mutable same-version edit failed", err)
	}
	second := developmentLinks(t, later)[0]
	if first == second {
		t.Fatal("edited CSS kept its old fingerprint URL")
	}
	fetch(second, "body{color:blue}")
	fetch(first, "body{color:red}")
	developmentWrite(t, source, "templates/single.html", "{{")
	developmentWrite(t, source, "assets/site.css", "body{color:green}")
	if _, err := development.Reload(); err == nil {
		t.Fatal("invalid template accepted")
	}
	if development.Renderer() != later || developmentLinks(t, development.Renderer())[0] != second {
		t.Fatal("rejected candidate replaced the renderer")
	}
	fetch(second, "body{color:blue}")
	if !reflect.DeepEqual(installedBytes, developmentTree(t, repo.dir)) {
		t.Fatal("preview changed installed same-ID/version bytes")
	}
	if _, err := repo.Inspect(source); err == nil {
		t.Fatal("normal immutable inspection accepted mutable invalid source")
	}
}

func TestPreparedThemeDevelopmentTokensParentsAndReadOnly(t *testing.T) {
	t.Run("generated memory assets without repository", func(t *testing.T) {
		directory := filepath.Join(t.TempDir(), "absent")
		repo, err := Open(directory)
		if err != nil {
			t.Fatal(err)
		}
		source := writePackage(t, map[string]string{"theme.json": `{"id":"preview.tokens","version":"1.0.0","theme_api":"1.0.0","tokens":{"accent":{"type":"color","label":"Accent","value":"#123456"}}}`, "templates/single.html": `<link href="{{asset "tokens"}}">{{.Content.Title}}`})
		before := developmentTree(t, source)
		development, err := repo.NewDevelopment(source)
		if err != nil {
			t.Fatal(err)
		}
		link := developmentLinks(t, development.Renderer())[0]
		response := developmentResponse(t, development, "GET", link, "")
		if response.Code != 200 || !strings.Contains(response.Body.String(), "--theme-accent: #123456;") {
			t.Fatalf("generated CSS: %d %s", response.Code, response.Body)
		}
		if !reflect.DeepEqual(before, developmentTree(t, source)) {
			t.Fatal("preview wrote source/generated token CSS")
		}
		if _, err := os.Stat(directory); !os.IsNotExist(err) {
			t.Fatal("preview created repository", err)
		}
	})
	t.Run("exact installed parent assets", func(t *testing.T) {
		repo := newTestRepository(t)
		parent := installTokenParent(t, repo)
		source := writePackage(t, map[string]string{"theme.json": `{"id":"preview.child","version":"1.0.0","theme_api":"1.0.0","parent":{"id":"studio.tokens","version":"1.0.0"},"tokens":{"accent":{"value":"#123456"}}}`})
		sourceBefore, repoBefore := developmentTree(t, source), developmentTree(t, repo.dir)
		development, err := repo.NewDevelopment(source)
		if err != nil {
			t.Fatal(err)
		}
		links := developmentLinks(t, development.Renderer())
		if len(links) != 2 || links[1] != assetURL(parent.Reference, "site") {
			t.Fatalf("parent asset URL: %v", links)
		}
		if got := developmentResponse(t, development, "GET", links[1], ""); got.Code != 200 || got.Body.String() != "h1{color:var(--theme-accent)}" {
			t.Fatalf("parent asset fallback: %d %s", got.Code, got.Body)
		}
		if got := developmentResponse(t, development, "GET", links[0], ""); got.Code != 200 || !strings.Contains(got.Body.String(), "--theme-accent: #123456;") {
			t.Fatalf("child token override: %d %s", got.Code, got.Body)
		}
		if !reflect.DeepEqual(sourceBefore, developmentTree(t, source)) || !reflect.DeepEqual(repoBefore, developmentTree(t, repo.dir)) {
			t.Fatal("preview wrote source or repository")
		}
		other := newTestRepository(t)
		if _, err := other.NewDevelopment(source); err == nil {
			t.Fatal("preview ignored missing exact parent")
		}
		developmentWrite(t, repo.dir, "studio.tokens/1.0.0/package/assets/site.css", "tampered")
		previous := development.Renderer()
		if _, err := development.Reload(); err == nil || development.Renderer() != previous {
			t.Fatal("tampered parent was accepted or replaced renderer")
		}
	})
}

func TestPreparedThemeDevelopmentRetentionAndHTTPBoundary(t *testing.T) {
	repo := newTestRepository(t)
	source := writePackage(t, map[string]string{"theme.json": developmentManifest, "templates/single.html": developmentTemplate, "assets/site.css": "edition-0"})
	development, err := repo.NewDevelopment(source)
	if err != nil {
		t.Fatal(err)
	}
	links := []string{developmentLinks(t, development.Renderer())[0]}
	for i := 1; i <= 4; i++ {
		developmentWrite(t, source, "assets/site.css", fmt.Sprintf("edition-%d", i))
		if _, err := development.Reload(); err != nil {
			t.Fatal(err)
		}
		links = append(links, developmentLinks(t, development.Renderer())[0])
	}
	if len(development.history) != developmentSnapshots {
		t.Fatalf("retained %d snapshots", len(development.history))
	}
	if got := developmentResponse(t, development, "GET", links[0], ""); got.Code != 404 {
		t.Fatalf("evicted asset status %d", got.Code)
	}
	for i := 1; i <= 4; i++ {
		if got := developmentResponse(t, development, "GET", links[i], ""); got.Code != 200 || got.Body.String() != fmt.Sprintf("edition-%d", i) {
			t.Fatalf("retained asset %d: %d %s", i, got.Code, got.Body)
		}
	}
	// Revisiting an older candidate moves it to the front without duplicates.
	developmentWrite(t, source, "assets/site.css", "edition-2")
	if _, err := development.Reload(); err != nil {
		t.Fatal(err)
	}
	if len(development.history) != 4 || developmentLinks(t, development.Renderer())[0] != links[2] {
		t.Fatal("revisited snapshot retention changed")
	}
	latest := links[2]
	get := developmentResponse(t, development, "GET", latest, "")
	if get.Header().Get("Content-Type") != "text/css; charset=utf-8" || get.Header().Get("X-Content-Type-Options") != "nosniff" || get.Header().Get("X-Robots-Tag") != "noindex" || !strings.Contains(get.Header().Get("Cache-Control"), "immutable") || get.Header().Get("ETag") == "" {
		t.Fatalf("asset headers: %v", get.Header())
	}
	head := developmentResponse(t, development, "HEAD", latest, "")
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("ETag") != get.Header().Get("ETag") || head.Header().Get("Content-Length") != get.Header().Get("Content-Length") {
		t.Fatal("HEAD representation mismatch")
	}
	cached := developmentResponse(t, development, "GET", latest, get.Header().Get("ETag"))
	if cached.Code != 304 || cached.Body.Len() != 0 {
		t.Fatal("conditional asset response failed")
	}
	post := developmentResponse(t, development, "POST", latest, "")
	if post.Code != 405 || post.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST: %d %v", post.Code, post.Header())
	}
	for _, target := range []string{AssetPrefix + "../theme.json", latest + "/extra", strings.Replace(latest, "/site", "/%73ite", 1), AssetPrefix + "studio.preview/1.0.0/bad/site", strings.TrimSuffix(latest, "site") + "theme.json"} {
		if got := developmentResponse(t, development, "GET", target, ""); got.Code != 404 {
			t.Fatalf("source/path exposure %s: %d", target, got.Code)
		}
	}
}

func TestPreparedThemeDevelopmentConcurrentReloadAndRead(t *testing.T) {
	repo := newTestRepository(t)
	source := writePackage(t, map[string]string{"theme.json": developmentManifest, "templates/single.html": developmentTemplate, "assets/site.css": "stable"})
	development, err := repo.NewDevelopment(source)
	if err != nil {
		t.Fatal(err)
	}
	link := developmentLinks(t, development.Renderer())[0]
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			for range 10 {
				var html bytes.Buffer
				if err := development.Renderer().Render(&html, rendering.Page{Locale: "en", Title: "Concurrent"}); err != nil || !strings.Contains(html.String(), link) {
					t.Errorf("concurrent renderer: %v %s", err, &html)
					return
				}
				if got := developmentResponse(t, development, "GET", link, ""); got.Code != 200 || got.Body.String() != "stable" {
					t.Errorf("concurrent asset: %d %s", got.Code, got.Body)
					return
				}
				if _, err := development.Reload(); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	workers.Wait()
}

// Valid replacements publish renderer and asset snapshots while requests use
// earlier references; all four editions fit inside the documented retention.
func TestPreparedThemeDevelopmentConcurrentCandidateSelection(t *testing.T) {
	repo := newTestRepository(t)
	source := writePackage(t, map[string]string{"theme.json": developmentManifest, "templates/single.html": developmentTemplate, "assets/site.css": "edition-0"})
	development, err := repo.NewDevelopment(source)
	if err != nil {
		t.Fatal(err)
	}
	var readers sync.WaitGroup
	stop := make(chan struct{})
	started := make(chan struct{}, 8)
	for range 8 {
		readers.Go(func() {
			started <- struct{}{}
			for {
				select {
				case <-stop:
					return
				default:
				}
				var html bytes.Buffer
				if err := development.Renderer().Render(&html, rendering.Page{Locale: "en", Title: "Concurrent"}); err != nil {
					t.Error(err)
					return
				}
				match := regexp.MustCompile(`href="([^"]+)"`).FindStringSubmatch(html.String())
				if len(match) != 2 {
					t.Errorf("missing asset: %s", &html)
					return
				}
				response := developmentResponse(t, development, "GET", match[1], "")
				if response.Code != 200 || !strings.HasPrefix(response.Body.String(), "edition-") {
					t.Errorf("selected renderer asset: %d %s", response.Code, response.Body)
					return
				}
			}
		})
	}
	for range 8 {
		<-started
	}
	for i := 1; i <= 3; i++ {
		developmentWrite(t, source, "assets/site.css", fmt.Sprintf("edition-%d", i))
		if _, err := development.Reload(); err != nil {
			t.Error(err)
			break
		}
	}
	close(stop)
	readers.Wait()
}
