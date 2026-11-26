package semantic

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestArticlePassagesAuthoredExcerpt(t *testing.T) {
	for _, test := range []struct {
		name, title, body string
		want              []string
	}{
		{"excerpt before blocks", " Story title ", `{"format":"pressprout.blocks","version":1,"excerpt":" Опис\nдля   читачів ","blocks":[{"id":"11111111-2222-4333-8444-555555555555","type":"core.paragraph","version":1,"attrs":{"text":"Article text"}}]}`,
			[]string{"Story title\n\nОпис для читачів\nArticle text"}},
		{"excerpt only", "Story title", `{"format":"pressprout.blocks","version":1,"excerpt":"<b>Written as plain text</b>","blocks":[]}`,
			[]string{"Story title\n\n<b>Written as plain text</b>"}},
		{"title only", "Story title", `{"format":"pressprout.blocks","version":1,"blocks":[]}`, []string{"Story title"}},
		{"empty", "", `{"format":"pressprout.blocks","version":1,"blocks":[]}`, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := ArticlePassages(test.title, json.RawMessage(test.body)); !slices.Equal(got, test.want) {
				t.Fatalf("passages = %q, want %q", got, test.want)
			}
		})
	}
}

func TestArticlePassagesMultibyteExcerptAtLimit(t *testing.T) {
	const prefix = "Назва\n\n"
	const runes = 8192
	excerpt := strings.Repeat("я", runes)
	body := json.RawMessage(`{"format":"pressprout.blocks","version":1,"excerpt":"` + excerpt + `","blocks":[]}`)
	var restored strings.Builder
	for _, passage := range ArticlePassages("Назва", body) {
		if !validEmbeddingInput(passage) || !strings.HasPrefix(passage, prefix) {
			t.Fatalf("invalid passage at byte length %d", len(passage))
		}
		restored.WriteString(strings.TrimPrefix(passage, prefix))
	}
	if restored.String() != excerpt {
		t.Fatalf("retained %d of %d excerpt bytes", restored.Len(), len(excerpt))
	}
}

func TestArticlePassagesBoundsAndPublicText(t *testing.T) {
	body, err := json.Marshal([]map[string]string{
		{"type": "heading", "text": "Heading"},
		{"type": "paragraph", "text": strings.Repeat("я", 3167) + " final tail"},
		{"type": "unsupported", "text": "inert text"},
	})
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "Story title\n\n"
	passages := ArticlePassages("  Story title  ", body)
	var text strings.Builder
	for _, passage := range passages {
		if !strings.HasPrefix(passage, prefix) || len(passage) > maxInputBytes || !utf8.ValidString(passage) {
			t.Fatal("invalid passage boundary or title prefix")
		}
		text.WriteString(strings.TrimPrefix(passage, prefix))
	}
	if len(passages) < 2 || strings.Count(text.String(), "я") != 3167 || !strings.HasSuffix(text.String(), "final tail") ||
		!strings.HasPrefix(text.String(), "Heading") || strings.Contains(text.String(), "inert text") {
		t.Fatal("public text was lost or unsupported text was indexed")
	}
}
