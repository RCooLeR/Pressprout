package editorialai

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
)

const insertionToolName = "propose_body_blocks"

// ProposeInsertions uses the explicit brief, the saved edition's language and
// any selected guide. The editor controls where to stage proposed blocks.
func (o *Ollama) ProposeInsertions(ctx context.Context, input CompositionInput) ([]CompositionBlock, error) {
	if err := ValidateCompositionInput(input); err != nil {
		return nil, err
	}
	parameters := map[string]any{
		"type": "object", "required": []string{"blocks"}, "additionalProperties": false,
		"properties": map[string]any{"blocks": proposedBlocksSchema()},
	}
	const prompt = "Write additional body text for a saved article in the requested locale, based on the editor's brief. " +
		"Call propose_body_blocks exactly once with one to eight ordered paragraph or heading blocks. " +
		"Use plain text. Include only the requested additions. Never invent statistics, sources or quotations. " +
		"The editor will review each block and choose the insertion point."
	var example toolCall
	example.Function.Name = insertionToolName
	example.Function.Arguments = []byte(`{"blocks":[{"kind":"heading","text":"Reading hours"},{"kind":"paragraph","text":"Check the opening hours before you visit."}]}`)
	calls, err := o.chat(ctx, input, withWritingGuidePolicy(prompt, input.WritingGuide), insertionToolName, parameters, 1, []chatMessage{
		{Role: "user", Content: `{"locale":"en","brief":"Add a heading about reading hours and a short reminder to check opening hours."}`},
		{Role: "assistant", ToolCalls: []toolCall{example}},
		{Role: "tool", ToolName: insertionToolName, Content: "Example additions received for review."},
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Blocks []CompositionBlock `json:"blocks"`
	}
	if len(calls) != 1 || calls[0].Function.Name != insertionToolName || jsonv2.Unmarshal(calls[0].Function.Arguments, &out, jsonv2.RejectUnknownMembers(true)) != nil {
		return nil, errors.New("invalid block insertion tool call")
	}
	if err := ValidateProposedBlocks(out.Blocks); err != nil {
		return nil, err
	}
	return out.Blocks, nil
}
