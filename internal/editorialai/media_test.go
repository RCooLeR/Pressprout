package editorialai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

func testMediaInput() MediaInput {
	return MediaInput{Locale: "uk", Brief: "Suggest a garden image", Placement: "featured", Candidates: []MediaCandidate{{Choice: 1, Name: "Міський сад 2026.jpg"}, {Choice: 2, Name: "library books.png"}}}
}

func TestRecommendMediaPrivateNativeTool(t *testing.T) {
	lookups, calls := 0, 0
	input := testMediaInput()
	input.Candidates[1].Description = "The library reading room"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			lookups++
			_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
			return
		}
		calls++
		var request struct {
			Messages []struct{ Role, Content string }
			Tools    []struct {
				Function struct {
					Name       string
					Parameters struct {
						Properties struct {
							Choice struct {
								Type             string
								Minimum, Maximum int
							}
						}
					}
				}
			}
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) != 2 || len(request.Tools) != 1 || request.Tools[0].Function.Name != mediaToolName {
			t.Fatal("missing private native media tool request")
		}
		choiceSchema := request.Tools[0].Function.Parameters.Properties.Choice
		if choiceSchema.Type != "integer" || choiceSchema.Minimum != 0 || choiceSchema.Maximum != 2 {
			t.Fatal("tool choices exceed disclosed candidates")
		}
		var disclosed MediaInput
		if json.Unmarshal([]byte(request.Messages[1].Content), &disclosed) != nil || !reflect.DeepEqual(disclosed, input) {
			t.Fatal("model received fields other than explicit media input")
		}
		var payload struct{ Candidates []map[string]json.RawMessage }
		if json.Unmarshal([]byte(request.Messages[1].Content), &payload) != nil || len(payload.Candidates) != 2 ||
			len(payload.Candidates[0]) != 2 || len(payload.Candidates[1]) != 3 || payload.Candidates[1]["description"] == nil {
			t.Fatal("candidate payload included an unshared field or lost its description")
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(request.Messages[1].Content), &fields) != nil || len(fields) != 4 {
			t.Fatal("unexpected media disclosure fields")
		}
		for _, key := range []string{"locale", "brief", "placement", "candidates"} {
			if _, ok := fields[key]; !ok {
				t.Fatal("missing explicit media disclosure")
			}
		}
		_, _ = w.Write([]byte(`{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":"recommend_media","arguments":{"choice":1}}}]}}`))
	}))
	defer server.Close()
	client, _ := NewOllama(server.URL, "local")
	choice, err := client.RecommendMedia(t.Context(), input)
	if err != nil || choice.Choice != 1 || lookups != 1 || calls != 1 {
		t.Fatalf("recommendation=%v error=%v lookups=%d calls=%d", choice, err, lookups, calls)
	}
}

