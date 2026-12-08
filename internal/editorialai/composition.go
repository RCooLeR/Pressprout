package editorialai

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"strings"
	"unicode"

	"github.com/RCooLeR/Pressprout/internal/content"
)

const compositionToolName = "propose_draft"

// CompositionInput supplies the canonical locale and an editor's brief of up to
// 4096 bytes, for either a new draft or additions to an existing article.
type CompositionInput struct {
	Locale       string `json:"locale"`
	Brief        string `json:"brief"`
	WritingGuide string `json:"writing_guide,omitempty"`
}

// Composition is an unsaved proposal requiring editorial review before creation.
type Composition struct {
	Title  string             `json:"title"`
	Blocks []CompositionBlock `json:"blocks"`
}

// CompositionBlock contains ordered root paragraph or heading plain text.
type CompositionBlock struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// ValidateCompositionInput checks the locale and bounded UTF-8 editorial brief.
func ValidateCompositionInput(input CompositionInput) error {
	if strings.TrimSpace(input.Locale) == "" || len(input.Locale) > 64 || !plainText(input.Locale) ||
		strings.IndexFunc(input.Locale, unicode.IsControl) != -1 || !ValidBrief(input.Brief) || !content.ValidWritingGuide(input.WritingGuide) {
		return errors.New("invalid composition input")
	}
	return nil
}

// ValidateComposition requires a single-line title and one to eight root blocks.
// Title is bounded to 1024 bytes, blocks to 8192 each and 24576 bytes in total.
// Headings are single-line plain text; paragraphs may contain line breaks.
func ValidateComposition(composition Composition) error {
	if strings.TrimSpace(composition.Title) == "" || len(composition.Title) > 1024 || !singleLine(composition.Title) {
		return errors.New("invalid composition")
	}
	return ValidateProposedBlocks(composition.Blocks)
}

// ValidateProposedBlocks checks the shared wire format for new articles and
// insertions into saved drafts before the desk assigns native block IDs.
func ValidateProposedBlocks(blocks []CompositionBlock) error {
	if len(blocks) < 1 || len(blocks) > 8 {
		return errors.New("expected one to eight proposed blocks")
	}
	total := 0
	for _, block := range blocks {
		total += len(block.Text)
		if strings.TrimSpace(block.Text) == "" || len(block.Text) > maxTextBytes || !plainText(block.Text) || (block.Kind != "paragraph" && block.Kind != "heading") || (block.Kind == "heading" && !singleLine(block.Text)) {
			return errors.New("invalid composition block")
		}
	}
	if total > 24576 {
		return errors.New("composition exceeds text limit")
	}
	return nil
}

func singleLine(value string) bool {
	return plainText(value) && strings.IndexFunc(value, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }) == -1
}

// Compose proposes a new draft with exactly one native typed tool call.
// It shares Suggest's local model preflight, transport bounds and inference deadline.
// It creates no content and never treats model prose as a composition.
func (o *Ollama) Compose(ctx context.Context, input CompositionInput) (Composition, error) {
	if err := ValidateCompositionInput(input); err != nil {
		return Composition{}, err
	}
	parameters := map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"title", "blocks"},
		"properties": map[string]any{
			"title":  map[string]any{"type": "string", "description": "The article title, in the requested locale. A single line of plain text.", "minLength": 1, "maxLength": 1024},
			"blocks": proposedBlocksSchema(),
		},
	}
	calls, err := o.chat(ctx, input, withWritingGuidePolicy(compositionPrompt, input.WritingGuide), compositionToolName, parameters, 1, compositionExample())
	if err != nil {
		return Composition{}, err
	}
	var composition Composition
	if len(calls) != 1 || calls[0].Function.Name != compositionToolName || jsonv2.Unmarshal(calls[0].Function.Arguments, &composition, jsonv2.RejectUnknownMembers(true)) != nil {
		return Composition{}, errors.New("invalid composition tool call")
	}
	if err := ValidateComposition(composition); err != nil {
		return Composition{}, err
	}
	return composition, nil
}

func proposedBlocksSchema() map[string]any {
	return map[string]any{"type": "array", "description": "Ordered article body blocks. Each requested section heading and each separate paragraph must be its own block. Do not include the article title as a block.", "minItems": 1, "maxItems": 8, "items": map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"kind", "text"},
		"properties": map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"paragraph", "heading"}},
			"text": map[string]any{"type": "string", "description": "Plain text for this individual block. Keep paragraphs short and separate. Headings must be single-line.", "minLength": 1, "maxLength": maxTextBytes}},
	}}
}

// The fixed example anchors the nested native tool arguments. With instructions
// alone, the local model can stop without returning any tool call. These three
// static messages are followed by exactly the current user input in one request.
func compositionExample() []chatMessage {
	var call toolCall
	call.Function.Name = compositionToolName
	call.Function.Arguments = []byte(`{"title":"Garden observations","blocks":[{"kind":"paragraph","text":"Take a moment to observe the garden."}]}`)
	return []chatMessage{
		{Role: "user", Content: `{"locale":"en","brief":"Write a title and one short paragraph about observing a garden."}`},
		{Role: "assistant", ToolCalls: []toolCall{call}},
		{Role: "tool", ToolName: compositionToolName, Content: "Example proposal received for editorial review."},
	}
}

const compositionPrompt = "You are an editorial drafting assistant. " +
	"Your response MUST call propose_draft exactly once. " +
	"Put the complete draft inside that one call: title is a string; blocks is an array of objects, each with exactly kind and text. " +
	"kind must be paragraph or heading. " +
	"The article title is not a body block. " +
	"Follow the brief and its requested block count and order in the requested locale. " +
	"Use 1 to 8 ordered blocks. " +
	"Keep each paragraph concise, usually 1 to 3 sentences. " +
	"Use single-line plain text for the title and headings. " +
	"Use at most 8192 UTF-8 bytes per block and 24576 bytes total. " +
	"Do not output prose instead of calling the tool and do not emit an empty response. " +
	"Do not invent statistics, quotes or sources. " +
	"Do not save or publish. " +
	"All output requires human review."
