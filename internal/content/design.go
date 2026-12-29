package content

import (
	"bytes"
	"cmp"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"html/template"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// Steps and choices an editor's design settings may name. A theme maps the
// steps it offers to its tokens; the renderer drops anything it does not offer.
var (
	// SpacingSteps size padding and margin; "none" is zero and comes with any scale.
	SpacingSteps = []string{"none", "s", "m", "l", "xl"}
	// FontSizeSteps size text, smallest first.
	FontSizeSteps = []string{"xs", "s", "m", "l", "xl", "2xl", "3xl"}
	// DesignWidths are the widths a section or block can take.
	DesignWidths = []string{"content", "wide", "full"}
	// TextAligns and VerticalAligns place content.
	TextAligns     = []string{"start", "center", "end"}
	VerticalAligns = []string{"start", "center", "end", "stretch"}
	// BackgroundSizes fit a background image into its section: cover fills it
	// and may crop, contain shows the whole image.
	BackgroundSizes = []string{"cover", "contain"}
	// BackgroundPositions anchor a background image, row by row from the top left.
	BackgroundPositions = []string{"top-left", "top", "top-right", "left", "center", "right", "bottom-left", "bottom", "bottom-right"}
	// OverlayOpacities are the strengths of an overlay over a background image, in percent.
	OverlayOpacities = []int{10, 20, 30, 40, 50, 60, 70, 80, 90}
)

const (
	// maxDesignEntries bounds the body's design map: every block of a full
	// document and as many flexible rows.
	maxDesignEntries  = 2 * MaxConfigurableBlocks
	maxDesignElements = 32
)

var (
	designKey    = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	designAnchor = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
)

// Sides holds a spacing step per side. Margins use only Top and Bottom, so a
// theme's horizontal centering stays intact.
type Sides struct {
	Top    string `json:"top,omitempty"`
	Right  string `json:"right,omitempty"`
	Bottom string `json:"bottom,omitempty"`
	Left   string `json:"left,omitempty"`
}

// TextStyle is a colour from the theme palette, a font size step and a weight.
type TextStyle struct {
	Color  string `json:"color,omitempty"`
	Size   string `json:"size,omitempty"`
	Weight int    `json:"weight,omitempty"`
}

// Alignment places text (start, center, end) and content vertically.
type Alignment struct {
	Text     string `json:"text,omitempty"`
	Vertical string `json:"vertical,omitempty"`
}

// Background is what lies behind a section or block: a palette colour, a
// gradient token over it and an image from the media library over both.
type Background struct {
	Color    string           `json:"color,omitempty"`
	Gradient string           `json:"gradient,omitempty"`
	Image    *BackgroundImage `json:"image,omitempty"`
}

// BackgroundImage is an image version from the media library behind a
// section, how it fits and where it is anchored, and an optional overlay: a
// palette colour at an opacity, so text stays readable over the image. The
// page shows the image only once its revision may deliver it, as for an image
// block.
type BackgroundImage struct {
	VersionID uuid.UUID `json:"version_id"`
	Size      string    `json:"size,omitempty"`
	Position  string    `json:"position,omitempty"`
	Overlay   string    `json:"overlay,omitempty"`
	Opacity   int       `json:"opacity,omitempty"`
}

func (b *Background) valid() bool {
	if b == nil {
		return true
	}
	if !optional(b.Color, validDesignKey) || !optional(b.Gradient, validDesignKey) || (b.Color == "" && b.Gradient == "" && b.Image == nil) {
		return false
	}
	image := b.Image
	return image == nil || image.VersionID != uuid.Nil && optional(image.Size, oneOf(BackgroundSizes)) &&
		optional(image.Position, oneOf(BackgroundPositions)) && optional(image.Overlay, validDesignKey) &&
		(image.Opacity == 0 || image.Overlay != "" && slices.Contains(OverlayOpacities, image.Opacity))
}

// DesignOverrides are the values that differ below the theme's breakpoint:
// spacing, text sizes and text alignment.
type DesignOverrides struct {
	Padding  *Sides               `json:"padding,omitempty"`
	Margin   *Sides               `json:"margin,omitempty"`
	Text     *TextStyle           `json:"text,omitempty"`
	Elements map[string]TextStyle `json:"elements,omitempty"`
	Align    *Alignment           `json:"align,omitempty"`
}

// Design is an editor's design settings for one block or flexible row, as the
// body document stores them. Every value names a step or a theme token key,
// never a CSS value. Preset names one of the theme's presets: its settings
// apply under the editor's own.
type Design struct {
	Preset     string               `json:"preset,omitempty"`
	Background *Background          `json:"background,omitempty"`
	Text       *TextStyle           `json:"text,omitempty"`
	Elements   map[string]TextStyle `json:"elements,omitempty"`
	Padding    *Sides               `json:"padding,omitempty"`
	Margin     *Sides               `json:"margin,omitempty"`
	Width      string               `json:"width,omitempty"`
	Align      *Alignment           `json:"align,omitempty"`
	Anchor     string               `json:"anchor,omitempty"`
	Mobile     *DesignOverrides     `json:"mobile,omitempty"`
}

func validDesignKey(key string) bool { return len(key) <= 64 && designKey.MatchString(key) }

// ValidDesignAnchor reports whether a block design may use id as its anchor:
// a lowercase letter followed by up to 63 letters, digits or hyphens, and not
// a UUID.
func ValidDesignAnchor(id string) bool {
	if _, err := uuid.Parse(id); err == nil {
		return false
	}
	return designAnchor.MatchString(id)
}

func optional(value string, valid func(string) bool) bool { return value == "" || valid(value) }

func oneOf(values []string) func(string) bool {
	return func(value string) bool { return slices.Contains(values, value) }
}

func (s *Sides) valid(margin bool) bool {
	if s == nil {
		return true
	}
	step := oneOf(SpacingSteps)
	return optional(s.Top, step) && optional(s.Bottom, step) && optional(s.Right, step) && optional(s.Left, step) &&
		!(margin && (s.Right != "" || s.Left != "")) && *s != (Sides{})
}

func (t *TextStyle) valid(sizeOnly bool) bool {
	if t == nil {
		return true
	}
	return optional(t.Color, validDesignKey) && optional(t.Size, oneOf(FontSizeSteps)) &&
		(t.Weight == 0 || t.Weight >= 100 && t.Weight <= 900 && t.Weight%100 == 0) &&
		!(sizeOnly && (t.Color != "" || t.Weight != 0)) && *t != (TextStyle{})
}

func validElements(elements map[string]TextStyle, sizeOnly bool) bool {
	if len(elements) > maxDesignElements {
		return false
	}
	for key, style := range elements {
		if !validDesignKey(key) || !style.valid(sizeOnly) {
			return false
		}
	}
	return elements == nil || len(elements) > 0
}

func (a *Alignment) valid(textOnly bool) bool {
	if a == nil {
		return true
	}
	return optional(a.Text, oneOf(TextAligns)) && optional(a.Vertical, oneOf(VerticalAligns)) &&
		!(textOnly && a.Vertical != "") && *a != (Alignment{})
}

func (d Design) validate() error {
	if !optional(d.Preset, validDesignKey) {
		return fmt.Errorf("preset: expected a theme preset key")
	}
	if !d.Background.valid() {
		return fmt.Errorf("background: expected a palette colour, a gradient key or an image version; image size %s, position %s, overlay a palette colour at an opacity from 10 to 90 in steps of 10",
			strings.Join(BackgroundSizes, " or "), strings.Join(BackgroundPositions, ", "))
	}
	if !d.Text.valid(false) || !validElements(d.Elements, false) {
		return fmt.Errorf("text: expected palette colour keys, sizes from %s and weights 100 to 900", strings.Join(FontSizeSteps, ", "))
	}
	if !d.Padding.valid(false) || !d.Margin.valid(true) {
		return fmt.Errorf("padding and margin: expected steps from %s (margin only top and bottom)", strings.Join(SpacingSteps, ", "))
	}
	if !optional(d.Width, oneOf(DesignWidths)) || !d.Align.valid(false) {
		return fmt.Errorf("width and align: expected %s; text %s; vertical %s", strings.Join(DesignWidths, ", "),
			strings.Join(TextAligns, ", "), strings.Join(VerticalAligns, ", "))
	}
	if d.Anchor != "" && !ValidDesignAnchor(d.Anchor) {
		return fmt.Errorf("anchor: expected a lowercase letter followed by up to 63 letters, digits or hyphens")
	}
	if m := d.Mobile; m != nil {
		if !m.Padding.valid(false) || !m.Margin.valid(true) || !m.Text.valid(true) || !validElements(m.Elements, true) || !m.Align.valid(true) ||
			(m.Padding == nil && m.Margin == nil && m.Text == nil && m.Elements == nil && m.Align == nil) {
			return fmt.Errorf("mobile: expected spacing, text sizes or text alignment")
		}
	}
	if d.Preset == "" && d.Background == nil && d.Text == nil && d.Elements == nil && d.Padding == nil && d.Margin == nil && d.Width == "" &&
		d.Align == nil && d.Anchor == "" && d.Mobile == nil {
		return fmt.Errorf("expected at least one setting")
	}
	return nil
}

// ValidatePreset checks the settings of a theme's preset: valid settings
// that name no preset, anchor or image, which belong to one section.
func ValidatePreset(d Design) error {
	if d.Preset != "" || d.Anchor != "" || d.Background != nil && d.Background.Image != nil {
		return fmt.Errorf("a preset names no preset, anchor or image")
	}
	return d.validate()
}

// readDesign decodes the top-level "design" member of a block document: an
// object from block or row UUIDs to design settings. Keys are kept in their
// canonical lowercase form. An absent member is an empty map.
func readDesign(raw json.RawMessage) (map[string]Design, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	// JSON v2 refuses a repeated ID, which would make the settings ambiguous.
	var entries map[string]json.RawMessage
	if err := jsonv2.Unmarshal(raw, &entries); err != nil || entries == nil {
		return nil, fmt.Errorf("design: expected an object of block and row IDs")
	}
	if len(entries) > maxDesignEntries {
		return nil, fmt.Errorf("design: at most %d entries", maxDesignEntries)
	}
	design := make(map[string]Design, len(entries))
	anchors := make(map[string]string)
	for key, entry := range entries {
		id, err := uuid.Parse(key)
		if err != nil || id == uuid.Nil || len(key) != 36 {
			return nil, fmt.Errorf("design: %q is not a block or row ID", key)
		}
		var value Design
		if err := decodeObject(entry, &value); err != nil {
			return nil, fmt.Errorf("design.%s: unsupported settings", key)
		}
		if err := value.validate(); err != nil {
			return nil, fmt.Errorf("design.%s: %w", key, err)
		}
		canonical := id.String()
		if _, repeated := design[canonical]; repeated {
			return nil, fmt.Errorf("design: duplicate ID %s", canonical)
		}
		if other, taken := anchors[value.Anchor]; value.Anchor != "" && taken {
			return nil, fmt.Errorf("design.%s: anchor %q is already used by %s", canonical, value.Anchor, other)
		}
		if value.Anchor != "" {
			anchors[value.Anchor] = canonical
		}
		design[canonical] = value
	}
	return design, nil
}

// readDesignTolerant keeps the valid entries of a design map and drops the
// rest, so one malformed entry cannot take the others with it.
func readDesignTolerant(raw json.RawMessage) map[string]Design {
	if design, err := readDesign(raw); err == nil {
		return design
	}
	var entries map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &entries) != nil {
		return nil
	}
	design := make(map[string]Design, len(entries))
	for key, entry := range entries {
		id, err := uuid.Parse(key)
		var value Design
		if err != nil || id == uuid.Nil || len(key) != 36 || decodeObject(entry, &value) != nil || value.validate() != nil {
			continue
		}
		design[id.String()] = value
	}
	return design
}

