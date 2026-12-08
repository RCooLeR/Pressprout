package themes

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

// Token types a theme can declare. Each one validates its value before the
// host writes it into a CSS custom property.
const (
	TokenColor  = "color"
	TokenLength = "length"
	TokenFont   = "font"
	TokenChoice = "choice"
	// TokenGradient is a linear or radial gradient whose stops are colours,
	// written as #rrggbb, transparent or var(--theme-<colour token>).
	TokenGradient = "gradient"
)

// TokensAsset is the reserved asset name of the stylesheet the host generates
// from a release's tokens; TokensFile is its path inside the package.
const (
	TokensAsset = "tokens"
	TokensFile  = "assets/tokens.css"
)

// Token is one design token: a typed CSS value with a label for the desk.
// A child release inherits its parent's tokens and may replace the value and
// the label of each one; the type and options stay the parent's.
type Token struct {
	Type    string   `json:"type,omitempty"`
	Label   string   `json:"label,omitempty"`
	Value   string   `json:"value,omitempty"`
	Options []string `json:"options,omitempty"`
}

// ErrInvalidTokens reports token declarations or values the host refuses.
var ErrInvalidTokens = errors.New("invalid theme design tokens")

const (
	maxTokens        = 64
	maxTokenValue    = 200
	maxChoiceOptions = 16
)

