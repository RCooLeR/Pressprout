package editorialai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestOllamaUnstructuredSuggestions(t *testing.T) {
	for _, content := range []string{"", "A prose rewrite"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/show" {
				_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "message": map[string]string{"role": "assistant", "content": content}})
		}))
		client, err := NewOllama(server.URL, "model")
		if err != nil {
			t.Fatal(err)
		}
		changes, err := client.Suggest(t.Context(), Input{Locale: "en", Brief: "Improve", Fields: map[string]string{"title": "Old"}})
		server.Close()
		if len(changes) != 0 || (content == "" && err != nil) || (content != "" && !errors.Is(err, ErrUnstructuredSuggestions)) {
			t.Fatalf("unexpected output: %+v, %v", changes, err)
		}
	}
}

func TestOllamaNativeTools(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
			return
		}
		if r.Method != "POST" || r.URL.Path != "/api/chat" {
			t.Errorf("unexpected endpoint %s %s", r.Method, r.URL.Path)
		}
		var request struct {
			Stream bool
			Tools  []struct {
				Type     string
				Function struct {
					Name       string
					Parameters struct {
						Properties map[string]struct{ Description string }
					}
				}
			}
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.Stream || len(request.Tools) != 1 || request.Tools[0].Function.Name != toolName || len(request.Messages) != 2 {
			t.Error("missing native tool contract")
			return
		}
		if got := request.Tools[0].Function.Parameters.Properties["value"].Description; got != "Maximum UTF-8 bytes per field: rich_text_1: 8192, seo_title: 256, title: 1024" {
			t.Errorf("unexpected limits: %s", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":"propose_text_change","arguments":{"field":"title","value":"New title"}}}]}}`))
	}))
	defer server.Close()
	client, err := NewOllama(server.URL, "local-model")
	if err != nil {
		t.Fatal(err)
	}
	changes, err := client.Suggest(t.Context(), Input{Locale: "en", Brief: "Improve clarity", Fields: map[string]string{"title": "Old title", "seo_title": "Search", "block:2e28d7f7-a53a-47c4-91dd-74070df9db85:rich:0:2": "Text"}})
	if err != nil || len(changes) != 1 || changes[0].Value != "New title" {
		t.Fatalf("unexpected suggestions: %v, %v", changes, err)
	}
}

func TestSuggestionByteLimits(t *testing.T) {
	input := Input{Locale: "uk", Brief: "Improve", Fields: map[string]string{"seo_title": "Old title"}}
	changes := []Change{{Field: "seo_title", Value: strings.Repeat("\u044f", 128)}}
	if err := ValidateChanges(input, changes); err != nil {
		t.Fatal(err)
	}
	changes[0].Value += "x"
	if ValidateChanges(input, changes) == nil {
		t.Fatal("accepted 257-byte search title")
	}
}

func TestOllamaRejectsUnsafeConfiguration(t *testing.T) {
	for _, baseURL := range []string{"http://example.com", "http://8.8.8.8:11434", "http://127.0.0.1/path", "http://user:secret@localhost", "http://localhost?secret=x", "http://[::ffff:192.0.2.1]"} {
		if _, err := NewOllama(baseURL, "model"); err == nil {
			t.Errorf("accepted unsafe base URL")
		}
	}
	if _, err := NewOllama("http://localhost:11434", "model:cloud"); err == nil {
		t.Fatal("accepted cloud model")
	}
}

func TestValidateChanges(t *testing.T) {
	input := Input{Locale: "en", Brief: "Improve", Fields: map[string]string{"title": "Old", "seo_title": "Old SEO", "block:11111111-1111-1111-1111-111111111111": "Old block"}}
	for name, changes := range map[string][]Change{
		"duplicate":   {{"title", "New"}, {"title", "Other"}},
		"unselected":  {{"seo_description", "New"}},
		"empty":       {{"title", " \n"}},
		"unchanged":   {{"title", " Old "}},
		"seo newline": {{"seo_title", "new\nline"}},
		"oversize":    {{"seo_title", strings.Repeat("x", 257)}},
		"control":     {{"title", "New\x00"}},
	} {
		t.Run(name, func(t *testing.T) {
			if ValidateChanges(input, changes) == nil {
				t.Fatal("accepted invalid proposal")
			}
		})
	}
	if err := ValidateChanges(input, []Change{{"block:11111111-1111-1111-1111-111111111111", "Improved"}}); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"excerpt", "block:00000000-0000-0000-0000-000000000000", "block:AAAAAAAA-1111-1111-1111-111111111111"} {
		if ValidateInput(Input{Locale: "en", Brief: "Improve", Fields: map[string]string{field: "text"}}) == nil {
			t.Errorf("accepted field %s", field)
		}
	}
}

