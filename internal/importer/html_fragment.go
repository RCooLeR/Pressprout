package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	stdlibHTML "html"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	// MaxHTMLFragmentBytes bounds the HTML of one conversion.
	MaxHTMLFragmentBytes = 1 << 20
	// MaxHTMLFragmentRequestBytes bounds the JSON request that carries a
	// fragment and its image mappings.
	MaxHTMLFragmentRequestBytes = 4 << 20
	// MaxHTMLFragmentImages bounds the image mappings of one conversion.
	MaxHTMLFragmentImages = MaxClassicReviewBlocks
	// MaxHTMLImageSourceBytes bounds one image source.
	MaxHTMLImageSourceBytes = 2048

	// The document budgets of the WordPress import apply to a converted
	// fragment, which leaves room for the blocks a caller adds.
	maxHTMLFragmentBlocks = 256
	maxHTMLFragmentNodes  = 8000
	// Only the first drops are listed; DroppedTotal counts all of them.
	maxHTMLFragmentDrops = 256
	// Nested inline marks past this depth are unwrapped. The rich-text
	// reader accepts at most 24 open elements.
	maxHTMLMarkDepth = 16
)

// ErrHTMLFragmentLimits reports a converted document over the native size limit.
var ErrHTMLFragmentLimits = errors.New("the converted document exceeds the native size limit; split the fragment")

// HTMLFragmentInputError reports a fragment or an image mapping that a
// conversion cannot accept. Rule names the rule as a sentence and never
// repeats the input.
type HTMLFragmentInputError struct{ Rule string }

func (e *HTMLFragmentInputError) Error() string {
	return "invalid HTML fragment conversion input: " + e.Rule
}

func htmlInputError(format string, args ...any) error {
	return &HTMLFragmentInputError{Rule: fmt.Sprintf(format, args...)}
}

// HTMLFragmentRequest is an HTML fragment and the media versions of its images.
type HTMLFragmentRequest struct {
	HTML   string      `json:"html"`
	Images []HTMLImage `json:"images,omitempty"`
}

// HTMLImage maps an image source, as the fragment's src attribute reads it,
// to an existing media version.
type HTMLImage struct {
	Src       string    `json:"src"`
	VersionID uuid.UUID `json:"version_id"`
}

// HTMLConversion is the native block document converted from an HTML
// fragment, the images the fragment places and the markup it left out.
type HTMLConversion struct {
	Body         json.RawMessage      `json:"body"`
	Blocks       int                  `json:"blocks"`
	Images       []HTMLConvertedImage `json:"images,omitempty"`
	Dropped      []HTMLDrop           `json:"dropped,omitempty"`
	DroppedTotal int                  `json:"dropped_total,omitempty"`
}

// HTMLConvertedImage is one image of the fragment. VersionID is the mapped
// media version; an image without one is left out of the body.
type HTMLConvertedImage struct {
	Line       int       `json:"line"`
	Src        string    `json:"src"`
	Alt        string    `json:"alt"`
	AltMissing bool      `json:"alt_missing,omitempty"`
	Caption    string    `json:"caption,omitempty"`
	VersionID  uuid.UUID `json:"version_id,omitzero"`
}

// HTMLDrop names markup the conversion left out. Line is the line of the
// top-level element that held it, and At the index in the body's blocks of
// the block that holds or would have taken its place, so a caller can insert
// blocks of its own there. Tag and Attribute are lower-case names and never
// carry a value.
type HTMLDrop struct {
	Line      int    `json:"line"`
	At        int    `json:"at"`
	Tag       string `json:"tag,omitempty"`
	Attribute string `json:"attribute,omitempty"`
	Reason    string `json:"reason"`
}

// ConvertHTMLFragment converts an HTML fragment into a version 1
// pressprout.blocks document. Paragraphs, headings h2 to h6, lists,
// quotations and images become native blocks with their inline marks and
// links; everything else is unwrapped or left out and reported in Dropped.
// An image becomes a block only when images maps its source to a media
// version. The document is never saved, and no raw HTML reaches it.
func ConvertHTMLFragment(source string, images []HTMLImage) (HTMLConversion, error) {
	return convertHTMLFragment(uuid.New(), source, images)
}

