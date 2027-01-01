// Package downloads manages the private blob store and authorizes file delivery.
package downloads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/internal/svgsanitize"
)

// MaxFileBytes is the default bounded size of a private file import.
const MaxFileBytes = 128 << 20

// MaxConfigurableFileBytes is the hard server ceiling for stored private blobs.
const MaxConfigurableFileBytes = 2048 << 20

// ErrBlobCorrupt indicates that a private blob disagrees with its metadata.
var ErrBlobCorrupt = errors.New("private blob failed integrity verification")

// ErrEmptyFile indicates that an uploaded or staged file contained zero bytes.
// It wraps storage.ErrInvalid so existing validation checks continue to match.
var ErrEmptyFile = fmt.Errorf("%w: the file is empty", storage.ErrInvalid)

// Import streams a blob into private staging, verifies its digest and installs
// it before registering the immutable database version. An interrupted SQL
// write leaves only an unreferenced blob, which a retry can reuse.
func Import(ctx context.Context, dir string, store *storage.Store, siteID, fileID uuid.UUID, name, expected string, reader io.Reader) (storage.PrivateFileVersion, error) {
	return ImportToGardenWithMirror(ctx, dir, store, siteID, uuid.Nil, fileID, name, expected, reader, nil)
}

// ImportToGarden imports a private file version owned by a specific garden
// (or the site's main garden when gardenID is uuid.Nil).
func ImportToGarden(ctx context.Context, dir string, store *storage.Store, siteID, gardenID, fileID uuid.UUID, name, expected string, reader io.Reader) (storage.PrivateFileVersion, error) {
	return ImportToGardenWithMirrorAs(ctx, dir, store, siteID, gardenID, fileID, uuid.Nil, name, expected, reader, nil)
}

// ImportToGardenAs imports a private file version owned by a specific garden
// and records actorID as the uploader.
func ImportToGardenAs(ctx context.Context, dir string, store *storage.Store, siteID, gardenID, fileID, actorID uuid.UUID, name, expected string, reader io.Reader) (storage.PrivateFileVersion, error) {
	return ImportToGardenWithMirrorAs(ctx, dir, store, siteID, gardenID, fileID, actorID, name, expected, reader, nil)
}

// ImportWithMirror keeps the normal local blob and verifies that the configured
// mirror has a copy before registering the immutable version.
func ImportWithMirror(ctx context.Context, dir string, store *storage.Store, siteID, fileID uuid.UUID, name, expected string, reader io.Reader, mirror *S3Mirror) (storage.PrivateFileVersion, error) {
	return ImportToGardenWithMirrorAs(ctx, dir, store, siteID, uuid.Nil, fileID, uuid.Nil, name, expected, reader, mirror)
}

// ImportToGardenWithMirror imports a private file version into gardenID while
// verifying the configured S3 mirror copy before registering metadata.
func ImportToGardenWithMirror(ctx context.Context, dir string, store *storage.Store, siteID, gardenID, fileID uuid.UUID, name, expected string, reader io.Reader, mirror *S3Mirror) (storage.PrivateFileVersion, error) {
	return ImportToGardenWithMirrorAs(ctx, dir, store, siteID, gardenID, fileID, uuid.Nil, name, expected, reader, mirror)
}

// ImportToGardenWithMirrorAs imports a private file version into gardenID,
// recording actorID as the uploader and verifying the S3 mirror if configured.
func ImportToGardenWithMirrorAs(ctx context.Context, dir string, store *storage.Store, siteID, gardenID, fileID, actorID uuid.UUID, name, expected string, reader io.Reader, mirror *S3Mirror) (storage.PrivateFileVersion, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	defer root.Close()
	file, err := stageBlobWithLimit(ctx, root, expected, reader, store.Limits().MaxUploadBytes())
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	file.GardenID = gardenID
	file.UploadedBy = actorID
	return registerBlob(ctx, root, store, siteID, fileID, name, file, mirror)
}

