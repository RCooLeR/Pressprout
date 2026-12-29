package importer

import (
	"encoding/json"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/net/html"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type ClassicReview struct {
	Body   json.RawMessage      `json:"body,omitempty"`
	Blocks int                  `json:"blocks,omitempty"`
	Held   string               `json:"held,omitempty"`
	Images []ClassicReviewImage `json:"images,omitempty"`
	Issue  *ClassicReviewIssue  `json:"issue,omitempty"`
}

type ClassicReviewIssue struct {
	Line      int    `json:"line"`
	Tag       string `json:"tag"`
	Attribute string `json:"attribute,omitempty"`
}

type ClassicReviewImage struct {
	ID         uuid.UUID `json:"id"`
	Filename   string    `json:"filename"`
	Alt        string    `json:"alt"`
	Caption    string    `json:"caption,omitempty"`
	AltMissing bool      `json:"alt_missing,omitempty"`
}

const MaxClassicReviewBlocks = content.MaxBlocks - 1

var classicBlankLine = regexp.MustCompile(`\n[\t ]*\n+`)
var classicIssueName = regexp.MustCompile(`^[a-z][a-z0-9:_-]{0,63}$`)
var classicIncompleteTag = regexp.MustCompile(`^</?([A-Za-z][A-Za-z0-9:_-]{0,63})(?:[\t\n\f />]|$)`)

type classicSourceLocation struct {
	offset         int
	tag, attribute string
}

func (p classicSourceLocation) issue(source string) *ClassicReviewIssue {
	if !classicIssueName.MatchString(p.tag) {
		return nil
	}
	issue := &ClassicReviewIssue{Line: strings.Count(source[:p.offset], "\n") + 1, Tag: p.tag}
	if classicIssueName.MatchString(p.attribute) {
		issue.Attribute = p.attribute
	}
	return issue
}

// PreviewClassicBody reads an existing source-only import without changing its
// opaque block. Block and list item IDs are stable across repeated previews.
func PreviewClassicBody(body json.RawMessage) ClassicReview {
	return PreviewClassicBodyWithImages(body, nil)
}

// PreviewClassicBodyWithImages uses explicit destination media versions for
// image placements. It never resolves or fetches the source URLs.
func PreviewClassicBodyWithImages(body json.RawMessage, mappings map[uuid.UUID]uuid.UUID) ClassicReview {
	hold := func(reason string) ClassicReview { return ClassicReview{Held: reason} }
	var document struct {
		Format  string
		Version int
		Blocks  []json.RawMessage
	}
	if json.Unmarshal(body, &document) != nil || document.Format != "pressprout.blocks" ||
		document.Version != 1 || len(document.Blocks) != 1 {
		return hold("source_only_required")
	}
	var source struct {
		ID      uuid.UUID
		Type    string
		Version int
		Attrs   struct {
			HTML string `json:"source_html"`
		}
	}
	if json.Unmarshal(document.Blocks[0], &source) != nil || source.Type != "wordpress.source" ||
		source.Version != 1 || source.ID == uuid.Nil {
		return hold("source_only_required")
	}
	blocks, lists, images, reason, issue := compileClassicFragments(source.ID, source.Attrs.HTML, mappings)
	if reason != "" {
		return ClassicReview{Held: reason, Issue: issue}
	}
	mapped := 0
	for _, img := range images {
		if version, exists := mappings[img.ID]; exists {
			if version == uuid.Nil {
				return hold("invalid_image_mapping")
			}
			mapped++
		}
	}
	if mapped != len(mappings) {
		return hold("invalid_image_mapping")
	}
	rawBlocks := make([]json.RawMessage, 0, len(blocks)+1)
	for _, block := range blocks {
		raw, err := json.Marshal(block)
		if err != nil {
			return hold("native_limits")
		}
		rawBlocks = append(rawBlocks, raw)
	}
	rawBlocks = append(rawBlocks, document.Blocks[0])
	// Preserve envelope extensions only once we know there is a native proposal.
	var envelope map[string]json.RawMessage
	if json.Unmarshal(body, &envelope) != nil {
		return hold("source_only_required")
	}
	envelope["blocks"], _ = json.Marshal(rawBlocks)
	if len(lists) != 0 {
		envelope["list_blocks"], _ = json.Marshal(lists)
	}
	proposed, err := json.Marshal(envelope)
	if err != nil || len(proposed) > storage.MaxJSONBytes {
		return hold("native_limits")
	}
	if _, _, err := content.ParseBlocks(proposed); err != nil {
		return hold("native_limits")
	}
	if mapped != len(images) {
		return ClassicReview{Held: "image_mapping_required", Images: images}
	}
	return ClassicReview{Body: proposed, Blocks: len(blocks), Images: images}
}

type classicFragment struct {
	tag, markup string
	hasImage    bool
	offset      int
}