func convertHTMLFragment(namespace uuid.UUID, source string, images []HTMLImage) (HTMLConversion, error) {
	if len(source) > MaxHTMLFragmentBytes {
		return HTMLConversion{}, htmlInputError("Send an HTML fragment of at most %d bytes.", MaxHTMLFragmentBytes)
	}
	if !utf8.ValidString(source) {
		return HTMLConversion{}, htmlInputError("Send the HTML fragment as UTF-8 text.")
	}
	if len(images) > MaxHTMLFragmentImages {
		return HTMLConversion{}, htmlInputError("Send at most %d image mappings.", MaxHTMLFragmentImages)
	}
	mapped := make(map[string]uuid.UUID, len(images))
	for _, image := range images {
		if _, duplicate := mapped[image.Src]; duplicate || image.Src == "" || len(image.Src) > MaxHTMLImageSourceBytes ||
			image.VersionID == uuid.Nil {
			return HTMLConversion{}, htmlInputError("Each image mapping needs a unique src of at most %d bytes and a media version ID.",
				MaxHTMLImageSourceBytes)
		}
		mapped[image.Src] = image.VersionID
	}
	// One line break per CRLF, LF or CR keeps the reported lines stable.
	// Browsers read a NUL as the replacement character.
	source = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\x00", "�").Replace(source)
	c := &htmlConverter{source: source, namespace: namespace, images: mapped, lineNo: 1,
		blocks: []nativeBlock{}, anchors: make(map[string]bool)}
	c.run()
	doc := struct {
		Format     string                       `json:"format"`
		Version    int                          `json:"version"`
		Blocks     []nativeBlock                `json:"blocks"`
		ListBlocks []uuid.UUID                  `json:"list_blocks,omitempty"`
		Design     map[uuid.UUID]htmlAnchorOnly `json:"design,omitempty"`
	}{"pressprout.blocks", 1, c.blocks, c.lists, c.design}
	body, err := json.Marshal(doc)
	if err != nil {
		return HTMLConversion{}, err
	}
	if len(body) > storage.MaxJSONBytes {
		return HTMLConversion{}, ErrHTMLFragmentLimits
	}
	if _, _, err := content.ParseBlocks(body); err != nil {
		// The converters only produce what the native reader accepts.
		return HTMLConversion{}, fmt.Errorf("converted document failed native validation: %w", err)
	}
	c.result.Body, c.result.Blocks = body, len(c.blocks)
	return c.result, nil
}

type htmlAnchorOnly struct {
	Anchor string `json:"anchor"`
}

type htmlConverter struct {
	source    string
	namespace uuid.UUID
	images    map[string]uuid.UUID

	lineOffset, lineNo int

	blocks []nativeBlock
	lists  []uuid.UUID
	design map[uuid.UUID]htmlAnchorOnly
	// An image waiting for its mapping keeps its block in the budget, so a
	// second conversion with the mapping meets the same limits.
	reserved     int
	nodes, items int
	anchors      map[string]bool
	result       HTMLConversion
}

// The role of an element decides what the conversion does with it.
type htmlRole uint8

const (
	// Inline elements are phrasing content: marks and links are kept, the
	// others are unwrapped. An unknown element counts as inline.
	htmlInline htmlRole = iota
	// Blocks convert to native blocks.
	htmlBlock
	htmlImage
	// Text blocks become paragraphs where no native block holds them.
	htmlTextBlock
	// Transparent containers are unwrapped and their content converted.
	htmlTransparent
	// Opaque elements are left out with their content.
	htmlOpaque
)

var htmlRoles = func() map[string]htmlRole {
	roles := make(map[string]htmlRole)
	set := func(role htmlRole, names string) {
		for _, name := range strings.Fields(names) {
			roles[name] = role
		}
	}
	set(htmlBlock, "p h2 h3 h4 h5 h6 ul ol blockquote figure")
	set(htmlImage, "img")
	set(htmlTextBlock, "li dt dd figcaption address summary")
	set(htmlTransparent, "div section article main header footer aside hgroup center dl details search")
	set(htmlOpaque, "h1 hr pre listing xmp plaintext table caption colgroup col thead tbody tfoot tr td th "+
		"script style template noscript iframe frame frameset noframes object embed param applet svg math "+
		"video audio source track canvas picture map area form fieldset legend input button select option "+
		"optgroup datalist textarea output progress meter nav menu dialog slot head title meta link base rp rt")
	return roles
}()

var htmlVoidElements = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
	"img": true, "input": true, "link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true}

var htmlBodyContext = &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}

func htmlRoleOf(name string) htmlRole { return htmlRoles[name] }

func htmlHeading(name string) bool {
	return len(name) == 2 && name[0] == 'h' && name[1] >= '1' && name[1] <= '6'
}

// htmlClosesParagraph lists the start tags that end an open paragraph.
var htmlClosesParagraph = map[string]bool{"address": true, "article": true, "aside": true, "blockquote": true,
	"center": true, "details": true, "dialog": true, "dir": true, "div": true, "dl": true, "fieldset": true,
	"figcaption": true, "figure": true, "footer": true, "form": true, "h1": true, "h2": true, "h3": true, "h4": true,
	"h5": true, "h6": true, "header": true, "hgroup": true, "hr": true, "listing": true, "main": true, "menu": true,
	"nav": true, "ol": true, "p": true, "pre": true, "search": true, "section": true, "summary": true, "table": true,
	"ul": true, "xmp": true}

