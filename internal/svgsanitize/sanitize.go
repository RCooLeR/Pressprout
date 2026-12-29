// Package svgsanitize turns an uploaded SVG into a self-contained public
// rendition. It parses the document, keeps an allow-list of SVG elements and
// attributes and writes a new document: nothing passes through unparsed.
//
// The output never runs script, never loads another resource and carries no
// comments, metadata or foreign namespaces. Documents that are unsafe to parse
// or render are rejected instead of cleaned.
package svgsanitize

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MediaType is the type of a sanitized rendition and of a detected SVG original.
const MediaType = "image/svg+xml"

// MaxBytes bounds the original a rendition is prepared from.
const MaxBytes = 2 << 20

const (
	svgNamespace   = "http://www.w3.org/2000/svg"
	xlinkNamespace = "http://www.w3.org/1999/xlink"
	xmlNamespace   = "http://www.w3.org/XML/1998/namespace"

	maxElements         = 20_000
	maxDepth            = 64
	maxAttributes       = 64
	maxAttributeBytes   = 256 << 10
	maxRenderedNodes    = 100_000
	maxFilterPrimitives = 256
	maxIntrinsicSize    = 1_000_000
)

// ErrRejected matches every rejection. Its reasons are fixed strings, safe to
// show an operator.
var ErrRejected = errors.New("SVG rejected")

type rejection string

func (r rejection) Error() string        { return "SVG rejected: " + string(r) }
func (r rejection) Is(target error) bool { return target == ErrRejected }

func reject(reason string) error { return rejection(reason) }

// ErrTooLarge rejects an original over MaxBytes before it is read.
var ErrTooLarge error = rejection("the file is larger than 2 MiB")

// Result is a sanitized document and the rendition size recorded for it.
type Result struct {
	SVG           []byte
	Width, Height int
}

type attribute struct{ name, value string }

type node struct {
	name     string
	attrs    []attribute
	children []any // *node or string
}

func (n *node) attr(name string) (string, bool) {
	for _, a := range n.attrs {
		if a.name == name {
			return a.value, true
		}
	}
	return "", false
}

// Sanitize parses src and writes a clean document whose longest edge is at
// most maxEdge pixels. The vector content keeps its own coordinate system: the
// root gets the rendition width and height plus a viewBox.
func Sanitize(src []byte, maxEdge int) (Result, error) {
	return SanitizeWithMaxBytes(src, maxEdge, MaxBytes)
}

// SanitizeWithMaxBytes behaves like Sanitize while enforcing a custom input and
// output byte ceiling (defaulting to MaxBytes when maxBytes <= 0).
func SanitizeWithMaxBytes(src []byte, maxEdge, maxBytes int) (Result, error) {
	if maxEdge < 1 {
		return Result{}, errors.New("svgsanitize: invalid maximum edge")
	}
	if maxBytes <= 0 {
		maxBytes = MaxBytes
	}
	if len(src) == 0 {
		return Result{}, reject("the file is empty")
	}
	if len(src) > maxBytes {
		if maxBytes == MaxBytes {
			return Result{}, ErrTooLarge
		}
		return Result{}, reject(fmt.Sprintf("the file is larger than %d KiB", maxBytes>>10))
	}
	src = bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(src) {
		return Result{}, reject("the file is not UTF-8")
	}
	root, err := parse(src)
	if err != nil {
		return Result{}, err
	}
	cleanStyleSheets(root)
	if err := checkRendering(root); err != nil {
		return Result{}, err
	}
	width, height, viewBox, err := intrinsicSize(root, maxEdge)
	if err != nil {
		return Result{}, err
	}
	attrs := []attribute{{"width", strconv.Itoa(width)}, {"height", strconv.Itoa(height)}, {"viewBox", viewBox}}
	for _, a := range root.attrs {
		switch a.name {
		case "width", "height", "viewBox", "x", "y":
		default:
			attrs = append(attrs, a)
		}
	}
	root.attrs = attrs
	var out bytes.Buffer
	out.WriteString(`<svg xmlns="` + svgNamespace + `"`)
	writeAttrs(&out, root.attrs)
	writeChildren(&out, root)
	if out.Len() > maxBytes {
		if maxBytes == MaxBytes {
			return Result{}, reject("the cleaned file is larger than 2 MiB")
		}
		return Result{}, reject(fmt.Sprintf("the cleaned file is larger than %d KiB", maxBytes>>10))
	}
	return Result{SVG: out.Bytes(), Width: width, Height: height}, nil
}

