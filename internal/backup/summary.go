package backup

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// ErrIncomplete reports a bundle directory without a manifest: a backup that
// did not finish or is still being written.
var ErrIncomplete = errors.New("backup bundle has no manifest")

// Summary is the manifest header of a completed bundle. It is read without
// verifying the inventory or payload, which Open and Stage do before a restore.
type Summary struct {
	SiteID         uuid.UUID
	Engine         storage.Engine
	CreatedAt      time.Time
	Modules        int
	InventoryBytes int64
}

// ReadSummary reads and validates the manifest header of the bundle directory
// name inside parent. A directory without manifest.json returns ErrIncomplete.
func ReadSummary(ctx context.Context, parent *os.Root, name string) (Summary, error) {
	if err := ctx.Err(); err != nil {
		return Summary{}, err
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return Summary{}, errors.New("invalid backup bundle name")
	}
	root, err := openChildRoot(parent, name)
	if err != nil {
		return Summary{}, err
	}
	defer root.Close()
	file, info, err := openBundleFile(root, manifestFile)
	if errors.Is(err, fs.ErrNotExist) {
		return Summary{}, ErrIncomplete
	}
	if err != nil {
		return Summary{}, err
	}
	defer file.Close()
	if info.Size() > maxManifestBytes {
		return Summary{}, errors.New("backup manifest exceeds size limit")
	}
	encoded, err := io.ReadAll(io.LimitReader(bundleReader{ctx, file}, maxManifestBytes+1))
	if err != nil {
		return Summary{}, err
	}
	if len(encoded) > maxManifestBytes {
		return Summary{}, errors.New("backup manifest exceeds size limit")
	}
	var manifest bundleManifest
	if err := json.Unmarshal(encoded, &manifest, json.RejectUnknownMembers(true)); err != nil {
		return Summary{}, errors.New("invalid backup manifest JSON")
	}
	if err := validateBundleManifest(manifest); err != nil {
		return Summary{}, err
	}
	return Summary{SiteID: manifest.SiteID, Engine: manifest.Engine, CreatedAt: manifest.CreatedAt.UTC(),
		Modules: len(manifest.Modules), InventoryBytes: manifest.Inventory.Size}, nil
}

// BundleEntry is one directory in a folder of backups with its manifest
// summary, or the reason it has none.
type BundleEntry struct {
	Name       string
	ModifiedAt time.Time
	Summary    *Summary
	Incomplete bool
	Invalid    bool
}

// BundlePage retains only the requested page and the newest complete backup
// of this site, which may be older than all the visible bundles.
type BundlePage struct {
	Items   []BundleEntry
	Next    string
	Omitted int
	Latest  *time.Time
}

var ErrBundleCursor = errors.New("invalid backup page cursor")

func ListBundles(ctx context.Context, folder string, limit int) ([]BundleEntry, bool, error) {
	page, err := ListBundlePage(ctx, folder, uuid.Nil, "", limit)
	return page.Items, page.Next != "", err
}

// ListBundlePage orders by the creation time in the manifest, falling back
// to directory time for incomplete bundles. Filesystem order is arbitrary.
// Keep at most one page and one batch of summaries in memory.
func ListBundlePage(ctx context.Context, folder string, site uuid.UUID, before string, limit int) (BundlePage, error) {
	if limit < 1 {
		return BundlePage{}, errors.New("invalid backup page size")
	}
	var cursor BundleEntry
	if before != "" {
		stamp, name, ok := strings.Cut(before, "_")
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if !ok || name == "" || err != nil {
			return BundlePage{}, ErrBundleCursor
		}
		cursor = BundleEntry{Name: name, ModifiedAt: at}
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return BundlePage{}, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return BundlePage{}, err
	}
	defer dir.Close()
	var page BundlePage
	for {
		if err := ctx.Err(); err != nil {
			return BundlePage{}, err
		}
		entries, err := dir.ReadDir(64)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return BundlePage{}, err
		}
		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			bundle := BundleEntry{Name: entry.Name(), ModifiedAt: info.ModTime().UTC()}
			summary, err := ReadSummary(ctx, root, entry.Name())
			switch {
			case err == nil:
				bundle.Summary = &summary
				if summary.SiteID == site && (page.Latest == nil || summary.CreatedAt.After(*page.Latest)) {
					page.Latest = &summary.CreatedAt
				}
			case errors.Is(err, ErrIncomplete):
				bundle.Incomplete = true
			case ctx.Err() != nil:
				return BundlePage{}, ctx.Err()
			default:
				bundle.Invalid = true
			}
			if before == "" || compareBundles(bundle, cursor) > 0 {
				page.Items = append(page.Items, bundle)
			}
		}
		slices.SortFunc(page.Items, compareBundles)
		if len(page.Items) > limit {
			page.Omitted += len(page.Items) - limit
			page.Items = page.Items[:limit]
		}
	}
	if page.Omitted > 0 {
		last := page.Items[limit-1]
		page.Next = last.time().Format(time.RFC3339Nano) + "_" + last.Name
	}
	return page, nil
}

func compareBundles(a, b BundleEntry) int {
	if cmp := b.time().Compare(a.time()); cmp != 0 {
		return cmp
	}
	return strings.Compare(a.Name, b.Name)
}

func (b BundleEntry) time() time.Time {
	if b.Summary != nil {
		return b.Summary.CreatedAt
	}
	return b.ModifiedAt
}