const htmlWhitespace = " \t\n\f\r"

func htmlSpace(text string) bool { return strings.Trim(text, htmlWhitespace) == "" }

func (c *htmlConverter) line(offset int) int {
	if offset < c.lineOffset {
		c.lineOffset, c.lineNo = 0, 1
	}
	c.lineNo += strings.Count(c.source[c.lineOffset:offset], "\n")
	c.lineOffset = offset
	return c.lineNo
}

func (c *htmlConverter) drop(line int, tag, attribute, reason string) {
	c.result.DroppedTotal++
	if len(c.result.Dropped) == maxHTMLFragmentDrops {
		return
	}
	entry := HTMLDrop{Line: line, At: len(c.blocks), Reason: reason}
	if classicIssueName.MatchString(tag) {
		entry.Tag = tag
	}
	if classicIssueName.MatchString(attribute) {
		entry.Attribute = attribute
	}
	c.result.Dropped = append(c.result.Dropped, entry)
}

type htmlToken struct {
	kind       html.TokenType
	name       string
	start, end int
}

type htmlTokens struct {
	z      *html.Tokenizer
	offset int
	back   *htmlToken
}

func (t *htmlTokens) next() (htmlToken, bool) {
	if t.back != nil {
		token := *t.back
		t.back = nil
		return token, true
	}
	kind := t.z.Next()
	if kind == html.ErrorToken {
		return htmlToken{}, false
	}
	token := htmlToken{kind: kind, start: t.offset}
	t.offset += len(t.z.Raw())
	token.end = t.offset
	if kind == html.StartTagToken || kind == html.SelfClosingTagToken || kind == html.EndTagToken {
		name, _ := t.z.TagName()
		token.name = string(name)
	}
	return token, true
}

func (t *htmlTokens) unread(token htmlToken) { t.back = &token }

// run splits the source into top-level chunks with the tokenizer, which
// knows where each one starts, and converts each chunk from its parsed tree.
func (c *htmlConverter) run() {
	tokens := &htmlTokens{z: html.NewTokenizer(strings.NewReader(c.source))}
	var containers []string
	pending := -1 // the start of a run of inline content
	flush := func(end int) {
		if pending >= 0 {
			c.chunk(pending, end)
			pending = -1
		}
	}
	for {
		token, ok := tokens.next()
		if !ok {
			break
		}
		switch token.kind {
		case html.TextToken:
			if pending < 0 && !htmlSpace(c.source[token.start:token.end]) {
				pending = token.start
			}
		case html.CommentToken:
			// A comment inside a run is reported with the run.
			if pending < 0 {
				c.drop(c.line(token.start), "", "", "comment")
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			role := htmlRoleOf(token.name)
			if role == htmlInline {
				if pending < 0 {
					pending = token.start
				}
				continue
			}
			flush(token.start)
			open := token.kind == html.StartTagToken && !htmlVoidElements[token.name]
			switch role {
			case htmlTransparent:
				c.drop(c.line(token.start), token.name, "", "unwrapped_element")
				if open {
					containers = append(containers, token.name)
				}
			case htmlOpaque:
				c.drop(c.line(token.start), token.name, "", "unsupported_element")
				if open {
					c.extent(tokens, token.name, containers)
				}
			default:
				end := token.end
				if open {
					end = c.extent(tokens, token.name, containers)
				}
				c.chunk(token.start, end)
			}
		case html.EndTagToken:
			if index := lastIndex(containers, token.name); index >= 0 {
				flush(token.start)
				containers = containers[:index]
				continue
			}
			if pending >= 0 && htmlRoleOf(token.name) == htmlInline {
				continue
			}
			flush(token.start)
			c.drop(c.line(token.start), token.name, "", "unsupported_structure")
		default:
			flush(token.start)
			c.drop(c.line(token.start), "", "", "unsupported_structure")
		}
	}
	flush(len(c.source))
}

// extent consumes the element that a start tag opened and returns the
// offset where it ends. As in a browser, a paragraph ends at the next block
// and a heading at the next heading, and an end tag of an enclosing
// container closes everything it holds.
func (c *htmlConverter) extent(tokens *htmlTokens, name string, containers []string) int {
	open := []string{name}
	for {
		token, ok := tokens.next()
		if !ok {
			return len(c.source)
		}
		switch token.kind {
		case html.StartTagToken:
			if (name == "p" && htmlClosesParagraph[token.name]) || (htmlHeading(name) && htmlHeading(token.name)) {
				tokens.unread(token)
				return token.start
			}
			if !htmlVoidElements[token.name] {
				open = append(open, token.name)
			}
		case html.EndTagToken:
			if index := lastIndex(open, token.name); index >= 0 {
				open = open[:index]
				if len(open) == 0 {
					return token.end
				}
			} else if slices.Contains(containers, token.name) {
				tokens.unread(token)
				return token.start
			}
		}
	}
}

func lastIndex(names []string, name string) int {
	for index := len(names) - 1; index >= 0; index-- {
		if names[index] == name {
			return index
		}
	}
	return -1
}

func children(n *html.Node) []*html.Node {
	var nodes []*html.Node
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		nodes = append(nodes, child)
	}
	return nodes
}

