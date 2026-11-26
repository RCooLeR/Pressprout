package downloads

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"pressprout/internal/content"
	"pressprout/internal/storage"
)

// FeaturedHandler runs under the site's public origin mux. Authorization is
// repeated even for HEAD, ranges and conditional requests. A cached hit must
// never turn a withdrawn publication into a 304 response.
func FeaturedHandler(site, host uuid.UUID, store *storage.Store, dir string) http.Handler {
	return articleImageHandler(site, host, dir, content.FeaturedImagePrefix, store.PublishedFeaturedRendition)
}

func InlineHandler(site, host uuid.UUID, store *storage.Store, dir string) http.Handler {
	return articleImageHandler(site, host, dir, content.InlineImagePrefix, store.PublishedInlineRendition)
}

func GalleryHandler(site, host uuid.UUID, store *storage.Store, dir string) http.Handler {
	return articleImageHandler(site, host, dir, content.GalleryImagePrefix, store.PublishedGalleryRendition)
}

func articleImageHandler(site, host uuid.UUID, dir, prefix string, lookup func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) (storage.FeaturedRendition, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		parts, ok := strings.CutPrefix(r.URL.EscapedPath(), prefix)
		first, last, slash := strings.Cut(parts, "/")
		stem, ext := strings.CutSuffix(last, ".jpg")
		article, err1 := uuid.Parse(first)
		version, err2 := uuid.Parse(stem)
		if !ok || !slash || !ext || err1 != nil || err2 != nil || article == uuid.Nil || version == uuid.Nil || first != article.String() || stem != version.String() || r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.NotFound(w, r)
			return
		}
		file, err := lookup(r.Context(), site, host, article, version)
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
