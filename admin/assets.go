// Package admin serves the embedded editorial application.
package admin

import (
	"embed"
	"io"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
)

//go:embed index.html dist social
var Assets embed.FS

// deskRoute matches the addresses of desk screens (media, articles/<id>, tools/404): plain
// segments without a file extension. The desk resolves them in the browser.
var deskRoute = regexp.MustCompile(`^[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)*$`)

// setNoCacheHeaders prevents browsers, CDNs and shared proxies from storing any
// Desk documents, stable asset names or errors. Successful versioned scripts
// override these headers at response time.
func setNoCacheHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("CDN-Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	h.Set("Expires", "0")
}

// Handler serves the editorial application under /admin/.
func Handler() http.Handler {
	var encodings assetEncodings
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setNoCacheHeaders(w)
		w.Header().Set("X-Content-Type-Options", "nosniff")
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
		stream := asset.(io.ReadSeeker)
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
		encodings.serve(w, r, strings.TrimPrefix(file, "dist/"), stream)
	})
}
