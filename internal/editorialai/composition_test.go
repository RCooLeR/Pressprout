package editorialai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestComposeNativeTool(t *testing.T) {
	dispatches, lookups := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			lookups++
			_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
			return
		}
		dispatches++
		var request struct {
			Tools    []struct{ Function struct{ Name string } }
			Messages []struct {
				Role, Content string
				ToolCalls     []toolCall `json:"tool_calls"`
			}
			Stream  bool
			Options map[string]float64
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Tools) != 1 || request.Tools[0].Function.Name != compositionToolName || request.Stream {
			t.Error("invalid native composition request")
		}
		if len(request.Messages) != 5 || request.Messages[1].Role != "user" || request.Messages[2].Role != "assistant" || len(request.Messages[2].ToolCalls) != 1 || request.Messages[2].ToolCalls[0].Function.Name != compositionToolName || request.Messages[3].Role != "tool" || request.Messages[4].Role != "user" {
			t.Error("missing native composition example before the current input")
		}
		if len(request.Messages) == 5 {
			if request.Messages[1].Content != compositionExample()[0].Content || request.Messages[3].Content != compositionExample()[2].Content {
				t.Error("sample must contain only fixed example text")
			}
			var actual CompositionInput
			if json.Unmarshal([]byte(request.Messages[4].Content), &actual) != nil || actual != (CompositionInput{Locale: "en", Brief: "Write about gardening"}) {
				t.Error("last user message must contain exactly the current input")
			}
		}
		if temperature, ok := request.Options["temperature"]; !ok || temperature != 0 {
			t.Error("composition must use deterministic sampling")
		}
		_, _ = w.Write([]byte(`{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":"propose_draft","arguments":{"title":"Garden notes","blocks":[{"kind":"heading","text":"Getting started"},{"kind":"paragraph","text":"Observe the garden."}]}}}]}}`))
	}))
	defer server.Close()
	client, _ := NewOllama(server.URL, "local")
	composition, err := client.Compose(t.Context(), CompositionInput{Locale: "en", Brief: "Write about gardening"})
	if lookups != 1 || dispatches != 1 {
		t.Errorf("unexpected provider requests: lookups=%d dispatches=%d", lookups, dispatches)
	}
	if err != nil || composition.Title != "Garden notes" || len(composition.Blocks) != 2 || composition.Blocks[0].Kind != "heading" {
		t.Fatalf("unexpected composition: %v %v", composition, err)
	}
}

func TestValidateComposition(t *testing.T) {
	valid := Composition{Title: "A < B", Blocks: []CompositionBlock{{Kind: "paragraph", Text: "First\nsecond"}}}
	if err := ValidateComposition(valid); err != nil {
		t.Fatal(err)
	}
	for name, composition := range map[string]Composition{
		"empty title":            {Blocks: valid.Blocks},
		"title line break":       {Title: "First\nsecond", Blocks: valid.Blocks},
		"unicode line separator": {Title: "First\u2028second", Blocks: valid.Blocks},
		"oversize title":         {Title: strings.Repeat("x", 1025), Blocks: valid.Blocks},
		"missing blocks":         {Title: "Title"},
		"unknown kind":           {Title: "Title", Blocks: []CompositionBlock{{Kind: "html", Text: "Body"}}},
		"empty block":            {Title: "Title", Blocks: []CompositionBlock{{Kind: "paragraph", Text: " "}}},
		"heading line break":     {Title: "Title", Blocks: []CompositionBlock{{Kind: "heading", Text: "First\nsecond"}}},
		"oversize block":         {Title: "Title", Blocks: []CompositionBlock{{Kind: "paragraph", Text: strings.Repeat("x", 8193)}}},
		"invalid UTF8":           {Title: "Title", Blocks: []CompositionBlock{{Kind: "paragraph", Text: "bad\xff"}}},
		"total limit":            {Title: "Title", Blocks: []CompositionBlock{{Kind: "paragraph", Text: strings.Repeat("x", 8192)}, {Kind: "paragraph", Text: strings.Repeat("x", 8192)}, {Kind: "paragraph", Text: strings.Repeat("x", 8192)}, {Kind: "paragraph", Text: "x"}}},
		"block count":            {Title: "Title", Blocks: make([]CompositionBlock, 9)},
	} {
		t.Run(name, func(t *testing.T) {
			if ValidateComposition(composition) == nil {
				t.Fatal("accepted invalid composition")
			}
		})
	}
	for _, input := range []CompositionInput{{Locale: "en"}, {Brief: "Write"}, {Locale: "en\n", Brief: "Write"}, {Locale: "uk", Brief: strings.Repeat("x", 4097)}, {Locale: "uk", Brief: "bad\x00"}} {
		if ValidateCompositionInput(input) == nil {
			t.Fatal("accepted invalid composition input")
		}
	}
}

