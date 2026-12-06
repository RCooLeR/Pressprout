package content

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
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
)

const (
	// maxDesignEntries bounds the body's design map: every block of a full
	// document and as many flexible rows.
	maxDesignEntries  = 2 * maxBlocks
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

// Background is the colour behind a section or block. Images follow later.
type Background struct {
	Color string `json:"color,omitempty"`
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
// never a CSS value.
type Design struct {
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
	if d.Background != nil && (d.Background.Color == "" || !validDesignKey(d.Background.Color)) {
		return fmt.Errorf("background: expected a palette colour key")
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
	if d.Anchor != "" {
		if _, err := uuid.Parse(d.Anchor); err == nil || !designAnchor.MatchString(d.Anchor) {
			return fmt.Errorf("anchor: expected a lowercase letter followed by up to 63 letters, digits or hyphens")
		}
	}
	if m := d.Mobile; m != nil {
		if !m.Padding.valid(false) || !m.Margin.valid(true) || !m.Text.valid(true) || !validElements(m.Elements, true) || !m.Align.valid(true) ||
			(m.Padding == nil && m.Margin == nil && m.Text == nil && m.Elements == nil && m.Align == nil) {
			return fmt.Errorf("mobile: expected spacing, text sizes or text alignment")
		}
	}
	if d.Background == nil && d.Text == nil && d.Elements == nil && d.Padding == nil && d.Margin == nil && d.Width == "" &&
		d.Align == nil && d.Anchor == "" && d.Mobile == nil {
		return fmt.Errorf("expected at least one setting")
	}
	return nil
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

// DesignView is design settings resolved against the active theme: the
// class names of the element itself, an anchor and the class names of each
// named element inside it. Templates read .Design.Class, .Design.Anchor and
// .Design.Element "title"; the zero view renders nothing.
type DesignView struct {
	class, anchor string
	elements      map[string]string
}

// NewDesignView is used by the renderer, which resolves the settings.
func NewDesignView(class, anchor string, elements map[string]string) DesignView {
	return DesignView{class: class, anchor: anchor, elements: elements}
}

// Class returns the class names for the element, such as "pp-bg-forest pp-pt-xl".
func (d DesignView) Class() string { return d.class }

// Anchor returns the editor's anchor ID, or "".
func (d DesignView) Anchor() string { return d.anchor }

// Element returns the class names for a named element, such as "pp-color-mint pp-size-xl".
func (d DesignView) Element(name string) string { return d.elements[name] }

// IsZero reports whether the view adds nothing.
func (d DesignView) IsZero() bool { return d.class == "" && d.anchor == "" && len(d.elements) == 0 }
