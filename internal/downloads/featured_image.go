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

	"github.com/HugoSmits86/nativewebp"
	"github.com/gen2brain/gav1d/avif"
	"github.com/google/uuid"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/svgsanitize"
)

const (
	featuredMaxEdge   = 2560
	featuredMaxPixels = 50_000_000
	defaultQuality    = 82
)

// Decoding expands compressed inputs in memory. Admission is per process
// and the header is checked before allocating decoded pixels.
var featuredDecodes = make(chan struct{}, 2)

// ErrFeaturedImageFormat identifies an original that cannot be prepared as a cover.
var ErrFeaturedImageFormat = errors.New("featured image must be a decodable JPEG, PNG, GIF, WebP or AVIF within the configured megapixel limit, or an SVG")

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
	limits := store.Limits()
	if source.ContentType == svgsanitize.MediaType {
		return prepareSVG(ctx, dir, store, site, version, source, approve)
	}
	if err := admitImageDecodeWithLimit(ctx, source, MaxConfigurableFileBytes, true); err != nil {
		return err
	}
	data, width, height, mediaType, err := func() ([]byte, int, int, string, error) {
		defer func() { <-featuredDecodes }()
		root, err := os.OpenRoot(dir)
		if err != nil {
			return nil, 0, 0, "", err
		}
		defer root.Close()
		return privateImageRenditionWithLimits(ctx, root, source, limits.MaxImageEdgePx, limits.MaxImagePixels(), limits.ImageQuality)
	}()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	blob, err := stageBlobWithLimit(ctx, root, "", bytes.NewReader(data), max(MaxFileBytes, limits.MaxUploadBytes()))
	if err != nil {
		return err
	}
	return approve(ctx, site, version, &storage.FeaturedRendition{Checksum: blob.Checksum, Size: blob.Size, Width: width, Height: height, MediaType: mediaType})
}

// admitImageDecode validates source metadata before reserving shared decoder
// capacity. A successful caller must release one slot after rendering finishes.
func admitImageDecode(ctx context.Context, source storage.PrivateFileVersion, wait bool) error {
	return admitImageDecodeWithLimit(ctx, source, MaxFileBytes, wait)
}

