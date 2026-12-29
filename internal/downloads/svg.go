package downloads

import (
	"bytes"
	"context"
	"net/http"
	"os"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/svgsanitize"
)

// SVGContentSecurityPolicy keeps an SVG rendition inert when a reader opens
// its URL directly: no script, plugins, forms or network. Inline styles and
// embedded raster images still draw, and text uses the reader's fonts.
const SVGContentSecurityPolicy = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox"

// setRenditionHeaders names an approved rendition's exact type. Callers set
// caching and authorization headers themselves.
func setRenditionHeaders(h http.Header, rendition storage.FeaturedRendition) {
	h.Set("X-Content-Type-Options", "nosniff")
	switch rendition.MediaType {
	case content.SVGRendition:
		h.Set("Content-Type", content.SVGRendition)
		h.Set("Content-Security-Policy", SVGContentSecurityPolicy)
	case content.WebPRendition:
		h.Set("Content-Type", content.WebPRendition)
	default:
		h.Set("Content-Type", content.JPEGRendition)
	}
}

// prepareSVG sanitizes an SVG original into its rendition. The original stays
// private and unchanged; only the re-serialized document becomes public.
func prepareSVG(ctx context.Context, dir string, store *storage.Store, site, version uuid.UUID, source storage.PrivateFileVersion,
	approve func(context.Context, uuid.UUID, uuid.UUID, *storage.FeaturedRendition) error) error {
	limits := store.Limits()
	maxSVGBytes := limits.MaxSVGBytes()
	if err := admitSVGDecodeWithLimit(ctx, source, MaxConfigurableFileBytes, maxSVGBytes, true); err != nil {
		return err
	}
	result, err := func() (svgsanitize.Result, error) {
		defer func() { <-featuredDecodes }()
		root, err := os.OpenRoot(dir)
		if err != nil {
			return svgsanitize.Result{}, err
		}
		defer root.Close()
		return sanitizedSVGWithLimit(ctx, root, source, limits.MaxImageEdgePx, maxSVGBytes)
	}()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	blob, err := stageBlobWithLimit(ctx, root, "", bytes.NewReader(result.SVG), max(MaxFileBytes, limits.MaxUploadBytes()))
	if err != nil {
		return err
	}
	return approve(ctx, site, version, &storage.FeaturedRendition{Checksum: blob.Checksum, Size: blob.Size,
		Width: result.Width, Height: result.Height, MediaType: content.SVGRendition})
}

// PrivateSVGPreview returns the sanitized document an operator would approve,
// sized to at most 480 pixels. Like PrivateImagePreview it writes nothing and
// returns ErrPrivatePreviewBusy at once when the decoder is occupied. Serve it
// with SVGContentSecurityPolicy.
func PrivateSVGPreview(ctx context.Context, dir string, source storage.PrivateFileVersion) ([]byte, error) {
	return PrivateSVGPreviewWithLimits(ctx, dir, source, storage.DefaultLimitsSettings())
}

// PrivateSVGPreviewWithLimits behaves like PrivateSVGPreview while enforcing
// the site's configured SVG byte limit.
func PrivateSVGPreviewWithLimits(ctx context.Context, dir string, source storage.PrivateFileVersion, limits storage.LimitsSettings) ([]byte, error) {
	maxSVGBytes := limits.MaxSVGBytes()
	if err := admitSVGDecodeWithLimit(ctx, source, max(MaxFileBytes, limits.MaxUploadBytes()), maxSVGBytes, false); err != nil {
		return nil, err
	}
	defer func() { <-featuredDecodes }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	result, err := sanitizedSVGWithLimit(ctx, root, source, privatePreviewMaxEdge, maxSVGBytes)
	return result.SVG, err
}

func admitSVGDecode(ctx context.Context, source storage.PrivateFileVersion, wait bool) error {
	return admitSVGDecodeWithLimit(ctx, source, MaxFileBytes, svgsanitize.MaxBytes, wait)
}

func admitSVGDecodeWithLimit(ctx context.Context, source storage.PrivateFileVersion, maxFileBytes int64, maxSVGBytes int, wait bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if maxFileBytes <= 0 {
		maxFileBytes = MaxFileBytes
	}
	if maxSVGBytes <= 0 {
		maxSVGBytes = svgsanitize.MaxBytes
	}
	if source.Size < 1 || source.Size > maxFileBytes {
		return ErrBlobCorrupt
	}
	if source.ContentType != svgsanitize.MediaType {
		return ErrFeaturedImageFormat
	}
	if source.Size > int64(maxSVGBytes) {
		return svgsanitize.ErrTooLarge
	}
	return acquireDecode(ctx, wait)
}

// sanitizedSVG verifies the exact stored original before sanitizing it.
func sanitizedSVG(ctx context.Context, root *os.Root, source storage.PrivateFileVersion, maxEdge int) (svgsanitize.Result, error) {
	return sanitizedSVGWithLimit(ctx, root, source, maxEdge, svgsanitize.MaxBytes)
}

func sanitizedSVGWithLimit(ctx context.Context, root *os.Root, source storage.PrivateFileVersion, maxEdge, maxSVGBytes int) (svgsanitize.Result, error) {
	original, err := openBlob(root, source.Checksum, source.Size)
	if err != nil {
		return svgsanitize.Result{}, err
	}
	defer original.Close()
	var data bytes.Buffer
	actual, err := readBlob(ctx, &data, original, source.Size)
	if err != nil {
		return svgsanitize.Result{}, err
	}
	if actual.Size != source.Size || actual.Checksum != source.Checksum || actual.ContentType != source.ContentType {
		return svgsanitize.Result{}, ErrBlobCorrupt
	}
	return svgsanitize.SanitizeWithMaxBytes(data.Bytes(), maxEdge, maxSVGBytes)
}
