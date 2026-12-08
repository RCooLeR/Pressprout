package themes

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	article "github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

// ErrInvalidDesign reports a design scale the host refuses.
var ErrInvalidDesign = errors.New("invalid theme design scale")

const (
	maxDesignLayouts     = 128
	maxDesignElements    = 32
	maxPaletteColors     = 48
	maxDesignGradients   = 24
	maxDesignPresets     = 32
	maxTargetPresets     = 16
	maxDesignDescription = 200
	// maxLayoutPreviewBytes bounds one layout preview image: the renderer
	// keeps every preview in memory to serve the desk.
	maxLayoutPreviewBytes = 256 << 10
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

// validDesignTarget checks one target. kind is "blocks", "layout" or
// "repeater": blocks take no elements and no image, and only a layout has a
// description and a preview, which may stand without any supported setting.
func validDesignTarget(name string, target rendering.DesignTarget, kind string, presets map[string]rendering.DesignPreset) error {
	presented := target.Description != "" || target.Preview != ""
	if len(target.Supports) == 0 && !(kind == "layout" && presented) {
		return designErr("%s supports nothing", name)
	}
	for i, support := range target.Supports {
		if !slices.Contains(rendering.DesignSupports, support) || slices.Contains(target.Supports[:i], support) ||
			(kind == "blocks" && (support == "elements" || support == "image")) {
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
	if len(target.Presets) > maxTargetPresets {
		return designErr("%s offers more than %d presets", name, maxTargetPresets)
	}
	for i, key := range target.Presets {
		if _, ok := presets[key]; !ok || slices.Contains(target.Presets[:i], key) {
			return designErr("%s offers an undeclared or repeated preset %q", name, key)
		}
	}
	if presented && kind != "layout" {
		return designErr("%s: only a layout has a description and a preview", name)
	}
	if target.Description != "" && !plainText(target.Description, maxDesignDescription) {
		return designErr("%s has an invalid description", name)
	}
	if target.Preview != "" && !portableName(target.Preview) {
		return designErr("%s names an invalid preview asset", name)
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
	if len(design.Gradients) > maxDesignGradients {
		return designErr("a scale offers at most %d gradients", maxDesignGradients)
	}
	for i, key := range design.Gradients {
		if !validTokenKey(key) || slices.Contains(design.Gradients[:i], key) {
			return designErr("gradient entry %q is invalid or repeated", key)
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
	if len(design.Presets) > maxDesignPresets {
		return designErr("a scale declares at most %d presets", maxDesignPresets)
	}
	for _, key := range slices.Sorted(maps.Keys(design.Presets)) {
		preset := design.Presets[key]
		if !validTokenKey(key) || !plainText(preset.Label, maxThemeNameLength) ||
			(preset.Description != "" && !plainText(preset.Description, maxDesignDescription)) {
			return designErr("preset %q needs a valid key, a label and at most a short description", key)
		}
		if err := article.ValidatePreset(preset.Design); err != nil {
			return designErr("preset %q: %v", key, err)
		}
	}
	if design.Blocks == nil && len(design.Layouts) == 0 && len(design.Repeaters) == 0 {
		return designErr("the scale applies to blocks, layouts, repeaters or a mix")
	}
	if design.Blocks != nil {
		if err := validDesignTarget("blocks", *design.Blocks, "blocks", design.Presets); err != nil {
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
		for _, key := range slices.Sorted(maps.Keys(group.targets)) {
			if !layoutKeyPattern.MatchString(key) {
				return designErr("invalid %s key %q", group.name, key)
			}
			if err := validDesignTarget(group.name+" "+key, group.targets[key], group.name, design.Presets); err != nil {
				return err
			}
		}
	}
	return nil
}

// presetFits checks that a preset uses only what its scale offers.
func presetFits(design *rendering.DesignScale, key string, preset article.Design) error {
	palette, gradients := set(design.Palette), set(design.Gradients)
	misfit := func(what, value string) error {
		return designErr("preset %q uses %s %q, which the scale does not offer", key, what, value)
	}
	color := func(value string) error {
		if value != "" && !palette[value] {
			return misfit("colour", value)
		}
		return nil
	}
	text := func(style *article.TextStyle) error {
		if style == nil {
			return nil
		}
		if _, ok := design.FontSizes[style.Size]; style.Size != "" && !ok {
			return misfit("font size", style.Size)
		}
		if style.Weight != 0 && !slices.Contains(design.FontWeights, style.Weight) {
			return misfit("font weight", fmt.Sprint(style.Weight))
		}
		return color(style.Color)
	}
	sides := func(s *article.Sides) error {
		if s == nil {
			return nil
		}
		for _, step := range []string{s.Top, s.Right, s.Bottom, s.Left} {
			if _, ok := design.Spacing[step]; step != "" && step != "none" && !ok {
				return misfit("spacing step", step)
			}
		}
		return nil
	}
	if background := preset.Background; background != nil {
		if err := color(background.Color); err != nil {
			return err
		}
		if background.Gradient != "" && !gradients[background.Gradient] {
			return misfit("gradient", background.Gradient)
		}
	}
	if _, ok := design.Widths[preset.Width]; preset.Width != "" && !ok {
		return misfit("width", preset.Width)
	}
	var overrides article.DesignOverrides
	if preset.Mobile != nil {
		overrides = *preset.Mobile
	}
	for _, style := range []*article.TextStyle{preset.Text, overrides.Text} {
		if err := text(style); err != nil {
			return err
		}
	}
	for _, elements := range []map[string]article.TextStyle{preset.Elements, overrides.Elements} {
		for _, style := range elements {
			if err := text(&style); err != nil {
				return err
			}
		}
	}
	for _, spacing := range []*article.Sides{preset.Padding, preset.Margin, overrides.Padding, overrides.Margin} {
		if err := sides(spacing); err != nil {
			return err
		}
	}
	return nil
}

func set(values []string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[value] = true
	}
	return result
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
	for _, key := range design.Gradients {
		if err := tokenOf("gradients", key, TokenGradient); err != nil {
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
	for _, key := range slices.Sorted(maps.Keys(design.Presets)) {
		if err := presetFits(design, key, design.Presets[key].Design); err != nil {
			return nil, err
		}
	}
	return design, nil
}

// layoutPreviews reads the preview image of each layout a manifest's own
// scale presents: an image asset the manifest declares.
func layoutPreviews(design *rendering.DesignScale, assets map[string]string, files map[string][]byte) (map[string]rendering.LayoutPreview, error) {
	if design == nil {
		return nil, nil
	}
	var previews map[string]rendering.LayoutPreview
	for _, key := range slices.Sorted(maps.Keys(design.Layouts)) {
		name := design.Layouts[key].Preview
		if name == "" {
			continue
		}
		file, declared := assets[name]
		contentType := assetTypes[strings.ToLower(path.Ext(file))]
		if !declared || !strings.HasPrefix(contentType, "image/") || contentType == "image/x-icon" {
			return nil, designErr("layout %s names preview %q, which is not an image asset of this release", key, name)
		}
		if len(files[file]) > maxLayoutPreviewBytes {
			return nil, designErr("layout %s preview %q is larger than %d KiB", key, name, maxLayoutPreviewBytes>>10)
		}
		if previews == nil {
			previews = make(map[string]rendering.LayoutPreview)
		}
		previews[key] = rendering.LayoutPreview{Data: files[file], ContentType: contentType}
	}
	return previews, nil
}

// designGradients lists the scale's gradients with their labels and values,
// colour references resolved for the desk.
func designGradients(design *rendering.DesignScale, tokens map[string]Token) []rendering.GradientChoice {
	if design == nil {
		return nil
	}
	gradients := make([]rendering.GradientChoice, 0, len(design.Gradients))
	for _, key := range design.Gradients {
		gradients = append(gradients, rendering.GradientChoice{Key: key, Label: tokens[key].Label, Value: resolveGradient(tokens[key].Value, tokens)})
	}
	return gradients
}

// backgroundPositions are the CSS object positions of the background
// image anchors; the centre is the default.
var backgroundPositions = map[string]string{
	"top-left": "left top", "top": "center top", "top-right": "right top", "left": "left center", "right": "right center",
	"bottom-left": "left bottom", "bottom": "center bottom", "bottom-right": "right bottom",
}

// supportsImage reports whether any layout or repeater offers background images.
func supportsImage(design *rendering.DesignScale) bool {
	for _, targets := range []map[string]rendering.DesignTarget{design.Layouts, design.Repeaters} {
		for _, target := range targets {
			if slices.Contains(target.Supports, "image") {
				return true
			}
		}
	}
	return false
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
	for _, key := range design.Gradients {
		fmt.Fprintf(css, ".pp-gradient-%s { background-image: var(--theme-%s) !important; }\n", key, key)
	}
	if supportsImage(design) {
		// The image and its overlay fill the section behind its content, which
		// stays in the section's own stacking context.
		css.WriteString(".pp-has-bg { position: relative !important; isolation: isolate !important; }\n")
		css.WriteString(".pp-bg-image { position: absolute !important; inset: 0 !important; width: 100% !important; height: 100% !important; " +
			"max-width: none !important; margin: 0 !important; object-fit: cover !important; object-position: center !important; z-index: -2 !important; pointer-events: none !important; }\n")
		css.WriteString(".pp-fit-contain { object-fit: contain !important; }\n")
		for _, position := range article.BackgroundPositions {
			if value, ok := backgroundPositions[position]; ok {
				fmt.Fprintf(css, ".pp-pos-%s { object-position: %s !important; }\n", position, value)
			}
		}
		css.WriteString(".pp-bg-overlay { position: absolute !important; inset: 0 !important; z-index: -1 !important; pointer-events: none !important; }\n")
		for _, key := range design.Palette {
			fmt.Fprintf(css, ".pp-overlay-%s { background-color: var(--theme-%s) !important; }\n", key, key)
		}
		for _, opacity := range article.OverlayOpacities {
			fmt.Fprintf(css, ".pp-opacity-%d { opacity: %s !important; }\n", opacity, strconv.FormatFloat(float64(opacity)/100, 'f', -1, 64))
		}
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
