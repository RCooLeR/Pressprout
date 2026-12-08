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

// ListBundles reads at most scan subdirectories of folder and their manifest
// headers, newest first. Files and symbolic links in the folder are skipped.
// The second result counts directories past scan that were not read.
func ListBundles(ctx context.Context, folder string, scan int) ([]BundleEntry, bool, error) {
	if scan < 1 {
		return nil, false, errors.New("invalid backup scan limit")
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, false, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return nil, false, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(scan + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, err
	}
	truncated := len(entries) > scan
	if truncated {
		entries = entries[:scan]
	}
	bundles := make([]BundleEntry, 0, len(entries))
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
		case errors.Is(err, ErrIncomplete):
			bundle.Incomplete = true
		case ctx.Err() != nil:
			return nil, false, ctx.Err()
		default:
			bundle.Invalid = true
		}
		bundles = append(bundles, bundle)
	}
	slices.SortStableFunc(bundles, func(a, b BundleEntry) int {
		return b.time().Compare(a.time())
	})
	return bundles, truncated, nil
}

func (b BundleEntry) time() time.Time {
	if b.Summary != nil {
		return b.Summary.CreatedAt
	}
	return b.ModifiedAt
}
