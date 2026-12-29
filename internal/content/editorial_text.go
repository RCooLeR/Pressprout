package content

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// EditorialBlockField identifies one supported root occurrence or rich text leaf.
// Rich ordinals are raw zero-based paragraph/inline positions, including breaks.
type EditorialBlockField struct {
	BlockID        uuid.UUID
	Attribute      string
	Paragraph, Run int
}

// ParseEditorialBlockField accepts only canonical, lowercase, nonzero UUIDs.
// Rich ordinals are canonical decimal values from 0 through 9999.
func ParseEditorialBlockField(field string) (EditorialBlockField, bool) {
	var result EditorialBlockField
	if len(field) > len("block:00000000-0000-0000-0000-000000000000:rich:9999:9999") {
		return result, false
	}
	parts := strings.Split(field, ":")
	if len(parts) < 2 || parts[0] != "block" {
		return result, false
	}
	id, err := uuid.Parse(parts[1])
	if err != nil || id == uuid.Nil || id.String() != parts[1] {
		return result, false
	}
	result.BlockID = id
	switch len(parts) {
	case 2:
		return result, true
	case 3:
		if parts[2] != "alt" && parts[2] != "caption" {
			return result, false
		}
		result.Attribute = parts[2]
		return result, true
	case 5:
		if parts[2] != "rich" {
			return result, false
		}
		ordinal := func(value string) (int, bool) {
			if len(value) == 0 || len(value) > 4 || (len(value) > 1 && value[0] == '0') {
				return 0, false
			}
			for _, r := range value {
				if r < '0' || r > '9' {
					return 0, false
				}
			}
			number, err := strconv.Atoi(value)
			return number, err == nil
		}
		paragraph, ok := ordinal(parts[3])
		if !ok {
			return result, false
		}
		run, ok := ordinal(parts[4])
		if !ok {
			return result, false
		}
		result.Attribute, result.Paragraph, result.Run = "rich", paragraph, run
		return result, true
	default:
		return result, false
	}
}

// ValidEditorialRichTextLeaf excludes line breaks: native rich text stores them
// as separate hardBreak nodes. Spaces, tabs and Unicode word boundaries survive.
func ValidEditorialRichTextLeaf(value string) bool {
	return len(value) <= 8192 && utf8.ValidString(value) && strings.TrimSpace(value) != "" && strings.IndexFunc(value, func(r rune) bool {
		return r == '\r' || r == '\n' || r == '\u2028' || r == '\u2029' || (unicode.IsControl(r) && r != '\t')
	}) == -1
}

// SelectDraftText extracts only the explicitly selected text from an immutable
// revision. A block selection names text on a root block or one native rich run
// by its stable ID. Missing SEO overrides stay empty so a
// selection never implicitly shares public fallbacks from the title or body.
func SelectDraftText(title string, body json.RawMessage, fields []string) (map[string]string, bool) {
	result := make(map[string]string, len(fields))
	selectedBlocks := make(map[uuid.UUID][]string)
	var needSEO bool
	for _, field := range fields {
		if _, exists := result[field]; exists {
			return nil, false
		}
		result[field] = ""
		switch field {
		case "title":
			result[field] = title
		case "seo_title", "seo_description", "social_title", "social_description", "twitter_title", "twitter_description":
			needSEO = true
		default:
			key, ok := ParseEditorialBlockField(field)
			if !ok {
				return nil, false
			}
			selectedBlocks[key.BlockID] = append(selectedBlocks[key.BlockID], field)
		}
	}
	if !needSEO && len(selectedBlocks) == 0 {
		return result, len(result) > 0
	}
	var doc document
	if err := jsonv2.Unmarshal(body, &doc); err != nil || doc.Format != documentFormat ||
		doc.Version != 1 || doc.Blocks == nil || len(doc.Blocks) > MaxConfigurableBlocks {
		return nil, false
	}
	if needSEO {
		seo, err := parseSEO(doc.SEO)
		if err != nil {
			return nil, false
		}
		for field, value := range map[string]string{
			"seo_title": seo.Title, "seo_description": seo.Description,
			"social_title": seo.SocialTitle, "social_description": seo.SocialDescription,
			"twitter_title": seo.TwitterTitle, "twitter_description": seo.TwitterDescription,
		} {
			if _, selected := result[field]; selected {
				result[field] = value
			}
		}

	}
	if len(selectedBlocks) == 0 {
		return result, true
	}
	seen := make(map[uuid.UUID]bool, len(selectedBlocks))
	remaining := maxRuns
	for _, raw := range doc.Blocks {
		var identity struct {
			ID uuid.UUID `json:"id"`
		}
		if err := jsonv2.Unmarshal(raw, &identity); err != nil {
			continue
		}
		fields, selected := selectedBlocks[identity.ID]
		if !selected {
			continue
		}
		var envelope blockEnvelope
		if seen[identity.ID] || jsonv2.Unmarshal(raw, &envelope, jsonv2.RejectUnknownMembers(true)) != nil ||
			(envelope.Type != "core.paragraph" && envelope.Type != "core.heading" && envelope.Type != "core.image" && envelope.Type != "core.rich-text") {
			return nil, false
		}
		block, err := prepareBlock(raw, envelope, &remaining)
		if err != nil {
			return nil, false
		}
		seen[identity.ID] = true
		for _, field := range fields {
			key, _ := ParseEditorialBlockField(field)
			switch {
			case key.Attribute == "alt" && block.Type == "image" && !block.Decorative:
				result[field] = block.Alt
			case key.Attribute == "caption" && block.Type == "image":
				result[field] = block.Caption
			case key.Attribute == "" && (block.Type == "paragraph" || (block.Type == "heading" && envelope.Version == 1)):
				result[field] = block.Text
			case key.Attribute == "rich" && (block.Type == "rich-text" || (block.Type == "heading" && envelope.Version == 2)):
				if key.Paragraph >= len(block.Paragraphs) || key.Run >= len(block.Paragraphs[key.Paragraph].Runs) {
					return nil, false
				}
				run := block.Paragraphs[key.Paragraph].Runs[key.Run]
				if run.Break || !ValidEditorialRichTextLeaf(run.Text) {
					return nil, false
				}
				result[field] = run.Text
			default:
				return nil, false
			}
		}
	}
	return result, len(seen) == len(selectedBlocks)
}
