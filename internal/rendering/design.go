package rendering

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"maps"
	"slices"
	"strconv"

	"github.com/google/uuid"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

// Design settings a target can support, in the order the desk shows them.
// "image" is a background image with its overlay; blocks cannot take one.
var DesignSupports = []string{"background", "image", "text", "elements", "padding", "margin", "width", "align", "anchor"}

// DesignScale is a theme's design options as theme.json declares them under
// "design". Colours, gradients, sizes, spacing and widths name the theme's tokens.
type DesignScale struct {
	// Breakpoint is a length such as "62rem": settings for phones apply
	// below it. Without one, editors set one value for every screen.
	Breakpoint string `json:"breakpoint,omitempty"`
	// Palette lists colour tokens editors may choose, in display order.
	Palette []string `json:"palette,omitempty"`
	// Gradients lists gradient tokens editors may lay over a background
	// colour, in display order.
	Gradients []string `json:"gradients,omitempty"`
	// FontSizes, Spacing and Widths map steps to length tokens; the "full"
	// width has no token.
	FontSizes   map[string]string `json:"font_sizes,omitempty"`
	FontWeights []int             `json:"font_weights,omitempty"`
	Spacing     map[string]string `json:"spacing,omitempty"`
	Widths      map[string]string `json:"widths,omitempty"`
	// Presets are named settings a target offers when it lists their keys.
	// One click applies a preset; the editor's own settings go on top, and a
	// theme that changes a preset changes every section that uses it.
	Presets map[string]DesignPreset `json:"presets,omitempty"`
	// Blocks, Layouts and Repeaters say which settings each target supports:
	// a flexible layout by its key, a repeater by its field key; "*" applies
	// to the layouts or repeaters not listed by key.
	Blocks    *DesignTarget           `json:"blocks,omitempty"`
	Layouts   map[string]DesignTarget `json:"layouts,omitempty"`
	Repeaters map[string]DesignTarget `json:"repeaters,omitempty"`
}

// DesignTarget is what one block kind, flexible layout or repeater supports,
// the elements inside it whose text editors can colour and size, and the
// presets it offers. Description and Preview present a flexible layout in
// the desk's module picker: one sentence and the name of an image asset.
type DesignTarget struct {
	Supports    []string        `json:"supports"`
	Elements    []DesignElement `json:"elements,omitempty"`
	Presets     []string        `json:"presets,omitempty"`
	Description string          `json:"description,omitempty"`
	Preview     string          `json:"preview,omitempty"`
}

// DesignElement names a styleable element of a layout, such as the title.
type DesignElement struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// DesignPreset is a named set of design settings. It names no image and no
// anchor: those belong to one section.
type DesignPreset struct {
	Label       string         `json:"label"`
	Description string         `json:"description,omitempty"`
	Design      article.Design `json:"design"`
}

// PaletteColor is a palette entry with its token's label and value.
type PaletteColor struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// GradientChoice is a gradient token with its label and its CSS value, in
// which colour token references are replaced by their values for the desk.
type GradientChoice struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// LayoutPreview is the image a theme shows for a flexible layout in the
// desk's module picker. Version changes with the bytes.
type LayoutPreview struct {
	Data        []byte
	ContentType string
	Version     string
}

// DesignCatalog is what the desk needs to offer the theme's design settings.
type DesignCatalog struct {
	Palette     []PaletteColor          `json:"palette,omitempty"`
	Gradients   []GradientChoice        `json:"gradients,omitempty"`
	FontSizes   []string                `json:"font_sizes,omitempty"`
	FontWeights []int                   `json:"font_weights,omitempty"`
	Spacing     []string                `json:"spacing,omitempty"`
	Widths      []string                `json:"widths,omitempty"`
	Responsive  bool                    `json:"responsive,omitempty"`
	Presets     map[string]DesignPreset `json:"presets,omitempty"`
	Blocks      *DesignTarget           `json:"blocks,omitempty"`
	Layouts     map[string]DesignTarget `json:"layouts,omitempty"`
	Repeaters   map[string]DesignTarget `json:"repeaters,omitempty"`
}

