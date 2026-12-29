package content

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/google/uuid"
)

const maxSectionDepth = 8
const maxSectionExpansions = 100
const maxSectionBodyBytes = 16 << 20

var ErrInvalidSection = errors.New("invalid reusable section")

type SectionPin struct {
	SectionID uuid.UUID `json:"section_id"`
	Revision  int64     `json:"revision"`
}

// SectionImageUse describes an inline image inherited from a specific pin chain.
type SectionImageUse struct {
	VersionID uuid.UUID
	Path      string
}

func sectionPin(block blockEnvelope) (SectionPin, error) {
	var pin SectionPin
	if block.Version != 1 || len(block.Children) != 0 || decodeObject(block.Attrs, &pin) != nil || pin.SectionID == uuid.Nil || pin.Revision < 1 {
		return SectionPin{}, errors.New("expected a section ID and positive pinned revision")
	}
	return pin, nil
}

func sectionDocument(raw json.RawMessage) (document, bool, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return document{}, false, nil
	}
	var format struct {
		Format string `json:"format"`
	}
	if json.Unmarshal(raw, &format) != nil || format.Format != documentFormat {
		return document{}, false, nil
	}
	var doc document
	if err := decodeObject(raw, &doc); err != nil || doc.Version != 1 || doc.Blocks == nil || len(doc.Blocks) > MaxConfigurableBlocks {
		return document{}, true, errors.New("invalid native section document")
	}
	return doc, true, nil
}

// ValidateSectionBody limits fragments to native blocks with defined delivery
// when embedded. Opaque lists and module data cannot become part of a pin.
func ValidateSectionBody(raw json.RawMessage) error {
	doc, native, err := sectionDocument(raw)
	if err != nil {
		return err
	}
	if !native {
		if bytes.Equal(bytes.TrimSpace(raw), []byte("[]")) {
			return nil
		}
		return errors.New("reusable sections need a native block document")
	}
	lists, err := readListSelection(raw, doc.ListBlocks)
	if err != nil {
		return err
	}
	for _, value := range doc.Blocks {
		var block blockEnvelope
		if decodeObject(value, &block) != nil || block.Version != 1 || len(block.Children) != 0 {
			return errors.New("reusable sections require supported leaf blocks")
		}
		switch block.Type {
		case "core.paragraph", "core.heading", "core.rich-text", "core.image", "core.section":
		case "core.list":
			if !lists[block.ID] {
				return errors.New("reusable sections cannot include opaque lists")
			}
		default:
			return errors.New("reusable sections support text, lists, inline images and pinned sections")
		}
	}
	_, _, err = ParseBlocksWithMax(raw, MaxConfigurableBlocks)
	return err
}

// SectionPinBlocks identifies root pins by their stable block IDs without
// interpreting opaque extension data.
func SectionPinBlocks(raw json.RawMessage) (map[uuid.UUID]SectionPin, error) {
	if !bytes.Contains(raw, []byte(`"core.section"`)) && !bytes.Contains(raw, []byte(`\u`)) {
		return nil, nil
	}
	doc, native, err := sectionDocument(raw)
	if err != nil || !native {
		return nil, err
	}
	pins := make(map[uuid.UUID]SectionPin)
	for _, value := range doc.Blocks {
		var block blockEnvelope
		if json.Unmarshal(value, &block) != nil || block.Type != "core.section" {
			continue
		}
		if err := decodeObject(value, &block); err != nil {
			return nil, err
		}
		pin, err := sectionPin(block)
		if err != nil {
			return nil, err
		}
		pins[block.ID] = pin
	}
	return pins, nil
}

// ExpandSections resolves the immutable section graph into the article body.
// An independent copy supplies a seed to rekey the fragment and strip its SEO.
func ExpandSections(raw json.RawMessage, source, copySeed uuid.UUID, resolve func(SectionPin) (json.RawMessage, error)) (json.RawMessage, error) {
	return ExpandSectionsRetaining(raw, source, copySeed, nil, nil, func(pin SectionPin, _ bool) (json.RawMessage, error) {
		return resolve(pin)
	})
}

