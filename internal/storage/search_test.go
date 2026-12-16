package storage

import (
	"slices"
	"strings"
	"testing"
)

func TestDefinitionSearchSubject(t *testing.T) {
	for _, test := range []struct {
		query string
		want  []string
	}{
		{" what is FieldBook?", []string{"fieldbook"}},
		{"WHAT ARE: citation tools", []string{"citation", "tools"}},
		{"ЩО ТАКЕ — SeedOne", []string{"seedone"}},
		{"what iswhat FieldBook", nil},
		{"what's FieldBook", nil},
		{"explain what is FieldBook", nil},
		{"what is'nt FieldBook", nil},
		{"що таке", nil},
		{"what is ...", nil},
		{"what is -- що", []string{"що"}},
	} {
		if got := definitionSearchSubject(test.query); !slices.Equal(got, test.want) {
			t.Fatalf("definition subject for %q was %q, want %q", test.query, got, test.want)
		}
	}
}

func TestSearchTermsArePortableWholeWords(t *testing.T) {
	for _, pair := range [][2]string{
		{"ШКОЛА ЄС", "школа єс"},
		{"ІМ’Я", "імʼя"},
		{"CAFE\u0301", "café"},
		{"α\u0345\u0301", "α\u0301\u0345"},
		{"STRASSE", "Straße"},
	} {
		a, errA := querySearchTerms(pair[0])
		b, errB := querySearchTerms(pair[1])
		if errA != nil || errB != nil || !slices.Equal(a, b) {
			t.Fatalf("expected equivalent words for %q and %q: %q %q", pair[0], pair[1], a, b)
		}
	}
	got, err := querySearchTerms("guide-guide 2026 ім’я АІ")
	if err != nil || !slices.Equal(got, []string{"guide", "2026", "ім'я", "аі"}) {
		t.Fatalf("unexpected tokens: %q, %v", got, err)
	}
	for _, text := range []string{"", "   ", strings.Repeat("a", MaxSearchQueryBytes)} {
		if err := ValidateSearchQuery(text); err != nil {
			t.Fatalf("valid search field: %v", err)
		}
	}
	for _, text := range []string{"%%", "\t", "a\x00b", string([]byte{0xff}), "1 2 3 4 5 6 7 8 9", strings.Repeat("ї", 129)} {
		if err := ValidateSearchQuery(text); err == nil {
			t.Fatalf("invalid query accepted: %q", text)
		}
	}
	terms := documentSearchTerms("Short", []byte(`[{"type":"paragraph","text":"visible"},{"type":"unknown","text":"hidden"}]`))
	if !slices.Equal(terms, []string{"short", "visible"}) {
		t.Fatalf("legacy search differs from rendered text: %v", terms)
	}
}

func TestSearchFieldPrefix(t *testing.T) {
	for _, text := range []string{"cartography", "cart’s", "carté"} {
		got := searchFieldPrefix("keep "+text, 9)
		if terms := documentSearchTerms(got, nil); !slices.Equal(terms, []string{"keep"}) {
			t.Fatalf("%q produced %v", text, terms)
		}
	}
	if got := searchFieldPrefix("keep cart next", 9); got != "keep cart" {
		t.Fatalf("lost complete term in %q", got)
	}
}

func TestSearchJapaneseTerms(t *testing.T) {
	terms := documentSearchTerms("Tokyo"+strings.Repeat("旅", 100)+"東京都の観光案内とカフェ", nil)
	for _, query := range []string{"東京都の観光案内とカフェ", "東京", "京", "観光", "都の", "旅東京都", "カフェ", "Tokyo東京"} {
		words, err := querySearchTerms(query)
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range words {
			if !slices.Contains(terms, word) {
				t.Fatalf("%q missing %q", query, word)
			}
		}
	}
	if ValidateSearchQuery("一二三四五六七八九十百千万億兆零天地玄黄宇宙洪荒日月") != ErrSearchPairs ||
		ValidateSearchQuery("a b c d e f g h i") != ErrInvalid {
		t.Fatal("word and overlapping pair budgets must be independent")
	}
	if slices.Contains(terms, "京東") {
		t.Fatal("reversed pair indexed")
	}
}

func TestSearchIndexesSelectedListText(t *testing.T) {
	const listID = "019ab080-0000-7000-8000-000000000001"
	const legacyID = "019ab080-0000-7000-8000-000000000002"
	const itemID = "019ab080-0000-7000-8000-000000000003"
	const nestedID = "019ab080-0000-7000-8000-000000000004"
	body := []byte(`{"format":"pressprout.blocks","version":1,"list_blocks":["` + listID + `"],"blocks":[
		{"id":"` + legacyID + `","type":"core.list","version":1,"attrs":{"ordered":false,"items":[
			{"id":"` + itemID + `","content":[{"type":"text","text":"historical"}]}]}},
		{"id":"` + listID + `","type":"core.list","version":1,"attrs":{"ordered":false,"items":[
			{"id":"` + itemID + `","content":[{"type":"text","text":"visible"}],
			 "list":{"ordered":false,"items":[{"id":"` + nestedID + `","content":[{"type":"text","text":"nested",
			 "marks":[{"type":"link","attrs":{"href":"/private"}}]}]}]}}]}}]}`)
	revision, err := prepareRevisionBody(body)
	if err != nil {
		t.Fatal(err)
	}
	if got := documentSearchTerms("Title", revision.json); !slices.Equal(got, []string{"nested", "title", "visible"}) {
		t.Fatalf("unexpected indexed words: %v", got)
	}
}
