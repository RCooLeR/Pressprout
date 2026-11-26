package content

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestSearchText(t *testing.T) {
	const paragraph = `{"id":"00000000-0000-4000-8000-000000000001","type":"core.paragraph","version":1,"attrs":{"text":"Public body"}}`
	const source = `{"id":"00000000-0000-4000-8000-000000000002","type":"wordpress.source","version":1,"attrs":{"excerpt":"Private original"}}`
	const start = `{"format":"pressprout.blocks","version":1,`
	const blocks = `"blocks":[` + source + `,` + paragraph + `]}`
	for _, tc := range []struct {
		name       string
		body       string
		want       []string
		hasExcerpt bool
	}{
		{"native", start + `"excerpt":"Анонс","seo":{"description":"SEO only"},` + blocks, []string{"Анонс", "Public body"}, true},
		{"escaped key", start + `"\u0065xcerpt":"Анонс","blocks":[]}`, []string{"Анонс"}, true},
		{"case sensitive", start + `"Excerpt":"Private",` + blocks, []string{"Public body"}, false},
		{"invalid excerpt", start + `"excerpt":{"text":"Private"},` + blocks, []string{"Public body"}, false},
		{"blank excerpt", start + `"excerpt":" \n",` + blocks, []string{"Public body"}, false},
		{"invalid block", start + `"excerpt":"Private","blocks":[{}]}`, nil, false},
		{"invalid blocks", start + `"excerpt":"Private","blocks":null}`, nil, false},
		{"legacy", `[{"type":"paragraph","text":"Legacy","excerpt":"Private"},{"type":"plugin","text":"Private"}]`, []string{"Legacy"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, hasExcerpt := SearchText([]byte(tc.body))
			if hasExcerpt != tc.hasExcerpt {
				t.Errorf("has excerpt = %v, want %v", hasExcerpt, tc.hasExcerpt)
			}
			if got := slices.Collect(text); !slices.Equal(got, tc.want) {
				t.Fatalf("search text = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAuthoredExcerpt(t *testing.T) {
	const start = `{"format":"pressprout.blocks","version":1,"blocks":[],`
	for _, tc := range []struct {
		value, want string
		valid       bool
	}{
		{`"excerpt":"  Україна\n& <text>  "`, "  Україна\n& <text>  ", true},
		{`"\u0065xcerpt":"escaped"`, "escaped", true},
		{`"excerpt":" \t\r\n "`, "", true},
		{`"excerpt":null`, "", false}, {`"excerpt":42`, "", false},
		{`"excerpt":"\u0000"`, "", false}, {`"excerpt":"\u0085"`, "", false},
		{`"excerpt":"\uFFFF"`, "", false}, {`"excerpt":"\uD800"`, "", false},
		{`"Excerpt":"unrecognized historical metadata"`, "", false},
		{`"excerpt":"a","excerpt":"b"`, "", false},
	} {
		body := json.RawMessage(start + tc.value + "}")
		_, native, err := ParseBlocks(body)
		if !native || (err == nil) != tc.valid || ReadExcerpt(body) != tc.want {
			t.Errorf("%s: parsed=%v, error=%v, excerpt=%q", tc.value, native, err, ReadExcerpt(body))
		}
	}
	limit := strings.Repeat("é", MaxExcerptBytes/2)
	if !ValidExcerpt(limit) || ValidExcerpt(limit+"a") || ValidExcerpt("\xff") {
		t.Fatal("expected a byte limit on valid UTF-8")
	}
	for _, body := range []string{`{"format":"other","version":1,"excerpt":"private"}`,
		`{"format":"pressprout.blocks","version":2,"excerpt":"future"}`, `{"blocks":[{"excerpt":"nested"}]}`} {
		if ReadExcerpt([]byte(body)) != "" {
			t.Fatal("non-native excerpt became public")
		}
	}
}

func TestExpandedArticleKeepsOnlyRootExcerpt(t *testing.T) {
	const root = `{"format":"pressprout.blocks","version":1,"excerpt":"article","blocks":[{"id":"00000000-0000-4000-8000-000000000001","type":"core.section","version":1,"attrs":{"section_id":"00000000-0000-4000-8000-000000000002","revision":1}}]}`
	fragment := json.RawMessage(`{"format":"pressprout.blocks","version":1,"excerpt":"section","blocks":[]}`)
	for _, seed := range []uuid.UUID{uuid.Nil, uuid.New()} {
		out, err := ExpandSections([]byte(root), uuid.New(), seed, func(SectionPin) (json.RawMessage, error) { return fragment, nil })
		if err != nil {
			t.Fatal(err)
		}
		if got := ReadExcerpt(out); (seed == uuid.Nil && got != "article") || (seed != uuid.Nil && got != "") {
			t.Fatalf("expanded excerpt with copy seed %v: %q", seed, got)
		}
	}
}