type parser struct {
	decoder  *xml.Decoder
	rootNS   string
	elements int
	stack    []*node // kept ancestors; nil marks a dropped subtree
	root     *node
}

func parse(src []byte) (*node, error) {
	d := xml.NewDecoder(bytes.NewReader(src))
	// Strict mode rejects undefined entities. Without Entity or
	// CharsetReader the decoder knows only the five XML entities and UTF-8.
	d.Strict = true
	p := &parser{decoder: d}
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var syntax *xml.SyntaxError
			if errors.As(err, &syntax) {
				return nil, reject(fmt.Sprintf("the XML is not well-formed (line %d)", syntax.Line))
			}
			return nil, reject("the XML could not be read")
		}
		if err := p.token(token); err != nil {
			return nil, err
		}
	}
	if p.root == nil {
		return nil, reject("the file has no <svg> root element")
	}
	if len(p.stack) != 0 {
		return nil, reject("the XML is not well-formed")
	}
	return p.root, nil
}

func (p *parser) token(token xml.Token) error {
	switch t := token.(type) {
	case xml.StartElement:
		return p.start(t)
	case xml.EndElement:
		p.stack = p.stack[:len(p.stack)-1]
	case xml.CharData:
		if len(p.stack) == 0 {
			if len(bytes.TrimSpace(t)) != 0 {
				return reject("the file has text outside the root element")
			}
			return nil
		}
		parent := p.stack[len(p.stack)-1]
		if parent != nil && textElements[parent.name] {
			parent.children = append(parent.children, string(t))
		}
	case xml.Directive:
		// A DOCTYPE without an internal subset declares nothing the parser
		// uses. Entity declarations are refused before any can be referenced.
		if p.root != nil || !bytes.HasPrefix(t, []byte("DOCTYPE")) || bytes.ContainsAny(t, "[]") {
			return reject("the file declares a document type or entities")
		}
	case xml.Comment, xml.ProcInst:
		// Comments, the XML declaration, style sheets and other processing
		// instructions are not carried over.
	}
	return nil
}

func (p *parser) start(t xml.StartElement) error {
	p.elements++
	if p.elements > maxElements {
		return reject(fmt.Sprintf("the file has more than %d elements", maxElements))
	}
	if len(p.stack) >= maxDepth {
		return reject(fmt.Sprintf("the elements are nested more than %d levels deep", maxDepth))
	}
	if len(t.Attr) > maxAttributes {
		return reject(fmt.Sprintf("an element has more than %d attributes", maxAttributes))
	}
	for _, a := range t.Attr {
		if len(a.Value) > maxAttributeBytes {
			return reject(fmt.Sprintf("an attribute value is longer than %d KiB", maxAttributeBytes>>10))
		}
	}
	if p.root == nil {
		if p.elements != 1 || t.Name.Local != "svg" || (t.Name.Space != svgNamespace && t.Name.Space != "") {
			return reject("the root element is not <svg>")
		}
		p.rootNS = t.Name.Space
		p.root = &node{name: "svg", attrs: cleanAttrs("svg", t.Attr, p.rootNS)}
		p.stack = append(p.stack, p.root)
		return nil
	}
	if len(p.stack) == 0 {
		return reject("the file has more than one root element")
	}
	parent := p.stack[len(p.stack)-1]
	name := t.Name.Local
	if name == "a" {
		// Links do nothing in an image and can mislead when the file is
		// opened directly; their content stays as a group.
		name = "g"
	}
	if parent == nil || t.Name.Space != p.rootNS || !elements[name] || (parent.name == "style" || textOnly[parent.name]) {
		p.stack = append(p.stack, nil)
		return nil
	}
	child := &node{name: name, attrs: cleanAttrs(name, t.Attr, p.rootNS)}
	if name == "image" {
		if _, ok := child.attr("href"); !ok {
			p.stack = append(p.stack, nil)
			return nil
		}
	}
	parent.children = append(parent.children, child)
	p.stack = append(p.stack, child)
	return nil
}

// elements lists what is kept. Script, foreignObject, animation, feImage,
// SVG fonts, cursors, color profiles and anything unknown are dropped with
// their content.
var elements = set(
	"svg", "g", "defs", "title", "desc", "symbol", "use", "switch", "style",
	"path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "image",
	"text", "tspan", "textPath",
	"linearGradient", "radialGradient", "stop", "pattern", "clipPath", "mask", "marker",
	"filter", "feBlend", "feColorMatrix", "feComponentTransfer", "feComposite", "feDiffuseLighting",
	"feDisplacementMap", "feDistantLight", "feDropShadow", "feFlood", "feFuncA", "feFuncB", "feFuncG",
	"feFuncR", "feGaussianBlur", "feMerge", "feMergeNode", "feMorphology", "feOffset", "fePointLight",
	"feSpecularLighting", "feSpotLight", "feTile", "feTurbulence",
)