func TestValidateMediaInputAndChoice(t *testing.T) {
	input := testMediaInput()
	for _, choice := range []int{0, 1, 2} {
		if err := ValidateMediaChoice(input, MediaChoice{Choice: choice}); err != nil {
			t.Fatal(err)
		}
	}
	for _, choice := range []int{-1, 3} {
		if ValidateMediaChoice(input, MediaChoice{Choice: choice}) == nil {
			t.Fatal("accepted out-of-range choice")
		}
	}
	for name, mutate := range map[string]func(*MediaInput){
		"empty candidates":      func(in *MediaInput) { in.Candidates = nil },
		"too many":              func(in *MediaInput) { in.Candidates = make([]MediaCandidate, 13) },
		"bad placement":         func(in *MediaInput) { in.Placement = "sidebar" },
		"bad locale":            func(in *MediaInput) { in.Locale = "uk\n" },
		"empty brief":           func(in *MediaInput) { in.Brief = " \n" },
		"oversize brief":        func(in *MediaInput) { in.Brief = strings.Repeat("x", 4097) },
		"invalid Unicode":       func(in *MediaInput) { in.Brief = "bad\xff" },
		"wrong ordinal":         func(in *MediaInput) { in.Candidates[0].Choice = 0 },
		"duplicate ordinal":     func(in *MediaInput) { in.Candidates[1].Choice = 1 },
		"description too large": func(in *MediaInput) { in.Candidates[0].Description = strings.Repeat("я", 513) },
		"description control":   func(in *MediaInput) { in.Candidates[0].Description = "invalid\x00note" },
	} {
		t.Run(name, func(t *testing.T) {
			copy := input
			copy.Candidates = append([]MediaCandidate(nil), input.Candidates...)
			mutate(&copy)
			if ValidateMediaInput(copy) == nil {
				t.Fatal("accepted invalid media input")
			}
		})
	}
	for _, name := range []string{"", "../file.jpg", "folder/file.jpg", `folder\file.jpg`, "https://host/image.jpg", "file\nname.jpg", "file\u0085name.jpg", "bad\xff", strings.Repeat("я", 128)} {
		copy := input
		copy.Candidates = []MediaCandidate{{Choice: 1, Name: name}}
		if ValidateMediaInput(copy) == nil {
			t.Fatal("accepted invalid filename")
		}
	}
	for _, name := range []string{" ", ".", "..", "Garden: spring 2026.jpg", "Сад 🪴.jpg"} {
		copy := input
		copy.Candidates = []MediaCandidate{{Choice: 1, Name: name}}
		if err := ValidateMediaInput(copy); err != nil {
			t.Fatal("rejected a legitimate stored display name")
		}
	}
	input.Candidates = []MediaCandidate{{Choice: 1, Name: strings.Repeat("я", 127) + "x"}}
	if err := ValidateMediaInput(input); err != nil {
		t.Fatal("rejected valid255-byte Unicode filename")
	}
	input.Candidates = make([]MediaCandidate, 12)
	for index := range input.Candidates {
		input.Candidates[index] = MediaCandidate{Choice: index + 1, Name: "Same name is allowed.jpg"}
	}
	if err := ValidateMediaInput(input); err != nil {
		t.Fatal("rejected twelve valid ordinal candidates")
	}
}

func TestRecommendMediaRejectsMalformedToolArguments(t *testing.T) {
	for name, args := range map[string]string{
		"missing": `{}`, "null": `{"choice":null}`, "negative": `{"choice":-1}`, "outside": `{"choice":3}`,
		"string": `{"choice":"1"}`, "fractional": `{"choice":1.5}`, "unknown": `{"choice":1,"reason":"invented pixels"}`,
		"duplicate": `{"choice":1,"choice":2}`, "mixed case": `{"Choice":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/show" {
					_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
					return
				}
				_, _ = w.Write([]byte(`{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":"recommend_media","arguments":` + args + `}}]}}`))
			}))
			defer server.Close()
			client, _ := NewOllama(server.URL, "local")
			if _, err := client.RecommendMedia(t.Context(), testMediaInput()); err == nil {
				t.Fatal("accepted malformed recommendation")
			}
		})
	}
}

func TestRecommendMediaRequiresOneCallAndAcceptsZero(t *testing.T) {
	call := `{"function":{"name":"recommend_media","arguments":{"choice":0}}}`
	for name, calls := range map[string]string{"zero choice": "[" + call + "]", "no calls": "[]", "two calls": "[" + call + "," + call + "]", "wrong tool": `[{"function":{"name":"publish","arguments":{"choice":0}}}]`} {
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
			choice, err := client.RecommendMedia(t.Context(), testMediaInput())
			if name == "zero choice" {
				if err != nil || choice.Choice != 0 {
					t.Fatal("explicit no-relevant-image choice rejected")
				}
				return
			}
			if err == nil {
				t.Fatal("accepted invalid native call count or name")
			}
		})
	}
}

