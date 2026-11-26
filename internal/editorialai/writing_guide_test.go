package editorialai

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOllamaWritingGuideWire(t *testing.T) {
	const brief, guide = "Write an opening", "Keep style plain.\nPreserve the facts."
	replies := map[string]string{
		toolName:            `{"field":"title","value":"New title"}`,
		compositionToolName: `{"title":"New title","blocks":[{"kind":"paragraph","text":"New paragraph"}]}`,
		insertionToolName:   `{"blocks":[{"kind":"paragraph","text":"An addition"}]}`,
	}
	type disclosure struct {
		fields map[string]json.RawMessage
		system string
	}
	wire := make(chan disclosure, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			io.WriteString(w, `{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`)
			return
		}
		var request struct {
			Messages []chatMessage
			Tools    []struct {
				Function struct{ Name string }
			}
		}
		if r.URL.Path != "/api/chat" || json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Tools) != 1 || len(request.Messages) < 2 {
			t.Error("invalid native chat request")
			w.WriteHeader(400)
			return
		}
		name := request.Tools[0].Function.Name
		var fields map[string]json.RawMessage
		last := request.Messages[len(request.Messages)-1]
		if replies[name] == "" || last.Role != "user" || json.Unmarshal([]byte(last.Content), &fields) != nil {
			t.Error("invalid native tool disclosure")
			w.WriteHeader(400)
			return
		}
		wire <- disclosure{fields, request.Messages[0].Content}
		io.WriteString(w, `{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":"`+name+`","arguments":`+replies[name]+`}}]}}`)
	}))
	defer server.Close()
	client, err := NewOllama(server.URL, "local")
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range []struct {
		name   string
		fields int
		call   func(string) error
	}{
		{"suggest", 3, func(text string) error {
			_, err := client.Suggest(t.Context(), Input{Locale: "en", Brief: brief, Fields: map[string]string{"title": "Saved title"}, WritingGuide: text})
			return err
		}},
		{"compose", 2, func(text string) error {
			_, err := client.Compose(t.Context(), CompositionInput{Locale: "en", Brief: brief, WritingGuide: text})
			return err
		}},
		{"insertions", 2, func(text string) error {
			_, err := client.ProposeInsertions(t.Context(), CompositionInput{Locale: "en", Brief: brief, WritingGuide: text})
			return err
		}},
	} {
		t.Run(run.name, func(t *testing.T) {
			for _, text := range []string{"", guide} {
				if err := run.call(text); err != nil {
					t.Fatal(err)
				}
				sent := <-wire
				expected := run.fields
				var sentGuide, sentBrief string
				if text != "" {
					expected++
					if err := json.Unmarshal(sent.fields["writing_guide"], &sentGuide); err != nil {
						t.Fatal(err)
					}
				}
				if err := json.Unmarshal(sent.fields["brief"], &sentBrief); err != nil {
					t.Fatal(err)
				}
				if sentGuide != text || sentBrief != brief || len(sent.fields) != expected || strings.Contains(sent.system, guide) ||
					strings.Contains(sent.system, "writing_guide") != (text != "") {
					t.Fatal("writing guide escaped the selected structured input or changed the legacy contract")
				}
			}
			for _, invalid := range []string{strings.Repeat("ї", 2049), "Bad\x00", "Bad\u202e", "\xff"} {
				if err := run.call(invalid); err == nil {
					t.Fatal("invalid guide reached the provider")
				}
			}
		})
	}
}
