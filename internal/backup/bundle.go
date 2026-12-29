package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	// PrivateDirectory contains content-addressed private blobs in a bundle or stage.
	PrivateDirectory = "private"
	// ThemesDirectory contains installed immutable theme releases.
	ThemesDirectory = "themes"

	bundleVersion    = 1
	manifestFile     = "manifest.json"
	dumpFile         = "database.dump"
	inventoryFile    = "files.ndjson"
	maxManifestBytes = 1 << 20
)

// Member describes the expected bytes of an archive member.
type Member struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type bundleFile = Member

// Module identifies a compiled extension by its canonical manifest digest.
type Module struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

type bundleManifest struct {
	Version   int            `json:"version"`
	SiteID    uuid.UUID      `json:"site_id"`
	Engine    storage.Engine `json:"engine"`
	CreatedAt time.Time      `json:"created_at"`
	Modules   []Module       `json:"modules"`
	Inventory bundleFile     `json:"inventory"`
}

// Bundle describes a parsed backup manifest. Stage verifies the payload bytes.
type Bundle struct {
	SiteID    uuid.UUID
	Engine    storage.Engine
	Modules   []Module
	source    string
	manifest  Member
	inventory bundleFile
}

// Create writes a backup into an exclusive new directory whose parent already
// exists. Missing optional asset directories are empty. The dump callback runs
// synchronously before asset enumeration. A manifest marks a complete bundle.
func Create(ctx context.Context, destination, privateDir, themesDir string, site uuid.UUID, engine storage.Engine, modules []Module, dump func(io.Writer) error) error {
	return CreateVerified(ctx, destination, privateDir, themesDir, site, engine, modules, dump, nil)
}

// CreateVerified runs the site's optional reference check against the copied
// files while the bundle is still incomplete.
func CreateVerified(ctx context.Context, destination, privateDir, themesDir string, site uuid.UUID, engine storage.Engine, modules []Module, dump func(io.Writer) error, verify func(private, themes string) error) error {
	if site == uuid.Nil || !backupEngine(engine) || dump == nil {
		return errors.New("backup requires a site, a supported database engine, and a dump callback")
	}
	inputs, err := separateBundlePaths(destination, privateDir, themesDir)
	if err != nil {
		return err
	}
	modules = append([]Module{}, modules...)
	slices.SortFunc(modules, func(a, b Module) int { return strings.Compare(a.ID, b.ID) })
	if err := validateBundleModules(modules); err != nil {
		return err
	}
	return newBundleTree(ctx, inputs[0], func(root, parent *os.Root) error {
		manifest := bundleManifest{Version: bundleVersion, SiteID: site, Engine: engine, CreatedAt: time.Now().UTC(), Modules: modules}
		database, err := writeBundleFile(ctx, root, dumpFile, dump)
		if err != nil {
			return fmt.Errorf("create database dump: %w", err)
		}
		if database.Size == 0 {
			return errors.New("database dump is empty")
		}
		manifest.Inventory, err = writeBundleInventory(ctx, root, database, inputs[1], inputs[2])
		if err != nil {
			return err
		}
		if err := validateBundleThemes(ctx, root, filepath.Join(inputs[0], ThemesDirectory)); err != nil {
			return err
		}
		if verify != nil {
			if err := verify(filepath.Join(inputs[0], PrivateDirectory), filepath.Join(inputs[0], ThemesDirectory)); err != nil {
				return fmt.Errorf("verify copied assets: %w", err)
			}
		}
		encoded, err := json.Marshal(manifest)
		if err != nil {
			return err
		}
		if len(encoded) > maxManifestBytes {
			return errors.New("backup manifest exceeds size limit")
		}
		const pendingManifest = ".manifest"
		_, err = writeBundleFile(ctx, root, pendingManifest, func(w io.Writer) error {
			_, err := w.Write(encoded)
			return err
		})
		if err != nil {
			return err
		}
		// Persist payload names before making the completion marker visible.
		if err := syncBundleDirectories(ctx, root); err != nil {
			return err
		}
		if err := publishBundleManifest(root, inputs[0], pendingManifest); err != nil {
			return err
		}
		if err := syncBundleDirectory(root); err != nil {
			return err
		}
		return syncBundleDirectory(parent)
	})
}

