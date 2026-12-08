package downloads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestStageGeneratedImageStripsProviderMetadata(t *testing.T) {
	var input bytes.Buffer
	if err := png.Encode(&input, image.NewRGBA(image.Rect(0, 0, 512, 512))); err != nil {
		t.Fatal(err)
	}
	private := []byte("parameters\x00private generation prompt")
	chunk := make([]byte, 12+len(private))
	binary.BigEndian.PutUint32(chunk[:4], uint32(len(private)))
	copy(chunk[4:8], "tEXt")
	copy(chunk[8:], private)
	binary.BigEndian.PutUint32(chunk[len(chunk)-4:], crc32.ChecksumIEEE(chunk[4:len(chunk)-4]))
	encoded := bytes.Join([][]byte{input.Bytes()[:33], chunk, input.Bytes()[33:], []byte("private trailing content")}, nil)
	dir := t.TempDir()
	version, err := StageGeneratedImage(t.Context(), dir, encoded)
	if err != nil {
		t.Fatal(err)
	}
	if version.ContentType != "image/jpeg" || version.ID != [16]byte{} || version.FileID != [16]byte{} {
		t.Fatal("staging registered a file or returned original format")
	}
	stored, err := os.ReadFile(filepath.Join(dir, version.Checksum))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(stored)
	if hex.EncodeToString(digest[:]) != version.Checksum || int64(len(stored)) != version.Size {
		t.Fatal("staged integrity metadata differs")
	}
	if bytes.Contains(stored, private) || bytes.Contains(stored, []byte("private trailing content")) {
		t.Fatal("staging retained provider prompt or trailing bytes")
	}
	decoded, err := jpeg.Decode(bytes.NewReader(stored))
	if err != nil || decoded.Bounds().Size() != image.Pt(512, 512) {
		t.Fatal("staged JPEG does not contain full bounded pixels")
	}
	clean, err := StageGeneratedImage(t.Context(), dir, input.Bytes())
	if err != nil || clean.Checksum != version.Checksum {
		t.Fatal("metadata changed staged pixel identity")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatal("staging retained raw original or temporary files")
	}
}

func TestStageGeneratedImageRejectsInvalidPixels(t *testing.T) {
	var small, valid bytes.Buffer
	if err := png.Encode(&small, image.NewRGBA(image.Rect(0, 0, 511, 512))); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&valid, image.NewRGBA(image.Rect(0, 0, 512, 512))); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, data := range map[string][]byte{
		"empty": nil, "oversize": make([]byte, MaxGeneratedImageBytes+1), "SVG": []byte(`<svg width="512" height="512"></svg>`),
		"wrong dimensions": small.Bytes(), "truncated pixels": valid.Bytes()[:40],
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := StageGeneratedImage(t.Context(), dir, data); !errors.Is(err, storage.ErrInvalid) {
				t.Fatalf("invalid image error=%v", err)
			}
		})
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatal("invalid provider bytes were staged")
	}
	if len(featuredDecodes) != 0 {
		t.Fatal("invalid image leaked shared decoder admission")
	}
	if _, err := StageGeneratedImage(t.Context(), filepath.Join(dir, "missing"), valid.Bytes()); !errors.Is(err, fs.ErrNotExist) || errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("filesystem failure misclassified: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := StageGeneratedImage(ctx, dir, valid.Bytes()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error=%v", err)
	}
}
