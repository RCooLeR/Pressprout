// Package content validates versioned native block documents and prepares their public text.
package content

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

const (
	documentFormat = "pressprout.blocks"
	// MaxBlocks bounds a single native block document by default.
	MaxBlocks = 1000
	// MaxConfigurableBlocks is the hard ceiling for stored block documents.
	MaxConfigurableBlocks = 5000
	maxRuns               = 10000
	MaxImageAltBytes      = 2048
	MaxImageCaptionBytes  = 8192
)

// ErrBlockLimit identifies a document with more blocks than can be saved.
var ErrBlockLimit = fmt.Errorf("block document exceeds the limit of %d blocks", MaxBlocks)

var blockType = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)

// Block exposes only validated presentation data. Text is the plain-text
// representation used by templates that predate structured rich text.
type Block struct {
	ID, Type, Text string
	// URL is supplied by the host after resolving a public module link.
	URL        string
	Level      int
	Paragraphs []Paragraph
	// Blockquote wraps these rich paragraphs as one authored quotation.
	Blockquote      bool
	List            *List
	ImageVersionID  uuid.UUID
	Alt, Caption    string
	Decorative      bool
	Section         *SectionPin
	Image           *BlockImage
	FieldRow        *FieldRowBinding
	PublicAggregate *PublicAggregatePresentation
	// Settings are the editor's design settings for the block, as stored. The
	// renderer resolves them against the active theme into .Design.
	Settings Design
}

// BlockImage is attached by the renderer only after the delivery grant has
// been resolved. Stored documents never supply a URL or intrinsic dimensions.
type BlockImage struct {
	URL           string
	Width, Height int
}

type Paragraph struct{ Runs []Run }

type Run struct {
	Text, Href                        string
	Break, Bold, Italic, Strike, Code bool
	Language                          string `json:"-"`
	Current                           bool   `json:"-"`
	Target                            string `json:",omitempty"`
	Rel                               string `json:",omitempty"`
	Superscript                       bool   `json:",omitempty"`
	Subscript                         bool   `json:",omitempty"`
}

type document struct {
	Format         string            `json:"format"`
	Version        int               `json:"version"`
	Blocks         []json.RawMessage `json:"blocks"`
	SEO            json.RawMessage   `json:"seo,omitempty"`
	Excerpt        json.RawMessage   `json:"excerpt,omitempty"`
	Sticky         json.RawMessage   `json:"sticky,omitempty"`
	ListBlocks     json.RawMessage   `json:"list_blocks,omitempty"`
	FieldRowBlocks json.RawMessage   `json:"field_row_blocks,omitempty"`
	Design         json.RawMessage   `json:"design,omitempty"`
}

type blockEnvelope struct {
	ID       uuid.UUID         `json:"id"`
	Type     string            `json:"type"`
	Version  int               `json:"version"`
	Attrs    json.RawMessage   `json:"attrs"`
	Children []json.RawMessage `json:"children,omitempty"`
}

// ParseBlocks returns the supported public blocks. The boolean reports whether
// the document opts into the native format. Unknown blocks stay in the original
// JSON stored by the caller and do not enter the rendering model.
func ParseBlocks(raw json.RawMessage) ([]Block, bool, error) {
	return parseBlocksWithMax(raw, nil, true, nil, MaxBlocks)
}

// ParseBlocksWithMax behaves like ParseBlocks with a caller-supplied block limit.
func ParseBlocksWithMax(raw json.RawMessage, maxBlocks int) ([]Block, bool, error) {
	return parseBlocksWithMax(raw, nil, true, nil, maxBlocks)
}

// ParseBlocksRetainingOpaqueImages permits a caller to retain exact legacy
// image envelopes it has verified against the previous immutable revision.
// Retained envelopes stay in the document and do not enter the rendering model.
func ParseBlocksRetainingOpaqueImages(raw json.RawMessage, retain func(uuid.UUID, json.RawMessage) bool) ([]Block, bool, error) {
	return parseBlocksWithMax(raw, retain, true, nil, MaxBlocks)
}

// ParseBlocksRetainingOpaqueImagesWithMax behaves like ParseBlocksRetainingOpaqueImages
// with a caller-supplied block limit.
func ParseBlocksRetainingOpaqueImagesWithMax(raw json.RawMessage, retain func(uuid.UUID, json.RawMessage) bool, maxBlocks int) ([]Block, bool, error) {
	return parseBlocksWithMax(raw, retain, true, nil, maxBlocks)
}