// ImportReplacement stages a new version of an existing library file and registers it with
// copies of the newest version's library texts, description and rights
// (storage.RegisterReplacementVersion); the actor authors the copied rights.
func ImportReplacement(ctx context.Context, dir string, store *storage.Store, siteID, fileID, actorID uuid.UUID, name string, reader io.Reader) (storage.PrivateFileVersion, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	defer root.Close()
	file, err := stageBlobWithLimit(ctx, root, "", reader, store.Limits().MaxUploadBytes())
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	file.Name, file.FileID = name, fileID
	return store.RegisterReplacementVersion(ctx, siteID, actorID, file)
}

func registerBlob(ctx context.Context, root *os.Root, store *storage.Store, siteID, fileID uuid.UUID, name string, file storage.PrivateFileVersion, mirror *S3Mirror) (storage.PrivateFileVersion, error) {
	file.Name, file.FileID = name, fileID
	if mirror == nil {
		return store.RegisterPrivateFileVersion(ctx, siteID, file)
	}
	return store.RegisterMirroredFileVersion(ctx, siteID, file, func() error {
		return mirror.upload(ctx, root, siteID, file)
	})
}

// ImportWordPressAttachment installs a private blob and registers its immutable
// attachment version. The boolean reports whether this call created the version.
// The caller owns the private blob root.
func ImportWordPressAttachment(ctx context.Context, root *os.Root, store *storage.Store, siteID uuid.UUID, sourceKey string, externalID int64, name string, reader io.Reader) (storage.PrivateFileVersion, bool, error) {
	return ImportWordPressAttachmentToGarden(ctx, root, store, siteID, uuid.Nil, sourceKey, externalID, name, reader)
}

// ImportWordPressAttachmentToGarden installs a private blob and registers its
// immutable attachment version in gardenID (or the main garden when uuid.Nil).
func ImportWordPressAttachmentToGarden(ctx context.Context, root *os.Root, store *storage.Store, siteID, gardenID uuid.UUID, sourceKey string, externalID int64, name string, reader io.Reader) (storage.PrivateFileVersion, bool, error) {
	known, err := store.WordPressAttachment(ctx, siteID, sourceKey, externalID)
	if err == nil {
		if err := verifyWordPressAttachment(ctx, root, known, name, reader); err != nil {
			return storage.PrivateFileVersion{}, false, err
		}
		return known, false, nil
	}
	if !errors.Is(err, storage.ErrNotFound) {
		return storage.PrivateFileVersion{}, false, err
	}
	file, err := stageBlobWithLimit(ctx, root, "", reader, store.Limits().MaxUploadBytes())
	if err != nil {
		return storage.PrivateFileVersion{}, false, err
	}
	file.Name = name
	file.GardenID = gardenID
	return store.RegisterWordPressAttachment(ctx, siteID, sourceKey, externalID, file)
}

func verifyWordPressAttachment(ctx context.Context, root *os.Root, known storage.PrivateFileVersion, name string, reader io.Reader) error {
	if known.Name != name {
		return storage.ErrConflict
	}
	if known.Size < 1 || known.Size > MaxConfigurableFileBytes {
		return ErrBlobCorrupt
	}
	actual, err := readBlob(ctx, io.Discard, reader, known.Size)
	if err != nil {
		return err
	}
	if actual.Size != known.Size || actual.Checksum != known.Checksum || actual.ContentType != known.ContentType {
		return storage.ErrConflict
	}
	return verifyExistingBlob(ctx, root, known.Checksum, known.Size)
}

func stageBlob(ctx context.Context, root *os.Root, expected string, reader io.Reader) (storage.PrivateFileVersion, error) {
	return stageBlobWithLimit(ctx, root, expected, reader, MaxFileBytes)
}

func stageBlobWithLimit(ctx context.Context, root *os.Root, expected string, reader io.Reader, maxBytes int64) (storage.PrivateFileVersion, error) {
	if maxBytes <= 0 {
		maxBytes = MaxFileBytes
	}
	return writeStagedBlobWithLimit(ctx, root, expected, maxBytes, func(w *os.File) (storage.PrivateFileVersion, error) {
		return readBlob(ctx, w, reader, maxBytes)
	})
}

