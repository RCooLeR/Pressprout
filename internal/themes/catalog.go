package themes

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// ErrInvalidCatalogQuery indicates an invalid release cursor or page length.
var ErrInvalidCatalogQuery = errors.New("invalid theme catalog query")

const catalogBatch = 64

// List returns installed release identities in bytewise ID, then version order.
// The digest is a catalog receipt. Validate or Load checks release integrity.
func (r *Repository) List(ctx context.Context, after string, limit int) ([]Reference, string, error) {
	return r.list(ctx, after, limit, nil)
}

// ListForSite pages through ordinary releases and this site's generated ones.
func (r *Repository) ListForSite(ctx context.Context, site uuid.UUID, after string, limit int) ([]Reference, string, error) {
	if site == uuid.Nil {
		return nil, "", ErrInvalidCatalogQuery
	}
	return r.list(ctx, after, limit, func(id string) bool { return VisibleToSite(site, id) })
}

func (r *Repository) list(ctx context.Context, after string, limit int, visible func(string) bool) ([]Reference, string, error) {
	var cursor identity
	if after != "" {
		id, version, ok := strings.Cut(after, "@")
		if !ok || !validIdentity(id, version) || (visible != nil && !visible(id)) {
			return nil, "", ErrInvalidCatalogQuery
		}
		cursor = identity{ID: id, Version: version}
	}
	if limit < 1 || limit > 100 {
		return nil, "", ErrInvalidCatalogQuery
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}

	result := make([]Reference, 0, limit+1)
	root, err := os.OpenRoot(r.dir)
	if errors.Is(err, os.ErrNotExist) {
		return result, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	defer root.Close()

	// Select a bounded page by metadata before opening digest files. Refill
	// only when invalid or disappeared markers left room in the page.
	for len(result) <= limit {
		wanted := max(limit+1-len(result), catalogBatch)
		candidates, err := selectReleases(ctx, root, cursor, wanted, visible)
		if err != nil {
			return nil, "", err
		}
		for _, candidate := range candidates {
			if err := ctx.Err(); err != nil {
				return nil, "", err
			}
			cursor = candidate
			digest, err := readFile(root, filepath.Join(candidate.ID, candidate.Version, "digest"), 64)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, "", err
			}
			if digestPattern.Match(digest) {
				result = append(result, Reference{ID: candidate.ID, Version: candidate.Version, Digest: string(digest)})
				if len(result) > limit {
					break
				}
			}
		}
		if len(candidates) < wanted {
			break
		}
	}
	if len(result) > limit {
		last := result[limit-1]
		return result[:limit], last.ID + "@" + last.Version, nil
	}
	return result, "", nil
}

func compareIdentity(a, b identity) int {
	if order := cmp.Compare(a.ID, b.ID); order != 0 {
		return order
	}
	return cmp.Compare(a.Version, b.Version)
}

func selectReleases(ctx context.Context, root *os.Root, after identity, wanted int, visible func(string) bool) ([]identity, error) {
	selected := make([]identity, 0, wanted+1)
	err := scanCatalogDir(ctx, root, ".", func(namespace os.DirEntry) error {
		id := namespace.Name()
		if !namespace.IsDir() || id < after.ID || !validIdentity(id, "1.0.0") || (visible != nil && !visible(id)) {
			return nil
		}
		return scanCatalogDir(ctx, root, id, func(entry os.DirEntry) error {
			item := identity{ID: id, Version: entry.Name()}
			if !entry.IsDir() || !validIdentity(item.ID, item.Version) || compareIdentity(item, after) <= 0 {
				return nil
			}
			pos, _ := slices.BinarySearchFunc(selected, item, compareIdentity)
			if pos >= wanted {
				return nil
			}
			eligible, err := installedReleaseShape(root, filepath.Join(item.ID, item.Version))
			if err != nil || !eligible {
				return err
			}
			selected = slices.Insert(selected, pos, item)
			if len(selected) > wanted {
				selected = selected[:wanted]
			}
			return nil
		})
	})
	return selected, err
}

func scanCatalogDir(ctx context.Context, root *os.Root, name string, visit func(os.DirEntry) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := root.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		entries, err := dir.ReadDir(catalogBatch)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := visit(entry); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
	}
}

func installedReleaseShape(root *os.Root, dir string) (bool, error) {
	marker, err := root.Lstat(filepath.Join(dir, "digest"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !marker.Mode().IsRegular() || marker.Size() != 64 {
		return false, err
	}
	body, err := root.Lstat(filepath.Join(dir, "package"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !body.IsDir() {
		return false, err
	}
	manifest, err := root.Lstat(filepath.Join(dir, "package", "theme.json"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil && manifest.Mode().IsRegular(), err
}