// Character data is kept only where it is rendered or describes the image.
var textElements = set("title", "desc", "text", "tspan", "textPath", "style")

// Descriptions and style sheets hold text only.
var textOnly = set("title", "desc")

var filterPrimitives = set(
	"feBlend", "feColorMatrix", "feComponentTransfer", "feComposite", "feDiffuseLighting",
	"feDisplacementMap", "feDropShadow", "feFlood", "feGaussianBlur", "feMerge", "feMorphology",
	"feOffset", "feSpecularLighting", "feTile", "feTurbulence",
)

// Attributes that are text for people, never parsed as CSS or a URL.
var textAttributes = set("id", "class", "role", "lang", "xml:lang", "systemLanguage",
	"aria-label", "aria-labelledby", "aria-describedby", "aria-hidden", "aria-roledescription")

var valueAttributes = set(
	// Geometry and coordinate systems.
	"x", "y", "x1", "y1", "x2", "y2", "cx", "cy", "r", "rx", "ry", "fx", "fy", "fr",
	"width", "height", "d", "points", "pathLength", "transform", "viewBox", "preserveAspectRatio",
	"xml:space",
	// Presentation.
	"fill", "fill-opacity", "fill-rule", "stroke", "stroke-width", "stroke-opacity", "stroke-linecap",
	"stroke-linejoin", "stroke-miterlimit", "stroke-dasharray", "stroke-dashoffset", "opacity", "color",
	"display", "visibility", "clip-path", "clip-rule", "mask", "filter", "marker-start", "marker-mid",
	"marker-end", "stop-color", "stop-opacity", "offset", "paint-order", "vector-effect", "shape-rendering",
	"text-rendering", "image-rendering", "color-interpolation", "color-interpolation-filters",
	"flood-color", "flood-opacity", "lighting-color", "mix-blend-mode", "isolation", "overflow",
	"transform-origin", "transform-box",
	// Text.
	"font-family", "font-size", "font-weight", "font-style", "font-variant", "font-stretch",
	"letter-spacing", "word-spacing", "text-anchor", "dominant-baseline", "alignment-baseline",
	"baseline-shift", "text-decoration", "writing-mode", "direction", "unicode-bidi", "dx", "dy",
	"rotate", "textLength", "lengthAdjust", "startOffset", "method", "spacing", "side",
	// Paint servers, clipping, masking and markers.
	"gradientUnits", "gradientTransform", "spreadMethod", "patternUnits", "patternContentUnits",
	"patternTransform", "clipPathUnits", "maskUnits", "maskContentUnits", "markerUnits",
	"markerWidth", "markerHeight", "refX", "refY", "orient",
	// Filters.
	"filterUnits", "primitiveUnits", "in", "in2", "result", "stdDeviation", "mode", "operator",
	"k1", "k2", "k3", "k4", "type", "values", "tableValues", "slope", "intercept", "amplitude",
	"exponent", "baseFrequency", "numOctaves", "seed", "stitchTiles", "scale", "xChannelSelector",
	"yChannelSelector", "radius", "surfaceScale", "diffuseConstant", "specularConstant",
	"specularExponent", "kernelUnitLength", "azimuth", "elevation", "z", "pointsAtX", "pointsAtY",
	"pointsAtZ", "limitingConeAngle",
)

// Elements whose href may name another element of the same document.
var localReferences = set("use", "textPath", "linearGradient", "radialGradient", "pattern", "filter")

func cleanAttrs(element string, raw []xml.Attr, rootNS string) []attribute {
	var kept []attribute
	seen := make(map[string]bool, len(raw))
	for _, a := range raw {
		name := a.Name.Local
		switch a.Name.Space {
		case "":
		case xlinkNamespace:
			if name != "href" {
				continue
			}
		case xmlNamespace:
			if name != "space" && name != "lang" {
				continue
			}
			name = "xml:" + name
		default:
			// Namespace declarations are written by the serializer; editor
			// namespaces (Inkscape, Illustrator, RDF) are not carried over.
			continue
		}
		if a.Name.Space == "" && name == "xmlns" {
			continue
		}
		if seen[name] {
			continue
		}
		value, ok := cleanValue(element, name, a.Value)
		if !ok {
			continue
		}
		seen[name] = true
		kept = append(kept, attribute{name, value})
	}
	return kept
}

