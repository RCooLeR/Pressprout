package downloads

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func previewSource(t *testing.T, data []byte) (string, storage.PrivateFileVersion) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	source, err := stageBlob(t.Context(), root, "", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return dir, source
}

func TestPrivateImagePreviewStripsAndOrientsWithoutWrites(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 1600, 800))
	for y := 0; y < 800; y++ {
		for x := 0; x < 1600; x++ {
			src.SetGray(x, y, color.Gray{Y: uint8(40 + 180*x/1600)})
		}
	}
	var original bytes.Buffer
	if err := jpeg.Encode(&original, src, nil); err != nil {
		t.Fatal(err)
	}
	data := bytes.Join([][]byte{original.Bytes()[:2], testFeaturedEXIF(binary.LittleEndian, 6, 8), original.Bytes()[2:], []byte("private trailing payload")}, nil)
	dir, source := previewSource(t, data)
	preview, err := PrivateImagePreview(t.Context(), dir, source)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(preview, []byte("Exif\x00\x00")) || bytes.Contains(preview, []byte("private trailing payload")) || bytes.Equal(preview, data) {
		t.Fatal("preview retained original bytes or metadata")
	}
	if len(preview) < 2 || !bytes.Equal(preview[len(preview)-2:], []byte{0xff, 0xd9}) {
		t.Fatal("preview has trailing content after JPEG end")
	}
	decoded, err := jpeg.Decode(bytes.NewReader(preview))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Bounds().Size() != image.Pt(240, 480) {
		t.Fatalf("preview dimensions=%v", decoded.Bounds())
	}
	_, top, _, _ := decoded.At(120, 40).RGBA()
	_, bottom, _, _ := decoded.At(120, 440).RGBA()
	if top >= bottom {
		t.Fatal("preview ignored EXIF rotation")
	}
	stored, err := os.ReadFile(filepath.Join(dir, source.Checksum))
	if err != nil || !bytes.Equal(stored, data) {
		t.Fatal("preview changed the immutable original")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatal("preview installed a blob or staging file")
	}
}

func TestPrivateImagePreviewDoesNotUpscaleAndFlattensTransparency(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 20, 10))); err != nil {
		t.Fatal(err)
	}
	dir, source := previewSource(t, data.Bytes())
	preview, err := PrivateImagePreview(t.Context(), dir, source)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(preview))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Bounds().Size() != image.Pt(20, 10) {
		t.Fatal("preview enlarged the original")
	}
	r, g, b, _ := decoded.At(10, 5).RGBA()
	if r < 65000 || g < 65000 || b < 65000 {
		t.Fatal("transparent pixels were not flattened to white")
	}
}

func TestPrivateImagePreviewRejectsInvalidSources(t *testing.T) {
	var valid bytes.Buffer
	if err := jpeg.Encode(&valid, image.NewGray(image.Rect(0, 0, 12, 6)), nil); err != nil {
		t.Fatal(err)
	}
	dir, source := previewSource(t, valid.Bytes())
	for name, mutate := range map[string]func(*storage.PrivateFileVersion){
		"zero bytes":          func(v *storage.PrivateFileVersion) { v.Size = 0 },
		"oversize bytes":      func(v *storage.PrivateFileVersion) { v.Size = MaxFileBytes + 1 },
		"wrong size":          func(v *storage.PrivateFileVersion) { v.Size++ },
		"wrong recorded MIME": func(v *storage.PrivateFileVersion) { v.ContentType = "image/png" },
		"unsupported MIME":    func(v *storage.PrivateFileVersion) { v.ContentType = "image/svg+xml" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := source
			mutate(&bad)
			if _, err := PrivateImagePreview(t.Context(), dir, bad); err == nil {
				t.Fatal("accepted invalid source")
			}
		})
	}
	corrupt := bytes.Clone(valid.Bytes())
	corrupt[len(corrupt)-1] ^= 1
	if err := os.WriteFile(filepath.Join(dir, source.Checksum), corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := PrivateImagePreview(t.Context(), dir, source); !errors.Is(err, ErrBlobCorrupt) {
		t.Fatalf("same-size corruption error=%v", err)
	}
	badDir, badSource := previewSource(t, valid.Bytes()[:12])
	if _, err := PrivateImagePreview(t.Context(), badDir, badSource); !errors.Is(err, ErrFeaturedImageFormat) {
		t.Fatalf("undecodable source error=%v", err)
	}
	var huge bytes.Buffer
	if err := gif.Encode(&huge, image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.White}), nil); err != nil {
		t.Fatal(err)
	}
	binary.LittleEndian.PutUint16(huge.Bytes()[6:8], 8000)
	binary.LittleEndian.PutUint16(huge.Bytes()[8:10], 8000)
	hugeDir, hugeSource := previewSource(t, huge.Bytes())
	if _, err := PrivateImagePreview(t.Context(), hugeDir, hugeSource); !errors.Is(err, ErrFeaturedImageFormat) {
		t.Fatalf("oversize pixel source error=%v", err)
	}
	if len(featuredDecodes) != 0 {
		t.Fatal("failed previews leaked decode admission")
	}
}

func TestPrivateImagePreviewAdmissionAndCancellation(t *testing.T) {
	for range cap(featuredDecodes) {
		featuredDecodes <- struct{}{}
	}
	defer func() {
		for range cap(featuredDecodes) {
			<-featuredDecodes
		}
	}()
	source := storage.PrivateFileVersion{Size: 1, ContentType: "image/jpeg"}
	if _, err := PrivateImagePreview(t.Context(), "not-opened", source); !errors.Is(err, ErrPrivatePreviewBusy) {
		t.Fatalf("occupied decoder should fail before blob access: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := PrivateImagePreview(ctx, "not-opened", source); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled preview error=%v", err)
	}
	if err := admitImageDecode(ctx, source, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled approval renderer error=%v", err)
	}
}

func TestRenderInspectionJPEGAndEmptyFile(t *testing.T) {
	if !IsRasterImageType("image/png") || !IsRasterImageType("image/jpeg") || !IsRasterImageType("image/gif") || !IsRasterImageType("image/webp") || !IsRasterImageType("image/avif") {
		t.Fatal("expected raster image types to be recognized")
	}
	if IsRasterImageType("image/svg+xml") || IsRasterImageType("application/pdf") {
		t.Fatal("non-raster MIME types misclassified")
	}

	var large bytes.Buffer
	if err := png.Encode(&large, image.NewNRGBA(image.Rect(0, 0, 3200, 1600))); err != nil {
		t.Fatal(err)
	}
	dir, source := previewSource(t, large.Bytes())
	jpg, w, h, err := RenderInspectionJPEG(t.Context(), dir, source, InspectionMaxEdge)
	if err != nil {
		t.Fatal(err)
	}
	if w != 1024 || h != 512 {
		t.Fatalf("got %dx%d, want 1024x512", w, h)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil || decoded.Bounds().Size() != image.Pt(1024, 512) {
		t.Fatalf("invalid rendered JPEG: err=%v bounds=%v", err, decoded)
	}
	// Capped at featuredMaxEdge even when caller requests larger.
	_, wCap, hCap, err := RenderInspectionJPEG(t.Context(), dir, source, 4000)
	if err != nil || wCap != featuredMaxEdge || hCap != featuredMaxEdge/2 {
		t.Fatalf("cap failed: %dx%d err=%v", wCap, hCap, err)
	}

	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := stageBlob(t.Context(), root, "", bytes.NewReader(nil)); !errors.Is(err, ErrEmptyFile) || !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("expected ErrEmptyFile wrapping ErrInvalid, got %v", err)
	}
}
