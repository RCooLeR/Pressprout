package themes

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

const maxInheritance = 4

// Repository holds installed releases under its directory.
type Repository struct {
	dir string
}

type snapshot struct {
	release       Release
	entries       map[string]string
	owners        map[string]string
	partials      map[string]string
	partialOwners map[string]string
	packages      []string
	parents       []ParentRelease
	urls          map[string]string
	catalogs      i18n.Catalogs
	files         map[string][]byte
	// generated holds the token set stylesheets, derived from the manifest
	// chain the digest covers and never part of the package.
	generated map[string][]byte
	// layoutPreviews are the images of the scale's flexible layouts.
	layoutPreviews map[string]rendering.LayoutPreview
}

// Open selects a trusted operator-managed package directory.
func Open(dir string) (*Repository, error) {
	if dir == "" {
		return nil, errors.New("theme repository directory is required")
	}
	name, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return &Repository{dir: name}, nil
}

// Install validates and publishes a release. Reinstalling identical bytes is safe.
func (r *Repository) Install(source string) (Release, error) {
	input, err := os.OpenRoot(source)
	if err != nil {
		return Release{}, err
	}
	defer input.Close()
	files, err := readPackage(input)
	if err != nil {
		return Release{}, err
	}
	return r.installPackage(files)
}

func (r *Repository) installPackage(files map[string][]byte) (Release, error) {
	m, err := parseManifest(files)
	if err != nil {
		return Release{}, err
	}
	if err := os.MkdirAll(r.dir, 0o750); err != nil {
		return Release{}, err
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return Release{}, err
	}
	defer root.Close()
	s, err := buildSnapshot(root, m, files, map[identity]bool{m.identity: true})
	if err != nil {
		return Release{}, err
	}
	if _, err = s.compile(); err != nil {
		return Release{}, fmt.Errorf("validate theme templates: %w", err)
	}
	if err := r.writeRelease(root, s); err != nil {
		return Release{}, err
	}
	return s.release, nil
}

// Validate checks installed bytes, exact dependencies and template compilation.
func (r *Repository) Validate(ref Reference) (Release, error) {
	s, err := r.snapshot(ref)
	if err != nil {
		return Release{}, err
	}
	if _, err := s.compile(); err != nil {
		return Release{}, err
	}
	return s.release, nil
}

// Load compiles an installed release for anonymous page rendering.
func (r *Repository) Load(ref Reference) (*rendering.Renderer, error) {
	_, renderer, err := r.LoadWithRelease(ref)
	return renderer, err
}

// LoadWithRelease returns both the verified Release metadata and its compiled
// renderer so preview handlers can apply manifest options such as PreviewScripts.
func (r *Repository) LoadWithRelease(ref Reference) (Release, *rendering.Renderer, error) {
	s, err := r.snapshot(ref)
	if err != nil {
		return Release{}, nil, err
	}
	renderer, err := s.compile()
	if err != nil {
		return Release{}, nil, err
	}
	return s.release, renderer, nil
}

func (s snapshot) compile() (*rendering.Renderer, error) {
	return rendering.LoadLocalizedTheme(s.entries, s.partials, s.urls, s.release.DefaultLocale, s.catalogs, rendering.ThemeOptions{
		Owners: s.owners, Layouts: s.release.Layouts, ArchivePages: s.release.ArchivePages, Collections: s.release.Collections, Navigation: s.release.Navigation,
		PartialOwners: s.partialOwners, Packages: s.packages,
		SectionLayouts: s.release.SectionLayouts, Design: s.release.Design, Palette: designPalette(s.release.Design, s.release.Tokens),
		Gradients: designGradients(s.release.Design, s.release.Tokens), LayoutPreviews: s.layoutPreviews,
	})
}

func (r *Repository) snapshot(ref Reference) (snapshot, error) {
	if !validIdentity(ref.ID, ref.Version) || (ref.Digest != "" && !digestPattern.MatchString(ref.Digest)) {
		return snapshot{}, errors.New("invalid theme release reference")
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return snapshot{}, err
	}
	defer root.Close()
	return loadInstalled(root, identity{ID: ref.ID, Version: ref.Version}, ref.Digest, make(map[identity]bool))
}