func admitImageDecodeWithLimit(ctx context.Context, source storage.PrivateFileVersion, maxFileBytes int64, wait bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if maxFileBytes <= 0 {
		maxFileBytes = MaxFileBytes
	}
	if source.Size < 1 || source.Size > maxFileBytes {
		return ErrBlobCorrupt
	}
	switch source.ContentType {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/avif":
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

// privateImageRendition verifies and renders through the caller's already-open
// root, choosing lossless WebP for transparent graphics when compact and JPEG
// on white otherwise.
func privateImageRendition(ctx context.Context, root *os.Root, source storage.PrivateFileVersion, maxEdge int) ([]byte, int, int, string, error) {
	return privateImageRenditionWithLimits(ctx, root, source, maxEdge, featuredMaxPixels, defaultQuality)
}

func privateImageRenditionWithLimits(ctx context.Context, root *os.Root, source storage.PrivateFileVersion, maxEdge, maxPixels, quality int) ([]byte, int, int, string, error) {
	original, err := openBlob(root, source.Checksum, source.Size)
	if err != nil {
		return nil, 0, 0, "", err
	}
	defer original.Close()
	// Verify the exact stored source before returning any derived bytes.
	actual, err := readBlob(ctx, io.Discard, original, source.Size)
	if err != nil {
		return nil, 0, 0, "", err
	}
	if actual.Size != source.Size || actual.Checksum != source.Checksum || actual.ContentType != source.ContentType {
		return nil, 0, 0, "", ErrBlobCorrupt
	}
	if _, err = original.Seek(0, io.SeekStart); err != nil {
		return nil, 0, 0, "", err
	}
	return boundedImageRenditionWithLimits(ctx, original, maxEdge, maxPixels, quality, true)
}

// privateImageJPEG verifies and renders through the caller's already-open root.
// The caller holds decode admission and retains this root for any later staging.
func privateImageJPEG(ctx context.Context, root *os.Root, source storage.PrivateFileVersion, maxEdge int) ([]byte, int, int, error) {
	return privateImageJPEGWithLimits(ctx, root, source, maxEdge, featuredMaxPixels, defaultQuality)
}

func privateImageJPEGWithLimits(ctx context.Context, root *os.Root, source storage.PrivateFileVersion, maxEdge, maxPixels, quality int) ([]byte, int, int, error) {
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
	data, w, h, _, err := boundedImageRenditionWithLimits(ctx, original, maxEdge, maxPixels, quality, false)
	return data, w, h, err
}

// Generate pixels afresh. Stored filenames, EXIF data, comments, animations
// and trailing source bytes do not pass through to the public representation.
func featuredJPEG(ctx context.Context, src io.ReadSeeker) ([]byte, int, int, error) {
	return boundedImageJPEG(ctx, src, featuredMaxEdge)
}

func boundedImageJPEG(ctx context.Context, src io.ReadSeeker, maxEdge int) ([]byte, int, int, error) {
	data, w, h, _, err := boundedImageRendition(ctx, src, maxEdge, false)
	return data, w, h, err
}

func imageHasTransparency(img image.Image) bool {
	if opaque, ok := img.(interface{ Opaque() bool }); ok && opaque.Opaque() {
		return false
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a < 0xffff {
				return true
			}
		}
	}
	return false
}

const (
	// keepWebPMaxRatioNum / keepWebPMaxRatioDen bounds lossless WebP size to at
	// most 1.5x the equivalent quality-82 JPEG on white so photos with
	// transparent corners or edges never bloat into huge lossless WebP files.
	keepWebPMaxRatioNum = 3
	keepWebPMaxRatioDen = 2
	// A picture is cut out when at least this share of its pixels is clear, such as
	// a round portrait, a logo or a chart. White would show around it on a colored
	// page, so it stays transparent at any size its variants can be made from.
	keepWebPClearPct = 15
	// Pixels below this alpha are clear: more background than picture. That includes
	// the soft shadow around a cut-out, and leaves out a slight veil over a photo.
	clearAlpha = 128
)

// shouldKeepLosslessWebP decides by the share of clear pixels, not by any
// transparency: a photo that is slightly translucent all over is not cut out.
func shouldKeepLosslessWebP(webpBytes, jpegBytes, clearPixels, totalPixels int) bool {
	if webpBytes <= 0 || jpegBytes <= 0 || totalPixels <= 0 || webpBytes > variantSourceBytes {
		return false
	}
	if int64(webpBytes)*keepWebPMaxRatioDen <= int64(jpegBytes)*keepWebPMaxRatioNum {
		return true
	}
	return int64(clearPixels)*100 >= int64(totalPixels)*keepWebPClearPct
}

// cleanTransparentRGB zeroes hidden RGB values under fully transparent pixels
// (A == 0) so lossless WebP does not spend bytes encoding invisible color noise.
// It returns the number of clear pixels and whether any pixel is not opaque.
func cleanTransparentRGB(img *image.NRGBA) (clearPixels int, transparent bool) {
	pix := img.Pix
	for i := 0; i < len(pix); i += 4 {
		alpha := pix[i+3]
		if alpha == 0 {
			pix[i], pix[i+1], pix[i+2] = 0, 0, 0
		}
		if alpha < clearAlpha {
			clearPixels++
		}
		transparent = transparent || alpha < 255
	}
	return clearPixels, transparent
}

func boundedImageRendition(ctx context.Context, src io.ReadSeeker, maxEdge int, preserveAlphaWebP bool) ([]byte, int, int, string, error) {
	return boundedImageRenditionWithLimits(ctx, src, maxEdge, featuredMaxPixels, defaultQuality, preserveAlphaWebP)
}

func boundedImageRenditionWithLimits(ctx context.Context, src io.ReadSeeker, maxEdge, maxPixels, quality int, preserveAlphaWebP bool) ([]byte, int, int, string, error) {
	if maxPixels <= 0 {
		maxPixels = featuredMaxPixels
	}
	if quality < 60 || quality > 95 {
		quality = defaultQuality
	}
	stream := checkedReader{ctx, src}
	cfg, format, err := image.DecodeConfig(stream)
	if ctx.Err() != nil {
		return nil, 0, 0, "", ctx.Err()
	}
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxPixels/cfg.Height {
		return nil, 0, 0, "", ErrFeaturedImageFormat
	}
	switch format {
	case "jpeg", "png", "gif", "webp", "avif":
	default:
		return nil, 0, 0, "", ErrFeaturedImageFormat
	}
	if _, err = src.Seek(0, io.SeekStart); err != nil {
		return nil, 0, 0, "", err
	}
	orientation := 1
	if format == "jpeg" {
		orientation = jpegOrientation(stream)
		if err := ctx.Err(); err != nil {
			return nil, 0, 0, "", err
		}
		if _, err = src.Seek(0, io.SeekStart); err != nil {
			return nil, 0, 0, "", err
		}
	}
	var pixels image.Image
	var decoded string
	if format == "avif" {
		pixels, err = avif.Decode(stream, avif.Options{AutoRotate: true, FrameSizeLimit: maxPixels})
		decoded = "avif"
	} else {
		pixels, decoded, err = image.Decode(stream)
	}
	if ctx.Err() != nil {
		return nil, 0, 0, "", ctx.Err()
	}
	if err != nil || format != decoded {
		return nil, 0, 0, "", ErrFeaturedImageFormat
	}
	w, h := cfg.Width, cfg.Height
	canvas := image.Rect(0, 0, w, h)
	if bounds := pixels.Bounds(); bounds != canvas {
		switch format {
		case "gif":
			if bounds.Empty() || !bounds.In(canvas) {
				return nil, 0, 0, "", ErrFeaturedImageFormat
			}
			pixels = featuredGIFScreen{Image: pixels, screen: canvas}
		case "avif":
			// AutoRotate can swap dimensions (irot) or apply clean-aperture crop (clap).
			bw, bh := bounds.Dx(), bounds.Dy()
			if bw < 1 || bh < 1 || bw > maxPixels/bh || bw > max(w, h) || bh > max(w, h) {
				return nil, 0, 0, "", ErrFeaturedImageFormat
			}
			w, h = bw, bh
		default:
			return nil, 0, 0, "", ErrFeaturedImageFormat
		}
	}
	if edge := max(w, h); edge > maxEdge {
		w = max(1, int(int64(w)*int64(maxEdge)/int64(edge)))
		h = max(1, int(int64(h)*int64(maxEdge)/int64(edge)))
	}
	if preserveAlphaWebP && format != "jpeg" && imageHasTransparency(pixels) {
		alphaDst := image.NewNRGBA(image.Rect(0, 0, w, h))
		xdraw.ApproxBiLinear.Scale(alphaDst, alphaDst.Bounds(), pixels, pixels.Bounds(), draw.Src, nil)
		if err := ctx.Err(); err != nil {
			return nil, 0, 0, "", err
		}
		clearPixels, transparent := cleanTransparentRGB(alphaDst)
		// Always encode a quality-82 JPEG on white to compare sizes; keep
		// lossless WebP only when it is compact or the picture is cut out.
		rgbDst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(rgbDst, rgbDst.Bounds(), image.White, image.Point{}, draw.Src)
		draw.Draw(rgbDst, rgbDst.Bounds(), alphaDst, image.Point{}, draw.Over)
		var jpgOut bytes.Buffer
		if err := jpeg.Encode(&jpgOut, rgbDst, &jpeg.Options{Quality: quality}); err != nil {
			return nil, 0, 0, "", err
		}
		if err := ctx.Err(); err != nil {
			return nil, 0, 0, "", err
		}
		if transparent {
			var webpOut bytes.Buffer
			if err := nativewebp.Encode(&webpOut, alphaDst, nil); err != nil {
				return nil, 0, 0, "", err
			}
			if err := ctx.Err(); err != nil {
				return nil, 0, 0, "", err
			}
			if shouldKeepLosslessWebP(webpOut.Len(), jpgOut.Len(), clearPixels, w*h) {
				return webpOut.Bytes(), alphaDst.Bounds().Dx(), alphaDst.Bounds().Dy(), content.WebPRendition, nil
			}
		}
		return jpgOut.Bytes(), rgbDst.Bounds().Dx(), rgbDst.Bounds().Dy(), content.JPEGRendition, nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), pixels, pixels.Bounds(), draw.Over, nil)
	if orientation != 1 {
		dst, err = orientFeaturedPixels(ctx, dst, orientation)
		if err != nil {
			return nil, 0, 0, "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, "", err
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: quality}); err != nil {
		return nil, 0, 0, "", err
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, "", err
	}
	return out.Bytes(), dst.Bounds().Dx(), dst.Bounds().Dy(), content.JPEGRendition, nil
}
