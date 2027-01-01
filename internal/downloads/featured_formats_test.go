package downloads

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"testing"

	"github.com/HugoSmits86/nativewebp"
	"github.com/gen2brain/gav1d/avif"
	"github.com/RCooLeR/kit/imagevariant"
	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestFeaturedWebP(t *testing.T) {
	// A three-by-two solid green lossless WebP, produced by an independent encoder.
	source, err := base64.StdEncoding.DecodeString("UklGRh4AAABXRUJQVlA4TBEAAAAvAkAAAAfQteZUp/+BiOh/AAA=")
	if err != nil {
		t.Fatal(err)
	}
	jpg, w, h, err := featuredJPEG(t.Context(), bytes.NewReader(source))
	if err != nil || w != 3 || h != 2 {
		t.Fatalf("WebP rendition is %dx%d: %v", w, h, err)
	}
	got, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := got.At(0, 0).RGBA()
	if g <= r || g <= b {
		t.Fatal("JPEG did not preserve the WebP's green pixels")
	}
}

func TestFeaturedRejectsOversizedLogicalScreen(t *testing.T) {
	var src bytes.Buffer
	if err := gif.Encode(&src, image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.White}), nil); err != nil {
		t.Fatal(err)
	}
	// The frame itself is tiny. Only its logical screen exceeds the decode budget.
	data := src.Bytes()
	binary.LittleEndian.PutUint16(data[6:8], 8000)
	binary.LittleEndian.PutUint16(data[8:10], 8000)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 8000 || cfg.Height != 8000 {
		t.Fatalf("invalid size fixture: %+v, %v", cfg, err)
	}
	if _, _, _, err := featuredJPEG(t.Context(), bytes.NewReader(data)); !errors.Is(err, ErrFeaturedImageFormat) {
		t.Fatalf("over-budget source: %v", err)
	}
}

func TestRasterOrientationAcrossRenditions(t *testing.T) {
	// Both inputs have a black left half, a white right half and EXIF orientation 6.
	// The lossless WebP was encoded independently with Pillow.
	webp, err := base64.StdEncoding.DecodeString("UklGRm4AAABXRUJQVlA4WAoAAAAIAAAAHwMAjwEAVlA4TC0AAAAvH8NjAA8w//M///MfeCAThtC/tAB+i+j/BGSwg/zHf/zHf/zHf/zHf/x38gEARVhJRhoAAABNTQAqAAAACAABARIAAwAAAAEABgAAAAAAAA==")
	if err != nil {
		t.Fatal(err)
	}
	pixels := image.NewGray(image.Rect(0, 0, 800, 400))
	draw.Draw(pixels, image.Rect(400, 0, 800, 400), image.White, image.Point{}, draw.Src)
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, pixels, nil); err != nil {
		t.Fatal(err)
	}
	jpg := bytes.Join([][]byte{encoded.Bytes()[:2], testFeaturedEXIF(binary.LittleEndian, 6, 8), encoded.Bytes()[2:]}, nil)
	for _, tc := range []struct {
		name                     string
		input                    []byte
		preview, approved, small image.Point
		topRight                 uint8
	}{
		{"JPEG", jpg, image.Pt(240, 480), image.Pt(400, 800), image.Pt(320, 640), 0},
		{"WebP", webp, image.Pt(480, 240), image.Pt(800, 400), image.Pt(320, 160), 255},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(data []byte, want image.Point) {
				t.Helper()
				decoded, err := jpeg.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				if got := decoded.Bounds().Size(); got != want {
					t.Fatalf("got %v, want %v", got, want)
				}
				testFeaturedPixel(t, decoded, image.Pt(want.X-20, 20), tc.topRight)
				testFeaturedPixel(t, decoded, image.Pt(20, want.Y-20), 255-tc.topRight)
			}
			preview, _, _, err := boundedImageJPEG(t.Context(), bytes.NewReader(tc.input), privatePreviewMaxEdge)
			if err != nil {
				t.Fatal(err)
			}
			check(preview, tc.preview)
			approved, w, h, err := featuredJPEG(t.Context(), bytes.NewReader(tc.input))
			if err != nil {
				t.Fatal(err)
			}
			check(approved, tc.approved)
			digest := sha256.Sum256(approved)
			source := imagevariant.Source{SHA256: hex.EncodeToString(digest[:]), Size: int64(len(approved)), Width: w, Height: h}
			small, err := imagevariant.Transform(t.Context(), bytes.NewReader(approved), source, variantTestRecipe, imagevariant.Limits{MaxInputBytes: variantSourceBytes, MaxPixels: 1280 * 1280, MaxOutputBytes: variantOutputBytes})
			if err != nil {
				t.Fatal(err)
			}
			check(small.JPEG, tc.small)
		})
	}
}

