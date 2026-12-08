package editorialai

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestRichTextChanges(t *testing.T) {
	const field = "block:2e28d7f7-a53a-47c4-91dd-74070df9db85:rich:0:2"
	input := Input{Locale: "uk", Brief: "Clarify this selected leaf", Fields: map[string]string{field: " \t\u00a0old guide\u2003 "}}
	proposals := []Change{{Field: field, Value: " revised guide "}}
	before := append([]Change(nil), proposals...)
	changes := PreserveRichTextBoundaries(input, proposals)
	if changes[0].Value != " \t\u00a0revised guide\u2003 " || !reflect.DeepEqual(proposals, before) {
		t.Fatal("normalization changed the source or lost saved whitespace")
	}
	if err := ValidateChanges(input, changes); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(changes, PreserveRichTextBoundaries(input, changes)) {
		t.Fatal("boundary preservation was not idempotent")
	}
	if ValidateChanges(input, proposals) == nil {
		t.Fatal("unrestored wire value accepted")
	}
	for _, value := range []string{"old guide", " \t ", "new\nline", "\nnew", "new\r", "new\u2028line", "new\u2029line", "new\x00", strings.Repeat("x", 8193), strings.Repeat(" ", 8192) + "x"} {
		changes := PreserveRichTextBoundaries(input, []Change{{Field: field, Value: value}})
		if ValidateChanges(input, changes) == nil {
			t.Fatalf("invalid rich proposal accepted: %q", value[:min(len(value), 30)])
		}
	}
	if ValidateChanges(input, append(changes, changes[0])) == nil {
		t.Fatal("duplicate rich proposal accepted")
	}
	if ValidateChanges(input, []Change{{Field: strings.Replace(field, ":0:2", ":0:3", 1), Value: "unselected"}}) == nil {
		t.Fatal("unselected rich leaf accepted")
	}
	for _, suffix := range []string{":rich:00:0", ":rich:0:01", ":rich:0:10000", ":rich:1e0:0", ":rich:0:0:alt"} {
		bad := Input{Locale: "en", Brief: "Improve", Fields: map[string]string{"block:2e28d7f7-a53a-47c4-91dd-74070df9db85" + suffix: "Old"}}
		if ValidateInput(bad) == nil {
			t.Fatal("noncanonical rich key accepted by adapter")
		}
	}
	bounded := Input{Locale: "en", Brief: "Improve", Fields: map[string]string{field: "old"}}
	if err := ValidateChanges(bounded, []Change{{Field: field, Value: strings.Repeat("🙂", 2048)}}); err != nil {
		t.Fatal("8192-byte Unicode proposal rejected")
	}
	if ValidateChanges(bounded, []Change{{Field: field, Value: strings.Repeat("🙂", 2049)}}) == nil {
		t.Fatal("oversized Unicode proposal accepted")
	}
	if ValidateInput(Input{Locale: "en", Brief: "Improve", Fields: map[string]string{field: "\t "}}) == nil {
		t.Fatal("blank rich source accepted")
	}
	ordinary := Input{Locale: "en", Brief: "Improve", Fields: map[string]string{"title": "Old", "block:2e28d7f7-a53a-47c4-91dd-74070df9db85": "Old"}}
	plain := []Change{{Field: "title", Value: " New "}}
	if !reflect.DeepEqual(plain, PreserveRichTextBoundaries(ordinary, plain)) {
		t.Fatal("rich helper changed ordinary proposal semantics")
	}
}

func TestOllamaRichTextWireValue(t *testing.T) {
	const field = "block:2e28d7f7-a53a-47c4-91dd-74070df9db85:rich:0:2"
	const second = "block:2e28d7f7-a53a-47c4-91dd-74070df9db85:rich:1:0"
	body := json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"2e28d7f7-a53a-47c4-91dd-74070df9db85","type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Private neighboring text"},{"type":"hardBreak"},{"type":"text","text":" guide ","marks":[{"type":"link","attrs":{"href":"https://private.example/hidden-link","target":"_blank","rel":"xfn.internal"}}]}]},{"type":"paragraph","content":[{"type":"text","text":" next "}]}]}}}]}`)
	fields, ok := content.SelectDraftText("Private unselected title", body, []string{second, field})
	if !ok {
		t.Fatal("wire source fixture invalid")
	}
	for _, echo := range []string{"rich_text_1", field, "rich_text_8"} {
		t.Run(echo, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/show" {
					_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
					return
				}
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				for _, private := range []string{"2e28d7f7-a53a-47c4-91dd-74070df9db85", ":rich:0:2", ":rich:1:0", "Private neighboring text",
					"Private unselected title", "https://private.example/hidden-link", "_blank", "xfn.internal", `"marks"`, `"href"`, `"target"`, `"rel"`} {
					if strings.Contains(string(raw), private) {
						t.Errorf("private rich source detail entered native wire: %s", private)
					}
				}
				var request struct {
					Messages []struct{ Role, Content string }
					Tools    []struct {
						Function struct {
							Parameters struct {
								Properties map[string]struct{ Enum []string }
							}
						}
					}
				}
				if err := json.Unmarshal(raw, &request); err != nil {
					t.Error(err)
					return
				}
				var wire Input
				if len(request.Messages) != 2 || json.Unmarshal([]byte(request.Messages[1].Content), &wire) != nil || wire.Fields["rich_text_1"] != " guide " || wire.Fields["rich_text_2"] != " next " || len(wire.Fields) != 2 {
					t.Error("selected rich leaves were not mapped in canonical sorted order")
				}
				if len(request.Tools) != 1 || !reflect.DeepEqual(request.Tools[0].Function.Parameters.Properties["field"].Enum, []string{"rich_text_1", "rich_text_2"}) {
					t.Error("native tool enum did not use the closed alias map")
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "message": map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"function": map[string]any{"name": toolName, "arguments": Change{Field: echo, Value: "new guide"}}}}}})
			}))
			defer server.Close()
			client, err := NewOllama(server.URL, "local-model")
			if err != nil {
				t.Fatal(err)
			}
			changes, err := client.Suggest(t.Context(), Input{Locale: "en", Brief: "Improve", Fields: fields})
			if echo != "rich_text_1" {
				if err == nil {
					t.Fatal("native tool escaped the closed rich alias map")
				}
				return
			}
			if err != nil || len(changes) != 1 || changes[0].Field != field || changes[0].Value != " new guide " {
				t.Fatalf("wire proposal differs from reviewed value: %+v %v", changes, err)
			}
		})
	}
}