type designTarget struct {
	supports, elements, presets map[string]bool
}

// designRules is a theme's scale prepared for resolving settings.
type designRules struct {
	catalog                                  DesignCatalog
	palette, gradients, sizes, spacing, wide map[string]bool
	weights                                  map[int]bool
	presets                                  map[string]article.Design
	previews                                 map[string]LayoutPreview
	blocks                                   *designTarget
	layouts, repeaters                       map[string]designTarget
}

func set(values []string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[value] = true
	}
	return result
}

func prepareTarget(target DesignTarget) designTarget {
	keys := make([]string, len(target.Elements))
	for i, element := range target.Elements {
		keys[i] = element.Key
	}
	return designTarget{supports: set(target.Supports), elements: set(keys), presets: set(target.Presets)}
}

// steps lists the declared steps of a scale in their fixed order.
func steps(order []string, declared map[string]string) []string {
	return slices.DeleteFunc(slices.Clone(order), func(step string) bool { _, ok := declared[step]; return !ok })
}

// newDesignRules prepares a validated scale; nil without one.
func newDesignRules(scale *DesignScale, palette []PaletteColor, gradients []GradientChoice, previews map[string]LayoutPreview) *designRules {
	if scale == nil {
		return nil
	}
	rules := &designRules{
		catalog: DesignCatalog{Palette: slices.Clone(palette), Gradients: slices.Clone(gradients), FontSizes: steps(article.FontSizeSteps, scale.FontSizes),
			FontWeights: slices.Sorted(slices.Values(scale.FontWeights)), Spacing: steps(article.SpacingSteps, scale.Spacing),
			Widths: steps(article.DesignWidths, scale.Widths), Responsive: scale.Breakpoint != "", Presets: maps.Clone(scale.Presets),
			Blocks: scale.Blocks, Layouts: maps.Clone(scale.Layouts), Repeaters: maps.Clone(scale.Repeaters)},
		palette: set(scale.Palette), gradients: set(scale.Gradients), sizes: set(steps(article.FontSizeSteps, scale.FontSizes)),
		spacing: set(append([]string{"none"}, steps(article.SpacingSteps, scale.Spacing)...)),
		wide:    set(steps(article.DesignWidths, scale.Widths)), weights: make(map[int]bool), presets: make(map[string]article.Design, len(scale.Presets)),
		previews: make(map[string]LayoutPreview, len(previews)), layouts: make(map[string]designTarget), repeaters: make(map[string]designTarget),
	}
	for _, weight := range scale.FontWeights {
		rules.weights[weight] = true
	}
	for key, preset := range scale.Presets {
		rules.presets[key] = preset.Design
	}
	for key, preview := range previews {
		if _, declared := scale.Layouts[key]; !declared || len(preview.Data) == 0 {
			continue
		}
		sum := sha256.Sum256(preview.Data)
		preview.Version = hex.EncodeToString(sum[:8])
		rules.previews[key] = preview
	}
	if scale.Blocks != nil {
		target := prepareTarget(*scale.Blocks)
		rules.blocks = &target
	}
	for key, target := range scale.Layouts {
		rules.layouts[key] = prepareTarget(target)
	}
	for key, target := range scale.Repeaters {
		rules.repeaters[key] = prepareTarget(target)
	}
	return rules
}

// DesignCatalog returns the theme's design options for the desk, or nil for
// a theme without a design scale. A layout's Preview is the name of its
// image asset; LayoutPreview serves the image.
func (r *Renderer) DesignCatalog() *DesignCatalog {
	if r.design == nil {
		return nil
	}
	catalog := r.design.catalog
	return &catalog
}

