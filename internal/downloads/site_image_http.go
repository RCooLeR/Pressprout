package downloads

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// SiteImageHandler serves the public renditions of the site's SEO images
// (default social image, organization logo) under content.SiteImagePrefix.
// A version is public only while the site's SEO settings name it and its
// operator-approved public rendition exists; both are checked per request.
func SiteImageHandler(site uuid.UUID, store *storage.Store, dir string) http.Handler {
	return siteImageHandler(site, dir, store.SiteSEOImageRendition, publicImageVariants)
}

func siteImageHandler(site uuid.UUID, dir string, lookup func(context.Context, uuid.UUID, uuid.UUID) (storage.FeaturedRendition, error), variants *approvedImageVariants) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		version, preset, variant, ok := parseSiteImage(r.URL.EscapedPath())
		if !ok || r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.NotFound(w, r)
			return
		}
		if variant {
			var finish func()
			r, finish, ok = beginVariantRequest(w, r)
			if !ok {
				return
			}
			defer finish()
		}
		file, err := lookup(r.Context(), site, version)
		if errors.Is(err, storage.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		// Site SEO images are raster only; storage returns JPEG renditions.
		if file.MediaType == content.SVGRendition {
			http.NotFound(w, r)
			return
		}
		if variant {
			serveApprovedVariant(w, r, dir, file, preset, func(ctx context.Context) (storage.FeaturedRendition, error) { return lookup(ctx, site, version) }, variants)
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