// writeStagedBlob gives streamed imports and generated archives the same
// atomic installation, existing-file verification and staging cleanup.
func writeStagedBlob(ctx context.Context, root *os.Root, expected string, write func(*os.File) (storage.PrivateFileVersion, error)) (storage.PrivateFileVersion, error) {
	return writeStagedBlobWithLimit(ctx, root, expected, MaxFileBytes, write)
}

func writeStagedBlobWithLimit(ctx context.Context, root *os.Root, expected string, maxBytes int64, write func(*os.File) (storage.PrivateFileVersion, error)) (storage.PrivateFileVersion, error) {
	if maxBytes <= 0 {
		maxBytes = MaxFileBytes
	}
	stage := ".upload-" + uuid.NewString()
	file, err := root.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	defer root.Remove(stage)
	defer file.Close()
	blob, err := write(file)
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	if blob.Size < 1 {
		return storage.PrivateFileVersion{}, ErrEmptyFile
	}
	if blob.Size > maxBytes {
		return storage.PrivateFileVersion{}, storage.ErrInvalid
	}
	if expected != "" && !strings.EqualFold(expected, blob.Checksum) {
		return storage.PrivateFileVersion{}, errors.New("file checksum does not match")
	}
	if err = file.Sync(); err != nil {
		return storage.PrivateFileVersion{}, err
	}
	if err = file.Close(); err != nil {
		return storage.PrivateFileVersion{}, err
	}
	// A hard link publishes the complete blob atomically and cannot overwrite
	// an existing immutable version, including during concurrent imports.
	for attempt := 0; ; attempt++ {
		if err = root.Link(stage, blob.Checksum); errors.Is(err, os.ErrExist) {
			err = verifyExistingBlob(ctx, root, blob.Checksum, blob.Size)
			if err == nil {
				// A reused blob is about to be referenced again: a fresh file
				// time keeps the media prune away for its grace period.
				now := time.Now()
				err = root.Chtimes(blob.Checksum, now, now)
			}
			if errors.Is(err, os.ErrNotExist) && attempt == 0 {
				// The media prune took the old copy meanwhile; install ours.
				continue
			}
		}
		break
	}
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	return blob, nil
}

// svgSniffBytes covers an SVG's XML declaration, editor comments and DOCTYPE
// before the root element; content sniffing reads only the first 512 bytes.
const svgSniffBytes = 4096

func readBlob(ctx context.Context, dst io.Writer, reader io.Reader, limit int64) (storage.PrivateFileVersion, error) {
	stream := &io.LimitedReader{R: checkedReader{ctx, reader}, N: limit + 1}
	var sample bytes.Buffer
	if _, err := io.Copy(&sample, io.LimitReader(stream, svgSniffBytes)); err != nil {
		return storage.PrivateFileVersion{}, err
	}
	detected := detectContentType(sample.Bytes())
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, hash), io.MultiReader(&sample, stream))
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	return storage.PrivateFileVersion{Checksum: hex.EncodeToString(hash.Sum(nil)), Size: n, ContentType: detected}, nil
}

// detectContentType is the immutable detected_type of a version. A text
// document whose root element is <svg> is an SVG image; only a sanitized
// rendition of it is ever public. Text with the WebVTT signature is subtitles.
// An ISO BMFF container carrying an AVIF brand is an AVIF image.
func detectContentType(sample []byte) string {
	detected := http.DetectContentType(sample)
	if strings.HasPrefix(detected, "text/") && strings.HasSuffix(detected, "charset=utf-8") && svgsanitize.Sniff(sample) {
		return svgsanitize.MediaType
	}
	if detected == "text/plain; charset=utf-8" && sniffSubtitles(sample) {
		return storage.SubtitlesMediaType
	}
	if detected == "application/octet-stream" && sniffAVIF(sample) {
		return "image/avif"
	}
	return detected
}

