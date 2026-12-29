package importer

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/net/html"
	"github.com/RCooLeR/Pressprout/internal/content"
)

var (
	wpBlockMarker = regexp.MustCompile(`(?s)^<!--\s+(/?)wp:([a-z0-9][a-z0-9/_-]{0,63})(\s.*)?-->$`)
)

type nativeBlock struct {
	ID      uuid.UUID `json:"id"`
	Type    string    `json:"type"`
	Version int       `json:"version"`
	Attrs   any       `json:"attrs"`
}

func convertBody(namespace uuid.UUID, item sourceItem, inline *inlineImageConversion, seo *content.SEO, lists *listConversion) (json.RawMessage, int, int, error) {
	blocks, listIDs, unsupported := convertBlocks(namespace, item.Body, inline, lists)
	converted := len(blocks)
	blocks = append(blocks, nativeBlock{ID: uuid.NewSHA1(namespace, []byte("source")), Type: "wordpress.source", Version: 1, Attrs: item})
	doc := struct {
		Format     string        `json:"format"`
		Version    int           `json:"version"`
		Blocks     []nativeBlock `json:"blocks"`
		SEO        *content.SEO  `json:"seo,omitempty"`
		ListBlocks []uuid.UUID   `json:"list_blocks,omitempty"`
		Excerpt    string        `json:"excerpt,omitempty"`
		Sticky     bool          `json:"sticky,omitempty"`
	}{"pressprout.blocks", 1, blocks, seo, listIDs, item.nativeExcerpt, item.nativeSticky}
	// Stored source markup is just JSON text. Only the static native blocks
	// above reach Go's contextually escaped presentation model.
	raw, err := json.Marshal(doc)
	return raw, converted, unsupported, err
}