func TestTransparentPNGProducesAlphaPreservingWebPRendition(t *testing.T) {
	transparent := image.NewNRGBA(image.Rect(0, 0, 3200, 1600))
	for y := 0; y < 1600; y++ {
		for x := 0; x < 1600; x++ {
			transparent.SetNRGBA(x, y, color.NRGBA{R: 20, G: 120, B: 200, A: 255})
		}
		for x := 1600; x < 3200; x++ {
			transparent.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, transparent); err != nil {
		t.Fatal(err)
	}
	data, w, h, mediaType, err := boundedImageRendition(t.Context(), bytes.NewReader(pngBuf.Bytes()), featuredMaxEdge, true)
	if err != nil {
		t.Fatal(err)
	}
	if mediaType != content.WebPRendition || w != 2560 || h != 1280 {
		t.Fatalf("transparent PNG rendition = %q %dx%d, want %q 2560x1280", mediaType, w, h, content.WebPRendition)
	}
	decoded, format, err := image.Decode(bytes.NewReader(data))
	if err != nil || format != "webp" {
		t.Fatalf("failed to decode WebP rendition: format=%q err=%v", format, err)
	}
	_, _, _, leftAlpha := decoded.At(200, 200).RGBA()
	_, _, _, rightAlpha := decoded.At(2400, 200).RGBA()
	if leftAlpha != 0xffff || rightAlpha != 0 {
		t.Fatalf("alpha not preserved: left=%d right=%d", leftAlpha, rightAlpha)
	}

	// Opaque PNG still renders compact JPEG (up to 2560px).
	opaque := image.NewNRGBA(image.Rect(0, 0, 1600, 800))
	draw.Draw(opaque, opaque.Bounds(), image.NewUniform(color.NRGBA{R: 180, G: 90, B: 30, A: 255}), image.Point{}, draw.Src)
	var opaqueBuf bytes.Buffer
	if err := png.Encode(&opaqueBuf, opaque); err != nil {
		t.Fatal(err)
	}
	_, w, h, mediaType, err = boundedImageRendition(t.Context(), bytes.NewReader(opaqueBuf.Bytes()), featuredMaxEdge, true)
	if err != nil {
		t.Fatal(err)
	}
	if mediaType != content.JPEGRendition || w != 1600 || h != 800 {
		t.Fatalf("opaque PNG rendition = %q %dx%d, want %q 1600x800", mediaType, w, h, content.JPEGRendition)
	}
}

// syntheticPhotoPNG generates a deterministic photographic-complexity image
// (continuous color gradients + fine pseudo-random grain) optionally masked
// with transparent rounded corners of radius cornerR (or a transparent edge
// border of borderPx).
func syntheticPhotoPNG(t *testing.T, width, height, cornerR, borderPx int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	var seed uint32 = 0x9e3779b9
	nextRand := func() uint32 {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		return seed
	}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			r := uint8(120 + 60*math.Sin(float64(x)/37.0+float64(y)/53.0) + float64(int(nextRand()%31)-15))
			g := uint8(115 + 55*math.Cos(float64(x)/41.0-float64(y)/29.0) + float64(int(nextRand()%31)-15))
			b := uint8(125 + 50*math.Sin(float64(x+y)/47.0) + float64(int(nextRand()%31)-15))
			a := uint8(255)
			if borderPx > 0 && (x < borderPx || y < borderPx || x >= width-borderPx || y >= height-borderPx) {
				a = 0
			}
			if cornerR > 0 {
				var dx, dy int
				if x < cornerR {
					dx = cornerR - 1 - x
				} else if x >= width-cornerR {
					dx = x - (width - cornerR)
				}
				if y < cornerR {
					dy = cornerR - 1 - y
				} else if y >= height-cornerR {
					dy = y - (height - cornerR)
				}
				if dx > 0 && dy > 0 && dx*dx+dy*dy > cornerR*cornerR {
					a = 0
				}
			}
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// syntheticLogoPNG generates a transparent graphic logo with either flat colors
// or a smooth anti-aliased gradient emblem over a transparent background.
func syntheticLogoPNG(t *testing.T, width, height int, gradient bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	cx, cy := float64(width)/2, float64(height)/2
	rx, ry := float64(width)*0.35, float64(height)*0.35
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			nx := (float64(x) - cx) / rx
			ny := (float64(y) - cy) / ry
			d := nx*nx + ny*ny
			if d <= 1.0 {
				if gradient {
					r := uint8(30 + 180*float64(x)/float64(width))
					g := uint8(100 + 100*float64(y)/float64(height))
					b := uint8(220 - 100*float64(x)/float64(width))
					a := uint8(255)
					if d > 0.92 {
						a = uint8(255 * (1.0 - (d-0.92)/0.08))
					}
					img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: a})
				} else {
					img.SetNRGBA(x, y, color.NRGBA{R: 25, G: 110, B: 215, A: 255})
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTransparentCornerPhotoFallsBackToCompactJPEG(t *testing.T) {
	photo := syntheticPhotoPNG(t, 640, 660, 32, 0)
	jpgOnly, _, _, err := boundedImageJPEG(t.Context(), bytes.NewReader(photo), featuredMaxEdge)
	if err != nil {
		t.Fatal(err)
	}
	// Confirm raw lossless WebP would indeed bloat far beyond 1.5x JPEG.
	decodedSrc, err := png.Decode(bytes.NewReader(photo))
	if err != nil {
		t.Fatal(err)
	}
	var rawWebP bytes.Buffer
	if err := nativewebp.Encode(&rawWebP, decodedSrc, nil); err != nil {
		t.Fatal(err)
	}
	if rawWebP.Len() <= len(jpgOnly)*2 {
		t.Fatalf("test fixture did not reproduce lossless WebP bloat: webp=%d jpeg=%d", rawWebP.Len(), len(jpgOnly))
	}

	got, w, h, mediaType, err := boundedImageRendition(t.Context(), bytes.NewReader(photo), featuredMaxEdge, true)
	if err != nil {
		t.Fatal(err)
	}
	if w != 640 || h != 660 {
		t.Fatalf("dimensions = %dx%d, want 640x660", w, h)
	}
	if mediaType != content.JPEGRendition {
		t.Fatalf("transparent-corner photo mediaType = %q (size=%d vs jpeg=%d), want %q", mediaType, len(got), len(jpgOnly), content.JPEGRendition)
	}
	if len(got)*2 > len(jpgOnly)*3 {
		t.Fatalf("transparent-corner photo size %d exceeds 1.5x JPEG baseline %d", len(got), len(jpgOnly))
	}
}

func TestTransparentLogoStaysTransparentWebP(t *testing.T) {
	for _, tc := range []struct {
		name     string
		w, h     int
		gradient bool
	}{
		{"flat logo", 640, 240, false},
		{"small gradient logo", 280, 120, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logo := syntheticLogoPNG(t, tc.w, tc.h, tc.gradient)
			data, w, h, mediaType, err := boundedImageRendition(t.Context(), bytes.NewReader(logo), featuredMaxEdge, true)
			if err != nil {
				t.Fatal(err)
			}
			if mediaType != content.WebPRendition || w != tc.w || h != tc.h {
				t.Fatalf("%s rendition = %q %dx%d, want %q %dx%d", tc.name, mediaType, w, h, content.WebPRendition, tc.w, tc.h)
			}
			decoded, format, err := image.Decode(bytes.NewReader(data))
			if err != nil || format != "webp" {
				t.Fatalf("%s decode failed: format=%q err=%v", tc.name, format, err)
			}
			if _, _, _, bgAlpha := decoded.At(2, 2).RGBA(); bgAlpha != 0 {
				t.Fatalf("%s lost background transparency: alpha=%d", tc.name, bgAlpha)
			}
			if _, _, _, fgAlpha := decoded.At(tc.w/2, tc.h/2).RGBA(); fgAlpha != 0xffff {
				t.Fatalf("%s lost center opacity: alpha=%d", tc.name, fgAlpha)
			}
		})
	}
}

// maskPNG replaces the transparency of a picture.
func maskPNG(t *testing.T, data []byte, alpha func(x, y, width, height int) uint8) []byte {
	t.Helper()
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	width, height := src.Bounds().Dx(), src.Bounds().Dy()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			c.A = alpha(x, y, width, height)
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The share of clear pixels tells a cut-out picture from a photo.
func TestCutOutPictureStaysTransparent(t *testing.T) {
	// A round portrait whose shadow fades out towards the corners: only a few pixels
	// are fully transparent, about four in ten belong to the shadow.
	softShadow := func(x, y, width, _ int) uint8 {
		dx, dy := float64(2*x-width+1)/float64(width), float64(2*y-width+1)/float64(width)
		distance := math.Sqrt(dx*dx + dy*dy)
		if distance <= 0.85 {
			return 255
		}
		return uint8(max(0, 90*(1.3-distance)/0.45))
	}
	photo, small := syntheticPhotoPNG(t, 480, 480, 0, 0), syntheticPhotoPNG(t, 120, 120, 0, 0)
	strip := func(percent int) func(x, y, width, height int) uint8 {
		return func(x, _, width, _ int) uint8 {
			if x*100 < width*percent {
				return 0
			}
			return 255
		}
	}
	for _, tc := range []struct {
		name     string
		photo    []byte
		alpha    func(x, y, width, height int) uint8
		wantType string
	}{
		{"round portrait", photo, func(x, y, width, height int) uint8 {
			dx, dy := 2*x-width+1, 2*y-height+1
			if dx*dx+dy*dy > width*width {
				return 0
			}
			return 255
		}, content.WebPRendition},
		{"just enough cut away", photo, strip(16), content.WebPRendition},
		{"not enough cut away", photo, strip(14), content.JPEGRendition},
		{"translucent all over", photo, func(int, int, int, int) uint8 { return 230 }, content.JPEGRendition},
		{"small and translucent all over", small, func(int, int, int, int) uint8 { return 230 }, content.JPEGRendition},
		{"portrait with a soft shadow", photo, softShadow, content.WebPRendition},
		{"small with a half transparent edge", small, func(x, _, width, _ int) uint8 {
			switch {
			case x*100 < width*10:
				return 0
			case x*100 < width*40:
				return 128
			}
			return 255
		}, content.JPEGRendition},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, _, _, mediaType, err := boundedImageRendition(t.Context(), bytes.NewReader(maskPNG(t, tc.photo, tc.alpha)), featuredMaxEdge, true)
			if err != nil {
				t.Fatal(err)
			}
			if mediaType != tc.wantType {
				t.Fatalf("rendition = %q with %d bytes, want %q", mediaType, len(data), tc.wantType)
			}
			if mediaType == content.WebPRendition && len(data) <= 64<<10 {
				t.Fatalf("%d bytes do not show that a large picture stays transparent", len(data))
			}
		})
	}
	zero, clearPixels := 0, 0
	for y := range 480 {
		for x := range 480 {
			alpha := softShadow(x, y, 480, 480)
			if alpha == 0 {
				zero++
			}
			if alpha < clearAlpha {
				clearPixels++
			}
		}
	}
	if total := 480 * 480; zero*100 >= total*keepWebPClearPct || clearPixels*100 < total*40 {
		t.Fatalf("the shadow fixture has %d fully transparent and %d clear pixels of %d", zero, clearPixels, total)
	}
	// Smaller sizes are made from the rendition, so it may not outgrow their source limit.
	if shouldKeepLosslessWebP(variantSourceBytes+1, 1000, 50, 100) {
		t.Fatal("kept a WebP that is too large for its variants")
	}
}

func TestFixedImageSetSizeBudget(t *testing.T) {
	// Fixed deterministic set mixing transparent-corner/edge photos, opaque photos,
	// and transparent logos to catch accidental image size regressions.
	fixtures := []struct {
		name     string
		data     []byte
		wantType string
	}{
		{"photo-640x660-corners", syntheticPhotoPNG(t, 640, 660, 36, 0), content.JPEGRendition},
		{"photo-960x640-corners", syntheticPhotoPNG(t, 960, 640, 24, 0), content.JPEGRendition},
		{"photo-800x600-edge", syntheticPhotoPNG(t, 800, 600, 0, 2), content.JPEGRendition},
		{"photo-800x600-opaque", syntheticPhotoPNG(t, 800, 600, 0, 0), content.JPEGRendition},
		{"logo-flat-600x200", syntheticLogoPNG(t, 600, 200, false), content.WebPRendition},
		{"logo-gradient-240x90", syntheticLogoPNG(t, 240, 90, true), content.WebPRendition},
	}
	var totalGot, totalJPEG int64
	for _, f := range fixtures {
		jpg, _, _, err := boundedImageJPEG(t.Context(), bytes.NewReader(f.data), featuredMaxEdge)
		if err != nil {
			t.Fatalf("%s jpeg baseline: %v", f.name, err)
		}
		got, _, _, mediaType, err := boundedImageRendition(t.Context(), bytes.NewReader(f.data), featuredMaxEdge, true)
		if err != nil {
			t.Fatalf("%s rendition: %v", f.name, err)
		}
		if mediaType != f.wantType {
			t.Fatalf("%s mediaType = %q (bytes=%d, jpeg=%d), want %q", f.name, mediaType, len(got), len(jpg), f.wantType)
		}
		totalGot += int64(len(got))
		totalJPEG += int64(len(jpg))
	}
	if totalGot*100 > totalJPEG*115 {
		t.Fatalf("fixed image set total bytes = %d, exceeds 1.15x JPEG baseline %d", totalGot, totalJPEG)
	}
}

func TestFeaturedAVIFAndSniffing(t *testing.T) {
	// 1. Opaque green AVIF -> detected as image/avif and rendered as compact JPEG.
	opaque := image.NewRGBA(image.Rect(0, 0, 64, 48))
	draw.Draw(opaque, opaque.Bounds(), image.NewUniform(color.RGBA{R: 0, G: 200, B: 40, A: 255}), image.Point{}, draw.Src)
	var opaqueAVIF bytes.Buffer
	if err := avif.Encode(&opaqueAVIF, opaque); err != nil {
		t.Fatalf("avif.Encode opaque: %v", err)
	}
	if got := detectContentType(opaqueAVIF.Bytes()); got != "image/avif" {
		t.Fatalf("detectContentType(opaque AVIF) = %q, want image/avif", got)
	}
	jpg, w, h, mediaType, err := boundedImageRendition(t.Context(), bytes.NewReader(opaqueAVIF.Bytes()), featuredMaxEdge, true)
	if err != nil {
		t.Fatalf("opaque AVIF rendition: %v", err)
	}
	if mediaType != content.JPEGRendition || w != 64 || h != 48 {
		t.Fatalf("opaque AVIF rendition = %q %dx%d, want %q 64x48", mediaType, w, h, content.JPEGRendition)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		t.Fatalf("decode JPEG from AVIF: %v", err)
	}
	r, g, b, _ := decoded.At(32, 24).RGBA()
	if g <= r*2 || g <= b*2 {
		t.Fatalf("AVIF green pixel lost after JPEG rendition: r=%d g=%d b=%d", r, g, b)
	}

	// 2. Cut-out transparent AVIF logo -> rendered as alpha-preserving WebP.
	logo := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	for y := 20; y < 60; y++ {
		for x := 30; x < 90; x++ {
			logo.SetNRGBA(x, y, color.NRGBA{R: 20, G: 90, B: 200, A: 255})
		}
	}
	var alphaAVIF bytes.Buffer
	if err := avif.Encode(&alphaAVIF, logo); err != nil {
		t.Fatalf("avif.Encode transparent: %v", err)
	}
	if got := detectContentType(alphaAVIF.Bytes()); got != "image/avif" {
		t.Fatalf("detectContentType(alpha AVIF) = %q, want image/avif", got)
	}
	webpData, w, h, mediaType, err := boundedImageRendition(t.Context(), bytes.NewReader(alphaAVIF.Bytes()), featuredMaxEdge, true)
	if err != nil {
		t.Fatalf("alpha AVIF rendition: %v", err)
	}
	if mediaType != content.WebPRendition || w != 120 || h != 80 {
		t.Fatalf("alpha AVIF rendition = %q %dx%d, want %q 120x80", mediaType, w, h, content.WebPRendition)
	}
	decodedAlpha, format, err := image.Decode(bytes.NewReader(webpData))
	if err != nil || format != "webp" {
		t.Fatalf("decode WebP from AVIF: format=%q err=%v", format, err)
	}
	if _, _, _, cornerA := decodedAlpha.At(2, 2).RGBA(); cornerA != 0 {
		t.Fatalf("expected transparent corner after AVIF->WebP, alpha=%d", cornerA)
	}
	if _, _, _, centerA := decodedAlpha.At(60, 40).RGBA(); centerA != 0xffff {
		t.Fatalf("expected opaque center after AVIF->WebP, alpha=%d", centerA)
	}

	// 3. Megapixel limit enforced before pixel decode.
	if _, _, _, _, err := boundedImageRenditionWithLimits(t.Context(), bytes.NewReader(opaqueAVIF.Bytes()), featuredMaxEdge, 100, defaultQuality, true); !errors.Is(err, ErrFeaturedImageFormat) {
		t.Fatalf("expected megapixel rejection for 64x48 AVIF under 100px cap, got %v", err)
	}

	// 4. Sniffing accepts mif1+avif and avis while rejecting non-AVIF ISO BMFF (MP4/HEIC).
	makeFtyp := func(major string, compat ...string) []byte {
		size := 16 + 4*len(compat)
		buf := make([]byte, size)
		binary.BigEndian.PutUint32(buf[0:4], uint32(size))
		copy(buf[4:8], "ftyp")
		copy(buf[8:12], major)
		for i, c := range compat {
			copy(buf[16+4*i:20+4*i], c)
		}
		return buf
	}
	if !sniffAVIF(makeFtyp("avif", "mif1", "miaf")) || !sniffAVIF(makeFtyp("avis", "msf1")) || !sniffAVIF(makeFtyp("mif1", "miaf", "avif")) {
		t.Fatal("sniffAVIF missed valid AVIF ftyp boxes")
	}
	if sniffAVIF(makeFtyp("isom", "iso2", "mp41")) || sniffAVIF(makeFtyp("heic", "mif1")) || sniffAVIF(makeFtyp("mif1", "heic")) {
		t.Fatal("sniffAVIF misclassified non-AVIF ftyp box")
	}
	if sniffAVIF([]byte{0, 0, 0, 99, 'f', 't', 'y', 'p', 'a', 'v', 'i', 'f', 0, 0, 0, 0}) {
		t.Fatal("sniffAVIF accepted truncated ftyp box")
	}

	// 5. PrivateImagePreview and RenderInspectionJPEG work end-to-end on stored AVIF originals.
	dir, source := previewSource(t, opaqueAVIF.Bytes())
	if source.ContentType != "image/avif" {
		t.Fatalf("staged AVIF content type = %q, want image/avif", source.ContentType)
	}
	preview, err := PrivateImagePreview(t.Context(), dir, source)
	if err != nil {
		t.Fatalf("PrivateImagePreview(AVIF): %v", err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(preview)); err != nil {
		t.Fatalf("PrivateImagePreview(AVIF) did not return JPEG: %v", err)
	}
	insp, iw, ih, err := RenderInspectionJPEG(t.Context(), dir, source, InspectionMaxEdge)
	if err != nil || iw != 64 || ih != 48 {
		t.Fatalf("RenderInspectionJPEG(AVIF) = %dx%d err=%v", iw, ih, err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(insp)); err != nil {
		t.Fatalf("RenderInspectionJPEG(AVIF) invalid JPEG: %v", err)
	}
}
