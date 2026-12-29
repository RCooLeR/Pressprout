package downloads

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// CreateBundle registers the selected site-owned versions as one immutable
// ZIP. The normal grant, terms, range and backup paths then treat it as a file.
func CreateBundle(ctx context.Context, dir string, store *storage.Store, site uuid.UUID, name string, ids []uuid.UUID, mirror *S3Mirror) (storage.PrivateFileVersion, error) {
	if !bundleFilename(name) || !strings.HasSuffix(strings.ToLower(name), ".zip") {
		return storage.PrivateFileVersion{}, fmt.Errorf("%w: supply a portable .zip filename", storage.ErrInvalid)
	}
	files, err := store.DownloadBundleFiles(ctx, site, ids)
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	maxBytes := store.Limits().MaxUploadBytes()
	if err := validateBundleFilesWithLimit(files, maxBytes); err != nil {
		return storage.PrivateFileVersion{}, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	defer root.Close()
	blob, err := writeStagedBlobWithLimit(ctx, root, "", maxBytes, func(out *os.File) (storage.PrivateFileVersion, error) {
		digest := sha256.New()
		archive := zip.NewWriter(io.MultiWriter(out, digest))
		for _, file := range files {
			if err := addBundleMember(ctx, root, archive, site, file, mirror); err != nil {
				return storage.PrivateFileVersion{}, err
			}
		}
		if err := archive.Close(); err != nil {
			return storage.PrivateFileVersion{}, err
		}
		size, err := out.Seek(0, io.SeekCurrent)
		return storage.PrivateFileVersion{Checksum: hex.EncodeToString(digest.Sum(nil)), Size: size, ContentType: "application/zip"}, err
	})
	if err != nil {
		return storage.PrivateFileVersion{}, err
	}
	return registerBlob(ctx, root, store, site, uuid.Nil, name, blob, mirror)
}

func validateBundleFiles(files []storage.PrivateFileVersion) error {
	return validateBundleFilesWithLimit(files, MaxFileBytes)
}

func validateBundleFilesWithLimit(files []storage.PrivateFileVersion, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = MaxFileBytes
	}
	fold := cases.Fold()
	names := make(map[string]bool, len(files))
	var total int64
	for _, file := range files {
		key := norm.NFC.String(fold.String(file.Name))
		if !bundleFilename(file.Name) || names[key] {
			return fmt.Errorf("%w: member names must be portable and distinct: %q", storage.ErrInvalid, file.Name)
		}
		names[key] = true
		if file.Size < 1 || file.Size > maxBytes-total {
			return fmt.Errorf("%w: ZIP exceeds the private file size limit", storage.ErrInvalid)
		}
		total += file.Size
	}
	return nil
}

func addBundleMember(ctx context.Context, root *os.Root, archive *zip.Writer, site uuid.UUID, file storage.PrivateFileVersion, mirror *S3Mirror) error {
	source, err := openBlob(root, file.Checksum, file.Size)
	if mirror != nil && errors.Is(err, os.ErrNotExist) {
		if err := mirror.hydrate(ctx, root, site, file); err != nil {
			return err
		}
		source, err = openBlob(root, file.Checksum, file.Size)
	}
	if err != nil {
		return err
	}
	defer source.Close()
	// Stable headers preserve the archive digest on rebuild. Store also keeps
	// the construction cost and the uncompressed archive size bounded.
	header := zip.FileHeader{Name: file.Name, Method: zip.Store, ModifiedDate: 33} // DOS epoch, 1980-01-01.
	header.SetMode(0644)
	member, err := archive.CreateHeader(&header)
	if err != nil {
		return err
	}
	actual, err := readBlob(ctx, member, source, file.Size)
	if err != nil {
		return err
	}
	if actual.Size != file.Size || actual.Checksum != file.Checksum {
		return ErrBlobCorrupt
	}
	return nil
}

// ZIP members can be extracted on another OS. Reject path components and
// Windows device names even when the operator builds the archive on Linux.
func bundleFilename(name string) bool {
	if name == "" || len(name) > 255 || !utf8.ValidString(name) || strings.ContainsAny(name, `/\:*?"<>|`) ||
		strings.TrimRight(name, ". ") != name || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	for _, prefix := range []string{"COM", "LPT"} {
		if suffix, ok := strings.CutPrefix(stem, prefix); ok && utf8.RuneCountInString(suffix) == 1 && strings.Contains("0123456789¹²³", suffix) {
			return false
		}
	}
	return true
}
