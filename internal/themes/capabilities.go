package themes

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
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
		{ID: "consent.preferences-v1", Description: "Host-owned consent controls in the public .Consent slot; page service eligibility remains host-controlled."},
		{ID: "content.fields", Description: "Public custom field presentation in .Content.Fields."},
		{ID: "content.translations", Description: "Native published language links in .Content.Translations."},
		{ID: "design.tokens", Description: "Typed manifest tokens and their generated stylesheet."},
		{ID: "images.responsive", Description: "Approved native image variants and responsive srcset presentation."},
		{ID: "measurement.ga4-consent", Description: "Host-owned consent-gated GA4 slot for eligible public articles."},
		{ID: "navigation.locations", Description: "Managed navigation declarations and named locations."},
		{ID: "navigation.render", Description: "Escaped nested menu HTML through the renderNavigation helper."},
		{ID: "template.layouts", Description: "Named article layouts with author-facing labels."},
		{ID: "template.site-sections", Description: "Site section layout families, token sets and the .SiteSection, .PageTree and .TokensURL presentation data."},
	}
}

// ModuleRequirementPrefix marks a requirement on a built-in module, such as
// "module:forms": activating the theme needs the module on, and the module
// cannot be turned off while the theme is active.
const ModuleRequirementPrefix = "module:"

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
		if module, ok := strings.CutPrefix(id, ModuleRequirementPrefix); ok {
			if !builtinmodules.Known(module) {
				return fmt.Errorf("unknown required built-in module %q", module)
			}
		} else if !known[id] {
			return fmt.Errorf("unsupported required theme capability %q", id)
		}
		if seen[id] {
			return fmt.Errorf("repeated required theme capability %q", id)
		}
		seen[id] = true
	}
	return nil
}

// RequiredModules lists the built-in modules the release and its parents require.
func (r Release) RequiredModules() []string {
	result := []string{}
	for _, id := range r.Requires {
		if module, ok := strings.CutPrefix(id, ModuleRequirementPrefix); ok {
			result = append(result, module)
		}
	}
	return result
}

// RequiredModules reads the built-in modules an installed release requires.
func (r *Repository) RequiredModules(ref Reference) ([]string, error) {
	s, err := r.snapshot(ref)
	if err != nil {
		return nil, err
	}
	return s.release.RequiredModules(), nil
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
	snapshot, err := r.preparedSnapshot(source)
	if err != nil {
		return Inspection{}, err
	}
	if _, err := snapshot.compile(); err != nil {
		return Inspection{}, fmt.Errorf("validate theme templates: %w", err)
	}
	installed := false
	root, err := os.OpenRoot(r.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Inspection{}, err
	}
	if root != nil {
		defer root.Close()
		m := identity{ID: snapshot.release.ID, Version: snapshot.release.Version}
		_, err := root.Lstat(filepath.Join(m.ID, m.Version))
		if err == nil {
			if _, err := loadInstalled(root, m, snapshot.release.Digest, make(map[identity]bool)); err != nil {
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
