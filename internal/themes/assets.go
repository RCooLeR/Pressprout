package themes

import (
	"bytes"
	"net/http"
	"path"
	"strings"
	"time"
)

// AssetPrefix is reserved for fingerprinted public theme assets.
const AssetPrefix = "/theme-assets/"

var assetTypes = map[string]string{
	".avif":  "image/avif",
	".css":   "text/css; charset=utf-8",
	".gif":   "image/gif",
	".ico":   "image/x-icon",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".js":    "text/javascript; charset=utf-8",
	".png":   "image/png",
	".svg":   "image/svg+xml",
	".webp":  "image/webp",
	".woff":  "font/woff",
	".woff2": "font/woff2",
}

func assetURL(ref Reference, name string) string {
	return AssetPrefix + ref.ID + "/" + ref.Version + "/" + ref.Digest + "/" + name
}

// assetNoIndex reports whether a theme asset is a code, font, icon or SVG
// resource that search engines should never index as a standalone page. Raster
// images stay eligible for image search and social previews.
func assetNoIndex(file string) bool {
	switch path.Ext(file) {
	case ".css", ".ico", ".js", ".svg", ".woff", ".woff2":
		return true
	default:
		return false
	}
}

// AssetHandler serves declared assets for fingerprinted installed releases.
func (r *Repository) AssetHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		raw := req.URL.EscapedPath()
		tail, ok := strings.CutPrefix(raw, AssetPrefix)
		parts := strings.SplitN(tail, "/", 5)
		if !ok || len(parts) != 4 || !portableName(parts[3]) || !digestPattern.MatchString(parts[2]) {
			http.NotFound(w, req)
			return
		}
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		s, err := r.snapshot(Reference{ID: parts[0], Version: parts[1], Digest: parts[2]})
		if err != nil {
			http.NotFound(w, req)
			return
		}
		file, ok := s.release.Assets[parts[3]]
		if !ok {
			http.NotFound(w, req)
			return
		}
		data := s.files[file]
		if data == nil {
			data = s.generated[file]
		}
		w.Header().Set("Content-Type", assetTypes[path.Ext(file)])
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		if assetNoIndex(file) {
			w.Header().Set("X-Robots-Tag", "noindex")
		}
		w.Header().Set("ETag", `"`+hash(data)+`"`)
		http.ServeContent(w, req, file, time.Time{}, bytes.NewReader(data))
	})
}