func cleanValue(element, name, value string) (string, bool) {
	if strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 && r != '\t' && r != '\n' && r != '\r' }) {
		return "", false
	}
	switch {
	case name == "href":
		value = strings.TrimSpace(value)
		if localReferences[element] && localFragment(value) {
			return value, true
		}
		if element == "image" && rasterDataURI(value) {
			return value, true
		}
		return "", false
	case name == "style":
		return cleanCSS(value, false)
	case element == "style":
		// The type of a style sheet; media queries live in the sheet.
		return value, name == "type" && strings.EqualFold(strings.TrimSpace(value), "text/css")
	case textAttributes[name]:
		return value, true
	case valueAttributes[name]:
		return value, safeCSSValue(value)
	}
	return "", false
}

// localFragment accepts "#id" with an XML name, nothing that leaves the document.
func localFragment(value string) bool {
	id, ok := strings.CutPrefix(value, "#")
	return ok && validID(id)
}

func validID(id string) bool {
	if id == "" || len(id) > 256 {
		return false
	}
	for i, r := range id {
		switch {
		case r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z':
		case i > 0 && (r == '-' || r == '.' || r >= '0' && r <= '9'):
		default:
			return false
		}
	}
	return true
}

// rasterDataURI accepts embedded PNG, JPEG, GIF and WebP pixels. Nested SVG,
// HTML and other types are refused, as is anything that is not base64.
func rasterDataURI(value string) bool {
	rest, ok := cutPrefixFold(value, "data:")
	if !ok {
		return false
	}
	mediaType, payload, ok := strings.Cut(rest, ",")
	if !ok || payload == "" {
		return false
	}
	switch strings.ToLower(strings.ReplaceAll(mediaType, " ", "")) {
	case "image/png;base64", "image/jpeg;base64", "image/jpg;base64", "image/gif;base64", "image/webp;base64":
	default:
		return false
	}
	for _, r := range payload {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '+', r == '/', r == '=',
			r == ' ', r == '\t', r == '\n', r == '\r':
		default:
			return false
		}
	}
	return true
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return s, false
	}
	return s[len(prefix):], true
}

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// cleanStyleSheets keeps a <style> element only when its whole sheet passes.
func cleanStyleSheets(n *node) {
	kept := n.children[:0]
	for _, c := range n.children {
		child, ok := c.(*node)
		if !ok {
			kept = append(kept, c)
			continue
		}
		if child.name == "style" {
			var sheet strings.Builder
			for _, text := range child.children {
				sheet.WriteString(text.(string))
			}
			css, ok := cleanCSS(sheet.String(), true)
			if !ok || css == "" {
				continue
			}
			child.children = []any{css}
		} else {
			cleanStyleSheets(child)
		}
		kept = append(kept, child)
	}
	n.children = kept
}

// checkRendering bounds the work a reader's browser does to draw the image:
// <use> copies can multiply exponentially, and filters are expensive.
func checkRendering(root *node) error {
	ids := make(map[string]*node)
	filters := 0
	var index func(*node)
	index = func(n *node) {
		if id, ok := n.attr("id"); ok {
			if _, dup := ids[id]; !dup {
				ids[id] = n
			}
		}
		if filterPrimitives[n.name] {
			filters++
		}
		for _, c := range n.children {
			if child, ok := c.(*node); ok {
				index(child)
			}
		}
	}
	index(root)
	if filters > maxFilterPrimitives {
		return reject("the file has more than 256 filter primitives")
	}
	cost := make(map[*node]int)
	active := make(map[*node]bool)
	var count func(*node) (int, error)
	count = func(n *node) (int, error) {
		if c, ok := cost[n]; ok {
			return c, nil
		}
		if active[n] {
			return 0, reject("a <use> element refers to itself")
		}
		active[n] = true
		total := 1
		add := func(c int) error {
			total += c
			if total > maxRenderedNodes {
				return reject("the file would draw more than 100000 elements")
			}
			return nil
		}
		for _, c := range n.children {
			if child, ok := c.(*node); ok {
				c, err := count(child)
				if err != nil {
					return 0, err
				}
				if err := add(c); err != nil {
					return 0, err
				}
			}
		}
		if n.name == "use" {
			if href, ok := n.attr("href"); ok {
				if target := ids[strings.TrimPrefix(href, "#")]; target != nil {
					c, err := count(target)
					if err != nil {
						return 0, err
					}
					if err := add(c); err != nil {
						return 0, err
					}
				}
			}
		}
		active[n] = false
		cost[n] = total
		return total, nil
	}
	_, err := count(root)
	return err
}

