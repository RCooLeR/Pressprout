package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/app"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/RCooLeR/Pressprout/pkg/host"
	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
)

type serverNotice chan string

func (n serverNotice) Write(p []byte) (int, error) {
	n <- string(p)
	return len(p), nil
}

func TestCustomBlockHTTPIntegration(t *testing.T) {
	engine, dsn := app.ManagedTestDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	dir := t.TempDir()
	writeFile := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	jsonFile := func(name string, value map[string]any) string {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return writeFile(name, data)
	}
	args := []string{"pressprout", "--engine", string(engine), "--dsn-file", writeFile("db.dsn", []byte(dsn))}

	const moduleID, blockID = "fixture.http-blocks", "fixture.banner"
	register := func(builder *extension.Builder) error {
		manifest := fstest.MapFS{
			"module.json": &fstest.MapFile{Data: []byte(`{
				"id":"` + moduleID + `",
				"version":"1.0.0",
				"extension_api":"^1.0.0",
				"kind":"trusted-go",
				"dependencies":{"core.content":"^1.0.0"},
				"blocks":[{"id":"` + blockID + `","version":1}]
			}`)},
		}
		return builder.ModuleWithHandlers(manifest, extension.Handlers{
			Renderers: map[string]extension.BlockRenderer{
				blockID: func(ctx context.Context, in extension.BlockInput) (extension.BlockOutput, error) {
					if err := ctx.Err(); err != nil {
						return extension.BlockOutput{}, err
					}
					var attrs struct {
						Message string `json:"message"`
					}
					if err := json.Unmarshal(in.Attributes, &attrs); err != nil {
						return extension.BlockOutput{}, err
					}
					return extension.BlockOutput{Text: in.Locale + ": " + attrs.Message}, nil
				},
			},
		})
	}
	run := func(sub ...string) {
		t.Helper()
		if err := host.Run(ctx, slices.Concat(args, sub), io.Discard, register); err != nil {
			t.Fatalf("%s: %v", sub[0], err)
		}
	}

	site, typ, publicationHost, item, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	run("migrate", "--type-file", jsonFile("type.json", map[string]any{
		"site_id": site, "type_id": typ, "namespace": "editorial", "key": "news", "label": "News",
	}))
	run("module", "enable", "--module", moduleID)
	const route, originHost = "/en/custom-block", "pressprout.test"
	run("content", "create", "--file", jsonFile("create.json", map[string]any{
		"site_id": site, "type_id": typ, "content_id": item, "owner_id": actor, "editor_id": actor,
		"locale": "en", "slug": "custom-block", "title": "Custom block",
		"body": map[string]any{"format": "pressprout.blocks", "version": 1, "blocks": []map[string]any{
			{"id": uuid.New(), "type": "core.paragraph", "version": 1, "attrs": map[string]string{"text": "Native paragraph"}},
			{"id": uuid.New(), "type": blockID, "version": 1, "attrs": map[string]string{"message": "Compiled <banner>"}},
		}},
	}))
	run("content", "publish", "--file", jsonFile("publish.json", map[string]any{
		"site_id": site, "content_id": item, "actor_id": actor, "host_id": publicationHost,
		"expected_version": 1, "revision": 1, "path": route, "visibility": "public",
	}))
	if err := os.Mkdir(filepath.Join(dir, "templates"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(filepath.Join("templates", "single-news.html"), []byte(
		`<head>{{.Head}}</head><article>{{range .Content.Blocks}}<p>{{.Text}}</p>{{end}}</article>`))

	hooks := metadata.Hooks{Page: func(_ context.Context, page metadata.Page) (metadata.Overrides, error) {
		if page.ContentID != item || page.SiteID != site || page.HostID != publicationHost ||
			page.TypeID != typ || page.TypeKey != "news" || page.CanonicalURL != "https://"+originHost+route+"/" {
			return metadata.Overrides{}, fmt.Errorf("unexpected public edition: %+v", page.Identity)
		}
		description := page.Locale + " | " + page.Resolved.Title
		return metadata.Overrides{Description: &description}, nil
	}}
	serverCtx, stop := context.WithCancel(ctx)
	defer stop()
	notice, stopped := make(serverNotice, 1), make(chan error, 1)
	go func() {
		stopped <- host.RunWithMetadata(serverCtx, slices.Concat(args, []string{
			"serve", "--site-id", site.String(), "--host-id", publicationHost.String(),
			"--listen", "127.0.0.1:0", "--ops-listen", "127.0.0.1:0",
			"--public-origin", "https://" + originHost, "--theme-dir", dir,
		}), notice, host.Options{Modules: []func(*extension.Builder) error{register}}, hooks)
	}()
	var address, operations string
	select {
	case startup := <-notice:
		defer func() {
			stop()
			select {
			case err := <-stopped:
				if err != nil {
					t.Errorf("server shutdown: %v", err)
				}
			case <-time.After(12 * time.Second):
				t.Error("server failed to drain")
			}
		}()
		if _, err := fmt.Sscanf(startup, "Public HTTP listening on %s\nOperations HTTP listening on %s", &address, &operations); err != nil {
			t.Fatalf("server addresses: %v", err)
		}
	case err := <-stopped:
		t.Fatalf("server startup: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	client := http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	assertRendered := func(enabled bool) {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+route+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Host = originHost
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		html := string(body)
		if response.StatusCode != http.StatusOK || !strings.Contains(html, "<p>Native paragraph</p>") ||
			!strings.Contains(html, `<meta name="description" content="en | Custom block">`) ||
			strings.Contains(html, "<p>en: Compiled &lt;banner&gt;</p>") != enabled {
			t.Fatalf("module enabled=%t: got status %d and body %q", enabled, response.StatusCode, html)
		}
	}
	assertRendered(true)
	run("module", "disable", "--module", moduleID)
	assertRendered(false)
	run("module", "enable", "--module", moduleID)
	assertRendered(true)
}
