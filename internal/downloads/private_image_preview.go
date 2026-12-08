package downloads

import (
	"context"
	"errors"
	"os"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const privatePreviewMaxEdge = 480

// ErrPrivatePreviewBusy indicates that the bounded image decoder is occupied.
// Callers can retry later without reading or rendering the private original.
var ErrPrivatePreviewBusy = errors.New("private image preview capacity is busy")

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
