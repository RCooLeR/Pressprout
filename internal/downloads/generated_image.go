package downloads

import (
	"bytes"
	"context"
	"errors"
	"image"
	"net/http"
	"os"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// MaxGeneratedImageBytes bounds encoded provider output before decoding.
const MaxGeneratedImageBytes = 4 << 20

// StageGeneratedImage validates one complete 512x512 image and stages a fresh
// JPEG containing only rendered pixels, without embedded prompts or metadata.
// It does not register, approve, attach or publish the returned private blob.
// Definitively invalid pixels return storage.ErrInvalid; filesystem failures
// remain distinguishable so the caller may safely retry staging the same bytes.
func StageGeneratedImage(ctx context.Context, dir string, data []byte) (storage.PrivateFileVersion, error) {
	if err := ctx.Err(); err != nil {
		return storage.PrivateFileVersion{}, err
	}
	if len(data) == 0 || len(data) > MaxGeneratedImageBytes {
		return storage.PrivateFileVersion{}, storage.ErrInvalid
	}
	source := storage.PrivateFileVersion{Size: int64(len(data)), ContentType: http.DetectContentType(data)}
	if err := admitImageDecode(ctx, source, true); err != nil {
		if errors.Is(err, ErrFeaturedImageFormat) || errors.Is(err, ErrBlobCorrupt) {
			err = storage.ErrInvalid
		}
		return storage.PrivateFileVersion{}, err
	}
	jpg, err := renderGeneratedImage(ctx, data)
	<-featuredDecodes
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	defer root.Close()
	return stageBlob(ctx, root, "", bytes.NewReader(jpg))
}

// The caller holds decode admission through header validation and full decoding.
func renderGeneratedImage(ctx context.Context, data []byte) ([]byte, error) {
	source := bytes.NewReader(data)
	cfg, _, err := image.DecodeConfig(checkedReader{ctx, source})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || cfg.Width != 512 || cfg.Height != 512 {
		return nil, storage.ErrInvalid
	}
	if _, err := source.Seek(0, 0); err != nil {
		return nil, err
	}
	jpg, width, height, err := boundedImageJPEG(ctx, source, 512)
	if errors.Is(err, ErrFeaturedImageFormat) {
		return nil, storage.ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	if width != 512 || height != 512 || len(jpg) > MaxGeneratedImageBytes {
		return nil, storage.ErrInvalid
	}
	return jpg, nil
}
