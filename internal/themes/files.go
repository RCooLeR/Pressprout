package themes

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/themelimits"
)

const (
	maxFiles        = themelimits.Entries
	maxDepth        = 8
	maxFileBytes    = themelimits.FileBytes
	maxPackageBytes = themelimits.PackageBytes
)

func readPackage(root *os.Root) (map[string][]byte, error) {
	return collectPackage(func(dirName string, limit int) ([]fs.DirEntry, error) {
		dir, err := root.Open(filepath.FromSlash(dirName))
		if err != nil {
			return nil, err
		}
		defer dir.Close()
		return dir.ReadDir(limit)
	}, func(name string, limit int) ([]byte, error) {
		return readFile(root, name, limit)
	})
}

func collectPackage(readDir func(string, int) ([]fs.DirEntry, error), read func(string, int) ([]byte, error)) (map[string][]byte, error) {
	files := make(map[string][]byte)
	var remainingEntries = maxFiles
	var remainingBytes = maxPackageBytes
	var walk func(string, int) error
	walk = func(dirName string, depth int) error {
		if depth > maxDepth {
			return errors.New("theme directory depth exceeded")
		}
		entries, err := readDir(dirName, remainingEntries+1)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		remainingEntries -= len(entries)
		if remainingEntries < 0 {
			return errors.New("theme directory entry limit exceeded")
		}
		seen := make(map[string]bool)
		for _, entry := range entries {
			name := entry.Name()
			folded := strings.ToLower(name)
			if !portableName(name) || seen[folded] {
				return fmt.Errorf("nonportable or colliding theme file %q", name)
			}
			seen[folded] = true
			file := path.Join(dirName, name)
			if entry.IsDir() && (file == "templates" || file == "partials" || file == "locales" || file == "assets" || strings.HasPrefix(file, "assets/")) {
				if err := walk(file, depth+1); err != nil {
					return err
				}
				continue
			}
			if !entry.Type().IsRegular() || !isPackageFile(file) {
				return fmt.Errorf("unsupported theme package entry %q", file)
			}
			data, err := read(file, min(maxFileBytes, remainingBytes))
			if err != nil {
				return fmt.Errorf("read theme entry %q: %w", file, err)
			}
			remainingBytes -= len(data)
			files[file] = data
		}
		return nil
	}
	return files, walk(".", 0)
}

func isPackageFile(name string) bool {
	dir, base := path.Split(name)
	return name == "theme.json" || (dir == "templates/" && rendering.IsEntryName(base)) ||
		(dir == "partials/" && rendering.IsPartialName(base)) ||
		(dir == "locales/" && path.Ext(base) == ".json") ||
		(strings.HasPrefix(dir, "assets/") && assetTypes[path.Ext(base)] != "")
}

func readFile(root *os.Root, name string, limit int) ([]byte, error) {
	info, err := root.Lstat(filepath.FromSlash(name))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, fmt.Errorf("file must be regular and no larger than %d bytes", limit)
	}
	file, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return readContents(file, limit)
}

func readContents(file io.Reader, limit int) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	return data, nil
}

func packageDigest(files map[string][]byte, parentDigest string) string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	tree := sha256.New()
	// Including the parent's verified digest also pins its dependency chain.
	fmt.Fprintln(tree, parentDigest)
	for _, name := range names {
		fmt.Fprintf(tree, "%s %s\n", hash(files[name]), name)
	}
	return hex.EncodeToString(tree.Sum(nil))
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