func TestComposeRejectsInvalidToolShapes(t *testing.T) {
	for name, args := range map[string]string{
		"unknown field":       `{"title":"Title","blocks":[{"kind":"paragraph","text":"Body","id":"x"}]}`,
		"duplicate title":     `{"title":"First","title":"Second","blocks":[{"kind":"paragraph","text":"Body"}]}`,
		"mixed-case key":      `{"Title":"Title","blocks":[{"kind":"paragraph","text":"Body"}]}`,
		"duplicate block key": `{"title":"Title","blocks":[{"kind":"paragraph","text":"Body","text":"Other"}]}`,
		"null blocks":         `{"title":"Title","blocks":null}`,
		"wrong block shape":   `{"title":"Title","blocks":["Body"]}`,
		"null block":          `{"title":"Title","blocks":[null]}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/show" {
					_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
					return
				}
				_, _ = w.Write([]byte(`{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":"propose_draft","arguments":` + args + `}}]}}`))
			}))
			defer server.Close()
			client, _ := NewOllama(server.URL, "local")
			if _, err := client.Compose(t.Context(), CompositionInput{Locale: "en", Brief: "Write"}); err == nil {
				t.Fatal("accepted invalid tool shape")
			}
		})
	}
}

func TestComposeLocalAcceptance(t *testing.T) {
	model := os.Getenv("PRESSPROUT_TEST_OLLAMA_MODEL")
	if model == "" {
		t.Skip("set PRESSPROUT_TEST_OLLAMA_MODEL to an installed local tools model")
	}
	client, err := NewOllama("http://127.0.0.1:11434", model)
	if err != nil {
		t.Fatal(err)
	}
	composition, err := client.Compose(t.Context(), CompositionInput{Locale: "uk", Brief: "Напиши коротку чернетку українською про спостереження за міським садом. Назва та два короткі абзаци. Не додавай статистику, цитати або вигадані факти."})
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateComposition(composition); err != nil {
		t.Fatal(err)
	}
	if !strings.ContainsAny(composition.Title, "абвгґдеєжзиіїйклмнопрстуфхцчшщьюяАБВГҐДЕЄЖЗИІЇЙКЛМНОПРСТУФХЦЧШЩЬЮЯ") {
		t.Fatal("model did not produce requested Ukrainian title")
	}
}

func TestComposeRequiresExactlyOneCompositionCall(t *testing.T) {
	valid := `{"function":{"name":"propose_draft","arguments":{"title":"Title","blocks":[{"kind":"paragraph","text":"Body"}]}}}`
	for name, calls := range map[string]string{
		"none":       "[]",
		"multiple":   "[" + valid + "," + valid + "]",
		"wrong tool": `[{"function":{"name":"propose_text_change","arguments":{"field":"title","value":"New"}}}]`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/show" {
					_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
					return
				}
				_, _ = w.Write([]byte(`{"done":true,"message":{"role":"assistant","tool_calls":` + calls + `}}`))
			}))
			defer server.Close()
			client, _ := NewOllama(server.URL, "local")
			if _, err := client.Compose(t.Context(), CompositionInput{Locale: "en", Brief: "Write"}); err == nil {
				t.Fatal("accepted invalid call count or name")
			}
		})
	}
	var zero *Ollama
	if _, err := zero.Compose(t.Context(), CompositionInput{Locale: "en", Brief: "Write"}); err == nil {
		t.Fatal("accepted unconfigured client")
	}
}