func TestImageTextSuggestionFields(t *testing.T) {
	const block = "block:11111111-1111-1111-1111-111111111111"
	for suffix, limit := range map[string]int{":alt": 2048, ":caption": 8192} {
		field := block + suffix
		input := Input{Locale: "en", Brief: "Observed by the editor: a red teapot on a table", Fields: map[string]string{field: ""}}
		if err := ValidateChanges(input, []Change{{Field: field, Value: strings.Repeat("x", limit)}}); err != nil {
			t.Fatal(err)
		}
		if ValidateChanges(input, []Change{{Field: field, Value: strings.Repeat("x", limit+1)}}) == nil {
			t.Fatal("accepted oversized image text")
		}
		if ValidateChanges(input, []Change{{Field: block + ":unselected", Value: "Invented"}}) == nil {
			t.Fatal("accepted an unselected image field")
		}
	}
	for _, field := range []string{block + ":src", block + ":version_id", block + ":alt:caption", "block:00000000-0000-0000-0000-000000000000:alt", "block:AAAAAAAA-1111-1111-1111-111111111111:caption"} {
		if ValidateInput(Input{Locale: "en", Brief: "Describe", Fields: map[string]string{field: ""}}) == nil {
			t.Fatal("accepted unknown image text key")
		}
	}
}

func TestImageTextSuggestionUsesObservedBrief(t *testing.T) {
	const field = "block:11111111-1111-1111-1111-111111111111:alt"
	input := Input{Locale: "en", Brief: "Observed by the editor: a red teapot on a wooden table", Fields: map[string]string{field: ""}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"general.parameter_count":100}}`))
			return
		}
		var request struct {
			Messages []struct{ Role, Content string }
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) != 2 {
			t.Fatal("invalid observed-text request")
		}
		if !strings.Contains(request.Messages[0].Content, "observed visual description") || !strings.Contains(request.Messages[0].Content, "cannot see pixels") {
			t.Fatal("image text prompt omitted visual-knowledge boundary")
		}
		var disclosed Input
		if json.Unmarshal([]byte(request.Messages[1].Content), &disclosed) != nil || !reflect.DeepEqual(disclosed, input) {
			t.Fatal("observed description or selected text changed")
		}
		_, _ = w.Write([]byte(`{"done":true,"message":{"role":"assistant","tool_calls":[{"function":{"name":"propose_text_change","arguments":{"field":"` + field + `","value":"A red teapot on a wooden table."}}}]}}`))
	}))
	defer server.Close()
	client, _ := NewOllama(server.URL, "local")
	changes, err := client.Suggest(t.Context(), input)
	if err != nil || len(changes) != 1 || changes[0].Field != field {
		t.Fatalf("observed image text proposal=%v error=%v", changes, err)
	}
}

func TestValidBrief(t *testing.T) {
	for _, brief := range []string{"Observe the image", "Notes\nfrom the editor\t", strings.Repeat("x", 4096)} {
		if !ValidBrief(brief) {
			t.Fatal("rejected valid brief")
		}
	}
	for _, brief := range []string{"", " \n\t", strings.Repeat("x", 4097), "bad\xff", "bad\x00"} {
		if ValidBrief(brief) {
			t.Fatal("accepted invalid brief")
		}
	}
}

func TestRecommendMediaLocalAcceptance(t *testing.T) {
	model := os.Getenv("PRESSPROUT_TEST_OLLAMA_MEDIA_MODEL")
	if model == "" {
		t.Skip("select an installed local tools model explicitly for the media acceptance")
	}
	client, err := NewOllama("http://127.0.0.1:11434", model)
	if err != nil {
		t.Fatal(err)
	}
	input := testMediaInput()
	input.Brief = "Обери за назвою один файл для головного зображення статті про міський сад. Не описуй пікселі."
	choice, err := client.RecommendMedia(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if choice.Choice != 1 {
		t.Fatalf("expected garden filename ordinal1, got%d", choice.Choice)
	}
	t.Logf("native recommendation passed; choice=%d; candidates=%d; no image bytes disclosed", choice.Choice, len(input.Candidates))
	// Both descriptions match a search for "library". Only the second fits
	// the editor's brief, and neither filename identifies its subject.
	input.Locale, input.Brief = "en", "Choose the reading room for the cover of the library article."
	input.Candidates = []MediaCandidate{
		{Choice: 1, Name: "IMG_0143.jpg", Description: "Entrance to the library from the street."},
		{Choice: 2, Name: "IMG_0142.jpg", Description: "Reading room inside the library."},
	}
	choice, err = client.RecommendMedia(t.Context(), input)
	if err != nil || choice.Choice != 2 {
		t.Fatalf("reading room recommendation: choice=%d, err=%v", choice.Choice, err)
	}
	t.Log("native recommendation selected the reading room from two described library images")
}