func compileClassicFragments(namespace uuid.UUID, source string, mappings map[uuid.UUID]uuid.UUID) ([]nativeBlock, []uuid.UUID, []ClassicReviewImage, string, *ClassicReviewIssue) {
	if strings.TrimSpace(source) == "" {
		return nil, nil, nil, "empty_source", nil
	}
	if len(markBlocks(source)) != 0 {
		return nil, nil, nil, "block_editor_source", nil
	}
	if shortcode.MatchString(source) {
		return nil, nil, nil, "shortcodes", nil
	}
	// Use the same normalized source for fragment offsets and the line count.
	// CRLF, LF and lone CR each represent one line break in the retained source.
	source = strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n")
	fragments, reason, location := splitClassicFragments(source, MaxClassicReviewBlocks)
	if reason != "" {
		return nil, nil, nil, reason, location.issue(source)
	}
	var blocks []nativeBlock
	var lists []uuid.UUID
	var images []ClassicReviewImage
	nodes, items := 0, 0
	mapped := func(image ClassicReviewImage) uuid.UUID { return mappings[image.ID] }
	for _, fragment := range fragments {
		id := uuid.NewSHA1(namespace, []byte("classic:"+strconv.Itoa(len(blocks))))
		block, n, count, image, reason, location := wordpressMarkup.compileFragment(id, fragment, mapped, maxHTMLFragmentNodes-nodes, 1000-items)
		if reason != "" {
			return nil, nil, nil, reason, location.issue(source)
		}
		if image != nil {
			images = append(images, *image)
		}
		if block.Type == "core.list" {
			lists = append(lists, id)
		}
		nodes, items = nodes+n, items+count
		if nodes > maxHTMLFragmentNodes {
			return nil, nil, nil, "native_limits", nil
		}
		blocks = append(blocks, block)
	}
	if len(blocks) == 0 {
		return nil, nil, nil, "empty_source", nil
	}
	return blocks, lists, images, "", nil
}

// compileFragment converts one fragment of the splitter's shape into a native
// block. It returns the rich-text nodes and list items the block uses and the
// image it places. version names the media version for that image; a nil
// version leaves a placeholder that still lets the caller check the native
// limits. A fragment that cannot be represented returns a hold reason and,
// when one is known, its location in the source the fragment was split from.
func (m sourceMarkup) compileFragment(id uuid.UUID, fragment classicFragment, version func(ClassicReviewImage) uuid.UUID, nodeBudget, itemBudget int) (nativeBlock, int, int, *ClassicReviewImage, string, classicSourceLocation) {
	fail := func(reason string, location classicSourceLocation) (nativeBlock, int, int, *ClassicReviewImage, string, classicSourceLocation) {
		return nativeBlock{}, 0, 0, nil, reason, location
	}
	if fragment.tag == "figure" || fragment.hasImage {
		image, decorative, valid := m.image(id, fragment.markup)
		if !valid {
			return fail("unsupported_image_markup", classicSourceLocation{})
		}
		selected := version(image)
		if selected == uuid.Nil {
			// A placeholder lets us validate the native limits before asking for mappings.
			selected = id
		}
		attrs := classicImageAttrs{
			inlineImageAttrs: inlineImageAttrs{VersionID: selected, Alt: image.Alt, Caption: image.Caption},
			Decorative:       decorative,
		}
		return nativeBlock{ID: id, Type: "core.image", Version: 1, Attrs: attrs}, 0, 0, &image, "", classicSourceLocation{}
	}
	var kind string
	var attrs any
	var nodes, items int
	switch fragment.tag {
	case "blockquote":
		quote, n, reason, location := m.quote(fragment.markup, nodeBudget)
		if reason != "" {
			location.offset += fragment.offset
			return fail(reason, location)
		}
		kind, attrs, nodes = "core.rich-text", quote, n
	case "ul", "ol":
		list, n, count, converted, location := m.list(id, listSource{fragment: fragment.markup}, nodeBudget, itemBudget)
		if !converted {
			location.offset += fragment.offset
			return fail("unsupported_list", location)
		}
		kind, attrs, nodes, items = "core.list", list, n, count
	default:
		markup := fragment.markup
		if fragment.tag == "" {
			markup = classicBareParagraph(markup)
		}
		var ok bool
		kind, attrs, nodes, ok = m.staticBlock("", markup)
		if !ok {
			return fail("unsupported_inline_markup", rejectedClassicInline(fragment))
		}
	}
	blockVersion := 1
	if _, richHeading := attrs.(richHeadingAttrs); richHeading {
		blockVersion = 2
	}
	return nativeBlock{ID: id, Type: kind, Version: blockVersion, Attrs: attrs}, nodes, items, nil, "", classicSourceLocation{}
}

