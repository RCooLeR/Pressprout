package docbundle

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// The first portable format intentionally excludes live media, section pins,
// field rows and module blocks. Those require an installation-specific resolver.
// Native content parsing then checks semantics, identity collisions, links and budgets.
type nativeDocument struct {
	Format     string        `json:"format"`
	Version    int           `json:"version"`
	Blocks     []nativeBlock `json:"blocks"`
	ListBlocks []string      `json:"list_blocks,omitempty"`
}

type nativeBlock struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Version int             `json:"version"`
	Attrs   json.RawMessage `json:"attrs"`
}

type richDocument struct {
	Type    string          `json:"type"`
	Content []richParagraph `json:"content"`
}

type richParagraph struct {
	Type    string       `json:"type"`
	Content []inlineNode `json:"content,omitempty"`
}

type inlineNode struct {
	Type  string     `json:"type"`
	Text  *string    `json:"text,omitempty"`
	Marks []textMark `json:"marks,omitempty"`
}

type textMark struct {
	Type  string          `json:"type"`
	Attrs json.RawMessage `json:"attrs,omitempty"`
}

func strict(raw []byte, target any) error {
	return jsonv2.Unmarshal(raw, target, jsonv2.RejectUnknownMembers(true))
}

func validateBody(raw json.RawMessage) error {
	if len(raw) == 0 || len(raw) > MaxBodyBytes || !jsontext.Value(raw).IsValid() {
		return errors.New("expected bounded, unambiguous native block JSON")
	}
	var doc nativeDocument
	if err := strict(raw, &doc); err != nil {
		return err
	}
	if doc.Format != "pressprout.blocks" || doc.Version != 1 || len(doc.Blocks) == 0 || len(doc.Blocks) > 1000 {
		return errors.New("expected a version 1 native document with 1 through 1000 blocks")
	}
	for index, block := range doc.Blocks {
		if err := validateBlockShape(block); err != nil {
			return fmt.Errorf("blocks[%d]: %w", index, err)
		}
	}
	blocks, native, err := content.ParseBlocks(raw)
	if err != nil {
		return err
	}
	if !native || len(blocks) != len(doc.Blocks) {
		return errors.New("every documentation block must have supported native presentation; lists require list_blocks selection")
	}
	return nil
}

func validateBlockShape(block nativeBlock) error {
	switch block.Type {
	case "core.paragraph":
		var attrs struct {
			Text *string `json:"text"`
		}
		return strict(block.Attrs, &attrs)
	case "core.heading":
		if block.Version == 1 {
			var attrs struct {
				Text  *string `json:"text"`
				Level int     `json:"level"`
			}
			return strict(block.Attrs, &attrs)
		}
		var attrs struct {
			Level    int          `json:"level"`
			Document richDocument `json:"document"`
		}
		if err := strict(block.Attrs, &attrs); err != nil {
			return err
		}
		return validateRichShape(attrs.Document)
	case "core.rich-text":
		var attrs struct {
			Document   richDocument `json:"document"`
			Blockquote bool         `json:"blockquote,omitempty"`
		}
		if err := strict(block.Attrs, &attrs); err != nil {
			return err
		}
		return validateRichShape(attrs.Document)
	case "core.list":
		return validateListShape(block.Attrs, 1)
	default:
		return errors.New("unsupported portable documentation block type")
	}
}

func validateRichShape(doc richDocument) error {
	for _, paragraph := range doc.Content {
		if err := validateInlineShape(paragraph.Content); err != nil {
			return err
		}
	}
	return nil
}

func validateInlineShape(nodes []inlineNode) error {
	for _, node := range nodes {
		for _, mark := range node.Marks {
			if mark.Type != "link" {
				continue // Native parsing rejects unsupported marks and attributes.
			}
			var attrs struct {
				Href   *string `json:"href"`
				Target *string `json:"target,omitempty"`
				Rel    *string `json:"rel,omitempty"`
			}
			if err := strict(mark.Attrs, &attrs); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateListShape(raw json.RawMessage, depth int) error {
	if depth > 8 {
		return errors.New("documentation list exceeds native depth bound")
	}
	var list struct {
		Ordered  *bool             `json:"ordered"`
		Start    *int32            `json:"start,omitempty"`
		Reversed *bool             `json:"reversed,omitempty"`
		Type     *string           `json:"type,omitempty"`
		Items    []json.RawMessage `json:"items"`
	}
	if err := strict(raw, &list); err != nil {
		return err
	}
	for _, rawItem := range list.Items {
		var item struct {
			ID      string          `json:"id"`
			Content []inlineNode    `json:"content"`
			List    json.RawMessage `json:"list,omitempty"`
		}
		if err := strict(rawItem, &item); err != nil {
			return err
		}
		if err := validateInlineShape(item.Content); err != nil {
			return err
		}
		if len(item.List) != 0 {
			if err := validateListShape(item.List, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}
