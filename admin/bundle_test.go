package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/RCooLeR/Pressprout/modules/commerce/catalog"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func bundleFixture(t *testing.T) (fstest.MapFS, BundleManifest, *extension.Registry) {
	t.Helper()
	builder := extension.NewBuilder()
	if err := catalog.Register(builder); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	var owner extension.ModulePackage
	for _, pkg := range registry.Packages() {
		if pkg.ID == catalog.ModuleID {
			owner = pkg
		}
	}
	manifest := BundleManifest{API: BundleAPI, Version: 1, Owners: []extension.ModulePackage{owner}, SPAPrefixes: []string{"articles", "extensions/commerce/catalog/product-inspector"}}
	files := fstest.MapFS{}
	for _, name := range []string{"admin.js", "admin.css", "third-party-licenses.txt", "chunks/editor-ABCDEFG2.js"} {
		data := []byte("fixture " + name)
		sum := sha256.Sum256(data)
		files[name] = &fstest.MapFile{Data: data}
		manifest.Files = append(manifest.Files, BundleFile{name, int64(len(data)), hex.EncodeToString(sum[:])})
	}
	return files, manifest, registry
}
func fixtureManifest(t *testing.T, files fstest.MapFS, manifest BundleManifest) {
	t.Helper()
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	files["admin-bundle.json"] = &fstest.MapFile{Data: raw}
}

func TestBundleClosureAndServing(t *testing.T) {
	files, manifest, registry := bundleFixture(t)
	fixtureManifest(t, files, manifest)
	bundle, err := LoadBundle(files)
	if err != nil {
		t.Fatal(err)
	}
	if err := bundle.CheckRegistry(registry); err != nil {
		t.Fatal(err)
	}
	manifest.Owners[0].Digest = strings.Repeat("f", 64)
	fixtureManifest(t, files, manifest)
	other, err := LoadBundle(files)
	if err != nil {
		t.Fatal(err)
	}
	if other.CheckRegistry(registry) == nil {
		t.Fatal("different package accepted")
	}
	// Snapshot bytes and paths cannot be changed through the original filesystem.
	files["admin.js"].Data = []byte("mutated")
	handler := HandlerWithBundle(bundle)
	for _, test := range []struct {
		method, path string
		status       int
		contains     string
	}{{"GET", "/admin/admin.js", 200, "fixture admin.js"}, {"HEAD", "/admin/admin.js", 200, ""}, {"GET", "/admin/articles/123", 200, "pressprout-admin"}, {"GET", "/admin/extensions/commerce/catalog/product-inspector", 200, "pressprout-admin"}, {"GET", "/admin/unknown", 404, ""}, {"GET", "/admin/chunks/missing-ABCDEFG2.js", 404, ""}, {"GET", "/admin/chunks/not-a-route", 404, ""}, {"GET", "/admin/admin.js.map", 404, ""}, {"GET", "/admin/../admin.js", 404, ""}, {"POST", "/admin/admin.js", 405, ""}} {
		t.Run(test.method+test.path, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.path, nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status || !strings.Contains(response.Body.String(), test.contains) {
				t.Fatalf("status %d", response.Code)
			}
			if test.method == "HEAD" && response.Body.Len() != 0 {
				t.Fatal("HEAD returned bytes")
			}
			assertNoCacheHeaders(t, test.method+" "+test.path, response.Header())
		})
	}
	request := httptest.NewRequest("GET", "/admin/chunks/editor-ABCDEFG2.js", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing chunk security header")
	}
	assertNoCacheHeaders(t, "GET /admin/chunks/editor-ABCDEFG2.js", response.Header())
	request.Header.Set("If-None-Match", `"stale-etag"`)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("expected fresh 200 without conditional caching, got %d", response.Code)
	}
	assertNoCacheHeaders(t, "conditional GET /admin/chunks/editor-ABCDEFG2.js", response.Header())
}

func TestBundleRejectsInvalidClosure(t *testing.T) {
	for _, kind := range []string{"unhashed-chunk", "traversal", "digest", "unlisted", "duplicate-case", "symlink", "unknown-field", "duplicate-json"} {
		t.Run(kind, func(t *testing.T) {
			files, manifest, _ := bundleFixture(t)
			switch kind {
			case "unhashed-chunk":
				manifest.Files[3].Path = "chunks/editor.js"
			case "traversal":
				manifest.Files[0].Path = "../admin.js"
			case "digest":
				manifest.Files[0].SHA256 = strings.Repeat("0", 64)
			case "unlisted":
				files["chunks/extra-ABCDEFG2.js"] = &fstest.MapFile{Data: []byte("extra")}
			case "duplicate-case":
				file := manifest.Files[0]
				file.Path = "ADMIN.JS"
				manifest.Files = append(manifest.Files, file)
			case "symlink":
				files["admin.js"].Mode = fs.ModeSymlink
			}
			fixtureManifest(t, files, manifest)
			if kind == "unknown-field" {
				files["admin-bundle.json"].Data = []byte(strings.Replace(string(files["admin-bundle.json"].Data), `"version":1`, `"version":1,"scripts":[]`, 1))
			}
			if kind == "duplicate-json" {
				files["admin-bundle.json"].Data = []byte(strings.Replace(string(files["admin-bundle.json"].Data), `"version":1`, `"version":1,"version":1`, 1))
			}
			if _, err := LoadBundle(files); err == nil {
				t.Fatal("invalid closure accepted")
			}
		})
	}
}
