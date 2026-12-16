package content

import (
	"bytes"
	"encoding/json"
	"iter"

	"github.com/google/uuid"
)

// PublicBlocks supplies the same visible text to article rendering, feeds and
// search. It also understands legacy arrays of paragraph and heading blocks.
func PublicBlocks(body json.RawMessage) []Block {
	return PublicBlocksWithModules(body, nil)
}

// PublicBlocksWithModules leaves a position in the presentation tree for each
// module envelope accepted by the host. Search and feeds use PublicBlocks and
// therefore only index text that can be derived from the revision itself.
func PublicBlocksWithModules(body json.RawMessage, module func(ModuleBlock) bool) []Block {
	blocks, _ := publicBlocks(body, module)
	return blocks
}

// SearchText yields the authored excerpt followed by visible block text in
// reading order. Both search indexes use this projection so opaque importer
// payloads and module attributes stay out of keyword and vector results. The
// boolean identifies projections that need rebuilding on a schema downgrade.
func SearchText(body json.RawMessage) (iter.Seq[string], bool) {
	blocks, native := publicBlocks(body, nil)
	var excerpt string
	if native {
		excerpt = ReadExcerpt(body)
	}
	return func(yield func(string) bool) {
		if excerpt != "" && !yield(excerpt) {
			return
		}
		for _, block := range blocks {
			if block.Text != "" && !yield(block.Text) || block.Caption != "" && !yield(block.Caption) {
				return
			}
		}
	}, excerpt != ""
}

// Only a readable native document can supply an authored excerpt. Legacy
// arrays have their own public block contract and never had document metadata.
func publicBlocks(body json.RawMessage, module func(ModuleBlock) bool) ([]Block, bool) {
	// Extension blocks previously used the core.image name. Inert legacy
	// payloads must not hide their valid siblings during reads.
	// ReadSEO handles retained metadata independently of the visible body.
	if blocks, versioned, err := parseBlocks(body, func(uuid.UUID, json.RawMessage) bool { return true }, false, module); versioned {
		return blocks, err == nil
	}
	return legacyPublicBlocks(body), false
}

func legacyPublicBlocks(body json.RawMessage) []Block {
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '[' {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if _, err := decoder.Token(); err != nil {
		return nil
	}
	// Reuse the input buffer for each element. Legacy arrays of scalar values
	// and unknown blocks do not need a second in-memory copy of the whole array.
	var raw json.RawMessage
	var blocks []Block
	for decoder.More() {
		if err := decoder.Decode(&raw); err != nil {
			return nil
		}
		if len(raw) == 0 || raw[0] != '{' {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			continue
		}
		var b Block
		if err := json.Unmarshal(fields["type"], &b.Type); err != nil || (b.Type != "paragraph" && b.Type != "heading") {
			continue
		}
		if err := json.Unmarshal(fields["text"], &b.Text); err != nil || b.Text == "" {
			continue
		}
		if b.Type == "heading" {
			b.Level = 2
		}
		blocks = append(blocks, b)
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim(']') || decoder.InputOffset() != int64(len(body)) {
		return nil
	}
	return blocks
}