func convertBlocks(namespace uuid.UUID, body string, inline *inlineImageConversion, lists *listConversion) ([]nativeBlock, []uuid.UUID, int) {
	const maxBlocks = content.MaxBlocks
	const maxRichNodes = 20000
	var blocks []nativeBlock
	var listSources []listSource
	var headingNodes []int
	unsupported, richNodes, textBlocks, headingOccurrences := 0, 0, 0, 0
	add := func(kind, fragment, open, close string) {
		blockType, attrs, nodes, ok := convertStaticBlock(kind, fragment)
		if kind == "heading" || blockType == "core.heading" {
			headingOccurrences++
		}
		if heading, richHeading := attrs.(richHeadingAttrs); richHeading {
			if close != "" || !supportedRichHeadingMarker(open, heading.Level) || !supportedRichHeadingAttributes(fragment) {
				unsupported++
				return
			}
			// Keep the IDs and budget priority of previously supported imports.
			id := uuid.NewSHA1(namespace, []byte("rich-heading:"+strconv.Itoa(headingOccurrences)))
			blocks = append(blocks, nativeBlock{ID: id, Type: blockType, Version: 2, Attrs: attrs})
			headingNodes = append(headingNodes, nodes)
			return
		}
		if !ok || textBlocks >= maxBlocks || richNodes+nodes > maxRichNodes {
			unsupported++
			return
		}
		richNodes += nodes
		blocks = append(blocks, nativeBlock{ID: uuid.NewSHA1(namespace, []byte("block:"+strconv.Itoa(textBlocks))), Type: blockType, Version: 1, Attrs: attrs})
		textBlocks++
	}
	markers := markBlocks(body)
	if inline != nil || lists != nil {
		listDepth := 0
		for _, marker := range markers {
			name := strings.TrimPrefix(marker.name, "core/")
			if inline != nil && !marker.closing && name == "image" {
				inline.observed++
			}
			if lists != nil && name == "list" {
				if marker.closing {
					listDepth = max(0, listDepth-1)
				} else {
					// Count a list inside an opaque group as unconverted. A
					// nested list inside a converted list belongs to that tree.
					if listDepth == 0 {
						lists.observed++
					}
					if !marker.selfClosing {
						listDepth++
					}
				}
			}
		}
	}
	if len(markers) == 0 {
		if strings.TrimSpace(body) != "" {
			add("", body, "", "")
		}
	} else {
		// Convert complete top-level static blocks.
		var stack []string
		start, freeformStart := 0, 0
		malformed := false
		var opening blockMarker
		for _, marker := range markers {
			name := strings.TrimPrefix(marker.name, "core/")
			// The list parser validates markers against the HTML structure.
			// A malformed item marker must not consume later sibling blocks.
			if lists != nil && len(stack) > 0 && stack[0] == "list" && (name != "list" || marker.selfClosing) {
				continue
			}
			if !marker.closing {
				if len(stack) == 0 {
					if strings.TrimSpace(body[freeformStart:marker.start]) != "" {
						unsupported++
					}
				}
				if marker.selfClosing {
					if len(stack) == 0 {
						unsupported++
						freeformStart = marker.end
					}
					continue
				}
				if len(stack) == 0 {
					start = marker.end
					opening = marker
				}
				stack = append(stack, name)
				continue
			}
			if len(stack) == 0 || stack[len(stack)-1] != name {
				unsupported++
				malformed = true
				break
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				fragment := body[start:marker.start]
				if inline != nil && name == "image" {
					if marker.attributes != "" {
						unsupported++
					} else if block, ok := inline.convert(namespace, opening.attributes, fragment, maxBlocks); ok {
						blocks = append(blocks, block)
					} else {
						unsupported++
					}
				} else if lists != nil && name == "list" {
					listSources = append(listSources, listSource{opening.attributes, marker.attributes, fragment})
					blocks = append(blocks, nativeBlock{Type: "core.list"})
				} else {
					add(name, fragment, opening.attributes, marker.attributes)
				}
				freeformStart = marker.end
			}
		}
		if !malformed && (len(stack) != 0 || strings.TrimSpace(body[freeformStart:]) != "") {
			unsupported++
		}
	}
	if inline != nil {
		// Keep the same text blocks and IDs even when adding images reaches the cap.
		available := maxBlocks - textBlocks
		kept := blocks[:0]
		for _, block := range blocks {
			if block.Type == "core.image" {
				if available == 0 {
					inline.converted--
					inline.counters["inline_image_limit"]++
					unsupported++
					continue
				}
				available--
			}
			kept = append(kept, block)
		}
		blocks = kept
		inline.finish()
	}
	var listIDs []uuid.UUID
	if len(listSources) > 0 {
		// Existing native blocks keep priority under the document budgets.
		available := maxBlocks - (len(blocks) - len(listSources) - len(headingNodes))
		nodes, items, index := maxRichNodes-richNodes, maxImportedListItems, 0
		kept := blocks[:0]
		for _, block := range blocks {
			if block.Type == "core.list" {
				source := listSources[index]
				id := uuid.NewSHA1(namespace, []byte("list:"+strconv.Itoa(index)))
				index++
				if available == 0 {
					unsupported++
					continue
				}
				attrs, usedNodes, usedItems, ok := convertList(id, source, nodes, items)
				if !ok {
					unsupported++
					continue
				}
				available--
				nodes -= usedNodes
				richNodes += usedNodes
				items -= usedItems
				lists.converted++
				listIDs = append(listIDs, id)
				block = nativeBlock{ID: id, Type: "core.list", Version: 1, Attrs: attrs}
			}
			kept = append(kept, block)
		}
		blocks = kept
	}
	if len(headingNodes) > 0 {
		available, index := maxBlocks-(len(blocks)-len(headingNodes)), 0
		kept := blocks[:0]
		for _, block := range blocks {
			if block.Type == "core.heading" && block.Version == 2 {
				nodes := headingNodes[index]
				index++
				if available == 0 || richNodes+nodes > maxRichNodes {
					unsupported++
					continue
				}
				available--
				richNodes += nodes
			}
			kept = append(kept, block)
		}
		blocks = kept
	}
	return blocks, listIDs, unsupported
}

type blockMarker struct {
	name                 string
	attributes           string
	start, end           int
	closing, selfClosing bool
}

func markBlocks(source string) []blockMarker {
	z := html.NewTokenizer(strings.NewReader(source))
	var markers []blockMarker
	offset := 0
	for tok := z.Next(); tok != html.ErrorToken; tok = z.Next() {
		raw := z.Raw()
		start := offset
		offset += len(raw)
		// Comments written inside script text, HTML attributes, or other
		// non-comment tokens cannot introduce a recoverable block.
		if tok != html.CommentToken {
			continue
		}
		parts := wpBlockMarker.FindStringSubmatch(string(raw))
		if len(parts) != 0 {
			attrs := strings.TrimSpace(parts[3])
			markers = append(markers, blockMarker{parts[2], attrs, start, offset, parts[1] != "", strings.HasSuffix(attrs, "/")})
		}
	}
	return markers
}