// ReadDesign returns the design settings of a native block document by
// lowercase block or row ID, or nil for a document without valid settings.
func ReadDesign(body json.RawMessage) map[string]Design {
	var doc struct {
		Format string          `json:"format"`
		Design json.RawMessage `json:"design"`
	}
	if json.Unmarshal(body, &doc) != nil || doc.Format != documentFormat {
		return nil
	}
	design, _ := readDesign(doc.Design)
	return design
}

// DesignImages returns the background image version of each entry that has
// one, by block or row ID. A revision claims these versions like the images
// of its image blocks, so the same approval and delivery rules apply.
func DesignImages(design map[string]Design) map[string]uuid.UUID {
	var images map[string]uuid.UUID
	for id, settings := range design {
		if settings.Background == nil || settings.Background.Image == nil {
			continue
		}
		if images == nil {
			images = make(map[string]uuid.UUID)
		}
		images[id] = settings.Background.Image.VersionID
	}
	return images
}

// MapDesignImages rewrites the background image versions of a body's design
// member with mapImage, as moving content to another site does for image
// blocks. It reports whether the body changed; a body without a valid design
// member comes back as it was.
func MapDesignImages(body json.RawMessage, mapImage func(uuid.UUID) uuid.UUID) (json.RawMessage, bool, error) {
	mapped, changed, err := rewriteDesignImages(body, func(_ string, version uuid.UUID) (uuid.UUID, bool) { return mapImage(version), true })
	if changed == 0 {
		return body, false, err
	}
	return mapped, err == nil, err
}

