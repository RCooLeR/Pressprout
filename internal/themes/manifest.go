// Package themes installs and loads immutable, operator-provided theme releases.
package themes

import (
	json "encoding/json/v2"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"pressprout/internal/apiversion"
	"pressprout/internal/rendering"
	"pressprout/internal/storage"
)

type Reference = storage.ThemeReference

// HostVersion identifies the theme contract understood by this renderer.
const HostVersion = "1.0.0"

type identity struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type manifest struct {
	identity
	ThemeAPI      string                           `json:"theme_api"`
	DefaultLocale string                           `json:"default_locale,omitempty"`
	Parent        *identity                        `json:"parent,omitempty"`
	Entrypoints   []string                         `json:"entrypoints,omitempty"`
	Layouts       map[string]string                `json:"layouts,omitempty"`
	Navigation    rendering.NavigationDeclarations `json:"navigation,omitempty"`
	Assets        map[string]string                `json:"assets,omitempty"`
	Checksums     map[string]string                `json:"checksums,omitempty"`
	VisualDesign  *VisualDesign                    `json:"visual_design,omitempty"`
}

type Release struct {
	Reference
	ThemeAPI      string            `json:"theme_api"`
	DefaultLocale string            `json:"default_locale,omitempty"`
	Parent        *Reference        `json:"parent,omitempty"`
	Entrypoints   []string          `json:"entrypoints,omitempty"`
	Layouts       map[string]string `json:"layouts,omitempty"`
	Navigation    map[string]string `json:"navigation,omitempty"`
	Assets        map[string]string `json:"assets,omitempty"`
}

var (
	idPattern     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}(\.[a-z][a-z0-9-]{0,31}){0,2}$`)
	digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
	namePattern   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$`)
)

func validIdentity(id, version string) bool {
	return idPattern.MatchString(id) && portableName(id) && apiversion.Valid(version)
}

func portableName(name string) bool {
	if !namePattern.MatchString(name) || strings.HasSuffix(name, ".") {
		return false
	}
	base := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return false
	}
	return !(len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) &&
		base[3] >= '0' && base[3] <= '9')
}

func parseManifest(files map[string][]byte) (manifest, error) {
	var m manifest
	// One release digest must describe one unambiguous manifest. JSON v2
	// rejects duplicate names, trailing values and malformed UTF-8 before
	// the archive can be installed or its parent reference persisted.
	if err := json.Unmarshal(files["theme.json"], &m, json.RejectUnknownMembers(true)); err != nil {
		return m, fmt.Errorf("read theme.json: %w", err)
	}
	if !validIdentity(m.ID, m.Version) {
		return m, errors.New("theme.json requires a portable id and a stable major.minor.patch version")
	}
	if m.VisualDesign != nil {
		design, err := m.VisualDesign.normalized()
		if err != nil || !design.Equal(*m.VisualDesign) || !visualThemeIDPattern.MatchString(m.ID) || m.Parent != nil {
			return m, ErrInvalidVisualDesign
		}
	} else if visualThemeIDPattern.MatchString(m.ID) {
		return m, ErrInvalidVisualDesign
	}
	if !apiversion.Accepts(m.ThemeAPI, HostVersion) {
		return m, fmt.Errorf("unsupported theme API %q", m.ThemeAPI)
	}
	if m.Parent != nil && !validIdentity(m.Parent.ID, m.Parent.Version) {
		return m, errors.New("invalid parent release")
	}
	seen := make(map[string]bool)
	for _, entry := range m.Entrypoints {
		if !rendering.IsEntryName(entry+".html") || seen[entry] {
			return m, fmt.Errorf("invalid or repeated entrypoint %q", entry)
		}
		seen[entry] = true
	}
	declared := make(map[string]bool)
	for name, file := range m.Assets {
		if !portableName(name) || !strings.HasPrefix(file, "assets/") ||
			assetTypes[path.Ext(file)] == "" || files[file] == nil {
			return m, fmt.Errorf("invalid or missing file for asset %q", name)
		}
		declared[file] = true
	}
	for file, data := range files {
		if strings.HasPrefix(file, "assets/") && !declared[file] {
			return m, fmt.Errorf("asset file %q is undeclared", file)
		}
		if m.Checksums != nil && file != "theme.json" && m.Checksums[file] != hash(data) {
			return m, fmt.Errorf("missing or mismatched checksum for %q", file)
		}
	}
	if m.Checksums != nil && len(m.Checksums) != len(files)-1 {
		return m, errors.New("checksums must cover exactly the package files besides theme.json")
	}
	return m, nil
}
