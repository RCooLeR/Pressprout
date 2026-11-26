package downloads

import (
	"net/http"
	"os"
	"time"

	"pressprout/internal/storage"
)

// ServePrivateFeaturedRendition serves an approved JPEG after the caller has
// validated the preview grant against the rendition's pinned revision.
func ServePrivateFeaturedRendition(w http.ResponseWriter, r *http.Request, dir string, rendition storage.FeaturedRendition) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer root.Close()
	blob, err := openBlob(root, rendition.Checksum, rendition.Size)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer blob.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeContent(w, r, "cover.jpg", time.Time{}, blob)
}
