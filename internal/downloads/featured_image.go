package downloads

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"

	"github.com/google/uuid"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/svgsanitize"
)

const (
	featuredMaxEdge   = 1280
	featuredMaxPixels = 24_000_000
)

// Decoding expands compressed inputs in memory. Admission is per process
// and the header is checked before allocating decoded pixels.
var featuredDecodes = make(chan struct{}, 2)

// ErrFeaturedImageFormat identifies an original that cannot be prepared as a cover.
var ErrFeaturedImageFormat = errors.New("featured image must be a decodable JPEG, PNG, GIF or WebP of at most 24 megapixels, or an SVG")

// PrepareFeaturedImage verifies the immutable original and installs the
// rendered JPEG, or the sanitized SVG of an SVG original, before recording
// approval, so a failed write cannot expose an incomplete file. Publishing
// the owning article is a separate operation. A rejected SVG returns an error
// matching svgsanitize.ErrRejected.
func PrepareFeaturedImage(ctx context.Context, dir string, store *storage.Store, site, version uuid.UUID) error {
	return prepareImage(ctx, dir, store, site, version, store.SetFeaturedRendition)
}

// PrepareInlineImage grants use inside image blocks. Both placements derive
// the same stripped JPEG, but the operator can revoke either independently.
func PrepareInlineImage(ctx context.Context, dir string, store *storage.Store, site, version uuid.UUID) error {
	return prepareImage(ctx, dir, store, site, version, store.SetInlineRendition)
}

func prepareImage(ctx context.Context, dir string, store *storage.Store, site, version uuid.UUID, approve func(context.Context, uuid.UUID, uuid.UUID, *storage.FeaturedRendition) error) error {
	source, err := store.FeaturedImageSource(ctx, site, version)
	if err != nil {
		return err
	}
	if source.ContentType == svgsanitize.MediaType {
		return prepareSVG(ctx, dir, store, site, version, source, approve)
	}
	if err := admitImageDecode(ctx, source, true); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		<-featuredDecodes
		return err
	}
	defer root.Close()
	jpg, width, height, err := privateImageJPEG(ctx, root, source, featuredMaxEdge)
	// The decode slot covers verification and rendering, not staging or approval.
	<-featuredDecodes
	if err != nil {
		return err
	}
	blob, err := stageBlob(ctx, root, "", bytes.NewReader(jpg))
	if err != nil {
		return err
	}
	return approve(ctx, site, version, &storage.FeaturedRendition{Checksum: blob.Checksum, Size: blob.Size, Width: width, Height: height, MediaType: content.JPEGRendition})
}

// admitImageDecode validates source metadata before reserving shared decoder
// capacity. A successful caller must release one slot after rendering finishes.
func admitImageDecode(ctx context.Context, source storage.PrivateFileVersion, wait bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if source.Size < 1 || source.Size > MaxFileBytes {
		return ErrBlobCorrupt
	}
	switch source.ContentType {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
	default:
		return ErrFeaturedImageFormat
	}
	return acquireDecode(ctx, wait)
}

// acquireDecode reserves one slot of the shared decoder capacity.
func acquireDecode(ctx context.Context, wait bool) error {
	if wait {
		select {
		case featuredDecodes <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
	} else {
		select {
		case featuredDecodes <- struct{}{}:
		default:
			return ErrPrivatePreviewBusy
		}
	}
	if err := ctx.Err(); err != nil {
		<-featuredDecodes
		return err
	}
	return nil
}

// privateImageJPEG verifies and renders through the caller's already-open root.
// The caller holds decode admission and retains this root for any later staging.
func privateImageJPEG(ctx context.Context, root *os.Root, source storage.PrivateFileVersion, maxEdge int) ([]byte, int, int, error) {
	original, err := openBlob(root, source.Checksum, source.Size)
	if err != nil {
		return nil, 0, 0, err
	}
	defer original.Close()
	// Verify the exact stored source before returning any derived bytes.
	actual, err := readBlob(ctx, io.Discard, original, source.Size)
	if err != nil {
		return nil, 0, 0, err
	}
	if actual.Size != source.Size || actual.Checksum != source.Checksum || actual.ContentType != source.ContentType {
		return nil, 0, 0, ErrBlobCorrupt
	}
	if _, err = original.Seek(0, io.SeekStart); err != nil {
		return nil, 0, 0, err
	}
	return boundedImageJPEG(ctx, original, maxEdge)
}

// Generate pixels afresh. Stored filenames, EXIF data, comments, animations
// and trailing source bytes do not pass through to the public representation.
func featuredJPEG(ctx context.Context, src io.ReadSeeker) ([]byte, int, int, error) {
	return boundedImageJPEG(ctx, src, featuredMaxEdge)
}

func boundedImageJPEG(ctx context.Context, src io.ReadSeeker, maxEdge int) ([]byte, int, int, error) {
	stream := checkedReader{ctx, src}
	cfg, format, err := image.DecodeConfig(stream)
	if ctx.Err() != nil {
		return nil, 0, 0, ctx.Err()
	}
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > featuredMaxPixels/cfg.Height {
		return nil, 0, 0, ErrFeaturedImageFormat
	}
	switch format {
	case "jpeg", "png", "gif", "webp":
	default:
		return nil, 0, 0, ErrFeaturedImageFormat
	}
	if _, err = src.Seek(0, io.SeekStart); err != nil {
		return nil, 0, 0, err
	}
	orientation := 1
	if format == "jpeg" {
		orientation = jpegOrientation(stream)
		if err := ctx.Err(); err != nil {
			return nil, 0, 0, err
		}
		if _, err = src.Seek(0, io.SeekStart); err != nil {
			return nil, 0, 0, err
		}
	}
	pixels, decoded, err := image.Decode(stream)
	if ctx.Err() != nil {
		return nil, 0, 0, ctx.Err()
	}
	if err != nil || format != decoded {
		return nil, 0, 0, ErrFeaturedImageFormat
	}
	w, h := cfg.Width, cfg.Height
	canvas := image.Rect(0, 0, w, h)
	if bounds := pixels.Bounds(); bounds != canvas {
		if format != "gif" || bounds.Empty() || !bounds.In(canvas) {
			return nil, 0, 0, ErrFeaturedImageFormat
		}
		pixels = featuredGIFScreen{Image: pixels, screen: canvas}
	}
	if edge := max(w, h); edge > maxEdge {
		w = max(1, int(int64(w)*int64(maxEdge)/int64(edge)))
		h = max(1, int(int64(h)*int64(maxEdge)/int64(edge)))
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), pixels, pixels.Bounds(), draw.Over, nil)
	if orientation != 1 {
		dst, err = orientFeaturedPixels(ctx, dst, orientation)
		if err != nil {
			return nil, 0, 0, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, err
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 82}); err != nil {
		return nil, 0, 0, err
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, err
	}
	return out.Bytes(), dst.Bounds().Dx(), dst.Bounds().Dy(), nil
}