// ModuleBlock is an extension envelope for host preparation. Its attributes
// never reach a theme. Only leaf blocks have a rendering contract in v1.
type ModuleBlock struct {
	ID         uuid.UUID
	Type       string
	Version    int
	Attributes json.RawMessage
	Leaf       bool
}

// The rendering path decodes the envelope strictly once. On an opaque
// historical shape, recover just the identity so its valid siblings survive.
func presentationEnvelope(raw json.RawMessage, envelope *blockEnvelope) (bool, error) {
	if err := jsonv2.Unmarshal(raw, envelope, jsonv2.RejectUnknownMembers(true)); err == nil {
		return len(envelope.Children) == 0, nil
	}
	var identity struct {
		ID      uuid.UUID `json:"id"`
		Type    string    `json:"type"`
		Version int       `json:"version"`
	}
	err := json.Unmarshal(raw, &identity)
	*envelope = blockEnvelope{ID: identity.ID, Type: identity.Type, Version: identity.Version}
	return false, err
}

func parseBlocks(raw json.RawMessage, retainOpaqueImage func(uuid.UUID, json.RawMessage) bool, validateWrite bool, module func(ModuleBlock) bool) ([]Block, bool, error) {
	return parseBlocksWithMax(raw, retainOpaqueImage, validateWrite, module, MaxBlocks)
}