func (c *htmlConverter) chunk(start, end int) {
	nodes, err := html.ParseFragment(strings.NewReader(c.source[start:end]), htmlBodyContext)
	line := c.line(start)
	if err != nil {
		c.drop(line, "", "", "unsupported_structure")
		return
	}
	c.convertNodes(nodes, line)
}

// convertNodes converts sibling nodes at block level. Adjacent text and
// inline elements form one paragraph.
func (c *htmlConverter) convertNodes(nodes []*html.Node, line int) {
	var run []*html.Node
	flush := func() {
		if len(run) > 0 {
			c.paragraph(run, "p", nil, line)
			run = nil
		}
	}
	for _, n := range nodes {
		switch {
		case n.Type == html.TextNode, n.Type == html.ElementNode && htmlRoleOf(n.Data) == htmlInline:
			run = append(run, n)
		case n.Type == html.CommentNode:
			c.drop(line, "", "", "comment")
		case n.Type == html.ElementNode:
			flush()
			c.convertElement(n, line)
		default:
			c.drop(line, "", "", "unsupported_structure")
		}
	}
	flush()
}

func (c *htmlConverter) convertElement(n *html.Node, line int) {
	switch htmlRoleOf(n.Data) {
	case htmlTransparent:
		c.drop(line, n.Data, "", "unwrapped_element")
		c.convertNodes(children(n), line)
	case htmlOpaque:
		c.drop(line, n.Data, "", "unsupported_element")
	case htmlTextBlock:
		c.drop(line, n.Data, "", "unwrapped_element")
		c.paragraph(children(n), "p", nil, line)
	case htmlImage:
		c.image(nil, n, nil, line)
	default:
		switch {
		case n.Data == "p":
			if img := soleImage(n); img != nil {
				c.image(n, img, nil, line)
				return
			}
			c.paragraph(children(n), "p", n, line)
		case htmlHeading(n.Data):
			c.paragraph(children(n), n.Data, n, line)
		case n.Data == "ul" || n.Data == "ol":
			c.list(n, line)
		case n.Data == "blockquote":
			c.quote(n, line)
		case n.Data == "figure":
			c.figure(n, line)
		}
	}
}

// soleImage returns the image of a paragraph that holds nothing else.
func soleImage(n *html.Node) *html.Node {
	var image *html.Node
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		switch {
		case child.Type == html.TextNode && htmlSpace(child.Data):
		case child.Type == html.ElementNode && child.Data == "img" && image == nil:
			image = child
		default:
			return nil
		}
	}
	return image
}

// rootAttributes reports the attributes of a converted element that no
// native block keeps and returns its id, a candidate design anchor.
func (c *htmlConverter) rootAttributes(n *html.Node, line int, keep func(string) bool) string {
	if n == nil {
		return ""
	}
	anchor := ""
	for _, attr := range n.Attr {
		switch {
		case attr.Namespace == "" && attr.Key == "id" && anchor == "":
			anchor = attr.Val
		case attr.Namespace == "" && keep != nil && keep(attr.Key):
		default:
			c.drop(line, n.Data, attr.Key, "unsupported_attribute")
		}
	}
	return anchor
}

func (c *htmlConverter) writer(line int) *htmlWriter { return &htmlWriter{c: c, line: line} }

func (c *htmlConverter) paragraph(nodes []*html.Node, tag string, root *html.Node, line int) {
	anchor := c.rootAttributes(root, line, nil)
	w := c.writer(line)
	w.inline(nodes)
	if !w.text {
		return
	}
	markup := "<" + tag + ">" + w.out.String() + "</" + tag + ">"
	c.emit(classicFragment{tag: tag, markup: markup}, tag, anchor, line, nil)
}

func (c *htmlConverter) list(n *html.Node, line int) {
	w := c.writer(line)
	anchor := w.list(n, 1)
	if !w.items {
		return
	}
	c.emit(classicFragment{tag: n.Data, markup: w.out.String()}, n.Data, anchor, line, nil)
}

func (c *htmlConverter) quote(n *html.Node, line int) {
	anchor := c.rootAttributes(n, line, nil)
	w := c.writer(line)
	w.out.WriteString("<blockquote>")
	w.quoted(children(n))
	w.out.WriteString("</blockquote>")
	if !w.text {
		return
	}
	c.emit(classicFragment{tag: "blockquote", markup: w.out.String()}, "blockquote", anchor, line, nil)
}

