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
	"testing"

	"github.com/RCooLeR/kit/imagevariant"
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