func parseBlocksWithMax(raw json.RawMessage, retainOpaqueImage func(uuid.UUID, json.RawMessage) bool, validateWrite bool, module func(ModuleBlock) bool, maxBlocks int) ([]Block, bool, error) {
	limit := maxBlocks
	if limit <= 0 {
		limit = MaxBlocks
	}
	if !validateWrite && limit < MaxConfigurableBlocks {
		limit = MaxConfigurableBlocks
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false, nil
	}
	var marker struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal(trimmed, &marker); err != nil || marker.Format != documentFormat {
		if validateWrite {
			if err := rejectIncompleteNativeDocument(trimmed); err != nil {
				return nil, true, err
			}
		}
		return nil, false, nil
	}
	var doc document
	if err := decodeObject(trimmed, &doc); err != nil || doc.Version != 1 || doc.Blocks == nil {
		return nil, true, fmt.Errorf(`expected native block document with "format": %q, "version": 1, and "blocks": [] (at most %d blocks)`, documentFormat, limit)
	}
	if len(doc.Blocks) > limit {
		if limit == MaxBlocks {
			return nil, true, ErrBlockLimit
		}
		return nil, true, fmt.Errorf("%w (configured limit %d)", ErrBlockLimit, limit)
	}
	if validateWrite {
		if len(doc.Sticky) != 0 {
			if _, err := nativeArticleSticky(trimmed, true); err != nil {
				return nil, true, err
			}
		}
		if len(doc.Excerpt) != 0 {
			if _, err := nativeExcerpt(trimmed); err != nil {
				return nil, true, err
			}
		}
		if _, err := parseSEO(doc.SEO); err != nil {
			return nil, true, err
		}
	}
	design, err := readDesign(doc.Design)
	if err != nil && validateWrite {
		return nil, true, err
	}
	// Older documents used core.list for opaque data. Only this new, explicit
	// selection may publish list content, including when both shapes coexist.
	selectedLists, err := readListSelection(trimmed, doc.ListBlocks)
	if err != nil && validateWrite {
		return nil, true, err
	}
	selectedFieldRows, err := readBlockSelection(trimmed, doc.FieldRowBlocks, "field_row_blocks")
	if err != nil && validateWrite {
		return nil, true, err
	}
	seen := make(map[uuid.UUID]bool, len(doc.Blocks))
	blocks := make([]Block, len(doc.Blocks))
	var lists []int
	remaining := max(maxRuns, limit*10)
	for index, rawBlock := range doc.Blocks {
		var envelope blockEnvelope
		var leaf bool
		var err error
		if !validateWrite {
			leaf, err = presentationEnvelope(rawBlock, &envelope)
		} else {
			err = json.Unmarshal(rawBlock, &envelope)
		}
		if err != nil || envelope.ID == uuid.Nil || len(envelope.Type) > 128 || !blockType.MatchString(envelope.Type) || envelope.Version < 1 {
			return nil, true, fmt.Errorf("blocks[%d]: expected a nonzero UUID, namespaced type and positive version", index)
		}
		if seen[envelope.ID] {
			return nil, true, fmt.Errorf("blocks[%d].id: duplicate block ID", index)
		}
		seen[envelope.ID] = true
		switch envelope.Type {
		case "core.paragraph", "core.heading", "core.rich-text", "core.image", "core.section":
			block, err := prepareBlock(rawBlock, envelope, &remaining)
			if err != nil {
				if envelope.Type == "core.image" && retainOpaqueImage != nil && retainOpaqueImage(envelope.ID, rawBlock) {
					continue
				}
				return nil, true, fmt.Errorf("blocks[%d]: %w", index, err)
			}
			blocks[index] = block
		case "core.list":
			if selectedLists[envelope.ID] {
				lists = append(lists, index)
				delete(selectedLists, envelope.ID)
			}
		case "core.field-row":
			if selectedFieldRows[envelope.ID] {
				delete(selectedFieldRows, envelope.ID)
				block, err := prepareFieldRowBlock(rawBlock)
				if err != nil && validateWrite {
					return nil, true, fmt.Errorf("blocks[%d]: %w", index, err)
				}
				blocks[index] = block
			}
		default:
			// The import source can contain unpublished metadata and raw markup.
			// Even a compiled renderer must never receive it from public delivery.
			if module != nil && envelope.Type != "wordpress.source" && !strings.HasPrefix(envelope.Type, "core.") &&
				module(ModuleBlock{envelope.ID, envelope.Type, envelope.Version, envelope.Attrs, leaf}) {
				blocks[index] = Block{ID: envelope.ID.String(), Type: envelope.Type}
			}
		}
	}
	if validateWrite && len(selectedLists) != 0 {
		return nil, true, fmt.Errorf("list_blocks: expected IDs of core.list blocks in this document")
	}
	if validateWrite && len(selectedFieldRows) != 0 {
		return nil, true, fmt.Errorf("field_row_blocks: expected IDs of core.field-row blocks in this document")
	}
	// Reserve all block IDs and existing rich-text nodes before admitting lists.
	// A previously opaque list cannot hide its siblings by using their budget.
	itemCount := 0
	for _, index := range lists {
		rawBlock := doc.Blocks[index]
		block, itemIDs, nodes, err := prepareListBlock(rawBlock)
		if err == nil {
			err = checkListBudget(seen, itemIDs, itemCount, remaining, nodes)
		}
		if err != nil {
			if !validateWrite {
				continue
			}
			return nil, true, fmt.Errorf("blocks[%d]: %w", index, err)
		}
		for itemID := range itemIDs {
			seen[itemID] = true
		}
		itemCount += len(itemIDs)
		remaining -= nodes
		blocks[index] = block
	}
	blocks = slices.DeleteFunc(blocks, func(block Block) bool { return block.Type == "" })
	for index := range blocks {
		blocks[index].Settings = design[blocks[index].ID]
	}
	return blocks, true, nil
}

