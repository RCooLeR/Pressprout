package semantic

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestEncoderPinAndPrompt(t *testing.T) {
	const model = "qwen3-embedding:0.6b"
	digest := strings.Repeat("a", 64)
	var mu sync.Mutex
	tag := digest
	changeAfterEmbed := false
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":%q,"digest":%q}]}`, model, tag)
		case "/api/embed":
			var input struct {
				Model      string
				Input      []string
				Truncate   *bool
				Dimensions int
			}
			err := json.NewDecoder(r.Body).Decode(&input)
			if err != nil || input.Model != model || input.Truncate == nil || *input.Truncate || input.Dimensions != 2 {
				t.Error("invalid embed request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			got = input.Input
			fmt.Fprintf(w, `{"model":%q,"embeddings":[[0.5,0.5]]}`, model)
			if changeAfterEmbed {
				tag = strings.Repeat("b", 64)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	encoder, err := NewEncoder(strings.Replace(server.URL, "127.0.0.1", "localhost", 1), model, digest, 2)
	if err != nil {
		t.Fatal(err)
	}
	received := func(text string) bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == 1 && got[0] == text
	}
	if _, err := encoder.Query(context.Background(), "прохолода"); err != nil || !received(queryPrefix+"прохолода") {
		t.Fatalf("query did not apply instruction: %v", err)
	}
	if _, err := encoder.Passages(context.Background(), []string{"text"}); err != nil || !received("text") {
		t.Fatalf("passage was not sent as plain text: %v", err)
	}
	mu.Lock()
	changeAfterEmbed = true
	mu.Unlock()
	if _, err := encoder.Query(context.Background(), "text"); err == nil {
		t.Fatal("accepted embedding when model digest changed")
	}
	for _, invalid := range []string{"http://example.org", "http://127.0.0.1/api", "http://user@127.0.0.1", "http://127.0.0.1/?x=y"} {
		if _, err := NewEncoder(invalid, model, digest, 2); err == nil {
			t.Errorf("accepted origin %q", invalid)
		}
	}
}
