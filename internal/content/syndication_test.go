package content

import (
	"strings"
	"testing"
)

func TestSyndicationExcerptBoundaries(t *testing.T) {
	words := strings.TrimSpace(strings.Repeat("слово ", 55))
	for _, test := range []struct{ input, want string }{
		{"  \n один\tдва ", "один два"},
		{words, words},
		{words + " завтра", words + "…"},
		{strings.Repeat("界", 400), strings.Repeat("界", 400)},
		{strings.Repeat("界", 401), strings.Repeat("界", 400) + "…"},
	} {
		if got := SyndicationExcerpt(test.input); got != test.want {
			t.Errorf("excerpt = %q, want %q", got, test.want)
		}
	}
}

func TestSyndicationRetainedVisibleBlocks(t *testing.T) {
	raw := []byte(`[{"type":"heading","text":"Події"},{"type":"private.widget","text":"internal payload"},{"type":"paragraph","text":"Перший рядок.\nПродовження."}]`)
	if got := SyndicationText(raw, false); got != "Події\n\nПерший рядок.\nПродовження." {
		t.Fatalf("published text = %q", got)
	}
	if got := SyndicationText(raw, true); got != "Події Перший рядок. Продовження." {
		t.Fatalf("excerpt = %q", got)
	}
}
