package downloads

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"testing"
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
