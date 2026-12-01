package themes

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"pressprout/internal/rendering"
)

const developmentSnapshots = 4

// preparedSnapshot reads an editable package and its immutable installed parent
// closure. It does not install, reserve an identity or write generated assets.
func (r *Repository) preparedSnapshot(source string) (snapshot, error) {
	input, err := os.OpenRoot(source)
	if err != nil {
		return snapshot{}, err
	}
	defer input.Close()
	files, err := readPackage(input)
	if err != nil {
		return snapshot{}, err
	}
	m, err := parseManifest(files)
	if err != nil {
		return snapshot{}, err
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil && (m.Parent != nil || !errors.Is(err, os.ErrNotExist)) {
		return snapshot{}, fmt.Errorf("open theme repository: %w", err)
	}
	if root != nil {
		defer root.Close()
	}
	return buildSnapshot(root, m, files, map[identity]bool{m.identity: true})
}

// Development holds validated in-memory package snapshots for an explicitly
// selected development source. Its asset URLs use the ordinary package digest.
// It retains at most four distinct snapshots; it is not a release repository.
type Development struct {
	repo     *Repository
	source   string
	reloadMu sync.Mutex
	mu       sync.RWMutex
	current  *rendering.Renderer
	history  []developmentAssets
	fallback http.Handler
}

type developmentAsset struct {
	file string
	data []byte
}

// Retain only declared asset bytes, not old template sources or parent copies.
type developmentAssets struct {
	reference Reference
	assets    map[string]developmentAsset
}

// NewDevelopment requires the initial source and exact parent closure to be
// valid. Existing installed bytes with the same ID/version are never changed.
func (r *Repository) NewDevelopment(source string) (*Development, error) {
	d := &Development{repo: r, source: source, fallback: r.AssetHandler()}
	if _, err := d.Reload(); err != nil {
		return nil, err
	}
	return d, nil
}

// Reload compiles a candidate before making its renderer or assets available.
// Failure leaves the prior snapshot intact. Repeated bytes reuse the renderer.
func (d *Development) Reload() (*rendering.Renderer, error) {
	d.reloadMu.Lock()
	defer d.reloadMu.Unlock()
	candidate, err := d.repo.preparedSnapshot(d.source)
	if err != nil {
		return nil, err
	}
	d.mu.RLock()
	if len(d.history) > 0 && d.history[0].reference == candidate.release.Reference {
		current := d.current
		d.mu.RUnlock()
		return current, nil
	}
	d.mu.RUnlock()
	compiled, err := candidate.compile()
	if err != nil {
		return nil, fmt.Errorf("validate theme templates: %w", err)
	}
	d.mu.Lock()
	// Revisiting older bytes should not retain two copies of the same package.
	assets := make(map[string]developmentAsset, len(candidate.release.Assets))
	for name, file := range candidate.release.Assets {
		assets[name] = developmentAsset{file: file, data: candidate.files[file]}
	}
	history := []developmentAssets{{reference: candidate.release.Reference, assets: assets}}
	for _, old := range d.history {
		if old.reference != candidate.release.Reference && len(history) < developmentSnapshots {
			history = append(history, old)
		}
	}
	d.current, d.history = compiled, history
	d.mu.Unlock()
	return compiled, nil
}

func (d *Development) Renderer() *rendering.Renderer {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.current
}

// ServeHTTP serves retained candidate assets, then delegates exact installed
// parent assets to the normal repository. It never serves editable source files.
func (d *Development) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	raw := req.URL.EscapedPath()
	tail, ok := strings.CutPrefix(raw, AssetPrefix)
	parts := strings.SplitN(tail, "/", 5)
	if !ok || len(parts) != 4 || !portableName(parts[3]) || !digestPattern.MatchString(parts[2]) {
		d.fallback.ServeHTTP(w, req)
		return
	}
	ref := Reference{ID: parts[0], Version: parts[1], Digest: parts[2]}
	d.mu.RLock()
	var data []byte
	var file string
	matched := false
	for _, retained := range d.history {
		if retained.reference == ref {
			var asset developmentAsset
			asset, matched = retained.assets[parts[3]]
			file, data = asset.file, asset.data
			break
		}
	}
	d.mu.RUnlock()
	if !matched {
		d.fallback.ServeHTTP(w, req)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", assetTypes[path.Ext(file)])
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("ETag", `"`+hash(data)+`"`)
	http.ServeContent(w, req, file, time.Time{}, bytes.NewReader(data))
}