func loadInstalled(root *os.Root, id identity, digest string, chain map[identity]bool) (snapshot, error) {
	if chain[id] {
		return snapshot{}, fmt.Errorf("theme inheritance cycle at %s %s", id.ID, id.Version)
	}
	if len(chain) >= maxInheritance {
		return snapshot{}, fmt.Errorf("theme inheritance exceeds %d releases", maxInheritance)
	}
	chain[id] = true
	defer delete(chain, id)

	releaseDir, err := root.OpenRoot(filepath.Join(id.ID, id.Version))
	if err != nil {
		return snapshot{}, fmt.Errorf("open installed theme %s %s: %w", id.ID, id.Version, err)
	}
	defer releaseDir.Close()
	body, err := releaseDir.OpenRoot("package")
	if err != nil {
		return snapshot{}, err
	}
	defer body.Close()
	expected, err := readFile(releaseDir, "digest", 64)
	if err != nil {
		return snapshot{}, err
	}
	if !digestPattern.Match(expected) || (digest != "" && digest != string(expected)) {
		return snapshot{}, errors.New("installed theme does not match the release digest")
	}
	// Check the reference before reading package bodies, including for requests
	// to public asset URLs that carry an arbitrary digest.
	files, err := readPackage(body)
	if err != nil {
		return snapshot{}, err
	}
	m, err := parseManifest(files)
	if err != nil {
		return snapshot{}, err
	}
	if m.identity != id {
		return snapshot{}, errors.New("installed theme identity does not match the requested release")
	}
	s, err := buildSnapshot(root, m, files, chain)
	if err != nil {
		return snapshot{}, err
	}
	if s.release.Digest != string(expected) {
		return snapshot{}, fmt.Errorf("installed theme %s %s failed integrity verification", id.ID, id.Version)
	}
	return s, nil
}

func buildSnapshot(root *os.Root, m manifest, files map[string][]byte, chain map[identity]bool) (snapshot, error) {
	owner := m.ID + "@" + m.Version
	s := snapshot{
		release: Release{
			Reference:           Reference{ID: m.ID, Version: m.Version},
			Name:                m.Name,
			Description:         m.Description,
			Author:              m.Author,
			Screenshot:          m.Screenshot,
			Requires:            mergeRequirements(m.Requires, nil),
			ThemeAPI:            m.ThemeAPI,
			DefaultLocale:       m.DefaultLocale,
			Entrypoints:         m.Entrypoints,
			Layouts:             make(map[string]string),
			Collections:         make(map[string]rendering.CollectionQuery),
			ArchivePages:        make(map[string]rendering.ArchivePageBinding),
			Navigation:          make(map[string]string),
			NavigationLocations: make(map[string]string),
			Assets:              m.Assets,
			PreviewScripts:      m.PreviewScripts,
		},
		entries:       make(map[string]string),
		owners:        make(map[string]string),
		partials:      make(map[string]string),
		partialOwners: make(map[string]string),
		packages:      []string{owner},
		urls:          make(map[string]string),
		catalogs:      make(i18n.Catalogs),
		files:         files,
	}
	var parentDigest string
	var inheritedTokens map[string]Token
	var inheritedDesign *rendering.DesignScale
	var inheritedPreviews map[string]rendering.LayoutPreview
	var inheritedLayouts map[string]SectionLayout
	var inheritedSets map[string]TokenSet
	if m.Parent != nil {
		parent, err := loadInstalled(root, *m.Parent, "", chain)
		if err != nil {
			return snapshot{}, err
		}
		s.release.Parent = &parent.release.Reference
		s.release.Requires = mergeRequirements(m.Requires, parent.release.Requires)
		parentDigest = parent.release.Digest
		// Overlay each logical name before rendering applies page specificity.
		s.entries, s.partials, s.urls = parent.entries, parent.partials, parent.urls
		s.owners = parent.owners
		s.partialOwners = parent.partialOwners
		s.packages = append(s.packages, parent.packages...)
		s.parents = append([]ParentRelease{{Reference: parent.release.Reference, Name: parent.release.Name}}, parent.parents...)
		maps.Copy(s.release.Layouts, parent.release.Layouts)
		maps.Copy(s.release.ArchivePages, parent.release.ArchivePages)
		maps.Copy(s.release.Collections, parent.release.Collections)
		maps.Copy(s.release.Navigation, parent.release.Navigation)
		maps.Copy(s.release.NavigationLocations, parent.release.NavigationLocations)
		inheritedTokens = parent.release.Tokens
		inheritedDesign = parent.release.Design
		inheritedPreviews = parent.layoutPreviews
		inheritedLayouts, inheritedSets = parent.release.SectionLayouts, parent.release.TokenSets
		s.catalogs = parent.catalogs
		if s.release.DefaultLocale == "" {
			s.release.DefaultLocale = parent.release.DefaultLocale
		}
	}
	// Labels and templates overlay independently: a child can relabel a
	// retained layout or replace its template without redeclaring it.
	maps.Copy(s.release.Layouts, m.Layouts)
	if len(s.release.Layouts) == 0 {
		s.release.Layouts = nil
	}
	maps.Copy(s.release.Collections, m.Collections)
	if len(s.release.Collections) == 0 {
		s.release.Collections = nil
	}
	maps.Copy(s.release.ArchivePages, m.ArchivePages)
	if len(s.release.ArchivePages) == 0 {
		s.release.ArchivePages = nil
	}
	// An empty value suppresses the owner's inherited menu declaration.
	maps.Copy(s.release.Navigation, m.Navigation)
	if len(s.release.Navigation) == 0 {
		s.release.Navigation = nil
	}
	maps.Copy(s.release.NavigationLocations, m.NavigationLocations)
	if len(s.release.NavigationLocations) == 0 {
		s.release.NavigationLocations = nil
	}
	tokens, err := mergeTokens(inheritedTokens, m.Tokens)
	if err != nil {
		return snapshot{}, err
	}
	s.release.Tokens = tokens
	if s.release.Design, err = mergeDesign(inheritedDesign, m.Design, tokens); err != nil {
		return snapshot{}, err
	}
	// Layout previews come with the scale: its own manifest's assets, or the
	// parent's when the release inherits the scale.
	s.layoutPreviews = inheritedPreviews
	if m.Design != nil {
		if s.layoutPreviews, err = layoutPreviews(m.Design, m.Assets, files); err != nil {
			return snapshot{}, err
		}
	}
	if len(m.Tokens) != 0 || m.Design != nil {
		// A release that declares or overrides tokens, or declares a design
		// scale, owns a complete token stylesheet under the reserved name, so
		// its templates and its children's inherited templates link one file
		// with every value and design rule.
		css := TokensCSS(tokens, s.release.Design)
		if existing, ok := files[TokensFile]; !ok {
			files[TokensFile] = css
		} else if !bytes.Equal(existing, css) {
			return snapshot{}, fmt.Errorf("%w: %s must hold the stylesheet generated from the manifest tokens", ErrInvalidTokens, TokensFile)
		}
		s.release.Assets = maps.Clone(m.Assets)
		if s.release.Assets == nil {
			s.release.Assets = make(map[string]string, 1)
		}
		s.release.Assets[TokensAsset] = TokensFile
	}
	if s.release.SectionLayouts, s.release.TokenSets, err = mergeSectionDeclarations(inheritedLayouts, m.SectionLayouts, inheritedSets, m.TokenSets, tokens); err != nil {
		return snapshot{}, err
	}
	if (len(m.Tokens) != 0 || len(m.TokenSets) != 0 || m.Design != nil) && len(s.release.TokenSets) != 0 {
		// A release that declares tokens or token sets owns a stylesheet per
		// set; a child without either links its parent's.
		s.generated = tokenSetStylesheets(tokens, s.release.TokenSets, s.release.Design)
		s.release.Assets = maps.Clone(s.release.Assets)
		if s.release.Assets == nil {
			s.release.Assets = make(map[string]string, len(s.release.TokenSets))
		}
		for set := range s.release.TokenSets {
			s.release.Assets[tokenSetAsset(set)] = tokenSetFile(set)
		}
	}
	s.release.Digest = packageDigest(files, parentDigest)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		data := files[name]
		switch {
		case strings.HasPrefix(name, "templates/"):
			base := path.Base(name)
			s.entries[base], s.owners[base] = string(data), owner
		case strings.HasPrefix(name, "partials/"):
			base := path.Base(name)
			s.partials[base], s.partialOwners[base] = string(data), owner
		case strings.HasPrefix(name, "locales/"):
			if err := s.catalogs.Overlay(path.Base(name), data); err != nil {
				return snapshot{}, err
			}
		}
	}
	for _, entry := range m.Entrypoints {
		if _, ok := s.entries[entry+".html"]; !ok {
			return snapshot{}, fmt.Errorf("declared entrypoint %q has no template", entry)
		}
	}
	for name := range s.release.Assets {
		s.urls[name] = assetURL(s.release.Reference, name)
	}
	return s, nil
}