var (
	tokenKeyPattern    = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	tokenLengthPattern = regexp.MustCompile(`^(0|([0-9]{1,4}(\.[0-9]{1,3})?|\.[0-9]{1,3})(px|rem|em|ch|ex|vw|vh|%))$`)
	tokenOptionPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	unquotedFamily     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*( [A-Za-z][A-Za-z0-9-]*)*$`)
	gradientAngle      = regexp.MustCompile(`^(0|[1-9][0-9]{0,2})deg$`)
	gradientStop       = regexp.MustCompile(`^(0|[1-9][0-9]?|100)%$`)
	colorReference     = regexp.MustCompile(`^var\(--theme-[a-z][a-z0-9]*(-[a-z0-9]+)*\)$`)
	colorReferences    = regexp.MustCompile(`var\(--theme-([a-z][a-z0-9]*(?:-[a-z0-9]+)*)\)`)
)

// genericFamilies are the CSS generic font families a font token may name.
var genericFamilies = map[string]bool{
	"serif": true, "sans-serif": true, "monospace": true, "cursive": true, "fantasy": true, "system-ui": true,
	"ui-serif": true, "ui-sans-serif": true, "ui-monospace": true, "ui-rounded": true, "math": true, "emoji": true,
}

// validTokenKey accepts lowercase words joined by single hyphens, the form
// of a CSS custom property suffix such as --theme-accent-dark.
func validTokenKey(key string) bool {
	return len(key) <= 64 && tokenKeyPattern.MatchString(key)
}

// validTokenValue reports whether value is the canonical form of a value
// of the token's type. Canonical values keep one release digest per design.
func validTokenValue(token Token, value string) bool {
	if len(value) > maxTokenValue {
		return false
	}
	switch token.Type {
	case TokenColor:
		return visualColor.MatchString(value)
	case TokenLength:
		return tokenLengthPattern.MatchString(value)
	case TokenFont:
		return validFontStack(value)
	case TokenChoice:
		return slices.Contains(token.Options, value)
	case TokenGradient:
		return validGradient(value)
	}
	return false
}

// validGradient accepts the canonical form of a gradient:
// linear-gradient(<0-360>deg, <stop>, <stop>...) or
// radial-gradient(circle|ellipse, <stop>, <stop>...) with two to eight stops,
// each a colour optionally followed by a whole percentage. Only ", " and the
// space before a percentage separate the parts, so no value can leave the
// declaration it is written into.
func validGradient(value string) bool {
	kind, inner, ok := strings.Cut(value, "(")
	if !ok || !strings.HasSuffix(inner, ")") {
		return false
	}
	first, stops, ok := strings.Cut(strings.TrimSuffix(inner, ")"), ", ")
	switch {
	case !ok:
		return false
	case kind == "linear-gradient":
		if degrees, err := strconv.Atoi(strings.TrimSuffix(first, "deg")); err != nil || !gradientAngle.MatchString(first) || degrees > 360 {
			return false
		}
	case kind == "radial-gradient":
		if first != "circle" && first != "ellipse" {
			return false
		}
	default:
		return false
	}
	parts := strings.Split(stops, ", ")
	if len(parts) < 2 || len(parts) > 8 {
		return false
	}
	for _, part := range parts {
		color, position, positioned := strings.Cut(part, " ")
		if !visualColor.MatchString(color) && color != "transparent" && !colorReference.MatchString(color) ||
			positioned && !gradientStop.MatchString(position) {
			return false
		}
	}
	return true
}

// gradientColors lists the colour tokens a valid gradient value refers to.
func gradientColors(value string) []string {
	var keys []string
	for _, match := range colorReferences.FindAllStringSubmatch(value, -1) {
		keys = append(keys, match[1])
	}
	return keys
}

// resolveGradient replaces a gradient's colour token references with their
// values, for the desk, which does not load the theme's stylesheet.
func resolveGradient(value string, tokens map[string]Token) string {
	return colorReferences.ReplaceAllStringFunc(value, func(reference string) string {
		return tokens[colorReferences.FindStringSubmatch(reference)[1]].Value
	})
}

// validFontStack accepts a comma-separated list of family names written as
// ", "-separated quoted names, unquoted names or generic families. Quotes,
// commas and spaces are the only punctuation, so no value can leave the
// CSS declaration it is written into.
func validFontStack(value string) bool {
	if value == "" {
		return false
	}
	for family := range strings.SplitSeq(value, ", ") {
		switch {
		case genericFamilies[family]:
		case len(family) >= 3 && family[0] == '"' && family[len(family)-1] == '"':
			name := family[1 : len(family)-1]
			if strings.TrimSpace(name) != name || strings.Contains(name, "  ") || strings.IndexFunc(name, func(r rune) bool {
				return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ' && r != '-'
			}) >= 0 {
				return false
			}
		case unquotedFamily.MatchString(family):
		default:
			return false
		}
	}
	return true
}

// NormalizeTokenValue returns the canonical form of a value typed in the
// desk: lowercase colors and single ", " separators between font families.
func NormalizeTokenValue(token Token, value string) string {
	value = strings.TrimSpace(value)
	switch token.Type {
	case TokenColor:
		return strings.ToLower(value)
	case TokenFont:
		parts := strings.Split(value, ",")
		for i, part := range parts {
			parts[i] = strings.Join(strings.Fields(part), " ")
		}
		return strings.Join(parts, ", ")
	}
	return value
}

// validOwnTokens checks the declarations of one manifest before its parent
// is known: keys, labels and value sizes. mergeTokens checks the rest.
func validOwnTokens(tokens map[string]Token) error {
	if len(tokens) > maxTokens {
		return fmt.Errorf("%w: a theme declares at most %d tokens", ErrInvalidTokens, maxTokens)
	}
	for key, token := range tokens {
		if !validTokenKey(key) {
			return fmt.Errorf("%w: invalid token key %q", ErrInvalidTokens, key)
		}
		if token.Label != "" && !plainText(token.Label, maxThemeNameLength) {
			return fmt.Errorf("%w: invalid label for token %q", ErrInvalidTokens, key)
		}
		if len(token.Options) > maxChoiceOptions {
			return fmt.Errorf("%w: token %q lists more than %d options", ErrInvalidTokens, key, maxChoiceOptions)
		}
	}
	return nil
}

// mergeTokens overlays a release's own declarations on its parent's merged
// tokens. A new token declares its type, label and value (and its options
// for a choice); an inherited one may replace only its label and value.
func mergeTokens(inherited, own map[string]Token) (map[string]Token, error) {
	merged := maps.Clone(inherited)
	if merged == nil {
		merged = make(map[string]Token, len(own))
	}
	for _, key := range slices.Sorted(maps.Keys(own)) {
		token := own[key]
		if parent, ok := inherited[key]; ok {
			if (token.Type != "" && token.Type != parent.Type) || (token.Options != nil && !slices.Equal(token.Options, parent.Options)) {
				return nil, fmt.Errorf("%w: a child keeps the type and options of token %q", ErrInvalidTokens, key)
			}
			if token.Label != "" {
				parent.Label = token.Label
			}
			if token.Value != "" {
				parent.Value = token.Value
			}
			token = parent
		} else {
			if token.Label == "" || token.Value == "" {
				return nil, fmt.Errorf("%w: token %q needs a type, a label and a value", ErrInvalidTokens, key)
			}
			switch token.Type {
			case TokenColor, TokenLength, TokenFont, TokenGradient:
				if token.Options != nil {
					return nil, fmt.Errorf("%w: only a choice token lists options", ErrInvalidTokens)
				}
			case TokenChoice:
				if len(token.Options) < 2 {
					return nil, fmt.Errorf("%w: choice token %q needs at least two options", ErrInvalidTokens, key)
				}
				for i, option := range token.Options {
					if len(option) > 64 || !tokenOptionPattern.MatchString(option) || slices.Contains(token.Options[:i], option) {
						return nil, fmt.Errorf("%w: choice token %q has an invalid or repeated option", ErrInvalidTokens, key)
					}
				}
			default:
				return nil, fmt.Errorf("%w: token %q has an unsupported type", ErrInvalidTokens, key)
			}
		}
		if !validTokenValue(token, token.Value) {
			return nil, fmt.Errorf("%w: token %q needs a canonical %s value", ErrInvalidTokens, key, token.Type)
		}
		merged[key] = token
	}
	if len(merged) > maxTokens {
		return nil, fmt.Errorf("%w: a theme chain declares at most %d tokens", ErrInvalidTokens, maxTokens)
	}
	for _, key := range slices.Sorted(maps.Keys(merged)) {
		if merged[key].Type != TokenGradient {
			continue
		}
		for _, color := range gradientColors(merged[key].Value) {
			if merged[color].Type != TokenColor {
				return nil, fmt.Errorf("%w: gradient token %q refers to %q, which is not a colour token", ErrInvalidTokens, key, color)
			}
		}
	}
	if len(merged) == 0 {
		return nil, nil
	}
	return merged, nil
}

// TokensCSS writes merged tokens as custom properties on :root, one
// --theme-<key> declaration per token in key order. A design scale adds the
// rules of its class names after them (see designCSS).
func TokensCSS(tokens map[string]Token, design *rendering.DesignScale) []byte {
	var css strings.Builder
	css.WriteString("/* Generated by Pressprout from the theme's design tokens. */\n:root {\n")
	for _, key := range slices.Sorted(maps.Keys(tokens)) {
		fmt.Fprintf(&css, "  --theme-%s: %s;\n", key, tokens[key].Value)
	}
	css.WriteString("}\n")
	designCSS(&css, design)
	return []byte(css.String())
}