// ReplaceDesignImage swaps the background image of one entry from before to
// after. It fails when that entry no longer shows before.
func ReplaceDesignImage(body json.RawMessage, id string, before, after uuid.UUID) (json.RawMessage, error) {
	replaced, changed, err := rewriteDesignImages(body, func(entry string, version uuid.UUID) (uuid.UUID, bool) {
		return after, entry == id && version == before
	})
	if err == nil && changed != 1 {
		err = fmt.Errorf("design.%s: the background image is no longer %s", id, before)
	}
	return replaced, err
}

// rewriteDesignImages replaces the image versions rewrite accepts and counts them.
func rewriteDesignImages(body json.RawMessage, rewrite func(id string, version uuid.UUID) (uuid.UUID, bool)) (json.RawMessage, int, error) {
	var doc map[string]json.RawMessage
	if json.Unmarshal(body, &doc) != nil {
		return nil, 0, fmt.Errorf("expected a block document")
	}
	design, err := readDesign(doc["design"])
	if err != nil {
		return nil, 0, err
	}
	changed := 0
	for _, id := range slices.Sorted(maps.Keys(design)) {
		settings := design[id]
		if settings.Background == nil || settings.Background.Image == nil {
			continue
		}
		next, ok := rewrite(id, settings.Background.Image.VersionID)
		if !ok {
			continue
		}
		background, image := *settings.Background, *settings.Background.Image
		image.VersionID = next
		background.Image = &image
		settings.Background = &background
		design[id] = settings
		changed++
	}
	if changed == 0 {
		return body, 0, nil
	}
	if doc["design"], err = json.Marshal(design); err != nil {
		return nil, 0, err
	}
	rewritten, err := json.Marshal(doc)
	return rewritten, changed, err
}

