package content

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

func TestArticleStickyNativeMetadata(t *testing.T) {
	const base = `{"format":"pressprout.blocks","version":1,"blocks":[]`
	for _, test := range []struct {
		name, member  string
		sticky, valid bool
	}{
		{"absent", "", false, true},
		{"true", `,"sticky":true`, true, true},
		{"false", `,"sticky":false`, false, true},
		{"escaped key", `,"\u0073ticky":true`, true, true},
		{"string", `,"sticky":"true"`, false, false},
		{"number", `,"sticky":1`, false, false},
		{"null", `,"sticky":null`, false, false},
		{"duplicate", `,"sticky":true,"sticky":false`, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := json.RawMessage(base + test.member + "}")
			sticky, err := ArticleSticky(body)
			_, native, validation := ParseBlocks(body)
			if !native || sticky != test.sticky || (err == nil) != test.valid || (validation == nil) != test.valid {
				t.Fatalf("sticky=%t, extraction=%v, validated native=%t (%v)", sticky, err, native, validation)
			}
		})
	}
	for _, body := range []json.RawMessage{
		json.RawMessage(`[{"type":"paragraph","text":"legacy","sticky":true}]`),
		json.RawMessage(`{"format":"other","sticky":true}`),
	} {
		if sticky, err := ArticleSticky(body); sticky || err != nil {
			t.Fatal("a legacy body opted into native sticky behavior")
		}
	}
	if _, _, err := ParseBlocks(json.RawMessage(base + `,"Sticky":true}`)); err == nil {
		t.Fatal("a differently cased key was accepted as native sticky metadata")
	}
}

func TestExpandedSectionDoesNotSupplyArticleSticky(t *testing.T) {
	const document = `{"format":"pressprout.blocks","version":1,"sticky":true,"blocks":[{"id":"00000000-0000-4000-8000-000000000001","type":"core.section","version":1,"attrs":{"section_id":"00000000-0000-4000-8000-000000000002","revision":1}}]}`
	fragment := json.RawMessage(`{"format":"pressprout.blocks","version":1,"sticky":false,"blocks":[]}`)
	for _, seed := range []uuid.UUID{uuid.Nil, uuid.New()} {
		expanded, err := ExpandSections([]byte(document), uuid.New(), seed, func(SectionPin) (json.RawMessage, error) {
			return fragment, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if sticky, err := ArticleSticky(expanded); sticky != (seed == uuid.Nil) || err != nil {
			t.Fatalf("expanded sticky with copy seed %s = %t (%v)", seed, sticky, err)
		}
	}
}