// intrinsicSize derives the rendition size from width and height, else from
// the viewBox, scaled down to maxEdge. The returned viewBox keeps the drawing's
// coordinates when the root had none.
func intrinsicSize(root *node, maxEdge int) (int, int, string, error) {
	widthValue, _ := root.attr("width")
	heightValue, _ := root.attr("height")
	w, wOK := parseLength(widthValue)
	h, hOK := parseLength(heightValue)
	viewBoxValue, hasViewBox := root.attr("viewBox")
	var box [4]float64
	if hasViewBox {
		var ok bool
		box, ok = parseViewBox(viewBoxValue)
		if !ok {
			return 0, 0, "", reject("the viewBox is not four numbers with a positive width and height")
		}
	}
	switch {
	case wOK && hOK:
	case wOK && hasViewBox:
		h = w * box[3] / box[2]
	case hOK && hasViewBox:
		w = h * box[2] / box[3]
	case hasViewBox:
		w, h = box[2], box[3]
	default:
		return 0, 0, "", reject("the root element needs a width and height or a viewBox")
	}
	if !(w > 0 && h > 0 && w <= maxIntrinsicSize && h <= maxIntrinsicSize) {
		return 0, 0, "", reject("the image size is out of range")
	}
	viewBox := viewBoxValue
	if !hasViewBox {
		viewBox = "0 0 " + formatNumber(w) + " " + formatNumber(h)
	}
	if edge := math.Max(w, h); edge > float64(maxEdge) {
		w, h = w*float64(maxEdge)/edge, h*float64(maxEdge)/edge
	}
	width := max(1, min(maxEdge, int(math.Round(w))))
	height := max(1, min(maxEdge, int(math.Round(h))))
	return width, height, viewBox, nil
}

var absoluteUnits = map[string]float64{"": 1, "px": 1, "in": 96, "cm": 96 / 2.54, "mm": 96 / 25.4, "pt": 96.0 / 72, "pc": 16}

// parseLength accepts a number with an absolute unit; percentages and font-relative
// units have no meaning without a viewport.
func parseLength(value string) (float64, bool) {
	value = strings.TrimSpace(value)
	end := len(value)
	for end > 0 && (value[end-1] >= 'a' && value[end-1] <= 'z' || value[end-1] >= 'A' && value[end-1] <= 'Z') {
		end--
	}
	factor, ok := absoluteUnits[strings.ToLower(value[end:])]
	if !ok || end == 0 {
		return 0, false
	}
	n, err := strconv.ParseFloat(value[:end], 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 {
		return 0, false
	}
	return n * factor, true
}

func parseViewBox(value string) ([4]float64, bool) {
	var box [4]float64
	fields := strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	if len(fields) != 4 {
		return box, false
	}
	for i, f := range fields {
		n, err := strconv.ParseFloat(f, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return box, false
		}
		box[i] = n
	}
	return box, box[2] > 0 && box[3] > 0
}

func formatNumber(n float64) string {
	return strconv.FormatFloat(math.Round(n*1000)/1000, 'f', -1, 64)
}

func writeChildren(out *bytes.Buffer, n *node) {
	if len(n.children) == 0 {
		out.WriteString("/>")
		return
	}
	out.WriteByte('>')
	for _, c := range n.children {
		switch child := c.(type) {
		case string:
			writeText(out, child)
		case *node:
			out.WriteString("<" + child.name)
			writeAttrs(out, child.attrs)
			writeChildren(out, child)
		}
	}
	out.WriteString("</" + n.name + ">")
}

func writeAttrs(out *bytes.Buffer, attrs []attribute) {
	for _, a := range attrs {
		out.WriteString(" " + a.name + `="`)
		for _, r := range a.value {
			switch r {
			case '&':
				out.WriteString("&amp;")
			case '<':
				out.WriteString("&lt;")
			case '>':
				out.WriteString("&gt;")
			case '"':
				out.WriteString("&quot;")
			case '\t':
				out.WriteString("&#x9;")
			case '\n':
				out.WriteString("&#xA;")
			case '\r':
				out.WriteString("&#xD;")
			default:
				out.WriteRune(r)
			}
		}
		out.WriteByte('"')
	}
}

func writeText(out *bytes.Buffer, text string) {
	for _, r := range text {
		switch r {
		case '&':
			out.WriteString("&amp;")
		case '<':
			out.WriteString("&lt;")
		case '>':
			out.WriteString("&gt;")
		case '\r':
			out.WriteString("&#xD;")
		default:
			out.WriteRune(r)
		}
	}
}