// ExpandSectionsRetaining marks exact root occurrences retained from the prior
// draft. Their immutable descendants inherit that status.
func ExpandSectionsRetaining(raw json.RawMessage, source, copySeed uuid.UUID, retained map[uuid.UUID]SectionPin, image func(SectionImageUse),
	resolve func(SectionPin, bool) (json.RawMessage, error)) (json.RawMessage, error) {
	pins, err := SectionPinBlocks(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSection, err)
	}
	if len(pins) == 0 && copySeed == uuid.Nil {
		return raw, nil
	}
	root, _, _ := sectionDocument(raw)
	result := document{Format: documentFormat, Version: 1, Blocks: make([]json.RawMessage, 0)}
	if copySeed == uuid.Nil {
		result.SEO = root.SEO
		result.Excerpt = root.Excerpt
		result.Sticky = root.Sticky
		result.FieldRowBlocks = root.FieldRowBlocks
	}
	var selectedLists []uuid.UUID
	// The article's own entries (blocks and field rows) stay when it is not a copy; a section's block
	// entries follow its blocks to their expanded IDs. A repeated anchor is dropped, as the first wins.
	designs := make(map[string]Design)
	anchors := make(map[string]bool)
	keepDesign := func(id string, design Design) {
		if anchors[design.Anchor] {
			design.Anchor = ""
		}
		if design.validate() != nil {
			return
		}
		if design.Anchor != "" {
			anchors[design.Anchor] = true
		}
		designs[id] = design
	}
	sectionBlocks := make(map[string]bool)
	for id := range pins {
		sectionBlocks[id.String()] = true
	}
	if copySeed == uuid.Nil {
		for id, design := range readDesignTolerant(root.Design) {
			if !sectionBlocks[id] {
				keepDesign(id, design)
			}
		}
	}
	active := map[uuid.UUID]bool{source: true}
	replaced, totalBytes := 0, 0
	var resolveErr error
	var walk func(json.RawMessage, uuid.UUID, int, bool, string) error
	walk = func(body json.RawMessage, namespace uuid.UUID, depth int, retainedBranch bool, parentPath string) error {
		doc, native, err := sectionDocument(body)
		if err != nil || !native {
			return err
		}
		lists, err := readListSelection(body, doc.ListBlocks)
		if err != nil {
			return err
		}
		// Entries of the root document are kept above, unless it is copied under new IDs.
		var ownDesign map[string]Design
		if namespace != uuid.Nil {
			ownDesign = readDesignTolerant(doc.Design)
		}
		// A section's background images are inherited like its image blocks.
		if depth > 0 && image != nil {
			images := DesignImages(readDesignTolerant(doc.Design))
			for _, id := range slices.Sorted(maps.Keys(images)) {
				image(SectionImageUse{VersionID: images[id], Path: parentPath + "design/" + id})
			}
		}
		for _, rawBlock := range doc.Blocks {
			var block blockEnvelope
			if err := json.Unmarshal(rawBlock, &block); err != nil {
				return err
			}
			id, selectedList, original := block.ID, lists[block.ID], block.ID.String()
			if namespace != uuid.Nil {
				id = uuid.NewSHA1(namespace, block.ID[:])
			}
			if block.Type == "core.section" {
				pin, err := sectionPin(block)
				if err != nil {
					return err
				}
				replaced++
				if active[pin.SectionID] || depth >= maxSectionDepth || replaced > maxSectionExpansions {
					return errors.New("reusable section cycle or expansion limit")
				}
				keep := retainedBranch || (depth == 0 && retained[block.ID] == pin)
				fragment, err := resolve(pin, keep)
				if err != nil {
					resolveErr = err
					return err
				}
				if err := ValidateSectionBody(fragment); err != nil {
					return err
				}
				path := ""
				if image != nil {
					path = parentPath + "sections/" + block.ID.String() + "/" + pin.SectionID.String() + "/" + strconv.FormatInt(pin.Revision, 10) + "/"
				}
				active[pin.SectionID] = true
				err = walk(fragment, id, depth+1, keep, path)
				delete(active, pin.SectionID)
				if err != nil {
					return err
				}
				continue
			}
			if depth > 0 && image != nil && block.Type == "core.image" {
				// ValidateSectionBody already checked this block's envelope.
				var attrs struct {
					VersionID uuid.UUID `json:"version_id"`
				}
				if err := json.Unmarshal(block.Attrs, &attrs); err != nil {
					return err
				}
				image(SectionImageUse{VersionID: attrs.VersionID, Path: parentPath + "blocks/" + block.ID.String()})
			}
			if namespace != uuid.Nil {
				block.ID = id
				if selectedList {
					block.Attrs, err = rekeySectionList(block.Attrs, namespace)
					if err != nil {
						return err
					}
				}
				rawBlock, err = json.Marshal(block)
				if err != nil {
					return err
				}
			}
			if selectedList {
				selectedLists = append(selectedLists, id)
			}
			if design, ok := ownDesign[original]; ok {
				keepDesign(id.String(), design)
			}
			totalBytes += len(rawBlock)
			if len(result.Blocks) >= MaxConfigurableBlocks || totalBytes > maxSectionBodyBytes {
				return errors.New("expanded reusable section exceeds the body limit")
			}
			result.Blocks = append(result.Blocks, rawBlock)
		}
		return nil
	}
	if err := walk(raw, copySeed, 0, false, ""); err != nil {
		if resolveErr != nil {
			return nil, resolveErr
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalidSection, err)
	}
	if len(selectedLists) > 0 {
		result.ListBlocks, err = json.Marshal(selectedLists)
		if err != nil {
			return nil, err
		}
	}
	if len(designs) > 0 {
		result.Design, err = json.Marshal(designs)
		if err != nil {
			return nil, err
		}
	}
	expanded, err := json.Marshal(result)
	if err != nil || len(expanded) > maxSectionBodyBytes {
		return nil, fmt.Errorf("%w: expanded document exceeds the limit", ErrInvalidSection)
	}
	if _, _, err := ParseBlocksRetainingOpaqueImagesWithMax(expanded, func(uuid.UUID, json.RawMessage) bool { return true }, MaxConfigurableBlocks); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSection, err)
	}
	return expanded, nil
}

func rekeySectionList(raw json.RawMessage, namespace uuid.UUID) (json.RawMessage, error) {
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	var rewrite func(any)
	rewrite = func(value any) {
		switch node := value.(type) {
		case []any:
			for _, entry := range node {
				rewrite(entry)
			}
		case map[string]any:
			for key, entry := range node {
				if text, ok := entry.(string); key == "id" && ok {
					if id, err := uuid.Parse(text); err == nil {
						node[key] = uuid.NewSHA1(namespace, id[:]).String()
					}
					continue
				}
				rewrite(entry)
			}
		}
	}
	rewrite(fields)
	return json.Marshal(fields)
}