func classicBareParagraph(markup string) string {
	var paragraph strings.Builder
	paragraph.WriteString("<p>")
	tokens := html.NewTokenizer(strings.NewReader(strings.TrimSpace(markup)))
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		raw := string(tokens.Raw())
		if kind == html.TextToken {
			raw = strings.ReplaceAll(raw, "\n", "<br>")
		}
		paragraph.WriteString(raw)
	}
	paragraph.WriteString("</p>")
	return paragraph.String()
}

func (m sourceMarkup) quote(markup string, nodeBudget int) (map[string]any, int, string, classicSourceLocation) {
	var document richNode
	document.Type = "doc"
	z := html.NewTokenizer(strings.NewReader(markup))
	// The fragment splitter already checked the wrapper's structure.
	z.Next()
	bodyOffset := len(z.Raw())
	markup = markup[bodyOffset:]
	closing := strings.LastIndexByte(markup, '<')
	// Paragraphs inside one quotation consume rich-text nodes, not article blocks.
	fragments, reason, location := splitClassicFragments(markup[:closing], nodeBudget)
	if reason != "" {
		location.offset += bodyOffset
		return nil, 0, reason, location
	}
	if len(fragments) == 0 {
		return nil, 0, "unsupported_inline_markup", classicSourceLocation{}
	}
	nodes := 0
	for _, fragment := range fragments {
		fragment.offset += bodyOffset
		paragraph := fragment.markup
		switch fragment.tag {
		case "":
			paragraph = classicBareParagraph(paragraph)
		case "p":
		default:
			return nil, 0, "unsupported_inline_markup", classicSourceLocation{offset: fragment.offset, tag: fragment.tag}
		}
		_, runs, _, ok := m.inline(paragraph)
		if !ok {
			return nil, 0, "unsupported_inline_markup", rejectedClassicInline(fragment)
		}
		nodes += len(runs) + 1
		if nodes > nodeBudget {
			return nil, 0, "native_limits", classicSourceLocation{}
		}
		document.Content = append(document.Content, richNode{Type: "paragraph", Content: runs})
	}
	return map[string]any{"document": document, "blockquote": true}, nodes, "", classicSourceLocation{}
}

