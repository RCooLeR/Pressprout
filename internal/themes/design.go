package themes

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	article "pressprout/internal/content"
	"pressprout/internal/rendering"
)

// ErrInvalidDesign reports a design scale the host refuses.
var ErrInvalidDesign = errors.New("invalid theme design scale")

const (
	maxDesignLayouts  = 128
	maxDesignElements = 32
	maxPaletteColors  = 48
)

var (
	breakpointPattern = regexp.MustCompile(`^[0-9]{1,4}(\.[0-9]{1,3})?(px|rem|em)$`)
	layoutKeyPattern  = regexp.MustCompile(`^([a-z][a-z0-9_-]{0,63}|\*)$`)
)

func designErr(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalidDesign}, args...)...)
}

func validStepTokens(name string, scale map[string]string, steps []string, allowNone bool) error {
	for step, token := range scale {
		if !slices.Contains(steps, step) || (step == "none" && !allowNone) {
			return designErr("%s step %q is not one of %s", name, step, strings.Join(steps, ", "))
		}
		if !validTokenKey(token) {
			return designErr("%s step %q names an invalid token key", name, step)
		}
	}
	return nil
}

func validDesignTarget(name string, target rendering.DesignTarget, block bool) error {
	if len(target.Supports) == 0 {
		return designErr("%s supports nothing", name)
	}
	for i, support := range target.Supports {
		if !slices.Contains(rendering.DesignSupports, support) || slices.Contains(target.Supports[:i], support) || (block && support == "elements") {
			return designErr("%s lists an unknown, repeated or unsupported setting %q", name, support)
		}
	}
	if len(target.Elements) > maxDesignElements {
		return designErr("%s names more than %d elements", name, maxDesignElements)
	}
	for i, element := range target.Elements {
		if !validTokenKey(element.Key) || !plainText(element.Label, maxThemeNameLength) ||
			slices.ContainsFunc(target.Elements[:i], func(other rendering.DesignElement) bool { return other.Key == element.Key }) {
			return designErr("%s has an invalid or repeated element %q", name, element.Key)
		}
	}
	if (len(target.Elements) > 0) != slices.Contains(target.Supports, "elements") {
		return designErr("%s names elements exactly when it supports elements", name)
	}
	return nil
}

// validOwnDesign checks one manifest's scale before its tokens are merged.
func validOwnDesign(design *rendering.DesignScale) error {
	if design == nil {
		return nil
	}
	if design.Breakpoint != "" && !breakpointPattern.MatchString(design.Breakpoint) {
		return designErr("breakpoint must be a length in px, rem or em")
	}
	if len(design.Palette) > maxPaletteColors {
		return designErr("a palette holds at most %d colours", maxPaletteColors)
	}
	for i, key := range design.Palette {
		if !validTokenKey(key) || slices.Contains(design.Palette[:i], key) {
			return designErr("palette entry %q is invalid or repeated", key)
		}
	}
	if err := validStepTokens("font size", design.FontSizes, article.FontSizeSteps, false); err != nil {
		return err
	}
	if err := validStepTokens("spacing", design.Spacing, article.SpacingSteps, false); err != nil {
		return err
	}
	for width, token := range design.Widths {
		if !slices.Contains(article.DesignWidths, width) || (width == "full") != (token == "") || (token != "" && !validTokenKey(token)) {
			return designErr("width %q must be content or wide with a token, or full without one", width)
		}
	}
	for i, weight := range design.FontWeights {
		if weight < 100 || weight > 900 || weight%100 != 0 || slices.Contains(design.FontWeights[:i], weight) {
			return designErr("font weights are distinct hundreds from 100 to 900")
		}
	}
	if design.Blocks == nil && len(design.Layouts) == 0 && len(design.Repeaters) == 0 {
		return designErr("the scale applies to blocks, layouts, repeaters or a mix")
	}
	if design.Blocks != nil {
		if err := validDesignTarget("blocks", *design.Blocks, true); err != nil {
			return err
		}
	}
	for _, group := range []struct {
		name    string
		targets map[string]rendering.DesignTarget
	}{{"layout", design.Layouts}, {"repeater", design.Repeaters}} {
		if len(group.targets) > maxDesignLayouts {
			return designErr("at most %d %ss", maxDesignLayouts, group.name)
		}
		for key, target := range group.targets {
			if !layoutKeyPattern.MatchString(key) {
				return designErr("invalid %s key %q", group.name, key)
			}
			if err := validDesignTarget(group.name+" "+key, target, false); err != nil {
				return err
			}
		}
	}
	return nil
}

