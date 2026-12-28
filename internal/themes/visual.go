package themes

import (
	"embed"
	"encoding/binary"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

// VisualDesign is the editable, declarative portion of a generated release.
type VisualDesign struct {
	Accent    string           `json:"accent"`
	Surface   string           `json:"surface"`
	Text      string           `json:"text"`
	Width     string           `json:"width"`
	Font      string           `json:"font"`
	Header    string           `json:"header"`
	Templates *VisualTemplates `json:"templates,omitempty"`
	Parts     *VisualParts     `json:"parts,omitempty"`
}

var (
	ErrInvalidVisualDesign  = errors.New("invalid visual theme design")
	ErrVisualDesignNotFound = errors.New("visual theme design not found")
	visualThemeIDPattern    = regexp.MustCompile(`^pressprout-visual\.s[0-9a-f]{16}\.s[0-9a-f]{16}$`)
	visualColor             = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

//go:embed visual/single.html
var visualSingle string

//go:embed visual/archive.html
var visualArchive string

//go:embed visual/header.html
var visualHeader string

//go:embed visual/navigation.html
var visualNavigation string

//go:embed visual/reading.css
var visualCSS string

// The design's message catalogs, one visual/<tag>.json per BCP 47 tag; adding a language
// means adding its file. visual/parts/<tag>.json adds the texts only shared parts use.
//
//go:embed visual/*.json visual/parts/*.json
var visualCatalogs embed.FS

// visualCatalogFiles returns the catalogs in a directory of the design as release files.
func visualCatalogFiles(dir string) map[string][]byte {
	entries, err := visualCatalogs.ReadDir(dir)
	if err != nil {
		panic(err)
	}
	files := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := visualCatalogs.ReadFile(dir + "/" + entry.Name())
		if err != nil {
			panic(err)
		}
		files["locales/"+entry.Name()] = raw
	}
	return files
}

// DefaultVisualDesign is a complete design suitable for a fresh editor session.
func DefaultVisualDesign() VisualDesign {
	return VisualDesign{Accent: "#596b48", Surface: "#faf8f2", Text: "#262920",
		Width: "reading", Font: "sans", Header: "title-tagline"}
}

func (design VisualDesign) normalized() (VisualDesign, error) {
	for _, field := range []*string{&design.Accent, &design.Surface, &design.Text} {
		*field = strings.ToLower(*field)
		if !visualColor.MatchString(*field) {
			return VisualDesign{}, fmt.Errorf("%w: colors require #rrggbb", ErrInvalidVisualDesign)
		}
	}
	if design.Width != "reading" && design.Width != "wide" {
		return VisualDesign{}, fmt.Errorf("%w: unsupported width", ErrInvalidVisualDesign)
	}
	if design.Font != "sans" && design.Font != "serif" {
		return VisualDesign{}, fmt.Errorf("%w: unsupported font", ErrInvalidVisualDesign)
	}
	if design.Header != "title-tagline" && design.Header != "title" && design.Header != "hidden" {
		return VisualDesign{}, fmt.Errorf("%w: unsupported header", ErrInvalidVisualDesign)
	}
	templates, err := design.Templates.normalized()
	if err != nil {
		return VisualDesign{}, err
	}
	design.Templates = templates
	design.Parts, err = design.Parts.normalized()
	if err != nil {
		return VisualDesign{}, err
	}
	return design, nil
}

// VisualThemeID returns the namespace reserved for one site's generated themes.
func VisualThemeID(site uuid.UUID) string {
	if site == uuid.Nil {
		return ""
	}
	return fmt.Sprintf("pressprout-visual.s%x.s%x", site[:8], site[8:])
}

// VisibleToSite reports whether an installed theme identity can be selected by
// a site. Ordinary themes are shared, while generated designs and
// customizations have one owner.
func VisibleToSite(site uuid.UUID, id string) bool {
	return !generatedThemeID(id) || id == VisualThemeID(site) || id == CustomThemeID(site)
}

// InstallVisual compiles a site's design into an immutable theme release.
// Check reports whether InstallVisual would refuse the settings of d.
func (d VisualDesign) Check() error {
	_, err := d.normalized()
	return err
}

func (r *Repository) InstallVisual(site uuid.UUID, design VisualDesign) (Release, error) {
	if site == uuid.Nil {
		return Release{}, ErrInvalidVisualDesign
	}
	design, err := design.normalized()
	if err != nil {
		return Release{}, err
	}
	width := map[string]string{"reading": "42rem", "wide": "64rem"}[design.Width]
	font := map[string]string{"sans": "system-ui, sans-serif", "serif": "Georgia, serif"}[design.Font]
	css := strings.NewReplacer("@ACCENT@", design.Accent, "@SURFACE@", design.Surface, "@TEXT@", design.Text,
		"@WIDTH@", width, "@FONT@", font).Replace(visualCSS)
	single, archive := visualEntries(design.Templates)
	single = strings.ReplaceAll(single, "@WIDTH@", width)
	files := map[string][]byte{
		"templates/single.html":       []byte(single + visualNavigation),
		"templates/archive.html":      []byte(archive + visualNavigation),
		"partials/visual-header.html": []byte(strings.ReplaceAll(visualHeader, "@HEADER@", design.Header)),
		"assets/reading.css":          []byte(css),
	}
	for name, catalog := range visualCatalogFiles("visual") {
		files[name] = catalog
	}
	m := manifest{identity: identity{ID: VisualThemeID(site)}, ThemeAPI: "^" + HostVersion, DefaultLocale: "en",
		Entrypoints: []string{"single", "archive"}, Assets: map[string]string{"visual-css": "assets/reading.css"},
		Navigation: rendering.NavigationDeclarations{"single.html": "primary", "archive.html": "primary"}, VisualDesign: &design}
	if design.Parts != nil {
		if err := installVisualParts(files, &m, design, single, archive); err != nil {
			return Release{}, err
		}
	}
	files["theme.json"], err = json.Marshal(m, json.Deterministic(true))
	if err != nil {
		return Release{}, err
	}
	digest, err := hex.DecodeString(packageDigest(files, ""))
	if err != nil {
		return Release{}, err
	}
	// Each version component is at most nine digits, as required by the
	// theme manifest. The complete release digest still verifies the bytes.
	revision := func(offset int) uint32 {
		return binary.BigEndian.Uint32(digest[offset:offset+4]) % 1_000_000_000
	}
	m.Version = fmt.Sprintf("%d.%d.%d", revision(0), revision(4), revision(8))
	files["theme.json"], err = json.Marshal(m, json.Deterministic(true))
	if err != nil {
		return Release{}, err
	}
	return r.installPackage(files)
}

// VisualDesign retrieves the editable portion of an exact installed release.
func (r *Repository) VisualDesign(site uuid.UUID, ref Reference) (VisualDesign, error) {
	if site == uuid.Nil || ref.ID != VisualThemeID(site) || !validIdentity(ref.ID, ref.Version) || !digestPattern.MatchString(ref.Digest) {
		return VisualDesign{}, ErrVisualDesignNotFound
	}
	s, err := r.snapshot(Reference{ID: ref.ID, Version: ref.Version})
	if errors.Is(err, os.ErrNotExist) {
		return VisualDesign{}, ErrVisualDesignNotFound
	}
	if err != nil {
		return VisualDesign{}, err
	}
	if s.release.Digest != ref.Digest {
		return VisualDesign{}, ErrVisualDesignNotFound
	}
	m, err := parseManifest(s.files)
	if err != nil {
		return VisualDesign{}, err
	}
	return *m.VisualDesign, nil
}