func prepareBlock(raw json.RawMessage, envelope blockEnvelope, remaining *int) (Block, error) {
	if err := decodeObject(raw, &envelope); err != nil || len(envelope.Children) != 0 {
		return Block{}, fmt.Errorf("expected a block without children")
	}
	if envelope.Version == 2 && envelope.Type == "core.heading" {
		return prepareRichHeading(envelope, remaining)
	}
	if envelope.Version != 1 {
		return Block{}, fmt.Errorf("unsupported block version")
	}
	b := Block{ID: envelope.ID.String(), Type: strings.TrimPrefix(envelope.Type, "core.")}
	switch b.Type {
	case "section":
		pin, err := sectionPin(envelope)
		if err != nil {
			return Block{}, err
		}
		b.Section = &pin
	case "image":
		var attrs struct {
			VersionID  uuid.UUID `json:"version_id"`
			Alt        *string   `json:"alt"`
			Caption    *string   `json:"caption"`
			Decorative bool      `json:"decorative,omitempty"`
		}
		if err := decodeObject(envelope.Attrs, &attrs); err != nil || attrs.VersionID == uuid.Nil ||
			attrs.Alt == nil || attrs.Caption == nil || len(*attrs.Alt) > MaxImageAltBytes ||
			len(*attrs.Caption) > MaxImageCaptionBytes || strings.ContainsRune(*attrs.Alt, 0) || strings.ContainsRune(*attrs.Caption, 0) {
			return Block{}, fmt.Errorf("attrs: expected an image version ID, alt text up to %d bytes and caption up to %d bytes", MaxImageAltBytes, MaxImageCaptionBytes)
		}
		b.ImageVersionID, b.Alt, b.Caption = attrs.VersionID, *attrs.Alt, *attrs.Caption
		if attrs.Decorative && b.Alt != "" {
			return Block{}, errors.New("attrs: decorative images must have empty alt text")
		}
		b.Decorative = attrs.Decorative
	case "paragraph":
		var attrs struct {
			Text *string `json:"text"`
		}
		if err := decodeObject(envelope.Attrs, &attrs); err != nil || attrs.Text == nil {
			return Block{}, fmt.Errorf("attrs: expected paragraph text")
		}
		b.Text = *attrs.Text
	case "heading":
		var attrs struct {
			Text  *string `json:"text"`
			Level int     `json:"level"`
		}
		if err := decodeObject(envelope.Attrs, &attrs); err != nil || attrs.Text == nil || attrs.Level < 2 || attrs.Level > 6 {
			return Block{}, fmt.Errorf("attrs: expected heading text and a level from 2 through 6")
		}
		b.Text, b.Level = *attrs.Text, attrs.Level
	case "rich-text":
		var attrs struct {
			Document   json.RawMessage `json:"document"`
			Blockquote bool            `json:"blockquote,omitempty"`
		}
		if err := decodeObject(envelope.Attrs, &attrs); err != nil {
			return Block{}, fmt.Errorf("attrs: expected a rich-text document")
		}
		var err error
		b.Blockquote = attrs.Blockquote
		b.Paragraphs, b.Text, err = prepareRichText(attrs.Document, remaining)
		if err != nil {
			return Block{}, fmt.Errorf("attrs.document: %w", err)
		}
	}
	return b, nil
}

func prepareRichHeading(envelope blockEnvelope, remaining *int) (Block, error) {
	var attrs struct {
		Level    int             `json:"level"`
		Document json.RawMessage `json:"document"`
	}
	if err := decodeObject(envelope.Attrs, &attrs); err != nil || attrs.Level < 2 || attrs.Level > 6 {
		return Block{}, fmt.Errorf("attrs: expected a rich-text document and a heading level from 2 through 6")
	}
	paragraphs, text, err := prepareRichText(attrs.Document, remaining)
	if err != nil {
		return Block{}, fmt.Errorf("attrs.document: %w", err)
	}
	if len(paragraphs) != 1 {
		return Block{}, fmt.Errorf("attrs.document: expected exactly one paragraph")
	}
	return Block{ID: envelope.ID.String(), Type: "heading", Level: attrs.Level, Paragraphs: paragraphs, Text: text}, nil
}

func rejectIncompleteNativeDocument(trimmed []byte) error {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &top); err != nil {
		return nil
	}
	for _, key := range []string{"format", "seo", "excerpt", "blocks", "sticky", "list_blocks", "field_row_blocks", "design"} {
		if _, ok := top[key]; ok {
			return fmt.Errorf(`expected native block document with "format": %q, "version": 1, and "blocks": []`, documentFormat)
		}
	}
	return nil
}

func decodeObject(raw json.RawMessage, target any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return fmt.Errorf("expected a JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

// AllowedRichTextLink is the shared URL policy for native and imported text marks.
func AllowedRichTextLink(href string) bool {
	if href == "" || len(href) > 2048 || strings.ContainsRune(href, '\\') || strings.IndexFunc(href, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) >= 0 {
		return false
	}
	parsed, err := url.Parse(href)
	if err != nil || parsed.User != nil || parsed.Opaque != "" {
		return false
	}
	if parsed.Scheme != "" {
		return parsed.Scheme == "https" && parsed.Hostname() != ""
	}
	return parsed.Host == "" && !strings.HasPrefix(href, "//") && !strings.HasPrefix(parsed.Path, "//") && !strings.ContainsRune(parsed.Path, '\\')
}