// mergeDesign returns a release's scale: its own, else its parent's. Each
// colour must be a colour token and each size, step and width a length token
// of the merged tokens.
func mergeDesign(inherited, own *rendering.DesignScale, tokens map[string]Token) (*rendering.DesignScale, error) {
	design := inherited
	if own != nil {
		design = own
	}
	if design == nil {
		return nil, nil
	}
	tokenOf := func(kind, key, want string) error {
		if token, ok := tokens[key]; !ok || token.Type != want {
			return designErr("%s names %q, which is not a %s token", kind, key, want)
		}
		return nil
	}
	for _, key := range design.Palette {
		if err := tokenOf("palette", key, TokenColor); err != nil {
			return nil, err
		}
	}
	for _, scale := range []map[string]string{design.FontSizes, design.Spacing, design.Widths} {
		for _, key := range scale {
			if key == "" {
				continue
			}
			if err := tokenOf("design", key, TokenLength); err != nil {
				return nil, err
			}
		}
	}
	return design, nil
}

// designPalette lists the palette with the labels and values of its tokens.
func designPalette(design *rendering.DesignScale, tokens map[string]Token) []rendering.PaletteColor {
	if design == nil {
		return nil
	}
	palette := make([]rendering.PaletteColor, 0, len(design.Palette))
	for _, key := range design.Palette {
		palette = append(palette, rendering.PaletteColor{Key: key, Label: tokens[key].Label, Value: tokens[key].Value})
	}
	return palette
}

// designCSS appends the rules for a scale's class names. Every rule is
// !important: it carries an editor's choice for one element over the theme's
// general styles. Phone overrides follow inside a media query below the
// breakpoint, so they win over the general value.
func designCSS(css *strings.Builder, design *rendering.DesignScale) {
	if design == nil {
		return
	}
	for _, key := range design.Palette {
		fmt.Fprintf(css, ".pp-bg-%s { background-color: var(--theme-%s) !important; }\n", key, key)
		fmt.Fprintf(css, ".pp-color-%s { color: var(--theme-%s) !important; }\n", key, key)
	}
	sizes := func(prefix string) {
		for _, step := range article.FontSizeSteps {
			if token, ok := design.FontSizes[step]; ok {
				fmt.Fprintf(css, ".%ssize-%s { font-size: var(--theme-%s) !important; }\n", prefix, step, token)
			}
		}
	}
	sizes("pp-")
	for _, weight := range slices.Sorted(slices.Values(design.FontWeights)) {
		fmt.Fprintf(css, ".pp-weight-%d { font-weight: %d !important; }\n", weight, weight)
	}
	spacing := func(prefix string) {
		for _, step := range article.SpacingSteps {
			value := "0"
			if step != "none" {
				token, ok := design.Spacing[step]
				if !ok {
					continue
				}
				value = "var(--theme-" + token + ")"
			}
			for _, side := range []struct{ class, property string }{{"pt", "padding-top"}, {"pr", "padding-right"}, {"pb", "padding-bottom"},
				{"pl", "padding-left"}, {"mt", "margin-top"}, {"mb", "margin-bottom"}} {
				fmt.Fprintf(css, ".%s%s-%s { %s: %s !important; }\n", prefix, side.class, step, side.property, value)
			}
		}
	}
	spacing("pp-")
	for _, width := range article.DesignWidths {
		token, ok := design.Widths[width]
		switch {
		case !ok:
		case width == "full":
			fmt.Fprintf(css, ".pp-width-full { max-width: none !important; }\n")
		default:
			fmt.Fprintf(css, ".pp-width-%s { max-width: var(--theme-%s) !important; margin-inline: auto !important; }\n", width, token)
		}
	}
	aligns := func(prefix string) {
		for _, align := range article.TextAligns {
			fmt.Fprintf(css, ".%stext-%s { text-align: %s !important; }\n", prefix, align, align)
		}
	}
	aligns("pp-")
	for _, align := range article.VerticalAligns {
		fmt.Fprintf(css, ".pp-items-%s { align-items: %s !important; }\n", align, align)
	}
	if design.Breakpoint != "" {
		fmt.Fprintf(css, "@media not all and (min-width: %s) {\n", design.Breakpoint)
		sizes("pp-m-")
		spacing("pp-m-")
		aligns("pp-m-")
		css.WriteString("}\n")
	}
}
