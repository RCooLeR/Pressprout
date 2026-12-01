package semantic

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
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

func TestEmbeddingGemmaPinAndPrompt(t *testing.T) {
	const model = "embeddinggemma:300m"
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
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Model != model || input.Truncate == nil || *input.Truncate || input.Dimensions != 128 {
				t.Error("invalid Gemma embed request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			got = input.Input
			vectors := make([][]float32, len(input.Input))
			for i := range vectors {
				vectors[i] = make([]float32, input.Dimensions)
				vectors[i][0] = 1
			}
			if err := json.NewEncoder(w).Encode(map[string]any{"model": model, "embeddings": vectors}); err != nil {
				t.Error(err)
			}
			if changeAfterEmbed {
				tag = strings.Repeat("b", 64)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	encoder, err := NewEncoder(server.URL, model, "sha256:"+digest, 128)
	if err != nil {
		t.Fatal(err)
	}
	received := func(want []string) bool {
		mu.Lock()
		defer mu.Unlock()
		return reflect.DeepEqual(got, want)
	}
	if _, err := encoder.Query(t.Context(), " прохолода "); err != nil || !received([]string{"task: search result | query: прохолода"}) {
		t.Fatalf("Gemma query did not receive its retrieval instruction: %v", err)
	}
	texts := []string{"Title\n\nVisible text", "Другий уривок"}
	if _, err := encoder.Passages(t.Context(), texts); err != nil || !received([]string{"title: none | text: Title\n\nVisible text", "title: none | text: Другий уривок"}) {
		t.Fatalf("Gemma documents did not receive their retrieval instructions: %v", err)
	}
	if texts[0] != "Title\n\nVisible text" || texts[1] != "Другий уривок" {
		t.Fatal("formatting mutated the caller's passages")
	}
	mu.Lock()
	changeAfterEmbed = true
	mu.Unlock()
	if _, err := encoder.Query(t.Context(), "text"); err == nil {
		t.Fatal("accepted Gemma vector after the model digest changed")
	}
}

func TestEncoderSupportedProfiles(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for _, dimensions := range []int{128, 256, 512, 768} {
		if _, err := NewEncoder("http://127.0.0.1", "embeddinggemma:300m", digest, dimensions); err != nil {
			t.Errorf("supported Gemma dimensions %d: %v", dimensions, err)
		}
	}
	for _, tc := range []struct {
		model, digest string
		dimensions    int
	}{
		{"embeddinggemma:300m", digest, 1024},
		{"embeddinggemma:300m", digest, 1},
		{"embeddinggemma:latest", digest, 768},
		{"embeddinggemma", digest, 768},
		{"gemma3:1b", digest, 768},
		{"embeddinggemma:300m", "bad-digest", 768},
		{"qwen3-embedding:latest", digest, 1024},
	} {
		if _, err := NewEncoder("http://127.0.0.1", tc.model, tc.digest, tc.dimensions); err == nil {
			t.Errorf("accepted unsupported profile %s/%d", tc.model, tc.dimensions)
		}
	}
	qwen, err := NewEncoder("http://127.0.0.1", "qwen3-embedding:0.6b", digest, 1024)
	if err != nil {
		t.Fatal(err)
	}
	// The published Qwen profile must retain compatibility with already built indexes.
	if qwen.Profile() != "e8443c18286b12c01d086a036fce60a181be5eed7a133233ec84c4f126409285" {
		t.Fatalf("changed the existing Qwen profile: %s", qwen.Profile())
	}
	gemma, err := NewEncoder("http://127.0.0.1", "embeddinggemma:300m", digest, 768)
	if err != nil {
		t.Fatal(err)
	}
	otherDimensions, _ := NewEncoder("http://127.0.0.1", "embeddinggemma:300m", digest, 512)
	otherDigest, _ := NewEncoder("http://127.0.0.1", "embeddinggemma:300m", strings.Repeat("b", 64), 768)
	if gemma.Profile() == qwen.Profile() || gemma.Profile() == otherDimensions.Profile() || gemma.Profile() == otherDigest.Profile() {
		t.Fatal("incompatible embedding profiles can share an index")
	}
}

func TestEncoderRejectsInvalidProviderResults(t *testing.T) {
	for _, model := range []string{"qwen3-embedding:0.6b", "embeddinggemma:300m"} {
		for _, problem := range []string{"dimensions", "digest before inference"} {
			t.Run(model+"/"+problem, func(t *testing.T) {
				digest := strings.Repeat("a", 64)
				embeds := 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/api/tags":
						tag := digest
						if problem == "digest before inference" {
							tag = strings.Repeat("b", 64)
						}
						fmt.Fprintf(w, `{"models":[{"name":%q,"digest":%q}]}`, model, tag)
					case "/api/embed":
						embeds++
						fmt.Fprintf(w, `{"model":%q,"embeddings":[[1,0]]}`, model)
					}
				}))
				defer server.Close()
				encoder, err := NewEncoder(server.URL, model, digest, 128)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := encoder.Query(t.Context(), "text"); err == nil {
					t.Fatal("accepted invalid provider result")
				}
				if problem == "digest before inference" && embeds != 0 {
					t.Fatal("sent text to an unpinned model")
				}
			})
		}
	}
}
