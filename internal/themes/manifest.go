// Package themes installs and loads immutable, operator-provided theme releases.
package themes

import (
	json "encoding/json/v2"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/RCooLeR/Pressprout/internal/apiversion"
	article "github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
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
	// Name, Description and Author describe this package in the desk. A
	// child does not inherit them: each release names itself.
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	// Screenshot names a raster image asset declared in this manifest.
	Screenshot    string                                  `json:"screenshot,omitempty"`
	Requires      []string                                `json:"requires,omitempty"`
	ThemeAPI      string                                  `json:"theme_api"`
	DefaultLocale string                                  `json:"default_locale,omitempty"`
	Parent        *identity                               `json:"parent,omitempty"`
	Entrypoints   []string                                `json:"entrypoints,omitempty"`
	Layouts       map[string]string                       `json:"layouts,omitempty"`
	Collections   map[string]rendering.CollectionQuery    `json:"collections,omitempty"`
	ArchivePages  map[string]rendering.ArchivePageBinding `json:"archive_pages,omitempty"`
	Navigation    rendering.NavigationDeclarations        `json:"navigation,omitempty"`
	// NavigationLocations labels menu locations for the desk; a child
	// inherits its parent's labels and can replace them one by one.
	NavigationLocations map[string]string `json:"navigation_locations,omitempty"`
	// Tokens declares design tokens, or overrides inherited ones in a child.
	Tokens map[string]Token `json:"tokens,omitempty"`
	// Design is the scale of design settings editors choose from: palette,
	// type scale, spacing, widths and what each target supports. A child that
	// declares it replaces its parent's scale.
	Design *rendering.DesignScale `json:"design,omitempty"`
	// SectionLayouts and TokenSets are what a site section can choose; a
	// child inherits its parent's and can replace them one by one.
	SectionLayouts map[string]SectionLayout `json:"section_layouts,omitempty"`
	TokenSets      map[string]TokenSet      `json:"token_sets,omitempty"`
	Assets         map[string]string        `json:"assets,omitempty"`
	Checksums      map[string]string        `json:"checksums,omitempty"`
	VisualDesign   *VisualDesign            `json:"visual_design,omitempty"`
	// PreviewScripts opts this release into running its installed theme-assets
	// scripts inside editor previews under a strict asset-origin CSP.
	PreviewScripts bool `json:"preview_scripts,omitzero"`
}

type Release struct {
	Reference
	Name                string                                  `json:"name,omitempty"`
	Description         string                                  `json:"description,omitempty"`
	Author              string                                  `json:"author,omitempty"`
	Screenshot          string                                  `json:"screenshot,omitempty"`
	Requires            []string                                `json:"requires,omitempty"`
	ThemeAPI            string                                  `json:"theme_api"`
	DefaultLocale       string                                  `json:"default_locale,omitempty"`
	Parent              *Reference                              `json:"parent,omitempty"`
	Entrypoints         []string                                `json:"entrypoints,omitempty"`
	Layouts             map[string]string                       `json:"layouts,omitempty"`
	Collections         map[string]rendering.CollectionQuery    `json:"collections,omitempty"`
	ArchivePages        map[string]rendering.ArchivePageBinding `json:"archive_pages,omitempty"`
	Navigation          map[string]string                       `json:"navigation,omitempty"`
	NavigationLocations map[string]string                       `json:"navigation_locations,omitempty"`
	// Tokens are the merged design tokens of the release and its parents.
	Tokens map[string]Token  `json:"tokens,omitempty"`
	Assets map[string]string `json:"assets,omitempty"`
	// Design is the release's design scale, its own or its nearest parent's.
	Design *rendering.DesignScale `json:"design,omitempty"`
	// SectionLayouts and TokenSets are merged with the parents'.
	SectionLayouts map[string]SectionLayout `json:"section_layouts,omitempty"`
	TokenSets      map[string]TokenSet      `json:"token_sets,omitempty"`
	PreviewScripts bool                     `json:"preview_scripts,omitzero"`
}

// Limits for the descriptive manifest text, counted in characters.
const (
	maxThemeNameLength        = 120
	maxThemeDescriptionLength = 1000
	maxNavigationLabels       = 64
)

// screenshotTypes are the asset types a screenshot may use. Scriptable
// formats such as SVG stay out: the desk serves the bytes from its own origin.
var screenshotTypes = map[string]bool{".avif": true, ".gif": true, ".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

// plainText accepts nonblank, trimmed text without control or format
// characters, the rule layout labels follow.
func plainText(text string, limit int) bool {
	return text != "" && strings.TrimSpace(text) == text && utf8.ValidString(text) &&
		utf8.RuneCountInString(text) <= limit && strings.IndexFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) < 0
}

