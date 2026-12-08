package themes

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	article "github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

// A theme declares the layout families and token sets a site section can
// choose. Both are optional theme API 1.0 manifest fields: an older 1.0 host
// rejects a manifest that declares them, as with tokens.

// SectionLayout is a layout family a site section can choose. Its templates
// are section-{key}-single-{type}.html and section-{key}-single.html. TokenSet
// names the token set its pages use unless a section chooses one.
type SectionLayout = rendering.SectionLayout

// TokenSet overrides declared token values for the pages of a site section.
type TokenSet struct {
	Label  string            `json:"label"`
	Values map[string]string `json:"values"`
}

// Limits of the section declarations of one release chain.
const (
	maxSectionLayouts = 32
	maxTokenSets      = 32
)

// TokenSetAssetPrefix starts the reserved asset name of each generated token
// set stylesheet, "tokens-{set}", served from "assets/tokens-{set}.css".
const TokenSetAssetPrefix = "tokens-"

func tokenSetAsset(set string) string { return TokenSetAssetPrefix + set }
func tokenSetFile(set string) string  { return "assets/" + TokenSetAssetPrefix + set + ".css" }

// ErrInvalidSectionDeclarations rejects malformed section layouts or token sets.
var ErrInvalidSectionDeclarations = errors.New("invalid section layouts or token sets")

// validSectionKey accepts a layout family or token set key: lowercase words
// joined by single hyphens, up to 48 characters, like a menu key.
func validSectionKey(key string) bool { return article.ValidNavigationKey(key) }

// validOwnSectionDeclarations checks what one manifest declares. Token values
// are checked against the merged tokens when the release loads.
func validOwnSectionDeclarations(layouts map[string]SectionLayout, sets map[string]TokenSet) error {
	if len(layouts) > maxSectionLayouts || len(sets) > maxTokenSets {
		return fmt.Errorf("%w: at most %d section layouts and %d token sets", ErrInvalidSectionDeclarations, maxSectionLayouts, maxTokenSets)
	}
	for key, layout := range layouts {
		if !validSectionKey(key) || !plainText(layout.Label, maxThemeNameLength) || layout.TokenSet != "" && !validSectionKey(layout.TokenSet) {
			return fmt.Errorf("%w: section layout %q", ErrInvalidSectionDeclarations, key)
		}
	}
	for key, set := range sets {
		if !validSectionKey(key) || !plainText(set.Label, maxThemeNameLength) || len(set.Values) == 0 || len(set.Values) > maxTokens {
			return fmt.Errorf("%w: token set %q", ErrInvalidSectionDeclarations, key)
		}
		for token, value := range set.Values {
			if !validTokenKey(token) || value == "" || len(value) > maxTokenValue {
				return fmt.Errorf("%w: token set %q value %q", ErrInvalidSectionDeclarations, key, token)
			}
		}
	}
	return nil
}

// mergeSectionDeclarations overlays a release's section layouts and token sets
// on its parent's, checks every set value against the merged tokens and every
// layout's token set, and returns the merged maps.
func mergeSectionDeclarations(parentLayouts, ownLayouts map[string]SectionLayout, parentSets, ownSets map[string]TokenSet,
	tokens map[string]Token) (map[string]SectionLayout, map[string]TokenSet, error) {
	layouts, sets := maps.Clone(parentLayouts), maps.Clone(parentSets)
	if layouts == nil {
		layouts = map[string]SectionLayout{}
	}
	if sets == nil {
		sets = map[string]TokenSet{}
	}
	maps.Copy(layouts, ownLayouts)
	maps.Copy(sets, ownSets)
	if len(layouts) > maxSectionLayouts || len(sets) > maxTokenSets {
		return nil, nil, fmt.Errorf("%w: at most %d section layouts and %d token sets", ErrInvalidSectionDeclarations, maxSectionLayouts, maxTokenSets)
	}
	for key, set := range sets {
		for name, value := range set.Values {
			token, ok := tokens[name]
			if !ok || !validTokenValue(token, value) {
				return nil, nil, fmt.Errorf("%w: token set %q gives %q an invalid value or names an undeclared token", ErrInvalidSectionDeclarations, key, name)
			}
		}
	}
	for key, layout := range layouts {
		if _, ok := sets[layout.TokenSet]; layout.TokenSet != "" && !ok {
			return nil, nil, fmt.Errorf("%w: section layout %q names undeclared token set %q", ErrInvalidSectionDeclarations, key, layout.TokenSet)
		}
	}
	if len(layouts) == 0 {
		layouts = nil
	}
	if len(sets) == 0 {
		sets = nil
	}
	return layouts, sets, nil
}

// tokenSetStylesheets writes one complete stylesheet per token set: the
// release's merged tokens with the set's values on top, so Customize values
// still apply to the tokens a set leaves alone.
func tokenSetStylesheets(tokens map[string]Token, sets map[string]TokenSet, design *rendering.DesignScale) map[string][]byte {
	files := make(map[string][]byte, len(sets))
	for key, set := range sets {
		merged := maps.Clone(tokens)
		for name, value := range set.Values {
			token := merged[name]
			token.Value = NormalizeTokenValue(token, value)
			merged[name] = token
		}
		files[tokenSetFile(key)] = TokensCSS(merged, design)
	}
	return files
}

// reservedAssetName reports names authors cannot declare.
func reservedAssetName(name string) bool {
	return name == TokensAsset || strings.HasPrefix(name, TokenSetAssetPrefix)
}