// figure converts a figure that holds one image and an optional caption to
// an image block. Any other figure is unwrapped.
func (c *htmlConverter) figure(n *html.Node, line int) {
	var img, caption *html.Node
	comments := 0
	simple := true
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		switch {
		case child.Type == html.TextNode && htmlSpace(child.Data):
		case child.Type == html.CommentNode:
			comments++
		case child.Type == html.ElementNode && child.Data == "img" && img == nil:
			img = child
		case child.Type == html.ElementNode && child.Data == "figcaption" && caption == nil:
			caption = child
		default:
			simple = false
		}
	}
	if !simple || img == nil {
		c.drop(line, "figure", "", "unwrapped_element")
		c.convertNodes(children(n), line)
		return
	}
	for range comments {
		c.drop(line, "", "", "comment")
	}
	c.image(n, img, caption, line)
}

type htmlFoundImage struct {
	src, alt, caption string
	altPresent        bool
}

func (c *htmlConverter) image(wrapper, img, caption *html.Node, line int) {
	anchor := c.rootAttributes(wrapper, line, nil)
	var found htmlFoundImage
	for _, attr := range img.Attr {
		switch {
		case attr.Namespace == "" && attr.Key == "src" && found.src == "":
			found.src = strings.Trim(attr.Val, htmlWhitespace)
		case attr.Namespace == "" && attr.Key == "alt" && !found.altPresent:
			found.alt, found.altPresent = collapseHTMLText(attr.Val), true
		default:
			c.drop(line, "img", attr.Key, "unsupported_attribute")
		}
	}
	if caption != nil {
		w := c.writer(line)
		w.attributes(caption)
		found.caption = w.plain(children(caption))
	}
	if found.src == "" || len(found.src) > MaxHTMLImageSourceBytes {
		c.drop(line, "img", "src", "unsupported_image")
		return
	}
	var markup strings.Builder
	markup.WriteString(`<figure><img src="` + stdlibHTML.EscapeString(found.src) + `"`)
	if found.altPresent {
		markup.WriteString(` alt="` + stdlibHTML.EscapeString(found.alt) + `"`)
	}
	markup.WriteString(">")
	if found.caption != "" {
		markup.WriteString("<figcaption>" + stdlibHTML.EscapeString(found.caption) + "</figcaption>")
	}
	markup.WriteString("</figure>")
	c.emit(classicFragment{tag: "figure", markup: markup.String(), hasImage: true}, "img", anchor, line, &found)
}

// emit converts one cleaned fragment with the WordPress import's block
// converters and adds the block under the document budgets.
func (c *htmlConverter) emit(fragment classicFragment, tag, anchor string, line int, found *htmlFoundImage) {
	if len(c.blocks)+c.reserved >= maxHTMLFragmentBlocks {
		c.drop(line, tag, "", "native_limits")
		return
	}
	id := uuid.NewSHA1(c.namespace, []byte("html:"+strconv.Itoa(len(c.blocks)+c.reserved)))
	var version uuid.UUID
	if found != nil {
		version = c.images[found.src]
	}
	selected := func(ClassicReviewImage) uuid.UUID { return version }
	nodeBudget, itemBudget := maxHTMLFragmentNodes-c.nodes, maxImportedListItems-c.items
	block, nodes, items, image, reason, location := plainMarkup.compileFragment(id, fragment, selected, nodeBudget, itemBudget)
	switch {
	case reason == "unsupported_image_markup":
		c.drop(line, "img", "", "unsupported_image")
		return
	case reason == "unsupported_list":
		// A list that converts without budgets only ran out of them.
		if _, _, _, fits, _ := plainMarkup.list(id, listSource{fragment: fragment.markup}, math.MaxInt32, math.MaxInt32); fits {
			reason = "native_limits"
		}
	case reason != "" && reason != "native_limits" && htmlNodeCount(fragment.markup) > maxHTMLFragmentNodes:
		reason = "native_limits"
	case reason == "" && c.nodes+nodes > maxHTMLFragmentNodes:
		reason = "native_limits"
	}
	if reason != "" {
		if reason != "native_limits" {
			reason = "unsupported_structure"
		}
		if classicIssueName.MatchString(location.tag) {
			c.drop(line, location.tag, location.attribute, reason)
		} else {
			c.drop(line, tag, "", reason)
		}
		return
	}
	if image != nil {
		if len(c.result.Images) < maxHTMLFragmentBlocks {
			c.result.Images = append(c.result.Images, HTMLConvertedImage{Line: line, Src: found.src, Alt: image.Alt,
				AltMissing: image.AltMissing, Caption: image.Caption, VersionID: version})
		}
		if version == uuid.Nil {
			c.reserved++
			c.drop(line, "img", "src", "image_mapping_required")
			return
		}
	}
	if anchor != "" {
		if !content.ValidDesignAnchor(anchor) || c.anchors[anchor] {
			c.drop(line, tag, "id", "unsupported_attribute")
		} else {
			c.anchors[anchor] = true
			if c.design == nil {
				c.design = make(map[uuid.UUID]htmlAnchorOnly)
			}
			c.design[id] = htmlAnchorOnly{Anchor: anchor}
		}
	}
	normalizeBlockText(block.Attrs)
	c.nodes += nodes
	c.items += items
	c.blocks = append(c.blocks, block)
	if block.Type == "core.list" {
		c.lists = append(c.lists, id)
	}
}

