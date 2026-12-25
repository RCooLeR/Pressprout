package downloads

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"testing"
)

func TestFeaturedImageOrientationTransforms(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	for y := range 2 {
		for x := range 3 {
			src.SetRGBA(x, y, color.RGBA{R: byte('a' + y*3 + x), A: 255})
		}
	}
	for index, rows := range [][]string{
		{"abc", "def"}, {"cba", "fed"}, {"fed", "cba"}, {"def", "abc"},
		{"ad", "be", "cf"}, {"da", "eb", "fc"}, {"fc", "eb", "da"}, {"cf", "be", "ad"},
	} {
		got, err := orientFeaturedPixels(t.Context(), src, index+1)
		if err != nil {
			t.Fatal(err)
		}
		if want := image.Rect(0, 0, len(rows[0]), len(rows)); got.Bounds() != want {
			t.Fatalf("orientation %d dimensions %v, want %v", index+1, got.Bounds(), want)
		}
		for y, row := range rows {
			for x := range len(row) {
				if p := got.RGBAAt(x, y).R; p != row[x] {
					t.Fatalf("orientation %d at %d,%d got %c, want %c", index+1, x, y, p, row[x])
				}
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := orientFeaturedPixels(ctx, src, 6); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled pixel transform: %v", err)
	}
}

func TestFeaturedJPEGEXIF(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 2800, 1400))
	fill := func(bounds image.Rectangle, gray uint8) {
		draw.Draw(src, bounds, image.NewUniform(color.Gray{Y: gray}), image.Point{}, draw.Src)
	}
	fill(image.Rect(0, 0, 1400, 700), 40)
	fill(image.Rect(1400, 0, 2800, 700), 90)
	fill(image.Rect(0, 700, 1400, 1400), 160)
	fill(image.Rect(1400, 700, 2800, 1400), 220)
	var original bytes.Buffer
	if err := jpeg.Encode(&original, src, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name           string
		exif           []byte
		wantDimensions image.Point
		wantCorners    [4]uint8
	}{
		{"missing", nil, image.Pt(2560, 1280), [4]uint8{40, 90, 160, 220}},
		{"rotated", testFeaturedEXIF(binary.LittleEndian, 6, 8), image.Pt(1280, 2560), [4]uint8{160, 40, 220, 90}},
		{"mirrored", testFeaturedEXIF(binary.BigEndian, 2, 8), image.Pt(2560, 1280), [4]uint8{90, 40, 220, 160}},
		{"invalid offset", testFeaturedEXIF(binary.LittleEndian, 6, ^uint32(0)), image.Pt(2560, 1280), [4]uint8{40, 90, 160, 220}},
		{"invalid value", testFeaturedEXIF(binary.BigEndian, 9, 8), image.Pt(2560, 1280), [4]uint8{40, 90, 160, 220}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := original.Bytes()
			if tc.exif != nil {
				data = bytes.Join([][]byte{data[:2], tc.exif, data[2:]}, nil)
			}
			output, w, h, err := featuredJPEG(t.Context(), bytes.NewReader(data))
			if err != nil || image.Pt(w, h) != tc.wantDimensions {
				t.Fatalf("wrong rendition dimensions %dx%d, %v", w, h, err)
			}
			if bytes.Contains(output, []byte("Exif\x00\x00")) {
				t.Fatal("rendition retained EXIF metadata")
			}
			decoded, err := jpeg.Decode(bytes.NewReader(output))
			if err != nil || decoded.Bounds().Size() != tc.wantDimensions {
				t.Fatalf("encoded output dimensions differ from the record: %v", err)
			}
			corners := []image.Point{{40, 40}, {w - 40, 40}, {40, h - 40}, {w - 40, h - 40}}
			for i, p := range corners {
				testFeaturedPixel(t, decoded, p, tc.wantCorners[i])
			}
		})
	}
}

func testFeaturedEXIF(order binary.ByteOrder, orientation uint16, ifd uint32) []byte {
	tiff := make([]byte, 26)
	copy(tiff, "II")
	if order == binary.BigEndian {
		copy(tiff, "MM")
	}
	order.PutUint16(tiff[2:4], 42)
	order.PutUint32(tiff[4:8], ifd)
	order.PutUint16(tiff[8:10], 1)
	order.PutUint16(tiff[10:12], 0x0112)
	order.PutUint16(tiff[12:14], 3)
	order.PutUint32(tiff[14:18], 1)
	order.PutUint16(tiff[18:20], orientation)
	payload := append([]byte("Exif\x00\x00"), tiff...)
	segment := []byte{0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(segment[2:], uint16(len(payload)+2))
	return append(segment, payload...)
}

func TestFeaturedGIFLogicalScreen(t *testing.T) {
	palette := color.Palette{color.Gray{Y: 32}, color.Gray{Y: 64}, color.Transparent}
	canvas := image.Rect(0, 0, 80, 64)
	first := image.NewPaletted(image.Rect(24, 24, 72, 56), palette)
	second := image.NewPaletted(canvas, palette)
	for y := first.Rect.Min.Y; y < first.Rect.Max.Y; y++ {
		for x := first.Rect.Min.X; x < first.Rect.Max.X; x++ {
			index := uint8(1)
			if x >= 48 {
				index = 2
			}
			first.SetColorIndex(x, y, index)
		}
	}
	var input bytes.Buffer
	err := gif.EncodeAll(&input, &gif.GIF{Image: []*image.Paletted{first, second}, Delay: []int{1, 1},
		Config: image.Config{ColorModel: palette, Width: canvas.Dx(), Height: canvas.Dy()}})
	if err != nil {
		t.Fatal(err)
	}
	output, w, h, err := featuredJPEG(t.Context(), bytes.NewReader(input.Bytes()))
	if err != nil || image.Pt(w, h) != canvas.Size() {
		t.Fatalf("offset GIF frame logical dimensions %dx%d, %v", w, h, err)
	}
	pixels, err := jpeg.Decode(bytes.NewReader(output))
	if err != nil {
		t.Fatal(err)
	}
	testFeaturedPixel(t, pixels, image.Pt(16, 16), 255)
	testFeaturedPixel(t, pixels, image.Pt(32, 32), 64)
	testFeaturedPixel(t, pixels, image.Pt(56, 32), 255)
}

func testFeaturedPixel(t *testing.T, pixels image.Image, p image.Point, want uint8) {
	t.Helper()
	got := color.GrayModel.Convert(pixels.At(p.X, p.Y)).(color.Gray).Y
	if diff := int(got) - int(want); diff < -4 || diff > 4 {
		t.Fatalf("pixel %v got %d, want approximately %d", p, got, want)
	}
}