func (r *Repository) writeRelease(root *os.Root, s snapshot) error {
	dest := filepath.Join(s.release.ID, s.release.Version)
	id := identity{ID: s.release.ID, Version: s.release.Version}
	verifyExisting := func() error {
		existing, err := loadInstalled(root, id, "", make(map[identity]bool))
		if err != nil {
			return err
		}
		if existing.release.Digest != s.release.Digest {
			return errors.New("a different package is already installed with this theme id and version")
		}
		return nil
	}
	if _, err := root.Lstat(dest); err == nil {
		return verifyExisting()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := root.MkdirAll(s.release.ID, 0o750); err != nil {
		return err
	}
	parent, err := root.Lstat(s.release.ID)
	if err != nil {
		return err
	}
	if !parent.IsDir() {
		return errors.New("theme release namespace must be a directory")
	}
	// The trusted repository's stage and destination are siblings. Readers see
	// the release name only after all package files and its digest are staged.
	stage, err := os.MkdirTemp(filepath.Join(r.dir, s.release.ID), ".install-")
	if err != nil {
		return err
	}
	stageName := filepath.Join(s.release.ID, filepath.Base(stage))
	defer root.RemoveAll(stageName)
	for name, data := range s.files {
		file := filepath.Join(stageName, "package", filepath.FromSlash(name))
		if err := root.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			return err
		}
		if err := root.WriteFile(file, data, 0o640); err != nil {
			return err
		}
	}
	if err := root.WriteFile(filepath.Join(stageName, "digest"), []byte(s.release.Digest), 0o640); err != nil {
		return err
	}
	if err := os.Rename(stage, filepath.Join(r.dir, dest)); err != nil {
		if _, statErr := root.Lstat(dest); statErr == nil {
			return verifyExisting()
		}
		return err
	}
	return nil
}
