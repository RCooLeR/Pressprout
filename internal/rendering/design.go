package rendering

import (
	"maps"
	"slices"
	"strconv"

	article "pressprout/internal/content"
)

// Design settings a target can support, in the order the desk shows them.
var DesignSupports = []string{"background", "text", "elements", "padding", "margin", "width", "align", "anchor"}

// DesignScale is a theme's design options as theme.json declares them under
// "design". Colours, sizes, spacing and widths name the theme's tokens.
type DesignScale struct {
	// Breakpoint is a length such as "62rem": settings for phones apply
	// below it. Without one, editors set one value for every screen.
	Breakpoint string `json:"breakpoint,omitempty"`
	// Palette lists colour tokens editors may choose, in display order.
	Palette []string `json:"palette,omitempty"`
	// FontSizes, Spacing and Widths map steps to length tokens; the "full"
	// width has no token.
	FontSizes   map[string]string `json:"font_sizes,omitempty"`
	FontWeights []int             `json:"font_weights,omitempty"`
	Spacing     map[string]string `json:"spacing,omitempty"`
	Widths      map[string]string `json:"widths,omitempty"`
	// Blocks, Layouts and Repeaters say which settings each target supports:
	// a flexible layout by its key, a repeater by its field key; "*" applies
	// to the layouts or repeaters not listed by key.
	Blocks    *DesignTarget           `json:"blocks,omitempty"`
	Layouts   map[string]DesignTarget `json:"layouts,omitempty"`
	Repeaters map[string]DesignTarget `json:"repeaters,omitempty"`
}

// DesignTarget is what one block kind or flexible layout supports, and the
// elements inside it whose text editors can colour and size.
type DesignTarget struct {
	Supports []string        `json:"supports"`
	Elements []DesignElement `json:"elements,omitempty"`
}

// DesignElement names a styleable element of a layout, such as the title.
type DesignElement struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// PaletteColor is a palette entry with its token's label and value.
type PaletteColor struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// DesignCatalog is what the desk needs to offer the theme's design settings.
type DesignCatalog struct {
	Palette     []PaletteColor          `json:"palette,omitempty"`
	FontSizes   []string                `json:"font_sizes,omitempty"`
	FontWeights []int                   `json:"font_weights,omitempty"`
	Spacing     []string                `json:"spacing,omitempty"`
	Widths      []string                `json:"widths,omitempty"`
	Responsive  bool                    `json:"responsive,omitempty"`
	Blocks      *DesignTarget           `json:"blocks,omitempty"`
	Layouts     map[string]DesignTarget `json:"layouts,omitempty"`
	Repeaters   map[string]DesignTarget `json:"repeaters,omitempty"`
}

type designTarget struct {
	supports map[string]bool
	elements map[string]bool
}

// designRules is a theme's scale prepared for resolving settings.
type designRules struct {
	catalog                       DesignCatalog
	palette, sizes, spacing, wide map[string]bool
	weights                       map[int]bool
	blocks                        *designTarget
	layouts, repeaters            map[string]designTarget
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
	return designTarget{supports: set(target.Supports), elements: set(keys)}
}

// steps lists the declared steps of a scale in their fixed order.
func steps(order []string, declared map[string]string) []string {
	return slices.DeleteFunc(slices.Clone(order), func(step string) bool { _, ok := declared[step]; return !ok })
}

// newDesignRules prepares a validated scale; nil without one.
func newDesignRules(scale *DesignScale, palette []PaletteColor) *designRules {
	if scale == nil {
		return nil
	}
	rules := &designRules{
		catalog: DesignCatalog{Palette: slices.Clone(palette), FontSizes: steps(article.FontSizeSteps, scale.FontSizes),
			FontWeights: slices.Sorted(slices.Values(scale.FontWeights)), Spacing: steps(article.SpacingSteps, scale.Spacing),
			Widths: steps(article.DesignWidths, scale.Widths), Responsive: scale.Breakpoint != "", Blocks: scale.Blocks,
			Layouts: maps.Clone(scale.Layouts), Repeaters: maps.Clone(scale.Repeaters)},
		palette: set(scale.Palette), sizes: set(steps(article.FontSizeSteps, scale.FontSizes)),
		spacing: set(append([]string{"none"}, steps(article.SpacingSteps, scale.Spacing)...)),
		wide:    set(steps(article.DesignWidths, scale.Widths)), weights: make(map[int]bool), layouts: make(map[string]designTarget), repeaters: make(map[string]designTarget),
	}
	for _, weight := range scale.FontWeights {
		rules.weights[weight] = true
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
// a theme without a design scale.
func (r *Renderer) DesignCatalog() *DesignCatalog {
	if r.design == nil {
		return nil
	}
	catalog := r.design.catalog
	return &catalog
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

// resolveDesign turns stored settings into class names, keeping only what
// the theme offers and the target supports. kind is "" for a block, else
// article.DesignLayout with a flexible row's layout key or
// article.DesignRepeater with a repeater's field key.
func (r *Renderer) resolveDesign(d article.Design, kind, key string) article.DesignView {
	target := r.designTarget(kind, key)
	if target == nil {
		return article.DesignView{}
	}
	rules, supports, mobile := r.design, target.supports, d.Mobile
	if !rules.catalog.Responsive {
		mobile = nil
	}
	var classes []string
	add := func(class string) { classes = append(classes, class) }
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
	if supports["background"] && d.Background != nil && rules.palette[d.Background.Color] {
		add("pp-bg-" + d.Background.Color)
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
	return article.NewDesignView(joinClasses(classes), anchor, elements)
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
