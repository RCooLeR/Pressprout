package rendering

import (
	json "encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	article "github.com/RCooLeR/Pressprout/internal/content"
)

// Layout is an article template advertised to editors by the active theme.
type Layout struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// Layouts returns a detached copy of the available layouts, sorted by key.
func (r *Renderer) Layouts() []Layout { return slices.Clone(r.layouts) }

func layoutFilename(key string) string {
	if !article.ValidLayoutKey(key) {
		return ""
	}
	return "layout-" + key + ".html"
}

func contentFilename(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return "content-" + id.String() + ".html"
}

func articleOverrideName(name string) bool {
	stem, ok := strings.CutSuffix(name, ".html")
	if !ok {
		return false
	}
	if key, ok := strings.CutPrefix(stem, "layout-"); ok {
		return layoutFilename(key) == name
	}
	if raw, ok := strings.CutPrefix(stem, "content-"); ok && len(raw) == 36 {
		id, err := uuid.Parse(raw)
		return err == nil && contentFilename(id) == name
	}
	return false
}

func readLocalThemeOptions(root *os.Root) (ThemeOptions, error) {
	raw, err := readEntry(root, "theme.json")
	if errors.Is(err, os.ErrNotExist) {
		return ThemeOptions{}, nil
	}
	if err != nil {
		return ThemeOptions{}, err
	}
	// Direct-directory themes read their layout and menu declarations. Other
	// installed-package metadata has no effect in the local loader.
	var manifest struct {
		Collections    map[string]CollectionQuery    `json:"collections"`
		Layouts        map[string]string             `json:"layouts"`
		Navigation     NavigationDeclarations        `json:"navigation"`
		ArchivePages   map[string]ArchivePageBinding `json:"archive_pages"`
		SectionLayouts map[string]SectionLayout      `json:"section_layouts"`
	}
	if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
		return ThemeOptions{}, fmt.Errorf("read local theme.json: %w", err)
	}
	return ThemeOptions{Collections: manifest.Collections, Layouts: manifest.Layouts, Navigation: manifest.Navigation, ArchivePages: manifest.ArchivePages,
		SectionLayouts: manifest.SectionLayouts}, nil
}

func validLayoutLabel(label string) bool {
	return label != "" && strings.TrimSpace(label) == label && utf8.ValidString(label) &&
		utf8.RuneCountInString(label) <= 120 && strings.IndexFunc(label, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) < 0
}