// htmlNodeCount counts the text runs and line breaks of cleaned markup: the
// fewest rich-text nodes its paragraphs need.
func htmlNodeCount(markup string) int {
	z := html.NewTokenizer(strings.NewReader(markup))
	count := 0
	for kind := z.Next(); kind != html.ErrorToken; kind = z.Next() {
		if kind == html.TextToken {
			count++
		} else if name, _ := z.TagName(); kind == html.StartTagToken && string(name) == "br" {
			count++
		}
	}
	return count
}

// htmlWriter writes the cleaned markup of one element: only the elements and
// attributes the block converters represent, with text escaped and its
// white space collapsed as a browser shows it.
type htmlWriter struct {
	c    *htmlConverter
	line int
	out  bytes.Buffer
	// text records whether the markup has visible text; items whether a list has items.
	text, items          bool
	links, scripts, mark int
}

func (w *htmlWriter) drop(tag, attribute, reason string) { w.c.drop(w.line, tag, attribute, reason) }

// attributes reports every attribute of an element whose attributes no
// native block keeps.
func (w *htmlWriter) attributes(n *html.Node) {
	for _, attr := range n.Attr {
		w.drop(n.Data, attr.Key, "unsupported_attribute")
	}
}

func (w *htmlWriter) inline(nodes []*html.Node) {
	for _, n := range nodes {
		w.node(n)
	}
}

func (w *htmlWriter) node(n *html.Node) {
	switch n.Type {
	case html.TextNode:
		w.writeText(n.Data)
	case html.CommentNode:
		w.drop("", "", "comment")
	case html.ElementNode:
		w.element(n)
	}
}

func (w *htmlWriter) writeText(text string) {
	text = collapseHTMLSpace(text)
	if strings.IndexFunc(text, func(r rune) bool { return !unicode.IsSpace(r) }) >= 0 {
		w.text = true
	}
	w.out.WriteString(stdlibHTML.EscapeString(text))
}

func (w *htmlWriter) element(n *html.Node) {
	switch name := n.Data; {
	case name == "br":
		w.attributes(n)
		w.out.WriteString("<br>")
	case name == "a":
		w.link(n)
	case name == "img":
		w.drop("img", "", "unsupported_image")
	case name == "strong" || name == "b" || name == "em" || name == "i" || name == "s" || name == "strike" ||
		name == "del" || name == "code" || name == "sup" || name == "sub":
		script := name == "sup" || name == "sub"
		if w.mark >= maxHTMLMarkDepth || (script && w.scripts > 0) {
			// A native run carries one baseline shift.
			w.unwrap(n, false)
			return
		}
		w.attributes(n)
		w.mark++
		if script {
			w.scripts++
		}
		w.out.WriteString("<" + name + ">")
		w.inline(children(n))
		w.out.WriteString("</" + name + ">")
		w.mark--
		if script {
			w.scripts--
		}
	default:
		switch htmlRoleOf(name) {
		case htmlOpaque:
			w.drop(name, "", "unsupported_element")
		case htmlInline:
			w.unwrap(n, false)
		default:
			w.unwrap(n, true)
		}
	}
}

// unwrap keeps the content of an element without the element. A block-level
// element keeps its words apart from its neighbours.
func (w *htmlWriter) unwrap(n *html.Node, block bool) {
	w.drop(n.Data, "", "unwrapped_element")
	if block {
		w.out.WriteByte(' ')
	}
	w.inline(children(n))
	if block {
		w.out.WriteByte(' ')
	}
}