func TestOllamaRejectsMalformedAndSanitizesFailures(t *testing.T) {
	for name, body := range map[string]string{
		"prose":               `{"done":true,"message":{"role":"assistant","content":"{field: title}"}}`,
		"unknown tool":        `{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":"publish","arguments":{}}}]}}`,
		"duplicate argument":  `{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":"propose_text_change","arguments":{"field":"title","value":"New","value":"Other"}}}]}}`,
		"mixed-case argument": `{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":"propose_text_change","arguments":{"Field":"title","value":"New"}}}]}}`,
		"unknown argument":    `{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":"propose_text_change","arguments":{"field":"title","value":"New","secret":"x"}}}]}}`,
		"incomplete":          `{"done":false,"message":{"role":"assistant"}}`,
		"token limit":         `{"done":true,"done_reason":"length","message":{"role":"assistant","tool_calls":[{"function":{"name":"propose_text_change","arguments":{"field":"title","value":"Partial title"}}}]}}`,
		"ambiguous tool name": `{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":"other","name":"propose_text_change","arguments":{"field":"title","value":"New"}}}]}}`,
		"oversize":            strings.Repeat("x", maxResponseBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/show" {
					_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
					return
				}
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			client, _ := NewOllama(server.URL, "model")
			changes, err := client.Suggest(t.Context(), Input{Locale: "en", Brief: "Improve", Fields: map[string]string{"title": "Old"}})
			if name == "prose" {
				if !errors.Is(err, ErrUnstructuredSuggestions) || len(changes) != 0 {
					t.Fatalf("expected a clear failure without proposals for prose: %v %v", changes, err)
				}
				return
			}
			if err == nil {
				t.Fatal("accepted malformed response")
			}
		})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
			return
		}
		http.Error(w, "private server details", 500)
	}))
	defer server.Close()
	client, _ := NewOllama(server.URL, "model")
	input := Input{Locale: "en", Brief: "Improve", Fields: map[string]string{"title": "Old"}}
	_, err := client.Suggest(t.Context(), input)
	if err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("unsanitized error: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.Suggest(ctx, input); err != context.Canceled {
		t.Fatalf("context not preserved: %v", err)
	}
}

func TestOllamaRefusesRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
			return
		}
		t.Error("followed redirect")
	}))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
			return
		}
		http.Redirect(w, r, target.URL, 307)
	}))
	defer server.Close()
	client, _ := NewOllama(server.URL, "model")
	if _, err := client.Suggest(t.Context(), Input{Locale: "en", Brief: "Improve", Fields: map[string]string{"title": "Old"}}); err == nil {
		t.Fatal("accepted redirect")
	}
}

func TestOllamaLocalAcceptance(t *testing.T) {
	model := os.Getenv("PRESSPROUT_TEST_OLLAMA_MODEL")
	if model == "" {
		t.Skip("set PRESSPROUT_TEST_OLLAMA_MODEL to an installed local tools model")
	}
	client, err := NewOllama("http://127.0.0.1:11434", model)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := client.Suggest(t.Context(), Input{Locale: "en", Brief: "Rewrite the title as Local gardening tips. Use the proposal tool.", Fields: map[string]string{"title": "Gardening"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Field != "title" {
		t.Fatal("model did not return one valid native tool proposal")
	}
}

func TestOllamaRefusesRemoteOrUnsupportedModelsBeforeContent(t *testing.T) {
	for name, metadata := range map[string]string{
		"remote":          `{"remote_host":"https://ollama.com","remote_model":"remote","capabilities":["tools"],"model_info":{"general.parameter_count":100}}`,
		"missing weights": `{"capabilities":["tools"]}`,
		"missing tools":   `{"capabilities":["completion"],"model_info":{"general.parameter_count":100}}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/show" {
					t.Error("editorial content sent before local model verification")
				}
				_, _ = w.Write([]byte(metadata))
			}))
			defer server.Close()
			client, _ := NewOllama(server.URL, "model")
			if _, err := client.Suggest(t.Context(), Input{Locale: "en", Brief: "Improve", Fields: map[string]string{"title": "Old"}}); err == nil {
				t.Fatal("accepted unverified model")
			}
		})
	}
}

func TestSocialOverrideValidation(t *testing.T) {
	for field, limit := range map[string]int{"social_title": 256, "social_description": 512, "twitter_title": 256, "twitter_description": 512} {
		t.Run(field, func(t *testing.T) {
			input := Input{Locale: "en", Brief: "Improve this override", Fields: map[string]string{field: ""}}
			if err := ValidateInput(input); err != nil {
				t.Fatal(err)
			}
			if err := ValidateChanges(input, []Change{{Field: field, Value: strings.Repeat("x", limit)}}); err != nil {
				t.Fatal(err)
			}
			for _, value := range []string{strings.Repeat("x", limit+1), "bad\nline", "bad\tline", "C1\u0085control", "invalid\xff"} {
				if ValidateChanges(input, []Change{{Field: field, Value: value}}) == nil {
					t.Fatal("accepted invalid social text")
				}
			}
			if ValidateChanges(input, []Change{{Field: "seo_title", Value: "Unselected"}}) == nil {
				t.Fatal("accepted unrelated override")
			}
		})
	}
}
