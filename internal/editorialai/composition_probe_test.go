package editorialai

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
)

type compositionProbeTransport struct {
	base http.RoundTripper
	t    *testing.T
}

func (p compositionProbeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := p.base.RoundTrip(request)
	if err != nil || request.URL.Path != "/api/chat" {
		return response, err
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return response, err
	}
	_ = response.Body.Close()
	response.Body = io.NopCloser(bytes.NewReader(data))
	var reply struct {
		DoneReason string `json:"done_reason"`
		EvalCount  int    `json:"eval_count"`
		Message    struct {
			Content   string     `json:"content"`
			Thinking  string     `json:"thinking"`
			ToolCalls []toolCall `json:"tool_calls"`
		} `json:"message"`
	}
	if json.Unmarshal(data, &reply) != nil {
		p.t.Log("model returned invalid response JSON")
		return response, nil
	}
	p.t.Logf("response bytes=%d done_reason=%q eval_count=%d calls=%d prose_bytes=%d thinking_bytes=%d", len(data), reply.DoneReason, reply.EvalCount, len(reply.Message.ToolCalls), len(reply.Message.Content), len(reply.Message.Thinking))
	for index, call := range reply.Message.ToolCalls {
		var composition Composition
		decodeErr := json.Unmarshal(call.Function.Arguments, &composition)
		kinds := make([]string, 0, len(composition.Blocks))
		for _, block := range composition.Blocks {
			if block.Kind == "heading" || block.Kind == "paragraph" {
				kinds = append(kinds, block.Kind)
			} else {
				kinds = append(kinds, "invalid")
			}
		}
		p.t.Logf("call=%d expected_name=%t decoded=%t title_bytes=%d block_count=%d block_kinds=%v valid=%t", index, call.Function.Name == compositionToolName, decodeErr == nil, len(composition.Title), len(composition.Blocks), kinds, ValidateComposition(composition) == nil)
	}
	return response, nil
}

// TestComposeLocalStructureProbe reports only counts and schema outcomes from a
// synthetic brief. It never logs prompts, generated text or response bodies.
func TestComposeLocalStructureProbe(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_OLLAMA_COMPOSITION_PROBE") != "1" {
		t.Skip("set PRESSPROUT_TEST_OLLAMA_COMPOSITION_PROBE=1 for the local model structure probe")
	}
	model := os.Getenv("PRESSPROUT_TEST_OLLAMA_MODEL")
	if model == "" {
		t.Fatal("set PRESSPROUT_TEST_OLLAMA_MODEL to an installed local tools model")
	}
	client, err := NewOllama("http://127.0.0.1:11434", model)
	if err != nil {
		t.Fatal(err)
	}
	client.client.Transport = compositionProbeTransport{base: client.client.Transport, t: t}
	succeeded := 0
	for attempt := 1; attempt <= 3; attempt++ {
		composition, err := client.Compose(t.Context(), CompositionInput{Locale: "uk", Brief: "Напиши українською статтю про весняну розсаду. Запропонуй заголовок та рівно три блоки в такому порядку: заголовок розділу, абзац про полив та абзац про освітлення. Кожен абзац має бути окремим блоком."})
		if err != nil {
			t.Logf("attempt=%d rejected=%v", attempt, err)
			continue
		}
		if len(composition.Blocks) != 3 || composition.Blocks[0].Kind != "heading" || composition.Blocks[1].Kind != "paragraph" || composition.Blocks[2].Kind != "paragraph" {
			t.Logf("attempt=%d valid composition ignored requested block order", attempt)
			continue
		}
		succeeded++
	}
	t.Logf("requested structure successes=%d/3", succeeded)
	if succeeded != 3 {
		t.Fatal("model did not reliably produce the requested valid structure")
	}
}

func TestSuggestLocalPlatformProbe(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_OLLAMA_COMPOSITION_PROBE") != "1" {
		t.Skip("enable the local model probe explicitly")
	}
	model := os.Getenv("PRESSPROUT_TEST_OLLAMA_MODEL")
	if model == "" {
		t.Fatal("select an installed local tools model")
	}
	client, err := NewOllama("http://127.0.0.1:11434", model)
	if err != nil {
		t.Fatal(err)
	}
	input := Input{Locale: "uk", Brief: "Запропонуй два індивідуальні оновлення. Для social_title запропонуй «Як виростити весняну розсаду», для twitter_description запропонуй «Поради про весняну розсаду». Виклич інструмент для кожного поля окремо.", Fields: map[string]string{"social_title": "Стара назва для друзів", "twitter_description": ""}}
	complete := 0
	for attempt := 1; attempt <= 3; attempt++ {
		changes, err := client.Suggest(t.Context(), input)
		if err != nil {
			t.Logf("attempt=%d rejected=%v", attempt, err)
			continue
		}
		fields := make([]string, 0, len(changes))
		for _, change := range changes {
			fields = append(fields, change.Field)
		}
		t.Logf("attempt=%d returned_count=%d fields=%v", attempt, len(changes), fields)
		if len(changes) == 2 {
			complete++
		}
	}
	t.Logf("both requested fields=%d/3; subsets remain valid", complete)
}
