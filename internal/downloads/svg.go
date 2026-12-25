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
	if err := admitSVGDecode(ctx, source, true); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		<-featuredDecodes
		return err
	}
	defer root.Close()
	result, err := sanitizedSVG(ctx, root, source, featuredMaxEdge)
	<-featuredDecodes
	if err != nil {
		return err
	}
	blob, err := stageBlob(ctx, root, "", bytes.NewReader(result.SVG))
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
	if err := admitSVGDecode(ctx, source, false); err != nil {
		return nil, err
	}
	defer func() { <-featuredDecodes }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	result, err := sanitizedSVG(ctx, root, source, privatePreviewMaxEdge)
	return result.SVG, err
}

func admitSVGDecode(ctx context.Context, source storage.PrivateFileVersion, wait bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if source.Size < 1 || source.Size > MaxFileBytes {
		return ErrBlobCorrupt
	}
	if source.ContentType != svgsanitize.MediaType {
		return ErrFeaturedImageFormat
	}
	if source.Size > svgsanitize.MaxBytes {
		return svgsanitize.ErrTooLarge
	}
	return acquireDecode(ctx, wait)
}

// sanitizedSVG verifies the exact stored original before sanitizing it.
func sanitizedSVG(ctx context.Context, root *os.Root, source storage.PrivateFileVersion, maxEdge int) (svgsanitize.Result, error) {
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
	return svgsanitize.Sanitize(data.Bytes(), maxEdge)
}
