package content

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"strings"
)

type containerNode struct {
	Type    string            `json:"type"`
	Content []json.RawMessage `json:"content,omitempty"`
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

func prepareRichText(raw json.RawMessage, remaining *int) ([]Paragraph, string, error) {
	var doc containerNode
	if err := decodeObject(raw, &doc); err != nil || doc.Type != "doc" || doc.Content == nil {
		return nil, "", fmt.Errorf("expected a doc node with content")
	}
	if len(doc.Content) > *remaining {
		return nil, "", fmt.Errorf("too many rich-text nodes")
	}
	*remaining -= len(doc.Content)
	paragraphs := make([]Paragraph, 0, len(doc.Content))
	var text strings.Builder
	for index, rawParagraph := range doc.Content {
		var node containerNode
		if err := decodeObject(rawParagraph, &node); err != nil || node.Type != "paragraph" {
			return nil, "", fmt.Errorf("content[%d]: expected a paragraph node", index)
		}
		if index > 0 {
			text.WriteByte('\n')
		}
		runs, err := prepareRuns(node.Content, remaining, &text)
		if err != nil {
			return nil, "", fmt.Errorf("content[%d]: %w", index, err)
		}
		paragraphs = append(paragraphs, Paragraph{Runs: runs})
	}
	return paragraphs, text.String(), nil
}

func prepareRuns(content []json.RawMessage, remaining *int, text *strings.Builder) ([]Run, error) {
	if len(content) > *remaining {
		return nil, fmt.Errorf("too many rich-text nodes")
	}
	*remaining -= len(content)
	runs := make([]Run, 0, len(content))
	for index, rawRun := range content {
		run, err := prepareRun(rawRun)
		if err != nil {
			return nil, fmt.Errorf("content[%d]: %w", index, err)
		}
		if run.Break {
			text.WriteByte('\n')
		} else {
			text.WriteString(run.Text)
		}
		runs = append(runs, run)
	}
	return runs, nil
}

func prepareRun(raw json.RawMessage) (Run, error) {
	var node inlineNode
	if err := decodeObject(raw, &node); err != nil {
		return Run{}, fmt.Errorf("expected a text or hardBreak node")
	}
	if node.Type == "hardBreak" && node.Text == nil && len(node.Marks) == 0 {
		return Run{Break: true}, nil
	}
	if node.Type != "text" || node.Text == nil || *node.Text == "" || len(node.Marks) > 6 {
		return Run{}, fmt.Errorf("expected text with at most six marks")
	}
	run := Run{Text: *node.Text}
	seen := make(map[string]bool, len(node.Marks))
	for index, mark := range node.Marks {
		if seen[mark.Type] || (mark.Type != "link" && len(mark.Attrs) != 0) {
			return Run{}, fmt.Errorf("marks[%d]: repeated mark or unexpected attributes", index)
		}
		seen[mark.Type] = true
		switch mark.Type {
		case "bold":
			run.Bold = true
		case "italic":
			run.Italic = true
		case "strike":
			run.Strike = true
		case "code":
			run.Code = true
		case "superscript":
			if run.Subscript {
				return Run{}, fmt.Errorf("marks[%d]: conflicting superscript and subscript", index)
			}
			run.Superscript = true
		case "subscript":
			if run.Superscript {
				return Run{}, fmt.Errorf("marks[%d]: conflicting superscript and subscript", index)
			}
			run.Subscript = true
		case "link":
			var attrs map[string]*string
			if err := jsonv2.Unmarshal(mark.Attrs, &attrs); err != nil {
				return Run{}, fmt.Errorf("marks[%d].attrs: expected link attributes", index)
			}
			var link RichTextLink
			for key, value := range attrs {
				if value == nil || !link.SetAttribute(key, *value) {
					return Run{}, fmt.Errorf("marks[%d].attrs: invalid link attribute", index)
				}
			}
			if key := link.Normalize(); key != "" {
				return Run{}, fmt.Errorf("marks[%d].attrs.%s: unsupported link value", index, key)
			}
			run.Href, run.Target, run.Rel = link.Href, link.Target, link.PublicRel()
		default:
			return Run{}, fmt.Errorf("marks[%d]: unsupported mark", index)
		}
	}
	return run, nil
}
