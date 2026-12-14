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

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

var variantRequests = make(chan struct{}, 32)

// beginVariantRequest also bounds responses retaining evicted cache bytes.
// Work has a request deadline; slow socket writes retain the host server's
// write-timeout policy, with a best-effort response-controller deadline.
func beginVariantRequest(w http.ResponseWriter, r *http.Request) (*http.Request, func(), bool) {
	select {
	case variantRequests <- struct{}{}:
	default:
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		return r, func() {}, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), variantDeadline)
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(variantDeadline))
	return r.WithContext(ctx), func() { cancel(); _ = controller.SetWriteDeadline(time.Time{}); <-variantRequests }, true
}

// parseArticleImage reads {article}/{version}.jpg, {article}/{version}.svg or
// {article}/{version}/{preset}.jpg. svg reports the requested format; only an
// approved rendition of that format answers.
func parseArticleImage(path, prefix string) (article, version uuid.UUID, preset content.ImagePreset, variant, svg, ok bool) {
	if len(path) > 256 {
		return
	}
	rest, found := strings.CutPrefix(path, prefix)
	if !found {
		return
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 && len(parts) != 3 {
		return
	}
	article, err := uuid.Parse(parts[0])
	if err != nil || article == uuid.Nil || article.String() != parts[0] {
		return uuid.Nil, uuid.Nil, preset, false, false, false
	}
	name := parts[1]
	if len(parts) == 2 {
		var found bool
		if name, found = strings.CutSuffix(name, ".jpg"); !found {
			name, svg = strings.CutSuffix(name, ".svg")
			found = svg
		}
		if !found {
			return uuid.Nil, uuid.Nil, preset, false, false, false
		}
	} else {
		var found bool
		presetName, found := strings.CutSuffix(parts[2], ".jpg")
		if !found {
			return uuid.Nil, uuid.Nil, preset, false, false, false
		}
		preset, found = content.NamedImagePreset(presetName)
		if !found {
			return uuid.Nil, uuid.Nil, preset, false, false, false
		}
		variant = true
	}
	version, err = uuid.Parse(name)
	if err != nil || version == uuid.Nil || version.String() != name {
		return uuid.Nil, uuid.Nil, preset, false, false, false
	}
	return article, version, preset, variant, svg, true
}

func parseSiteImage(path string) (version uuid.UUID, preset content.ImagePreset, variant, ok bool) {
	if len(path) > 256 {
		return
	}
	rest, found := strings.CutPrefix(path, content.SiteImagePrefix)
	if !found {
		return
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 1 && len(parts) != 2 {
		return
	}
	name := parts[0]
	if len(parts) == 1 {
		var found bool
		name, found = strings.CutSuffix(name, ".jpg")
		if !found {
			return
		}
	} else {
		var found bool
		presetName, found := strings.CutSuffix(parts[1], ".jpg")
		if !found {
			return
		}
		preset, found = content.NamedImagePreset(presetName)
		if !found {
			return
		}
		variant = true
	}
	version, err := uuid.Parse(name)
	if err != nil || version == uuid.Nil || version.String() != name {
		return uuid.Nil, preset, false, false
	}
	return version, preset, variant, true
}

func serveApprovedVariant(w http.ResponseWriter, r *http.Request, dir string, source storage.FeaturedRendition, preset content.ImagePreset, recheck func(context.Context) (storage.FeaturedRendition, error), cache *approvedImageVariants) {
	if !validVariantSource(source) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	// Opening the exact approved blob is required even for a warm cache/304.
	// A restored installation with missing files cannot be hidden by process RAM.
	root, err := os.OpenRoot(dir)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	input, err := openBlob(root, source.Checksum, source.Size)
	if err == nil {
		err = input.Close()
	}
	root.Close()
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	result, generated, err := cache.get(r.Context(), dir, source, preset.Recipe)
	if err != nil {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if generated {
		current, err := recheck(r.Context())
		if errors.Is(err, storage.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil || current != source {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	// Multipart ranges can amplify a small cached image with response framing.
	// Single ranges retain native ServeContent behavior within the encoded bound.
	if strings.Contains(r.Header.Get("Range"), ",") {
		w.Header().Set("Content-Range", "bytes */"+strconv.Itoa(len(result.JPEG)))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	w.Header().Set("Cache-Control", "public, no-cache, must-revalidate")
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("ETag", `"`+result.SHA256+`"`)
	w.Header().Set("X-Pressprout-Image-Width", strconv.Itoa(result.Width))
	w.Header().Set("X-Pressprout-Image-Height", strconv.Itoa(result.Height))
	w.Header().Set("X-Pressprout-Image-Preset", preset.Name)
	http.ServeContent(w, r, "image.jpg", time.Time{}, bytes.NewReader(result.JPEG))
}
