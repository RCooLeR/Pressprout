// Package admin serves the embedded editorial application.
package admin

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed index.html dist social
var Assets embed.FS

// deskRoute matches the addresses of desk screens (media, articles/<id>, tools/404): plain
// segments without a file extension. The desk resolves them in the browser.
var deskRoute = regexp.MustCompile(`^[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)*$`)

// Validators are shared across handlers. Only existing embedded files can add
// entries, and their bytes remain immutable for the lifetime of the process.
var assetValidators sync.Map // map[string]string

// Handler serves the editorial application under /admin/.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		file := strings.TrimPrefix(r.URL.Path, "/admin/")
		chunk, isChunk := strings.CutPrefix(file, "chunks/")
		// Only flat, bundled modules and their license notices are public.
		isChunk = isChunk && fs.ValidPath(chunk) && !strings.Contains(chunk, "/") &&
			(strings.HasSuffix(chunk, ".js") || strings.HasSuffix(chunk, ".js.LEGAL.txt"))
		switch {
		case file == "":
			file = "index.html"
		case file == "admin.css", file == "admin.css.LEGAL.txt":
			file = "dist/" + file
		case file == "social/apple-en.png", file == "social/apple-pl.png", file == "social/apple-uk.png",
			file == "social/google.png", file == "social/google-sans-medium.woff2", file == "social/google-sans-license.txt":
		case file == "admin.js", file == "admin.js.LEGAL.txt", file == "third-party-licenses.txt", isChunk:
			file = "dist/" + file
		case deskRoute.MatchString(file) && !strings.HasPrefix(file, "chunks/") && !strings.HasPrefix(file, "social/"):
			// Every screen has an address under /admin/ so it can be reloaded and shared.
			file = "index.html"
		default:
			http.NotFound(w, r)
			return
		}
		asset, err := Assets.Open(file)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer asset.Close()
		// embed.FS guarantees that each regular file implements io.ReadSeeker.
		// Serve directly from it even for large modules and conditional requests.
		stream := asset.(io.ReadSeeker)
		tag, ok := assetValidators.Load(file)
		if !ok {
			hash := sha256.New()
			if _, err := io.Copy(hash, stream); err != nil {
				http.Error(w, "Cannot read embedded asset", http.StatusInternalServerError)
				return
			}
			tag = `"` + hex.EncodeToString(hash.Sum(nil)) + `"`
			assetValidators.Store(file, tag)
		}
		w.Header().Set("ETag", tag.(string))
		if isChunk {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		switch {
		case strings.HasSuffix(file, ".js"):
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Link", "</admin/third-party-licenses.txt>; rel=\"license\"")
		case strings.HasSuffix(file, ".css"):
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			w.Header().Set("Link", "</admin/third-party-licenses.txt>; rel=\"license\"")
		case strings.HasSuffix(file, ".png"):
			w.Header().Set("Content-Type", "image/png")
		case strings.HasSuffix(file, ".woff2"):
			w.Header().Set("Content-Type", "font/woff2")
		case file == "index.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		default:
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		}
		http.ServeContent(w, r, file, time.Time{}, stream)
	})
}