// paragraphText also accepts line breaks between paragraphs of a description.
func paragraphText(text string, limit int) bool {
	return plainText(strings.NewReplacer("\r\n", " ", "\n", " ").Replace(text), limit)
}

func validDescriptiveFields(m manifest) error {
	for _, field := range []struct{ name, value string }{{"name", m.Name}, {"author", m.Author}} {
		if field.value != "" && !plainText(field.value, maxThemeNameLength) {
			return fmt.Errorf("theme.json %s must be one line of plain text up to %d characters", field.name, maxThemeNameLength)
		}
	}
	if m.Description != "" && !paragraphText(m.Description, maxThemeDescriptionLength) {
		return fmt.Errorf("theme.json description must be plain text up to %d characters", maxThemeDescriptionLength)
	}
	if m.Screenshot != "" {
		file, ok := m.Assets[m.Screenshot]
		if !ok || !screenshotTypes[strings.ToLower(path.Ext(file))] {
			return errors.New("theme.json screenshot must name a PNG, JPEG, WebP, AVIF or GIF asset declared in the same manifest")
		}
	}
	if len(m.NavigationLocations) > maxNavigationLabels {
		return fmt.Errorf("theme.json labels at most %d navigation locations", maxNavigationLabels)
	}
	for key, label := range m.NavigationLocations {
		if !article.ValidNavigationKey(key) || !plainText(label, maxThemeNameLength) {
			return fmt.Errorf("invalid navigation location label for %q", key)
		}
	}
	return nil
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
	if customThemeIDPattern.MatchString(m.ID) && !validCustomManifest(m, files) {
		return m, ErrInvalidCustomization
	}
	if !apiversion.Accepts(m.ThemeAPI, HostVersion) {
		return m, fmt.Errorf("unsupported theme API %q", m.ThemeAPI)
	}
	if err := validateRequirements(m.Requires); err != nil {
		return m, err
	}
	if m.Parent != nil && !validIdentity(m.Parent.ID, m.Parent.Version) {
		return m, errors.New("invalid parent release")
	}
	if err := validDescriptiveFields(m); err != nil {
		return m, err
	}
	if err := validOwnTokens(m.Tokens); err != nil {
		return m, err
	}
	if err := validOwnDesign(m.Design); err != nil {
		return m, err
	}
	if err := validOwnSectionDeclarations(m.SectionLayouts, m.TokenSets); err != nil {
		return m, err
	}
	if m.VisualDesign != nil && (m.Tokens != nil || m.Design != nil || m.ArchivePages != nil || m.Collections != nil || m.SectionLayouts != nil || m.TokenSets != nil) {
		return m, ErrInvalidVisualDesign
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
		if reservedAssetName(name) || file == TokensFile || strings.HasPrefix(file, "assets/"+TokenSetAssetPrefix) {
			return m, fmt.Errorf("asset names %q and %q* and their files are reserved for the generated token stylesheets", TokensAsset, TokenSetAssetPrefix)
		}
		if !portableName(name) || !strings.HasPrefix(file, "assets/") ||
			assetTypes[path.Ext(file)] == "" || files[file] == nil {
			return m, fmt.Errorf("invalid or missing file for asset %q", name)
		}
		declared[file] = true
	}
	// The host writes the token stylesheet of a release that declares tokens,
	// so it is neither declared nor covered by the author's checksums.
	generated := 0
	if files[TokensFile] != nil {
		if len(m.Tokens) == 0 && m.Design == nil {
			return m, fmt.Errorf("asset file %q is generated only for a release that declares tokens or a design scale", TokensFile)
		}
		generated = 1
	}
	for file, data := range files {
		if file == TokensFile {
			continue
		}
		if strings.HasPrefix(file, "assets/") && !declared[file] {
			return m, fmt.Errorf("asset file %q is undeclared", file)
		}
		if m.Checksums != nil && file != "theme.json" && m.Checksums[file] != hash(data) {
			return m, fmt.Errorf("missing or mismatched checksum for %q", file)
		}
	}
	if m.Checksums != nil && len(m.Checksums) != len(files)-1-generated {
		return m, errors.New("checksums must cover exactly the package files besides theme.json and the generated token stylesheet")
	}
	return m, nil
}