// MergeDesign returns over's settings on top of base's, value by value: a
// preset's settings under an editor's own. The anchor and the image are the
// editor's alone, so they come from over.
func MergeDesign(base, over Design) Design {
	pick := func(value, fallback string) string { return cmp.Or(value, fallback) }
	text := func(style, fallback *TextStyle) *TextStyle {
		if style == nil || fallback == nil {
			return cmp.Or(style, fallback)
		}
		return &TextStyle{Color: pick(style.Color, fallback.Color), Size: pick(style.Size, fallback.Size), Weight: cmp.Or(style.Weight, fallback.Weight)}
	}
	sides := func(value, fallback *Sides) *Sides {
		if value == nil || fallback == nil {
			return cmp.Or(value, fallback)
		}
		return &Sides{Top: pick(value.Top, fallback.Top), Right: pick(value.Right, fallback.Right),
			Bottom: pick(value.Bottom, fallback.Bottom), Left: pick(value.Left, fallback.Left)}
	}
	align := func(value, fallback *Alignment) *Alignment {
		if value == nil || fallback == nil {
			return cmp.Or(value, fallback)
		}
		return &Alignment{Text: pick(value.Text, fallback.Text), Vertical: pick(value.Vertical, fallback.Vertical)}
	}
	elements := func(value, fallback map[string]TextStyle) map[string]TextStyle {
		if len(value) == 0 || len(fallback) == 0 {
			if len(value) == 0 {
				return fallback
			}
			return value
		}
		merged := maps.Clone(fallback)
		for name, style := range value {
			if under, ok := merged[name]; ok {
				style = *text(&style, &under)
			}
			merged[name] = style
		}
		return merged
	}
	merged := Design{Preset: over.Preset, Text: text(over.Text, base.Text), Elements: elements(over.Elements, base.Elements),
		Padding: sides(over.Padding, base.Padding), Margin: sides(over.Margin, base.Margin), Width: pick(over.Width, base.Width),
		Align: align(over.Align, base.Align), Anchor: over.Anchor}
	if over.Background != nil || base.Background != nil {
		var own, fallback Background
		if over.Background != nil {
			own = *over.Background
		}
		if base.Background != nil {
			fallback = *base.Background
		}
		merged.Background = &Background{Color: pick(own.Color, fallback.Color), Gradient: pick(own.Gradient, fallback.Gradient), Image: own.Image}
	}
	if over.Mobile != nil || base.Mobile != nil {
		var own, fallback DesignOverrides
		if over.Mobile != nil {
			own = *over.Mobile
		}
		if base.Mobile != nil {
			fallback = *base.Mobile
		}
		merged.Mobile = &DesignOverrides{Padding: sides(own.Padding, fallback.Padding), Margin: sides(own.Margin, fallback.Margin),
			Text: text(own.Text, fallback.Text), Elements: elements(own.Elements, fallback.Elements), Align: align(own.Align, fallback.Align)}
	}
	return merged
}