// LayoutPreview returns the image a flexible layout shows in the desk's
// module picker, if the theme ships one.
func (r *Renderer) LayoutPreview(key string) (LayoutPreview, bool) {
	if r.design == nil {
		return LayoutPreview{}, false
	}
	preview, ok := r.design.previews[key]
	return preview, ok
}

// designTarget finds what a target supports: blocks for kind "", else the
// flexible layout or repeater of key, or that kind's "*" entry.
func (r *Renderer) designTarget(kind, key string) *designTarget {
	if r.design == nil {
		return nil
	}
	targets := r.design.layouts
	switch kind {
	case "":
		return r.design.blocks
	case article.DesignRepeater:
		targets = r.design.repeaters
	}
	if target, ok := targets[key]; ok {
		return &target
	}
	if target, ok := targets["*"]; ok {
		return &target
	}
	return nil
}

// designResolver resolves settings for one page, whose revision may deliver
// the background images in images.
func (r *Renderer) designResolver(images map[uuid.UUID]article.BlockImage) func(article.Design, string, string) article.DesignView {
	return func(d article.Design, kind, key string) article.DesignView {
		return r.resolveDesign(d, kind, key, images)
	}
}

// resolveDesign turns stored settings into class names, keeping only what
// the theme offers and the target supports. kind is "" for a block, else
// article.DesignLayout with a flexible row's layout key or
// article.DesignRepeater with a repeater's field key. A preset the target
// offers applies under the editor's own settings.
func (r *Renderer) resolveDesign(d article.Design, kind, key string, images map[uuid.UUID]article.BlockImage) article.DesignView {
	target := r.designTarget(kind, key)
	if target == nil {
		return article.DesignView{}
	}
	rules, supports := r.design, target.supports
	var classes []string
	add := func(class string) { classes = append(classes, class) }
	if preset, ok := rules.presets[d.Preset]; ok && target.presets[d.Preset] {
		add("pp-preset-" + d.Preset)
		d = article.MergeDesign(preset, d)
	}
	mobile := d.Mobile
	if !rules.catalog.Responsive {
		mobile = nil
	}
	text := func(style article.TextStyle, small *article.TextStyle) []string {
		var names []string
		if rules.palette[style.Color] {
			names = append(names, "pp-color-"+style.Color)
		}
		if rules.sizes[style.Size] {
			names = append(names, "pp-size-"+style.Size)
		}
		if rules.weights[style.Weight] {
			names = append(names, "pp-weight-"+strconv.Itoa(style.Weight))
		}
		if small != nil && rules.sizes[small.Size] {
			names = append(names, "pp-m-size-"+small.Size)
		}
		return names
	}
	if supports["background"] && d.Background != nil {
		if rules.palette[d.Background.Color] {
			add("pp-bg-" + d.Background.Color)
		}
		if rules.gradients[d.Background.Gradient] {
			add("pp-gradient-" + d.Background.Gradient)
		}
	}
	var layers template.HTML
	var shown *article.BlockImage
	if supports["image"] && d.Background != nil && d.Background.Image != nil {
		if image, ok := images[d.Background.Image.VersionID]; ok {
			layers, shown = backgroundLayers(image, *d.Background.Image, rules.palette[d.Background.Image.Overlay]), &image
			add("pp-has-bg")
		}
	}
	if supports["text"] && d.Text != nil {
		var small *article.TextStyle
		if mobile != nil {
			small = mobile.Text
		}
		classes = append(classes, text(*d.Text, small)...)
	}
	sides := func(prefix string, s *article.Sides, margin bool) {
		if s == nil {
			return
		}
		for _, side := range []struct{ name, step string }{{"t", s.Top}, {"r", s.Right}, {"b", s.Bottom}, {"l", s.Left}} {
			if (margin && (side.name == "r" || side.name == "l")) || !rules.spacing[side.step] {
				continue
			}
			add(prefix + side.name + "-" + side.step)
		}
	}
	if supports["padding"] {
		sides("pp-p", d.Padding, false)
		if mobile != nil {
			sides("pp-m-p", mobile.Padding, false)
		}
	}
	if supports["margin"] {
		sides("pp-m", d.Margin, true)
		if mobile != nil {
			sides("pp-m-m", mobile.Margin, true)
		}
	}
	if supports["width"] && rules.wide[d.Width] {
		add("pp-width-" + d.Width)
	}
	if supports["align"] && d.Align != nil {
		if slices.Contains(article.TextAligns, d.Align.Text) {
			add("pp-text-" + d.Align.Text)
		}
		if slices.Contains(article.VerticalAligns, d.Align.Vertical) {
			add("pp-items-" + d.Align.Vertical)
		}
		if mobile != nil && mobile.Align != nil && slices.Contains(article.TextAligns, mobile.Align.Text) {
			add("pp-m-text-" + mobile.Align.Text)
		}
	}
	var elements map[string]string
	if supports["elements"] {
		for name, style := range d.Elements {
			if !target.elements[name] {
				continue
			}
			var small *article.TextStyle
			if mobile != nil {
				if override, ok := mobile.Elements[name]; ok {
					small = &override
				}
			}
			if names := text(style, small); len(names) != 0 {
				if elements == nil {
					elements = make(map[string]string)
				}
				elements[name] = joinClasses(names)
			}
		}
		if mobile != nil {
			for name, override := range mobile.Elements {
				if _, styled := d.Elements[name]; styled || !target.elements[name] || !rules.sizes[override.Size] {
					continue
				}
				if elements == nil {
					elements = make(map[string]string)
				}
				elements[name] = "pp-m-size-" + override.Size
			}
		}
	}
	anchor := ""
	if supports["anchor"] {
		anchor = d.Anchor
	}
	return article.NewDesignView(joinClasses(classes), anchor, elements).WithBackground(layers, shown)
}

