package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/importer"
)

// openWordPressUpload resolves a slash-separated WordPress path against the
// operator's uploads directory. The rooted operations also contain symlinks.
func openWordPressUpload(root *os.Root, relativePath string) (*os.File, error) {
	name, err := filepath.Localize(relativePath)
	if err != nil || name == "." || strings.ContainsAny(relativePath, `\:`) {
		return nil, importer.ErrOfflineAttachmentUnsafePath
	}
	// Inspect before opening so a FIFO or a device in an offline copy cannot
	// block the importer. Recheck the open handle before handing it to staging.
	info, err := root.Stat(name)
	if err != nil {
		return nil, uploadOpenError(err)
	}
	if !info.Mode().IsRegular() {
		return nil, importer.ErrOfflineAttachmentNotRegular
	}
	if info.Size() < 1 || info.Size() > downloads.MaxConfigurableFileBytes {
		return nil, importer.ErrOfflineAttachmentSize
	}
	file, err := root.OpenFile(name, uploadOpenFlags, 0)
	if err != nil {
		return nil, uploadOpenError(err)
	}
	opened, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, withoutLocalPath(err)
	}
	if !os.SameFile(info, opened) || info.Size() != opened.Size() {
		file.Close()
		return nil, importer.ErrOfflineAttachmentRejected
	}
	return file, nil
}

func uploadOpenError(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return importer.ErrOfflineAttachmentMissing
	case errors.Is(err, syscall.EIO), errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENFILE), errors.Is(err, syscall.ENOMEM):
		return withoutLocalPath(err)
	default:
		// An unreadable entry, including a symlink that leaves the root,
		// needs reconciliation on this attachment. Other entries can proceed.
		return importer.ErrOfflineAttachmentUnsafePath
	}
}

func withoutLocalPath(err error) error {
	if pathErr, ok := errors.AsType[*os.PathError](err); ok {
		return fmt.Errorf("local file %s: %w", pathErr.Op, pathErr.Err)
	}
	if linkErr, ok := errors.AsType[*os.LinkError](err); ok {
		return fmt.Errorf("local file %s: %w", linkErr.Op, linkErr.Err)
	}
	return err
}
