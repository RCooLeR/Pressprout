// Package importjob runs desk WordPress imports as background jobs on the server: the desk
// uploads the export, its mapping and a ZIP of wp-content/uploads, and a worker in the serve
// process imports them while recording progress, so closing the tab does not stop the import
// and a restarted server resumes it from the importer's checkpoints.
package importjob

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/importer"
)

// The files of one job, below <import dir>/<site>/<job>.
const (
	SourceFile  = "source.xml"
	ACFFile     = "acf.json"
	MappingFile = "mapping.json"
	UploadsZip  = "uploads.zip"
	uploadsDir  = "uploads"
	unpackedTag = "uploads.done"
)

// Limits of a ZIP of the WordPress uploads folder.
const (
	MaxUploadsBytes   int64 = 4 << 30
	maxUnpackedBytes  int64 = 16 << 30
	maxUploadsEntries       = 200_000
)

// ErrUploadsArchive reports a ZIP the worker refuses: unsafe names, links, duplicate files,
// sizes over the limits or a compressed size that does not match.
var ErrUploadsArchive = errors.New("the uploads ZIP is not a plain archive of the uploads folder within the size limits")

// jobRoot opens the directory of one job inside the import directory, creating it.
func jobRoot(base *os.Root, site, job uuid.UUID, create bool) (*os.Root, error) {
	name := filepath.Join(site.String(), job.String())
	if create {
		if err := base.MkdirAll(name, 0o700); err != nil {
			return nil, err
		}
	}
	return base.OpenRoot(name)
}

// unpackUploads extracts the uploads ZIP of a job into its uploads folder. Names are checked
// as WordPress upload paths (2026/11/photo.jpg); a leading wp-content/uploads/ or uploads/
// shared by every entry is removed. Writes go through os.Root, so no entry can leave the folder.
func unpackUploads(job *os.Root, progress func(done, total int)) error {
	if _, err := job.Stat(unpackedTag); err == nil {
		return nil
	}
	if err := job.RemoveAll(uploadsDir); err != nil {
		return err
	}
	archive, err := job.Open(UploadsZip)
	if err != nil {
		return fmt.Errorf("%w: the uploads ZIP is missing", ErrUploadsArchive)
	}
	defer archive.Close()
	info, err := archive.Stat()
	if err != nil {
		return err
	}
	reader, err := zip.NewReader(archive, info.Size())
	if err != nil || len(reader.File) > maxUploadsEntries {
		return ErrUploadsArchive
	}
	entries := make([]*zip.File, 0, len(reader.File))
	for _, file := range reader.File {
		name := file.Name
		if strings.HasSuffix(name, "/") || strings.HasPrefix(name, "__MACOSX/") || path.Base(name) == ".DS_Store" {
			continue
		}
		entries = append(entries, file)
	}
	prefix := sharedPrefix(entries)
	if err := job.Mkdir(uploadsDir, 0o700); err != nil {
		return err
	}
	uploads, err := job.OpenRoot(uploadsDir)
	if err != nil {
		return err
	}
	defer uploads.Close()
	var total int64
	for i, file := range entries {
		name, err := uploadName(strings.TrimPrefix(file.Name, prefix))
		if err != nil || file.Mode()&fs.ModeType != 0 || file.UncompressedSize64 > uint64(downloads.MaxConfigurableFileBytes) {
			return fmt.Errorf("%w: %s", ErrUploadsArchive, safeName(file.Name))
		}
		written, err := extract(uploads, name, file)
		if err != nil {
			return err
		}
		total += written
		if total > maxUnpackedBytes {
			return fmt.Errorf("%w: more than %d GiB unpacked", ErrUploadsArchive, maxUnpackedBytes>>30)
		}
		if progress != nil && (i%50 == 0 || i == len(entries)-1) {
			progress(i+1, len(entries))
		}
	}
	if err := job.WriteFile(unpackedTag, nil, 0o600); err != nil {
		return err
	}
	// The ZIP is no longer needed once every file is in place.
	_ = job.Remove(UploadsZip)
	return nil
}

func extract(uploads *os.Root, name string, file *zip.File) (int64, error) {
	if dir := filepath.Dir(name); dir != "." {
		if err := uploads.MkdirAll(dir, 0o700); err != nil {
			return 0, err
		}
	}
	source, err := file.Open()
	if err != nil {
		return 0, fmt.Errorf("%w: %s", ErrUploadsArchive, safeName(file.Name))
	}
	defer source.Close()
	target, err := uploads.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return 0, fmt.Errorf("%w: duplicate entry %s", ErrUploadsArchive, safeName(file.Name))
	}
	if err != nil {
		return 0, err
	}
	// The declared size bounds the copy; a stream that runs longer is not this archive's file.
	written, err := io.Copy(target, io.LimitReader(source, int64(file.UncompressedSize64)+1))
	closeErr := target.Close()
	if err != nil {
		return 0, fmt.Errorf("%w: %s", ErrUploadsArchive, safeName(file.Name))
	}
	if written != int64(file.UncompressedSize64) {
		return 0, fmt.Errorf("%w: size mismatch in %s", ErrUploadsArchive, safeName(file.Name))
	}
	return written, closeErr
}

// sharedPrefix finds wp-content/uploads/ or uploads/ when every entry starts with it.
func sharedPrefix(entries []*zip.File) string {
	for _, prefix := range []string{"wp-content/uploads/", "uploads/"} {
		all := len(entries) > 0
		for _, file := range entries {
			if !strings.HasPrefix(file.Name, prefix) {
				all = false
				break
			}
		}
		if all {
			return prefix
		}
	}
	return ""
}

// uploadName checks a slash-separated relative path and returns it in local form.
func uploadName(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") || path.Clean(name) != name ||
		name == "." || strings.HasPrefix(name, "../") || name == ".." {
		return "", ErrUploadsArchive
	}
	for segment := range strings.SplitSeq(name, "/") {
		if segment == "" || segment == "." || segment == ".." || strings.IndexFunc(segment, func(r rune) bool { return r < 0x20 }) >= 0 {
			return "", ErrUploadsArchive
		}
	}
	return filepath.Localize(name)
}

// safeName keeps an archive entry name readable in a problem without control characters.
func safeName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '?'
		}
		return r
	}, name)
	if len(name) > 160 {
		name = name[:160] + "…"
	}
	return name
}

// openUpload opens an unpacked upload by the path WordPress recorded for an attachment.
func openUpload(uploads *os.Root, relative string) (*os.File, error) {
	name, err := uploadName(relative)
	if err != nil {
		return nil, importer.ErrOfflineAttachmentUnsafePath
	}
	info, err := uploads.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, importer.ErrOfflineAttachmentMissing
	}
	if err != nil {
		return nil, importer.ErrOfflineAttachmentUnsafePath
	}
	if !info.Mode().IsRegular() {
		return nil, importer.ErrOfflineAttachmentNotRegular
	}
	if info.Size() < 1 || info.Size() > downloads.MaxConfigurableFileBytes {
		return nil, importer.ErrOfflineAttachmentSize
	}
	return uploads.Open(name)
}
