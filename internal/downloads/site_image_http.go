package downloads

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"pressprout/internal/content"
	"pressprout/internal/storage"
)

// SiteImageHandler serves the public renditions of the site's SEO images
// (default social image, organization logo) under content.SiteImagePrefix.
// A version is public only while the site's SEO settings name it and its
// operator-approved public rendition exists; both are checked per request.
func SiteImageHandler(site uuid.UUID, store *storage.Store, dir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		name, ok := strings.CutPrefix(r.URL.EscapedPath(), content.SiteImagePrefix)
		stem, ext := strings.CutSuffix(name, ".jpg")
		version, err := uuid.Parse(stem)
		if !ok || !ext || err != nil || version == uuid.Nil || stem != version.String() || r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.NotFound(w, r)
			return
		}
		file, err := store.SiteSEOImageRendition(r.Context(), site, version)
		if errors.Is(err, storage.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer root.Close()
		blob, err := openBlob(root, file.Checksum, file.Size)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer blob.Close()
		w.Header().Set("Cache-Control", "public, no-cache, must-revalidate")
		w.Header().Set("ETag", `"`+file.Checksum+`"`)
		w.Header().Set("Content-Type", "image/jpeg")
		http.ServeContent(w, r, "image.jpg", time.Time{}, blob)
	})
}