// DesignView is design settings resolved against the active theme: the
// class names of the element itself, an anchor, the class names of each
// named element inside it and the layers of a background image. Templates
// read .Design.Class, .Design.Anchor, .Design.Element "title" and
// .Design.Background; the zero view renders nothing.
type DesignView struct {
	class, anchor string
	elements      map[string]string
	background    template.HTML
	image         *BlockImage
}

// NewDesignView is used by the renderer, which resolves the settings.
func NewDesignView(class, anchor string, elements map[string]string) DesignView {
	return DesignView{class: class, anchor: anchor, elements: elements}
}

// WithBackground returns the view with the markup of its background layers
// and the image they show; the renderer builds both.
func (d DesignView) WithBackground(layers template.HTML, image *BlockImage) DesignView {
	d.background, d.image = layers, image
	return d
}

// Background returns the background image and overlay layers to put first
// inside the element that has .Design.Class, or "". The class names make that
// element their positioning context and keep the layers behind its content.
func (d DesignView) Background() template.HTML { return d.background }

// Image returns the background image for a theme that draws its own markup:
// .URL, .Width, .Height and .SrcSet; nil without one.
func (d DesignView) Image() *BlockImage { return d.image }

// Class returns the class names for the element, such as "pp-bg-forest pp-pt-xl".
func (d DesignView) Class() string { return d.class }

// Anchor returns the editor's anchor ID, or "".
func (d DesignView) Anchor() string { return d.anchor }

// Element returns the class names for a named element, such as "pp-color-mint pp-size-xl".
func (d DesignView) Element(name string) string { return d.elements[name] }

// IsZero reports whether the view adds nothing.
func (d DesignView) IsZero() bool {
	return d.class == "" && d.anchor == "" && len(d.elements) == 0 && d.background == ""
}
