package editorialai

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestProposeInsertionsNativeTool(t *testing.T) {
	input := CompositionInput{Locale: "uk", Brief: "Додай розклад"}
	const blocks = `[{"kind":"heading","text":"Розклад"},{"kind":"paragraph","text":"Перевірте години роботи."}]`
	tool := func(args string) string {
		return `{"function":{"name":"propose_body_blocks","arguments":` + args + `}}`
	}
	good := tool(`{"blocks":` + blocks + `}`)
	replies := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			io.WriteString(w, `{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`)
			return
		}
		var request struct {
			Tools []struct {
				Function struct {
					Name       string
					Parameters struct {
						Properties           map[string]json.RawMessage
						Required             []string
						AdditionalProperties *bool
					}
				}
			}
			Messages []chatMessage
		}
		if r.URL.Path != "/api/chat" || json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Tools) != 1 || len(request.Messages) != 5 {
			t.Error("unexpected insertion request")
			return
		}
		fn := request.Tools[0].Function
		if fn.Name != insertionToolName || len(fn.Parameters.Properties) != 1 || fn.Parameters.Properties["blocks"] == nil || !reflect.DeepEqual(fn.Parameters.Required, []string{"blocks"}) || fn.Parameters.AdditionalProperties == nil || *fn.Parameters.AdditionalProperties {
			t.Error("the model received capabilities outside a block proposal")
		}
		last := request.Messages[len(request.Messages)-1]
		var sent map[string]string
		if last.Role != "user" || json.Unmarshal([]byte(last.Content), &sent) != nil || !reflect.DeepEqual(sent, map[string]string{"locale": input.Locale, "brief": input.Brief}) {
			t.Error("only the requested brief and locale belong in the input")
		}
		select {
		case calls := <-replies:
			io.WriteString(w, `{"done":true,"message":{"role":"assistant","tool_calls":`+calls+`}}`)
		default:
			t.Error("unexpected additional model dispatch")
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer server.Close()
	client, err := NewOllama(server.URL, "local")
	if err != nil {
		t.Fatal(err)
	}
	replies <- "[" + good + "]"
	got, err := client.ProposeInsertions(t.Context(), input)
	if err != nil || !reflect.DeepEqual(got, []CompositionBlock{{Kind: "heading", Text: "Розклад"}, {Kind: "paragraph", Text: "Перевірте години роботи."}}) {
		t.Fatal("ordered native proposal", got, err)
	}
	for name, bad := range map[string]string{
		"no call":          "[]",
		"two calls":        "[" + good + "," + good + "]",
		"composition tool": "[" + strings.Replace(good, insertionToolName, compositionToolName, 1) + "]",
		"title":            "[" + tool(`{"title":"replacement","blocks":`+blocks+`}`) + "]",
		"empty":            "[" + tool(`{"blocks":[]}`) + "]",
		"location":         "[" + tool(`{"blocks":[{"kind":"heading","text":"Place","after":"uuid"}]}`) + "]",
		"custom block":     "[" + tool(`{"blocks":[{"kind":"image","text":"private"}]}`) + "]",
		"oversize":         "[" + tool(`{"blocks":[{"kind":"paragraph","text":"`+strings.Repeat("x", 8193)+`"}]}`) + "]",
	} {
		t.Run(name, func(t *testing.T) {
			replies <- bad
			if _, err := client.ProposeInsertions(t.Context(), input); err == nil {
				t.Fatal("invalid provider call accepted")
			}
		})
	}
}