// Open verifies the bounded manifest and streams its checksummed inventory.
// Stage additionally verifies that inventory entries name distinct usable files.
func Open(ctx context.Context, source string) (*Bundle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name, err := canonicalBundlePath(source)
	if err != nil {
		return nil, err
	}
	root, err := openBundleRoot(name)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, info, err := openBundleFile(root, manifestFile)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if info.Size() > maxManifestBytes {
		return nil, errors.New("backup manifest exceeds size limit")
	}
	encoded, err := io.ReadAll(io.LimitReader(bundleReader{ctx, file}, maxManifestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(encoded) > maxManifestBytes {
		return nil, errors.New("backup manifest exceeds size limit")
	}
	var manifest bundleManifest
	if err := json.Unmarshal(encoded, &manifest, json.RejectUnknownMembers(true)); err != nil {
		return nil, errors.New("invalid backup manifest JSON")
	}
	if err := validateBundleManifest(manifest); err != nil {
		return nil, err
	}
	if err := readBundleInventory(ctx, root, manifest.Inventory, nil); err != nil {
		return nil, err
	}
	slices.SortFunc(manifest.Modules, func(a, b Module) int { return strings.Compare(a.ID, b.ID) })
	digest := sha256.Sum256(encoded)
	header := Member{Path: manifestFile, Size: int64(len(encoded)), SHA256: hex.EncodeToString(digest[:])}
	return &Bundle{manifest: header, SiteID: manifest.SiteID, Engine: manifest.Engine, Modules: manifest.Modules, source: name, inventory: manifest.Inventory}, nil
}

// Members returns the sorted metadata of the verified manifest, inventory,
// and every file listed in the bundle inventory.
func (b *Bundle) Members(ctx context.Context) ([]Member, error) {
	if b == nil || b.source == "" || b.inventory.Path != inventoryFile {
		return nil, errors.New("an opened backup bundle is required")
	}
	source, err := openBundleRoot(b.source)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	members := []Member{b.manifest, b.inventory}
	err = readBundleInventory(ctx, source, b.inventory, func(entry bundleFile) error {
		members = append(members, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(members, func(a, b Member) int { return strings.Compare(a.Path, b.Path) })
	return members, nil
}

// VerifyPayloads checks the inventory and each listed file without staging a restore.
func (b *Bundle) VerifyPayloads(ctx context.Context) error {
	root, err := openBundleRoot(b.source)
	if err != nil {
		return err
	}
	defer root.Close()
	return readBundleInventory(ctx, root, b.inventory, func(entry bundleFile) error {
		file, info, err := openBundleFile(root, entry.Path)
		if err != nil {
			return err
		}
		defer file.Close()
		if info.Size() != entry.Size {
			return errors.New("backup payload size mismatch")
		}
		hash := sha256.New()
		n, err := io.Copy(hash, bundleReader{ctx, file})
		if err != nil {
			return err
		}
		if n != entry.Size || hex.EncodeToString(hash.Sum(nil)) != entry.SHA256 {
			return errors.New("backup payload checksum mismatch")
		}
		return nil
	})
}

// Stage verifies and copies a backup into an exclusive new directory with
// PrivateDirectory and ThemesDirectory roots. It returns a read-only dump
// descriptor at offset zero. On success the caller owns the staging directory
// and must close the descriptor before removing or moving that directory.
func (b *Bundle) Stage(ctx context.Context, destination string) (*os.File, error) {
	if b == nil || b.source == "" || b.inventory.Path != inventoryFile {
		return nil, errors.New("an opened backup bundle is required")
	}
	names, err := separateBundlePaths(destination, b.source)
	if err != nil {
		return nil, err
	}
	source, err := openBundleRoot(names[1])
	if err != nil {
		return nil, err
	}
	defer source.Close()
	var dump *os.File
	err = newBundleTree(ctx, names[0], func(root, parent *os.Root) error {
		var expectedDump bundleFile
		err := readBundleInventory(ctx, source, b.inventory, func(entry bundleFile) error {
			if err := stageBundleFile(ctx, root, source, entry); err != nil {
				return err
			}
			if entry.Path == dumpFile {
				expectedDump = entry
			}
			return nil
		})
		if err != nil {
			return err
		}
		if err := validateBundleThemes(ctx, root, filepath.Join(names[0], ThemesDirectory)); err != nil {
			return err
		}
		// The database can become durably ready after Stage returns. Persist
		// the asset directory entries it will reference before starting import.
		if err := syncBundleDirectories(ctx, root); err != nil {
			return err
		}
		if err := syncBundleDirectory(parent); err != nil {
			return err
		}
		dump, err = openStagedDump(ctx, root, expectedDump)
		return err
	})
	return dump, err
}

func openStagedDump(ctx context.Context, root *os.Root, entry bundleFile) (*os.File, error) {
	file, _, err := openBundleFile(root, dumpFile)
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	copied, err := io.Copy(hash, io.LimitReader(bundleReader{ctx, file}, entry.Size+1))
	if err == nil && (copied != entry.Size || hex.EncodeToString(hash.Sum(nil)) != entry.SHA256) {
		err = errors.New("staged database dump changed before opening")
	}
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func stageBundleFile(ctx context.Context, root, source *os.Root, entry bundleFile) error {
	file, info, err := openBundleFile(source, entry.Path)
	if err != nil {
		return err
	}
	defer file.Close()
	if info.Size() != entry.Size {
		return fmt.Errorf("backup file size mismatch for %q", entry.Path)
	}
	actual, err := copyBundleFile(ctx, root, entry.Path, file, entry.Size)
	if err != nil {
		return err
	}
	if actual != entry {
		return fmt.Errorf("backup file checksum mismatch for %q", entry.Path)
	}
	return nil
}

func backupEngine(engine storage.Engine) bool {
	return engine == storage.PostgreSQL || engine == storage.MySQL || engine == storage.MariaDB
}

func validDigest(value string) bool {
	if len(value) != 64 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validateBundleManifest(m bundleManifest) error {
	if m.Version != bundleVersion || m.SiteID == uuid.Nil || !backupEngine(m.Engine) || m.CreatedAt.IsZero() ||
		m.Inventory.Path != inventoryFile || m.Inventory.Size < 1 || m.Inventory.Size == math.MaxInt64 || !validDigest(m.Inventory.SHA256) {
		return errors.New("invalid or unsupported backup manifest header")
	}
	return validateBundleModules(m.Modules)
}

var bundleModuleID = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)

func validateBundleModules(modules []Module) error {
	if modules == nil {
		return errors.New("backup manifest has no module inventory")
	}
	seen := make(map[string]bool, len(modules))
	for _, module := range modules {
		if len(module.ID) > 48 || !bundleModuleID.MatchString(module.ID) ||
			!releaseVersionPattern.MatchString(module.Version) || !validDigest(module.SHA256) || seen[module.ID] {
			return errors.New("invalid or duplicate backup module inventory entry")
		}
		seen[module.ID] = true
	}
	return nil
}

func validBundlePathSize(name string, size int64) bool {
	if size < 0 || size == math.MaxInt64 {
		return false
	}
	if name == dumpFile {
		return size > 0
	}
	if digest, ok := strings.CutPrefix(name, PrivateDirectory+"/"); ok {
		return validDigest(digest) && size > 0 && size <= downloads.MaxConfigurableFileBytes
	}
	return validThemeBundleFile(bundleFile{Path: name, Size: size})
}

type bundleReader struct {
	ctx context.Context
	io.Reader
}

func (r bundleReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(data)
}

type bundleWriter struct {
	ctx context.Context
	io.Writer
}

func (w bundleWriter) Write(data []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.Writer.Write(data)
}

func copyBundleFile(ctx context.Context, root *os.Root, name string, file *os.File, limit int64) (bundleFile, error) {
	return writeBundleFile(ctx, root, name, func(writer io.Writer) error {
		_, err := io.Copy(writer, io.LimitReader(bundleReader{ctx, file}, limit+1))
		return err
	})
}

func writeBundleFile(ctx context.Context, root *os.Root, name string, write func(io.Writer) error) (bundleFile, error) {
	relative := filepath.FromSlash(name)
	if err := root.MkdirAll(filepath.Dir(relative), 0o700); err != nil {
		return bundleFile{}, err
	}
	file, err := root.OpenFile(relative, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return bundleFile{}, err
	}
	defer file.Close()
	hash := sha256.New()
	if err := write(bundleWriter{ctx, io.MultiWriter(file, hash)}); err != nil {
		return bundleFile{}, err
	}
	if err := ctx.Err(); err != nil {
		return bundleFile{}, err
	}
	if err := file.Sync(); err != nil {
		return bundleFile{}, err
	}
	info, err := file.Stat()
	if err != nil {
		return bundleFile{}, err
	}
	if err := file.Close(); err != nil {
		return bundleFile{}, err
	}
	return bundleFile{Path: name, Size: info.Size(), SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}