// The splitter accepts individual anchors and baseline shifts. Locate nested
// anchors or compound baseline shifts only after rich-text conversion failed.
func rejectedClassicInline(fragment classicFragment) classicSourceLocation {
	z := html.NewTokenizer(strings.NewReader(fragment.markup))
	insideLink, insideScript := false, false
	offset := fragment.offset
	for kind := z.Next(); kind != html.ErrorToken; kind = z.Next() {
		switch kind {
		case html.StartTagToken:
			name, _ := z.TagName()
			tag := string(name)
			if tag == "a" {
				if insideLink {
					return classicSourceLocation{offset: offset, tag: "a"}
				}
				insideLink = true
			} else if isScriptTag(tag) {
				if insideScript {
					return classicSourceLocation{offset: offset, tag: tag}
				}
				insideScript = true
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if tag := string(name); tag == "a" {
				insideLink = false
			} else if isScriptTag(tag) {
				insideScript = false
			}
		}
		offset += len(z.Raw())
	}
	return classicSourceLocation{}
}

// The caller normalizes line endings before splitting so all positions can be
// resolved against one source string.
func splitClassicFragments(source string, limit int) ([]classicFragment, string, classicSourceLocation) {
	z := html.NewTokenizer(strings.NewReader(source))
	var result []classicFragment
	var fragment strings.Builder
	var stack []classicSourceLocation
	var root string
	var hasImage bool
	var paragraphAttrs classicSourceLocation
	var offset, fragmentStart int
	appendText := func(raw string, start int) {
		if fragment.Len() == 0 {
			fragmentStart = start
		}
		fragment.WriteString(raw)
	}
	flush := func() bool {
		if left := strings.TrimLeftFunc(fragment.String(), unicode.IsSpace); left != "" {
			if len(result) == limit {
				return false
			}
			markup := strings.TrimRightFunc(left, unicode.IsSpace)
			result = append(result, classicFragment{tag: root, markup: markup, hasImage: hasImage,
				offset: fragmentStart + fragment.Len() - len(left)})
		}
		fragment.Reset()
		root = ""
		hasImage = false
		paragraphAttrs = classicSourceLocation{}
		return true
	}
	for kind := z.Next(); kind != html.ErrorToken; kind = z.Next() {
		raw := string(z.Raw())
		start := offset
		offset += len(raw)
		token := z.Token()
		tag := token.Data
		location := classicSourceLocation{offset: start, tag: tag}
		inList := root == "ul" || root == "ol"
		centeredImage := false
		switch kind {
		case html.TextToken:
			if len(stack) == 0 {
				if root == "img" {
					if before, after, split := strings.Cut(raw, "\n"); split && strings.TrimSpace(before) == "" {
						if !flush() {
							return nil, "native_limits", classicSourceLocation{}
						}
						start += len(before) + 1
						raw = after
					}
				}
				// Split incrementally. One text token may contain hundreds of
				// thousands of paragraphs, far exceeding the native document limits.
				for {
					boundary := classicBlankLine.FindStringIndex(raw)
					if boundary == nil {
						appendText(raw, start)
						break
					}
					appendText(raw[:boundary[0]], start)
					if !flush() {
						return nil, "native_limits", classicSourceLocation{}
					}
					start += boundary[1]
					raw = raw[boundary[1]:]
				}
				continue
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			block := tag == "p" || tag == "ul" || tag == "ol" || tag == "figure" || tag == "blockquote" ||
				(len(tag) == 2 && tag[0] == 'h' && tag[1] >= '2' && tag[1] <= '6')
			if len(stack) == 0 && block {
				if !flush() {
					return nil, "native_limits", classicSourceLocation{}
				}
				root = tag
				if tag == "p" && len(token.Attr) != 0 {
					paragraphAttrs = location
					paragraphAttrs.attribute = token.Attr[0].Key
				}
			} else if block && !inList && !(root == "blockquote" && len(stack) == 1 && tag == "p") {
				return nil, "unsupported_structure", location
			}
			if tag == "img" {
				centeredImage = len(stack) == 0 && classicCenteredImage(token)
				if root == "" && len(stack) == 0 {
					// Only the trailing whitespace can separate an image onto a new line.
					tail := strings.TrimRightFunc(fragment.String(), func(r rune) bool {
						return r != '\n' && unicode.IsSpace(r)
					})
					if centeredImage || strings.HasSuffix(tail, "\n") {
						if !flush() {
							return nil, "native_limits", classicSourceLocation{}
						}
					}
				}
				hasImage = true
				if len(stack) == 0 && strings.TrimSpace(fragment.String()) == "" {
					root = tag
				}
			}
			if isScriptTag(tag) && len(token.Attr) != 0 {
				location.attribute = token.Attr[0].Key
				return nil, "unsupported_attributes", location
			}
			inline := tag == "br" || tag == "img" || (root == "figure" && tag == "figcaption")
			if tag == "a" {
				if duplicate := content.DuplicateRichLinkAttribute(raw); duplicate != "" {
					location.attribute = duplicate
					return nil, "unsupported_attributes", location
				}
				if _, attribute := readInlineLink(token, true); attribute != "" {
					location.attribute = attribute
					if attribute == "href" {
						return nil, "unsupported_elements", location
					}
					return nil, "unsupported_attributes", location
				}
				inline = true
			} else if _, safe := safeMark(token); safe {
				inline = true
			}
			if !block && !inline && !(tag == "li" && inList) {
				return nil, "unsupported_elements", location
			}
			imageAttrs := tag == "img" || tag == "p" || tag == "figure" || tag == "figcaption"
			if !inList && !imageAttrs && tag != "ul" && tag != "ol" && tag != "a" && len(token.Attr) != 0 {
				location.attribute = token.Attr[0].Key
				return nil, "unsupported_attributes", location
			}
			if tag != "br" && tag != "img" {
				if kind != html.StartTagToken || len(stack) >= 24 {
					return nil, "unsupported_structure", location
				}
				stack = append(stack, location)
			}
		case html.EndTagToken:
			if isScriptTag(tag) {
				if remainder := scriptEndRemainder(raw, tag); remainder != "" {
					location.attribute = strings.ToLower(scriptEndAttribute(remainder))
					return nil, "unsupported_attributes", location
				}
			}
			if len(stack) == 0 || stack[len(stack)-1].tag != tag {
				return nil, "unsupported_structure", location
			}
			stack = stack[:len(stack)-1]
		default:
			return nil, "unsupported_elements", classicSourceLocation{}
		}
		appendText(raw, start)
		if root != "" && (root != "img" || centeredImage) && len(stack) == 0 {
			if paragraphAttrs.tag != "" && !hasImage {
				return nil, "unsupported_attributes", paragraphAttrs
			}
			if !flush() {
				return nil, "native_limits", classicSourceLocation{}
			}
		}
	}
	if z.Err() != io.EOF || len(stack) != 0 {
		if match := classicIncompleteTag.FindSubmatch(z.Raw()); len(match) > 1 {
			return nil, "unsupported_structure", classicSourceLocation{offset: offset, tag: strings.ToLower(string(match[1]))}
		}
		if len(stack) != 0 {
			return nil, "unsupported_structure", stack[len(stack)-1]
		}
		return nil, "unsupported_structure", classicSourceLocation{}
	}
	if !flush() {
		return nil, "native_limits", classicSourceLocation{}
	}
	return result, "", classicSourceLocation{}
}
