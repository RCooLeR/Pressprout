package downloads

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/RCooLeR/kit/imagevariant"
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
		// Site SEO images are raster only; SVG is rejected.
		if file.MediaType == content.SVGRendition {
			http.NotFound(w, r)
			return
		}
		// Site SEO routes always serve JPEG for broad social-crawler support.
		// If the underlying approved raster is lossless WebP, render JPEG on demand.
		if file.MediaType == content.WebPRendition {
			recipe := imagevariant.Recipe{MaxWidth: file.Width, MaxHeight: file.Height, Quality: 82}
			presetName := ""
			if variant {
				recipe = preset.Recipe
				presetName = preset.Name
			} else {
				var finish func()
				r, finish, ok = beginVariantRequest(w, r)
				if !ok {
					return
				}
				defer finish()
			}
			serveSiteWebPAsJPEG(w, r, dir, file, recipe, presetName, func(ctx context.Context) (storage.FeaturedRendition, error) { return lookup(ctx, site, version) })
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

func serveSiteWebPAsJPEG(w http.ResponseWriter, r *http.Request, dir string, source storage.FeaturedRendition, recipe imagevariant.Recipe, presetName string, recheck func(context.Context) (storage.FeaturedRendition, error)) {
	if !validVariantSource(source) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err := acquireDecode(r.Context(), true); err != nil {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		<-featuredDecodes
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	input, err := openBlob(root, source.Checksum, source.Size)
	if err != nil {
		root.Close()
		<-featuredDecodes
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	result, err := transformWebPVariant(r.Context(), input, source, recipe, true)
	input.Close()
	root.Close()
	<-featuredDecodes
	if err != nil {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	current, err := recheck(r.Context())
	if errors.Is(err, storage.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil || current != source {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if strings.Contains(r.Header.Get("Range"), ",") {
		w.Header().Set("Content-Range", "bytes */"+strconv.Itoa(len(result.JPEG)))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	w.Header().Set("Cache-Control", "public, no-cache, must-revalidate")
	w.Header().Set("Content-Type", content.JPEGRendition)
	w.Header().Set("ETag", `"`+result.SHA256+`"`)
	if presetName != "" {
		w.Header().Set("X-Pressprout-Image-Width", strconv.Itoa(result.Width))
		w.Header().Set("X-Pressprout-Image-Height", strconv.Itoa(result.Height))
		w.Header().Set("X-Pressprout-Image-Preset", presetName)
	}
	http.ServeContent(w, r, "image.jpg", time.Time{}, bytes.NewReader(result.JPEG))
}
