package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/themelimits"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

const (
	maxThemeEntries      = themelimits.Entries
	maxThemeDepth        = 8
	maxThemeFileBytes    = themelimits.FileBytes
	maxThemePackageBytes = themelimits.PackageBytes
)

var (
	themeIDPattern        = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}(\.[a-z][a-z0-9-]{0,31}){0,2}$`)
	releaseVersionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
	bundleNamePattern     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$`)
)

func portableBundleName(name string) bool {
	if !bundleNamePattern.MatchString(name) || strings.HasSuffix(name, ".") {
		return false
	}
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return false
	}
	return !(len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) &&
		base[3] >= '0' && base[3] <= '9')
}

func validThemeBundleFile(entry bundleFile) bool {
	name, ok := strings.CutPrefix(entry.Path, ThemesDirectory+"/")
	if !ok {
		return false
	}
	parts := strings.Split(name, "/")
	if len(parts) < 3 || len(parts) > 4+maxThemeDepth || !validThemeID(parts[0]) || !releaseVersionPattern.MatchString(parts[1]) {
		return false
	}
	if len(parts) == 3 {
		return parts[2] == "digest" && entry.Size == 64
	}
	if parts[2] != "package" || entry.Size > maxThemeFileBytes {
		return false
	}
	for _, segment := range parts[3:] {
		if !portableBundleName(segment) {
			return false
		}
	}
	return validThemePackageFile(strings.Join(parts[3:], "/"))
}

func validThemeID(id string) bool {
	return themeIDPattern.MatchString(id) && portableBundleName(id)
}

func validThemePackageFile(name string) bool {
	dir, base := path.Split(name)
	switch dir {
	case "":
		return name == "theme.json"
	case "templates/":
		return rendering.IsEntryName(base)
	case "partials/":
		return rendering.IsPartialName(base)
	case "locales/":
		return path.Ext(base) == ".json"
	}
	if !strings.HasPrefix(dir, "assets/") {
		return false
	}
	switch path.Ext(base) {
	case ".avif", ".css", ".gif", ".ico", ".jpg", ".jpeg", ".js", ".png", ".svg", ".webp", ".woff", ".woff2":
		return true
	}
	return false
}

func backupThemes(ctx context.Context, directory string, add addBundleAsset) error {
	return withOptionalBundleRoot(directory, func(root *os.Root) error {
		return eachBundleEntry(ctx, root, func(namespace os.DirEntry) error {
			id := namespace.Name()
			if !validThemeID(id) || namespace.Type().IsRegular() {
				return nil
			}
			source, err := openChildRoot(root, id)
			if err != nil {
				return err
			}
			defer source.Close()
			return eachBundleEntry(ctx, source, func(entry os.DirEntry) error {
				version := entry.Name()
				if !releaseVersionPattern.MatchString(version) {
					return nil
				}
				return backupThemeRelease(ctx, source, id, version, add)
			})
		})
	})
}

func backupThemeRelease(ctx context.Context, namespace *os.Root, id, version string, add addBundleAsset) error {
	root, err := openChildRoot(namespace, version)
	if err != nil {
		return err
	}
	defer root.Close()
	_, digestErr := root.Lstat("digest")
	_, packageErr := root.Lstat("package")
	if errors.Is(digestErr, os.ErrNotExist) && errors.Is(packageErr, os.ErrNotExist) {
		// A version-shaped directory with neither install artifact is unmanaged.
		return nil
	}
	if err := errors.Join(digestErr, packageErr); err != nil {
		return fmt.Errorf("incomplete installed theme %s %s: %w", id, version, err)
	}
	prefix := path.Join(ThemesDirectory, id, version)
	if err := add(root, "digest", prefix+"/digest"); err != nil {
		return err
	}
	body, err := openChildRoot(root, "package")
	if err != nil {
		return err
	}
	defer body.Close()
	return backupThemePackage(ctx, body, prefix+"/package", add)
}

func backupThemePackage(ctx context.Context, root *os.Root, prefix string, add addBundleAsset) error {
	var files, bytes int64
	var walk func(*os.Root, string, int) error
	walk = func(dir *os.Root, parent string, depth int) error {
		return eachBundleEntry(ctx, dir, func(entry os.DirEntry) error {
			name := entry.Name()
			file := path.Join(parent, name)
			files++
			if !portableBundleName(name) || files > maxThemeEntries {
				return errors.New("invalid installed theme package entries")
			}
			if entry.IsDir() && depth < maxThemeDepth && (file == "templates" || file == "partials" || file == "locales" ||
				file == "assets" || strings.HasPrefix(file, "assets/")) {
				child, err := openChildRoot(dir, name)
				if err != nil {
					return err
				}
				defer child.Close()
				return walk(child, file, depth+1)
			}
			if !entry.Type().IsRegular() || !validThemePackageFile(file) {
				return fmt.Errorf("unsupported installed theme file %q", file)
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			bytes += info.Size()
			if bytes > maxThemePackageBytes {
				return errors.New("installed theme package exceeds size limit")
			}
			return add(dir, name, prefix+"/"+file)
		})
	}
	return walk(root, ".", 0)
}

func validateBundleThemes(ctx context.Context, root *os.Root, directory string) error {
	repository, err := themes.Open(directory)
	if err != nil {
		return err
	}
	body, err := openChildRoot(root, ThemesDirectory)
	if err != nil {
		return err
	}
	defer body.Close()
	return eachBundleEntry(ctx, body, func(namespace os.DirEntry) error {
		versions, err := openChildRoot(body, namespace.Name())
		if err != nil {
			return err
		}
		defer versions.Close()
		return eachBundleEntry(ctx, versions, func(version os.DirEntry) error {
			if !version.IsDir() {
				return errors.New("installed theme release must be a directory")
			}
			release := themes.Reference{ID: namespace.Name(), Version: version.Name()}
			if _, err := repository.Validate(release); err != nil {
				return fmt.Errorf("verify installed theme %s %s: %w", release.ID, release.Version, err)
			}
			return nil
		})
	})
}