// backgroundTemplate draws a background image as a decorative img behind the
// content, which works under a strict style policy and keeps srcset, and an
// overlay over it. The generated stylesheet places both layers.
var backgroundTemplate = template.Must(template.New("background").Parse(`<img class="pp-bg-image` +
	`{{if eq .Size "contain"}} pp-fit-contain{{end}}{{with .Position}} pp-pos-{{.}}{{end}}" src="{{.Image.URL}}"` +
	`{{with .Image.SrcSet}} srcset="{{.}}" sizes="100vw"{{end}} width="{{.Image.Width}}" height="{{.Image.Height}}" alt="" loading="lazy" decoding="async">` +
	`{{with .Overlay}}<span class="pp-bg-overlay pp-overlay-{{.}} pp-opacity-{{$.Opacity}}" aria-hidden="true"></span>{{end}}`))

func backgroundLayers(image article.BlockImage, settings article.BackgroundImage, overlay bool) template.HTML {
	data := struct {
		Image                   article.BlockImage
		Size, Position, Overlay string
		Opacity                 int
	}{Image: image, Size: settings.Size, Opacity: cmp.Or(settings.Opacity, 50)}
	if settings.Position != "center" {
		data.Position = settings.Position
	}
	if overlay {
		data.Overlay = settings.Overlay
	}
	var html bytes.Buffer
	if backgroundTemplate.Execute(&html, data) != nil {
		return ""
	}
	return template.HTML(html.String())
}

func joinClasses(names []string) string {
	result := ""
	for i, name := range names {
		if i > 0 {
			result += " "
		}
		result += name
	}
	return result
}

// listView is a list with the design of its block; nested lists have none.
type listView struct {
	List   *article.List
	Class  string
	Anchor string
}

func spacedList(list *article.List, design article.DesignView) listView {
	return listView{List: list, Class: design.Class(), Anchor: design.Anchor()}
}

func plainList(list *article.List) listView { return listView{List: list} }