// link keeps a link whose target a native link can hold: an https URL or a
// path on this site.
func (w *htmlWriter) link(n *html.Node) {
	if w.links > 0 || w.mark >= maxHTMLMarkDepth {
		w.unwrap(n, false)
		return
	}
	var link content.RichTextLink
	hasHref := false
	for _, attr := range n.Attr {
		switch {
		case attr.Namespace == "" && attr.Key == "href" && !hasHref:
			link.Href, hasHref = strings.Trim(attr.Val, htmlWhitespace), true
		case attr.Namespace == "" && attr.Key == "target" && link.Target == "":
			link.Target = attr.Val
		case attr.Namespace == "" && attr.Key == "rel" && link.Rel == "":
			link.Rel = attr.Val
		default:
			w.drop("a", attr.Key, "unsupported_attribute")
		}
	}
	if !hasHref {
		w.unwrap(n, false)
		return
	}
	for {
		rejected := link.Normalize()
		if rejected == "" {
			break
		}
		switch rejected {
		case "target":
			w.drop("a", "target", "unsupported_attribute")
			link.Target = ""
		case "rel":
			w.drop("a", "rel", "unsupported_attribute")
			link.Rel = ""
		default:
			w.drop("a", "href", "unsupported_link")
			w.inline(children(n))
			return
		}
	}
	w.out.WriteString(`<a href="` + stdlibHTML.EscapeString(link.Href) + `"`)
	if link.Target != "" {
		w.out.WriteString(` target="` + link.Target + `"`)
	}
	if link.Rel != "" {
		w.out.WriteString(` rel="` + stdlibHTML.EscapeString(link.Rel) + `"`)
	}
	w.out.WriteString(">")
	w.links++
	w.mark++
	w.inline(children(n))
	w.links--
	w.mark--
	w.out.WriteString("</a>")
}

// list writes a list and returns the id of the outermost one. A nested list
// stays nested when it closes its item; otherwise it is unwrapped.
func (w *htmlWriter) list(n *html.Node, depth int) string {
	anchor := ""
	ordered := n.Data == "ol"
	var attrs strings.Builder
	for _, attr := range n.Attr {
		value := strings.Trim(attr.Val, htmlWhitespace)
		switch {
		case attr.Namespace != "":
			w.drop(n.Data, attr.Key, "unsupported_attribute")
		case attr.Key == "id" && depth == 1 && anchor == "":
			anchor = attr.Val
		case ordered && attr.Key == "start" && !strings.Contains(attrs.String(), " start="):
			start, err := strconv.ParseInt(value, 10, 32)
			if err != nil {
				w.drop(n.Data, attr.Key, "unsupported_attribute")
				continue
			}
			attrs.WriteString(` start="` + strconv.FormatInt(start, 10) + `"`)
		case ordered && attr.Key == "reversed" && !strings.Contains(attrs.String(), " reversed"):
			attrs.WriteString(" reversed")
		case ordered && attr.Key == "type" && len(attr.Val) == 1 && strings.Contains("1aAiI", attr.Val) &&
			!strings.Contains(attrs.String(), " type="):
			attrs.WriteString(` type="` + attr.Val + `"`)
		default:
			w.drop(n.Data, attr.Key, "unsupported_attribute")
		}
	}
	w.out.WriteString("<" + n.Data + attrs.String() + ">")
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		switch {
		case child.Type == html.TextNode && htmlSpace(child.Data):
		case child.Type == html.CommentNode:
			w.drop("", "", "comment")
		case child.Type == html.ElementNode && child.Data == "li":
			w.attributes(child)
			w.item(children(child), depth)
		case child.Type == html.ElementNode && htmlRoleOf(child.Data) == htmlOpaque:
			w.drop(child.Data, "", "unsupported_element")
		case child.Type == html.ElementNode:
			// Content a list cannot hold directly becomes its own item.
			w.drop(child.Data, "", "unwrapped_element")
			w.item(children(child), depth)
		default:
			w.drop(n.Data, "", "unsupported_structure")
			w.item([]*html.Node{child}, depth)
		}
	}
	w.out.WriteString("</" + n.Data + ">")
	return anchor
}

func (w *htmlWriter) item(nodes []*html.Node, depth int) {
	w.items = true
	w.out.WriteString("<li>")
	last := len(nodes) - 1
	for last >= 0 && (nodes[last].Type == html.CommentNode || nodes[last].Type == html.TextNode && htmlSpace(nodes[last].Data)) {
		last--
	}
	var nested *html.Node
	if last >= 0 && nodes[last].Type == html.ElementNode && (nodes[last].Data == "ul" || nodes[last].Data == "ol") &&
		depth < maxImportedListDepth && hasListItems(nodes[last]) {
		nested = nodes[last]
	}
	for _, n := range nodes {
		if n != nested {
			w.node(n)
		}
	}
	if nested != nil {
		w.list(nested, depth+1)
	}
	w.out.WriteString("</li>")
}

func hasListItems(n *html.Node) bool {
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode || child.Type == html.TextNode && !htmlSpace(child.Data) {
			return true
		}
	}
	return false
}

