package downloads

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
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
	return articleImageHandlerUsing(site, host, dir, prefix, lookup, publicImageVariants)
}

func articleImageHandlerUsing(site, host uuid.UUID, dir, prefix string, lookup func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) (storage.FeaturedRendition, error), variants *approvedImageVariants) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		article, version, preset, variant, mediaType, ok := parseArticleImage(r.URL.EscapedPath(), prefix)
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
		file, err := lookup(r.Context(), site, host, article, version)
		if errors.Is(err, storage.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		// Each URL has one representation: the suffix must name the approved
		// format, and an SVG rendition has no derived sizes.
		approvedType := file.MediaType
		if approvedType == "" {
			approvedType = content.JPEGRendition
		}
		if redirectToRasterFormat(w, r, content.RenditionSuffix(mediaType), approvedType) {
			return
		}
		if mediaType != approvedType || (variant && approvedType == content.SVGRendition) {
			http.NotFound(w, r)
			return
		}
		if variant {
			serveApprovedVariant(w, r, dir, file, preset, func(ctx context.Context) (storage.FeaturedRendition, error) {
				return lookup(ctx, site, host, article, version)
			}, variants)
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
		setRenditionHeaders(w.Header(), file)
		http.ServeContent(w, r, "image", time.Time{}, blob)
	})
}

// redirectToRasterFormat leads the address of a picture that was made again in the
// other raster format to the one it has now. The caller has just found the picture
// published, so a withdrawn one stays a 404. The redirect is temporary and not
// stored, because a later rebuild may turn the picture back.
func redirectToRasterFormat(w http.ResponseWriter, r *http.Request, suffix, approvedType string) bool {
	now := content.RenditionSuffix(approvedType)
	if suffix == now || suffix == ".svg" || now == ".svg" {
		return false
	}
	http.Redirect(w, r, strings.TrimSuffix(r.URL.EscapedPath(), suffix)+now, http.StatusFound)
	return true
}
