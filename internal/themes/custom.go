package themes

import (
	"encoding/binary"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/google/uuid"
)

var (
	// ErrInvalidCustomization reports token values a release does not accept,
	// a base release without tokens, or a customization that changes nothing.
	ErrInvalidCustomization = errors.New("invalid theme customization")
	customThemeIDPattern    = regexp.MustCompile(`^pressprout-custom\.s[0-9a-f]{16}\.s[0-9a-f]{16}$`)
)

// CustomThemeID returns the namespace reserved for one site's customized
// releases: generated children that only change token values.
func CustomThemeID(site uuid.UUID) string {
	if site == uuid.Nil {
		return ""
	}
	return fmt.Sprintf("pressprout-custom.s%x.s%x", site[:8], site[8:])
}

// generatedThemeID reports whether id names a release the host generates for
// one site: a visual design or a customization.
func generatedThemeID(id string) bool {
	return visualThemeIDPattern.MatchString(id) || customThemeIDPattern.MatchString(id)
}

// IsCustomized reports whether id names a site's customized release.
func IsCustomized(id string) bool { return customThemeIDPattern.MatchString(id) }

// validCustomManifest keeps a customized release to what the host writes: a
// parent, token values and the generated stylesheet, nothing else.
func validCustomManifest(m manifest, files map[string][]byte) bool {
	if m.Parent == nil || generatedThemeID(m.Parent.ID) || m.VisualDesign != nil || len(m.Tokens) == 0 ||
		m.Name != "" || m.Description != "" || m.Author != "" || m.Screenshot != "" || m.DefaultLocale != "" ||
		m.Entrypoints != nil || m.Layouts != nil || m.ArchivePages != nil || m.Collections != nil || m.Navigation != nil || m.NavigationLocations != nil ||
		m.Assets != nil || m.Checksums != nil || len(files) != 2 || files[TokensFile] == nil {
		return false
	}
	for _, token := range m.Tokens {
		if token.Type != "" || token.Label != "" || token.Options != nil || token.Value == "" {
			return false
		}
	}
	return true
}

// InstallCustom writes a site's customization of an installed release: a
// generated child whose package holds only theme.json, with the changed token
// values, and the complete token stylesheet. Activation, rollback and preview
// treat it like any other release. Values equal to the base release's are
// left out, and a customization that changes nothing is refused.
func (r *Repository) InstallCustom(site uuid.UUID, base Reference, values map[string]string) (Release, error) {
	if site == uuid.Nil || generatedThemeID(base.ID) {
		return Release{}, fmt.Errorf("%w: customize an installed theme, not a generated release", ErrInvalidCustomization)
	}
	parent, err := r.exactSnapshot(base)
	if err != nil {
		return Release{}, err
	}
	if len(parent.release.Tokens) == 0 {
		return Release{}, fmt.Errorf("%w: this theme declares no design tokens", ErrInvalidCustomization)
	}
	if len(parent.parents)+2 > maxInheritance {
		return Release{}, fmt.Errorf("%w: the theme already inherits from %d releases", ErrInvalidCustomization, len(parent.parents))
	}
	own := make(map[string]Token)
	for _, key := range slices.Sorted(maps.Keys(values)) {
		token, ok := parent.release.Tokens[key]
		if !ok {
			return Release{}, fmt.Errorf("%w: the theme has no token %q", ErrInvalidCustomization, key)
		}
		value := NormalizeTokenValue(token, values[key])
		if !validTokenValue(token, value) {
			return Release{}, fmt.Errorf("%w: token %q needs a valid %s value", ErrInvalidCustomization, key, token.Type)
		}
		if value != token.Value {
			own[key] = Token{Value: value}
		}
	}
	if len(own) == 0 {
		return Release{}, fmt.Errorf("%w: every value matches the theme's own", ErrInvalidCustomization)
	}
	merged, err := mergeTokens(parent.release.Tokens, own)
	if err != nil {
		return Release{}, fmt.Errorf("%w: %v", ErrInvalidCustomization, err)
	}
	m := manifest{identity: identity{ID: CustomThemeID(site)}, ThemeAPI: "^" + HostVersion,
		Parent: &identity{ID: parent.release.ID, Version: parent.release.Version}, Tokens: own}
	files := map[string][]byte{TokensFile: TokensCSS(merged)}
	if files["theme.json"], err = json.Marshal(m, json.Deterministic(true)); err != nil {
		return Release{}, err
	}
	// Like a visual design, the version comes from the package digest, which
	// also pins the parent, so one customization has one release.
	digest, err := hex.DecodeString(packageDigest(files, parent.release.Digest))
	if err != nil {
		return Release{}, err
	}
	revision := func(offset int) uint32 {
		return binary.BigEndian.Uint32(digest[offset:offset+4]) % 1_000_000_000
	}
	m.Version = fmt.Sprintf("%d.%d.%d", revision(0), revision(4), revision(8))
	if files["theme.json"], err = json.Marshal(m, json.Deterministic(true)); err != nil {
		return Release{}, err
	}
	return r.installPackage(files)
}
