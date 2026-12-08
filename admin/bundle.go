package admin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

const BundleAPI = "pressprout.admin"
const BundleVersion = 1
const MaxBundleBytes = 32 << 20
const maxBundleFiles = 256

type BundleFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type BundleManifest struct {
	API         string                    `json:"api"`
	Version     int                       `json:"version"`
	Owners      []extension.ModulePackage `json:"owners"`
	SPAPrefixes []string                  `json:"spa_prefixes"`
	Files       []BundleFile              `json:"files"`
}

// Bundle snapshots deployment-trusted compiled JavaScript and CSS. File hashes
// check integrity, not script behavior or authorship. It is not a sandbox.
type Bundle struct {
	manifest BundleManifest
	files    map[string][]byte
	tags     map[string]string
}

func LoadBundle(source fs.FS) (*Bundle, error) {
	if source == nil {
		return nil, errors.New("admin bundle filesystem is required")
	}
	// Inspect entries before opening any asset. In particular, Stat follows links.
	inventory := map[string]bool{}
	err := fs.WalkDir(source, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return errors.New("admin bundle symlinks are unsupported")
		}
		if entry.IsDir() {
			if path != "." && path != "chunks" {
				return errors.New("unexpected admin bundle directory")
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("admin bundle requires regular files")
		}
		if path != "admin-bundle.json" && !bundleAssetPath(path) {
			return errors.New("unexpected admin bundle file")
		}
		inventory[path] = true
		if len(inventory) > maxBundleFiles+1 {
			return errors.New("admin bundle exceeds its file bound")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	manifestFile, err := source.Open("admin-bundle.json")
	if err != nil {
		return nil, errors.New("admin bundle manifest is required")
	}
	raw, err := io.ReadAll(io.LimitReader(manifestFile, 256<<10+1))
	manifestFile.Close()
	if err != nil || len(raw) > 256<<10 {
		return nil, errors.New("admin bundle manifest exceeds its bound")
	}
	var manifest BundleManifest
	if jsonv2.Unmarshal(raw, &manifest, jsonv2.RejectUnknownMembers(true)) != nil || manifest.API != BundleAPI || manifest.Version != BundleVersion || len(manifest.Files) == 0 || len(manifest.Files) > maxBundleFiles || len(manifest.Owners) > 32 || len(manifest.SPAPrefixes) > 128 {
		return nil, errors.New("invalid admin bundle manifest")
	}
	bundle := &Bundle{manifest: manifest, files: map[string][]byte{}, tags: map[string]string{}}
	owners := map[string]bool{}
	for _, owner := range manifest.Owners {
		if owners[owner.ID] || strings.HasPrefix(owner.ID, "core.") || !validPackage(owner) {
			return nil, errors.New("invalid repeated or reserved admin bundle owner")
		}
		owners[owner.ID] = true
	}
	routes := map[string]bool{}
	for _, prefix := range manifest.SPAPrefixes {
		if len(prefix) > 256 || !deskRoute.MatchString(prefix) || prefix == "chunks" || prefix == "social" || strings.HasPrefix(prefix, "chunks/") || strings.HasPrefix(prefix, "social/") || routes[prefix] {
			return nil, errors.New("invalid admin bundle SPA prefix")
		}
		routes[prefix] = true
	}
	seen := map[string]bool{}
	total := int64(0)
	for _, file := range manifest.Files {
		key := strings.ToLower(file.Path)
		if !bundleAssetPath(file.Path) || seen[key] || file.Size < 1 || file.Size > MaxBundleBytes || !sha256Hex(file.SHA256) {
			return nil, errors.New("invalid or repeated admin bundle asset")
		}
		seen[key] = true
		total += file.Size
		if total > MaxBundleBytes {
			return nil, errors.New("admin bundle exceeds its size bound")
		}
		info, err := fs.Stat(source, file.Path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != file.Size {
			return nil, errors.New("admin bundle asset must be a bounded regular file")
		}
		input, err := source.Open(file.Path)
		if err != nil {
			return nil, errors.New("cannot open admin bundle asset")
		}
		data, err := io.ReadAll(io.LimitReader(input, file.Size+1))
		input.Close()
		if err != nil || int64(len(data)) != file.Size {
			return nil, errors.New("cannot read admin bundle asset within its bound")
		}
		digest := sha256.Sum256(data)
		if hex.EncodeToString(digest[:]) != file.SHA256 {
			return nil, errors.New("admin bundle asset digest mismatch")
		}
		bundle.files[file.Path] = data
		bundle.tags[file.Path] = `"` + file.SHA256 + `"`
	}
	if len(inventory) != len(bundle.files)+1 {
		return nil, errors.New("unlisted admin bundle asset")
	}
	for _, required := range []string{"admin.js", "admin.css", "third-party-licenses.txt"} {
		if _, ok := bundle.files[required]; !ok {
			return nil, errors.New("admin bundle lacks a required entry or license notice")
		}
	}
	return bundle, nil
}

func bundleAssetPath(path string) bool {
	if !fs.ValidPath(path) || strings.ContainsAny(path, `\?#%`) {
		return false
	}
	if path == "admin.js" || path == "admin.css" || path == "admin.js.LEGAL.txt" || path == "admin.css.LEGAL.txt" || path == "third-party-licenses.txt" {
		return true
	}
	return bundleChunk.MatchString(path)
}

var bundleChunk = regexp.MustCompile(`^chunks/[A-Za-z0-9_-]+-[A-Z0-9]{8}\.js(?:\.LEGAL\.txt)?$`)

func sha256Hex(value string) bool {
	if len(value) != 64 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
func validPackage(pkg extension.ModulePackage) bool {
	return bundleOwner.MatchString(pkg.ID) && len(pkg.ID) <= 48 && extension.ValidVersion(pkg.Version) && sha256Hex(pkg.Digest)
}

var bundleOwner = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)

func (bundle *Bundle) CheckRegistry(registry *extension.Registry) error {
	if bundle == nil {
		return nil
	}
	if registry == nil {
		return errors.New("admin bundle requires a compiled registry")
	}
	packages := registry.Packages()
	for _, owner := range bundle.manifest.Owners {
		if !slices.Contains(packages, owner) {
			return errors.New("admin bundle owner differs from its exact compiled module package")
		}
	}
	return nil
}

// HandlerWithBundle preserves stock serving when bundle is nil. A custom
// deployment can replace compiled assets, never core HTML or social resources.
func HandlerWithBundle(bundle *Bundle) http.Handler {
	if bundle == nil {
		return Handler()
	}
	stock := Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/admin/")
		if strings.HasPrefix(path, "social/") {
			stock.ServeHTTP(w, r)
			return
		}
		if data, ok := bundle.files[path]; ok {
			w.Header().Set("ETag", bundle.tags[path])
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if strings.HasPrefix(path, "chunks/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			switch {
			case strings.HasSuffix(path, ".js"):
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			case strings.HasSuffix(path, ".css"):
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
			default:
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			}
			w.Header().Set("Link", `</admin/third-party-licenses.txt>; rel="license"`)
			http.ServeContent(w, r, path, time.Time{}, bytes.NewReader(data))
			return
		}
		allowed := path == ""
		if deskRoute.MatchString(path) {
			for _, prefix := range bundle.manifest.SPAPrefixes {
				if path == prefix || strings.HasPrefix(path, prefix+"/") {
					allowed = true
					break
				}
			}
		}
		if !allowed {
			http.NotFound(w, r)
			return
		}
		request := r.Clone(r.Context())
		url := *r.URL
		url.Path = "/admin/"
		request.URL = &url
		stock.ServeHTTP(w, request)
	})
}
