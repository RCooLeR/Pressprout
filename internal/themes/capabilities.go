package themes

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// Capability identifies a supported, additive theme contract. Requirements
// complement the theme API version; they do not enable host services.
type Capability struct {
	ID          string `json:"id"`
	Description string `json:"description"`
}

// Capabilities returns a new, deterministically ordered host capability list.
func Capabilities() []Capability {
	return []Capability{
		{ID: "content.fields", Description: "Public custom field presentation in .Content.Fields."},
		{ID: "content.translations", Description: "Native published language links in .Content.Translations."},
		{ID: "design.tokens", Description: "Typed manifest tokens and their generated stylesheet."},
		{ID: "navigation.locations", Description: "Managed navigation declarations and named locations."},
		{ID: "template.layouts", Description: "Named article layouts with author-facing labels."},
	}
}

func validateRequirements(required []string) error {
	if len(required) > 64 {
		return errors.New("theme.json requires at most 64 capabilities")
	}
	known := make(map[string]bool)
	for _, capability := range Capabilities() {
		known[capability.ID] = true
	}
	seen := make(map[string]bool)
	for _, id := range required {
		if !known[id] {
			return fmt.Errorf("unsupported required theme capability %q", id)
		}
		if seen[id] {
			return fmt.Errorf("repeated required theme capability %q", id)
		}
		seen[id] = true
	}
	return nil
}

func mergeRequirements(own, inherited []string) []string {
	result := append(slices.Clone(own), inherited...)
	slices.Sort(result)
	return slices.Compact(result)
}

// Inspection describes a validated source package and its exact installed
// parent closure. Inspect does not install a package or activate a site theme.
type Inspection struct {
	Release   Release         `json:"release"`
	Parents   []ParentRelease `json:"parents"`
	Installed bool            `json:"installed"`
}

// Inspect uses the same package, dependency and template validation as Install
// without creating or changing the repository. Install must revalidate later:
// this report neither reserves a release identity nor authorizes activation.
func (r *Repository) Inspect(source string) (Inspection, error) {
	input, err := os.OpenRoot(source)
	if err != nil {
		return Inspection{}, err
	}
	defer input.Close()
	files, err := readPackage(input)
	if err != nil {
		return Inspection{}, err
	}
	m, err := parseManifest(files)
	if err != nil {
		return Inspection{}, err
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil && (m.Parent != nil || !errors.Is(err, os.ErrNotExist)) {
		return Inspection{}, fmt.Errorf("open theme repository: %w", err)
	}
	if root != nil {
		defer root.Close()
	}
	snapshot, err := buildSnapshot(root, m, files, map[identity]bool{m.identity: true})
	if err != nil {
		return Inspection{}, err
	}
	if _, err := snapshot.compile(); err != nil {
		return Inspection{}, fmt.Errorf("validate theme templates: %w", err)
	}
	installed := false
	if root != nil {
		_, err := root.Lstat(filepath.Join(m.ID, m.Version))
		if err == nil {
			if _, err := loadInstalled(root, m.identity, snapshot.release.Digest, make(map[identity]bool)); err != nil {
				return Inspection{}, fmt.Errorf("installed release conflicts with prepared source: %w", err)
			}
			installed = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return Inspection{}, err
		}
	}
	parents := snapshot.parents
	if parents == nil {
		parents = []ParentRelease{}
	}
	return Inspection{Release: snapshot.release, Parents: parents, Installed: installed}, nil
}