// quoted writes the content of a quotation as its paragraphs.
func (w *htmlWriter) quoted(nodes []*html.Node) {
	for _, n := range nodes {
		if n.Type != html.ElementNode {
			w.node(n)
			continue
		}
		switch role := htmlRoleOf(n.Data); {
		case n.Data == "p":
			w.attributes(n)
			w.quoteParagraph(children(n))
		case role == htmlInline || role == htmlOpaque || role == htmlImage:
			w.node(n)
		case role == htmlTransparent || n.Data == "ul" || n.Data == "ol" || n.Data == "blockquote" || n.Data == "figure":
			w.drop(n.Data, "", "unwrapped_element")
			w.out.WriteByte(' ')
			w.quoted(children(n))
			w.out.WriteByte(' ')
		default:
			w.drop(n.Data, "", "unwrapped_element")
			w.quoteParagraph(children(n))
		}
	}
}

// quoteParagraph writes one paragraph of a quotation unless it has no text.
func (w *htmlWriter) quoteParagraph(nodes []*html.Node) {
	start, text := w.out.Len(), w.text
	w.text = false
	w.out.WriteString("<p>")
	w.inline(nodes)
	w.out.WriteString("</p>")
	if !w.text {
		w.out.Truncate(start)
	}
	w.text = w.text || text
}

// plain returns the text of a caption. Native captions hold no marks.
func (w *htmlWriter) plain(nodes []*html.Node) string {
	var text strings.Builder
	var walk func([]*html.Node)
	walk = func(nodes []*html.Node) {
		for _, n := range nodes {
			switch {
			case n.Type == html.TextNode:
				text.WriteString(n.Data)
			case n.Type == html.CommentNode:
				w.drop("", "", "comment")
			case n.Type != html.ElementNode:
			case n.Data == "br":
				w.attributes(n)
				text.WriteByte(' ')
			case n.Data == "img":
				w.drop("img", "", "unsupported_image")
			case htmlRoleOf(n.Data) == htmlOpaque:
				w.drop(n.Data, "", "unsupported_element")
			default:
				w.drop(n.Data, "", "unwrapped_element")
				text.WriteByte(' ')
				walk(children(n))
				text.WriteByte(' ')
			}
		}
	}
	walk(nodes)
	return collapseHTMLText(text.String())
}

// collapseHTMLSpace turns each run of HTML white space into one space. A
// non-breaking space is text.
func collapseHTMLSpace(text string) string {
	var out strings.Builder
	space := false
	for _, r := range text {
		if strings.ContainsRune(htmlWhitespace, r) {
			if !space {
				out.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		out.WriteRune(r)
	}
	return out.String()
}

func collapseHTMLText(text string) string {
	return strings.Trim(collapseHTMLSpace(text), " ")
}

// normalizeBlockText collapses the spaces the cleaned markup left between
// runs, and trims them at the edges of each paragraph, item and line, as a
// browser shows the source.
func normalizeBlockText(attrs any) {
	switch attrs := attrs.(type) {
	case map[string]string:
		attrs["text"] = collapseHTMLText(attrs["text"])
	case map[string]any:
		if text, ok := attrs["text"].(string); ok {
			attrs["text"] = collapseHTMLText(text)
		}
		if document, ok := attrs["document"].(richNode); ok {
			normalizeDocument(&document)
			attrs["document"] = document
		}
	case map[string]richNode:
		document := attrs["document"]
		normalizeDocument(&document)
		attrs["document"] = document
	case richHeadingAttrs:
		// A value copy: the caller's block holds the same slices.
		normalizeDocument(&attrs.Document)
	case *importedList:
		normalizeList(attrs)
	}
}

func normalizeDocument(document *richNode) {
	for index := range document.Content {
		document.Content[index].Content = normalizeRuns(document.Content[index].Content)
	}
}

func normalizeList(list *importedList) {
	for index := range list.Items {
		list.Items[index].Content = normalizeRuns(list.Items[index].Content)
		if list.Items[index].List != nil {
			normalizeList(list.Items[index].List)
		}
	}
}

func normalizeRuns(nodes []richNode) []richNode {
	out := nodes[:0]
	space := true
	trimEnd := func() {
		for len(out) > 0 && out[len(out)-1].Type == "text" {
			last := &out[len(out)-1]
			last.Text = strings.TrimRight(last.Text, " ")
			if last.Text != "" {
				return
			}
			out = out[:len(out)-1]
		}
	}
	for _, node := range nodes {
		if node.Type != "text" {
			trimEnd()
			out = append(out, node)
			space = true
			continue
		}
		var text strings.Builder
		for _, r := range node.Text {
			if r == ' ' {
				if space {
					continue
				}
				space = true
			} else {
				space = false
			}
			text.WriteRune(r)
		}
		if text.Len() == 0 {
			continue
		}
		node.Text = text.String()
		out = append(out, node)
	}
	trimEnd()
	return out
}
