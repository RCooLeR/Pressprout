package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// canonicalBundlePath resolves existing ancestors for overlap checks and
// rejects a link at the configured root itself.
func canonicalBundlePath(name string) (string, error) {
	if name == "" {
		return "", errors.New("backup path is required")
	}
	full, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	var missing []string
	for candidate := full; ; candidate = filepath.Dir(candidate) {
		info, err := os.Lstat(candidate)
		if err == nil {
			if candidate == full && info.Mode()&os.ModeSymlink != 0 {
				return "", errors.New("backup root cannot be a symbolic link")
			}
			resolved, err := filepath.EvalSymlinks(candidate)
			if err != nil {
				return "", err
			}
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved, nil
		}
		if !errors.Is(err, os.ErrNotExist) || candidate == filepath.Dir(candidate) {
			return "", err
		}
		missing = append(missing, filepath.Base(candidate))
	}
}

func separateBundlePaths(destination string, inputs ...string) ([]string, error) {
	first, err := canonicalBundlePath(destination)
	if err != nil {
		return nil, err
	}
	paths := []string{first}
	for _, input := range inputs {
		if input == "" {
			paths = append(paths, "")
			continue
		}
		name, err := canonicalBundlePath(input)
		if err != nil {
			return nil, err
		}
		for _, prior := range paths {
			if prior != "" && (pathContains(prior, name) || pathContains(name, prior)) {
				return nil, errors.New("backup input and output directories must not overlap")
			}
		}
		paths = append(paths, name)
	}
	return paths, nil
}

func pathContains(base, name string) bool {
	relative, err := filepath.Rel(base, name)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func newBundleTree(ctx context.Context, destination string, work func(root, parent *os.Root) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	parent, err := os.OpenRoot(filepath.Dir(destination))
	if err != nil {
		return err
	}
	defer parent.Close()
	name := filepath.Base(destination)
	if err := parent.Mkdir(name, 0o700); err != nil {
		return err
	}
	created, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			current, check := parent.Lstat(name)
			if check == nil && current.IsDir() && os.SameFile(created, current) {
				err = errors.Join(err, parent.RemoveAll(name))
			}
		}
	}()
	root, err := openChildRoot(parent, name)
	if err != nil {
		return err
	}
	defer root.Close()
	current, err := root.Stat(".")
	if err != nil || !os.SameFile(created, current) {
		return errors.New("new backup directory changed while opening")
	}
	for _, dir := range []string{PrivateDirectory, ThemesDirectory} {
		if err := root.Mkdir(dir, 0o700); err != nil {
			return err
		}
	}
	return work(root, parent)
}

func publishBundleManifest(root *os.Root, directory, pending string) error {
	if _, err := root.Lstat(manifestFile); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return os.ErrExist
		}
		return err
	}
	err := root.Rename(pending, manifestFile)
	if err == nil || runtime.GOOS != "windows" {
		return err
	}
	// Some Windows filesystems reject a rename through the directory handle.
	// Use full same-directory paths only if they still name the owned tree.
	rootInfo, statErr := root.Stat(".")
	pathInfo, pathErr := os.Lstat(directory)
	if statErr != nil || pathErr != nil || !pathInfo.IsDir() || !os.SameFile(rootInfo, pathInfo) {
		return errors.Join(err, errors.New("backup directory changed before publishing the manifest"))
	}
	source := filepath.Join(directory, pending)
	tempInfo, statErr := root.Lstat(pending)
	pathInfo, pathErr = os.Lstat(source)
	if statErr != nil || pathErr != nil || !pathInfo.Mode().IsRegular() || !os.SameFile(tempInfo, pathInfo) {
		return errors.Join(err, errors.New("backup manifest changed before publication"))
	}
	target := filepath.Join(directory, manifestFile)
	if _, pathErr := os.Lstat(target); !errors.Is(pathErr, os.ErrNotExist) {
		if pathErr == nil {
			return os.ErrExist
		}
		return pathErr
	}
	return os.Rename(source, target)
}

func syncBundleDirectories(ctx context.Context, root *os.Root) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	if err := eachBundleEntry(ctx, root, func(entry os.DirEntry) error {
		if !entry.IsDir() {
			return nil
		}
		child, err := openChildRoot(root, entry.Name())
		if err != nil {
			return err
		}
		defer child.Close()
		return syncBundleDirectories(ctx, child)
	}); err != nil {
		return err
	}
	return syncBundleDirectory(root)
}

func syncBundleDirectory(root *os.Root) error {
	// Windows does not expose directory fsync on handles opened by os.Root.
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	err = dir.Sync()
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) {
		return nil
	}
	return err
}

func openChildRoot(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("expected a directory for %q", name)
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	actual, err := child.Stat(".")
	if err != nil || !os.SameFile(info, actual) {
		child.Close()
		return nil, fmt.Errorf("backup directory changed while opening %q", name)
	}
	return child, nil
}

func openBundleFile(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	parts := strings.Split(name, "/")
	for _, segment := range parts[:len(parts)-1] {
		child, err := openChildRoot(root, segment)
		if err != nil {
			return nil, nil, err
		}
		defer child.Close()
		root = child
	}
	base := parts[len(parts)-1]
	info, err := root.Lstat(base)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("backup file %q is not regular", name)
	}
	file, err := root.Open(base)
	if err != nil {
		return nil, nil, err
	}
	actual, err := file.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		file.Close()
		return nil, nil, fmt.Errorf("backup file changed while opening %q", name)
	}
	return file, actual, nil
}

func withOptionalBundleRoot(name string, use func(*os.Root) error) error {
	if name == "" {
		return nil
	}
	root, err := openBundleRoot(name)
	if err == nil {
		defer root.Close()
		return use(root)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func openBundleRoot(name string) (*os.Root, error) {
	parentName := filepath.Dir(name)
	if parentName == name {
		return nil, errors.New("a backup input cannot be a filesystem root")
	}
	parent, err := os.OpenRoot(parentName)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return openChildRoot(parent, filepath.Base(name))
}

func eachBundleEntry(ctx context.Context, root *os.Root, visit func(os.DirEntry) error) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			if err := visit(entry); err != nil {
				return err
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

type addBundleAsset func(source *os.Root, name, archivePath string) error

func backupBlobs(ctx context.Context, directory string, add addBundleAsset) error {
	return withOptionalBundleRoot(directory, func(root *os.Root) error {
		return eachBundleEntry(ctx, root, func(entry os.DirEntry) error {
			if !validDigest(entry.Name()) {
				return nil
			}
			return add(root, entry.Name(), PrivateDirectory+"/"+entry.Name())
		})
	})
}