// sniffAVIF checks for an ISO BMFF ftyp box whose major brand is avif/avis, or
// mif1/msf1 with avif/avis among its compatible brands.
func sniffAVIF(sample []byte) bool {
	if len(sample) < 16 || string(sample[4:8]) != "ftyp" {
		return false
	}
	size := int(binary.BigEndian.Uint32(sample[0:4]))
	if size < 16 || size > len(sample) || size%4 != 0 {
		return false
	}
	major := string(sample[8:12])
	if major == "avif" || major == "avis" {
		return true
	}
	if major != "mif1" && major != "msf1" {
		return false
	}
	for i := 16; i+4 <= size; i += 4 {
		brand := string(sample[i : i+4])
		if brand == "avif" || brand == "avis" {
			return true
		}
	}
	return false
}

type checkedReader struct {
	context.Context
	io.Reader
}

func (r checkedReader) Read(dst []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(dst)
}

func verifyExistingBlob(ctx context.Context, root *os.Root, checksum string, size int64) error {
	existing, err := openBlob(root, checksum, size)
	if err != nil {
		return err
	}
	defer existing.Close()
	hash := sha256.New()
	if n, err := io.Copy(hash, io.LimitReader(checkedReader{ctx, existing}, size+1)); err != nil {
		return err
	} else if n != size || hex.EncodeToString(hash.Sum(nil)) != checksum {
		return ErrBlobCorrupt
	}
	return nil
}

func openBlob(root *os.Root, checksum string, size int64) (*os.File, error) {
	raw, err := hex.DecodeString(checksum)
	if err != nil || len(raw) != sha256.Size || checksum != strings.ToLower(checksum) {
		return nil, storage.ErrInvalid
	}
	info, err := root.Lstat(checksum)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return nil, ErrBlobCorrupt
	}
	return root.Open(checksum)
}

// ReadBlobAt copies a range of a recorded immutable version. The caller
// supplies the buffer, so a small read never allocates the full file.
func ReadBlobAt(dir string, version storage.PrivateFileVersion, offset int64, dst []byte) error {
	if version.Size < 1 || version.Size > MaxConfigurableFileBytes || offset < 0 || offset >= version.Size || int64(len(dst)) > version.Size-offset {
		return storage.ErrInvalid
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	file, err := openBlob(root, version.Checksum, version.Size)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.ReadAt(dst, offset)
	return err
}

// VerifyBlob streams a recorded version's checksum without writing the store.
// A missing blob returns an error matching fs.ErrNotExist.
func VerifyBlob(ctx context.Context, dir string, version storage.PrivateFileVersion) error {
	if version.Size < 1 || version.Size > MaxConfigurableFileBytes {
		return ErrBlobCorrupt
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return verifyExistingBlob(ctx, root, version.Checksum, version.Size)
}

// PruneStaged removes only stale private staging files. Digest-named blobs are
// retained because an immutable version or a concurrent import may need them.
func PruneStaged(ctx context.Context, dir string, grace time.Duration) (int, error) {
	if grace < time.Hour {
		return 0, storage.ErrInvalid
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	rootDir, err := root.Open(".")
	if err != nil {
		return 0, err
	}
	defer rootDir.Close()
	removed := 0
	cutoff := time.Now().Add(-grace)
	for {
		if err = ctx.Err(); err != nil {
			return removed, err
		}
		names, err := rootDir.Readdirnames(100)
		if errors.Is(err, io.EOF) {
			return removed, nil
		}
		if err != nil {
			return removed, err
		}
		for _, name := range names {
			suffix, found := strings.CutPrefix(name, ".upload-")
			id, parseErr := uuid.Parse(suffix)
			if !found || parseErr != nil || id.String() != suffix {
				continue
			}
			info, err := root.Lstat(name)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return removed, err
			}
			if info.Mode().IsRegular() && info.ModTime().Before(cutoff) {
				err = root.Remove(name)
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					return removed, err
				}
				if err == nil {
					removed++
				}
			}
		}
	}
}
