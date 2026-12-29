package downloads

import (
	"context"
	"errors"
	"os"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	privatePreviewMaxEdge = 480
	// InspectionMaxEdge bounds derived JPEG previews returned to AI agents for
	// visual inspection without exceeding typical multimodal token budgets.
	InspectionMaxEdge = 1024
)

// ErrPrivatePreviewBusy indicates that the bounded image decoder is occupied.
// Callers can retry later without reading or rendering the private original.
var ErrPrivatePreviewBusy = errors.New("private image preview capacity is busy")

// IsRasterImageType reports whether a stored detected content type can be
// decoded by the bounded raster image pipeline.
func IsRasterImageType(contentType string) bool {
	switch contentType {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return true
	default:
		return false
	}
}

// PrivateImagePreview verifies an immutable private original and returns a
// metadata-stripped JPEG with longest edge at most 480 pixels, without upscaling.
// It neither writes blobs nor grants publication approval. The caller must
// authorize the source's site and version before calling this function.
// It returns ErrPrivatePreviewBusy immediately when both decode slots are busy.
func PrivateImagePreview(ctx context.Context, dir string, source storage.PrivateFileVersion) ([]byte, error) {
	if err := admitImageDecode(ctx, source, false); err != nil {
		return nil, err
	}
	defer func() { <-featuredDecodes }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	jpg, _, _, err := privateImageJPEG(ctx, root, source, privatePreviewMaxEdge)
	return jpg, err
}

// PrivateImagePreviewWithLimits behaves like PrivateImagePreview while applying
// the site's configured upload, megapixel, and JPEG quality limits.
func PrivateImagePreviewWithLimits(ctx context.Context, dir string, source storage.PrivateFileVersion, limits storage.LimitsSettings) ([]byte, error) {
	if err := admitImageDecodeWithLimit(ctx, source, max(MaxFileBytes, limits.MaxUploadBytes()), false); err != nil {
		return nil, err
	}
	defer func() { <-featuredDecodes }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	jpg, _, _, err := privateImageJPEGWithLimits(ctx, root, source, privatePreviewMaxEdge, limits.MaxImagePixels(), limits.ImageQuality)
	return jpg, err
}

// RenderInspectionJPEG verifies an immutable private raster image and returns a
// metadata-stripped, EXIF-oriented JPEG bounded by maxEdge (defaulting to
// InspectionMaxEdge and capped at featuredMaxEdge), plus its rendered width and
// height. Unlike PrivateImagePreview it waits on the caller's context for a
// decode slot, and it never writes blobs or grants publication approval.
func RenderInspectionJPEG(ctx context.Context, dir string, source storage.PrivateFileVersion, maxEdge int) ([]byte, int, int, error) {
	return RenderInspectionJPEGWithLimits(ctx, dir, source, maxEdge, storage.DefaultLimitsSettings())
}

// RenderInspectionJPEGWithLimits behaves like RenderInspectionJPEG while using
// the site's configured upload, megapixel, edge, and quality limits.
func RenderInspectionJPEGWithLimits(ctx context.Context, dir string, source storage.PrivateFileVersion, maxEdge int, limits storage.LimitsSettings) ([]byte, int, int, error) {
	if maxEdge <= 0 {
		maxEdge = InspectionMaxEdge
	}
	if maxEdge > limits.MaxImageEdgePx {
		maxEdge = limits.MaxImageEdgePx
	}
	if err := admitImageDecodeWithLimit(ctx, source, max(MaxFileBytes, limits.MaxUploadBytes()), true); err != nil {
		return nil, 0, 0, err
	}
	defer func() { <-featuredDecodes }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, 0, 0, err
	}
	defer root.Close()
	return privateImageJPEGWithLimits(ctx, root, source, maxEdge, limits.MaxImagePixels(), limits.ImageQuality)
}
