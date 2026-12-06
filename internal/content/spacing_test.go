package content

import (
	"strings"
	"testing"
)

func spacingDocument(spacing string) string {
	return `{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"019ac000-0000-7000-8000-000000000051","type":"core.paragraph","version":1,"attrs":{"text":"One"}}],"spacing":` + spacing + `}`
}

func TestBlockSpacingChoices(t *testing.T) {
	blocks, native, err := ParseBlocks([]byte(spacingDocument(`{"019AC000-0000-7000-8000-000000000051":{"top":"none","bottom":"xl"},
		"019ac000-0000-7000-8000-000000000099":{"top":"m"}}`)))
	if err != nil || !native || len(blocks) != 1 {
		t.Fatalf("parse: %v %v %d", err, native, len(blocks))
	}
	if blocks[0].Spacing != (Spacing{Top: "none", Bottom: "xl"}) || blocks[0].Spacing.Class() != "space-top-none space-bottom-xl" {
		t.Fatalf("block spacing: %+v %q", blocks[0].Spacing, blocks[0].Spacing.Class())
	}
	// A row's choice is read by ID from the same map; it is not a block here.
	if got := ReadSpacing([]byte(spacingDocument(`{"019ac000-0000-7000-8000-000000000099":{"top":"m"}}`))); got["019ac000-0000-7000-8000-000000000099"] != (Spacing{Top: "m"}) {
		t.Fatalf("row spacing: %+v", got)
	}
	if (Spacing{}).Class() != "" || (Spacing{Bottom: "s"}).Class() != "space-bottom-s" {
		t.Fatal("class names")
	}
	if blocks, _, _ := ParseBlocks([]byte(spacingDocument(`{}`))); blocks[0].Spacing != (Spacing{}) {
		t.Fatalf("empty map: %+v", blocks[0].Spacing)
	}
}

func TestBlockSpacingValidation(t *testing.T) {
	cases := map[string]string{
		"array":         `[]`,
		"not an ID":     `{"first":{"top":"m"}}`,
		"nil ID":        `{"00000000-0000-0000-0000-000000000000":{"top":"m"}}`,
		"no side":       `{"019ac000-0000-7000-8000-000000000051":{}}`,
		"unknown step":  `{"019ac000-0000-7000-8000-000000000051":{"top":"huge"}}`,
		"unknown side":  `{"019ac000-0000-7000-8000-000000000051":{"left":"m"}}`,
		"number step":   `{"019ac000-0000-7000-8000-000000000051":{"top":2}}`,
		"repeated ID":   `{"019ac000-0000-7000-8000-000000000051":{"top":"m"},"019ac000-0000-7000-8000-000000000051":{"top":"l"}}`,
		"same ID twice": `{"019ac000-0000-7000-8000-000000000051":{"top":"m"},"019AC000-0000-7000-8000-000000000051":{"top":"l"}}`,
	}
	for name, spacing := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := ParseBlocks([]byte(spacingDocument(spacing))); err == nil || !strings.Contains(err.Error(), "spacing") {
				t.Fatalf("accepted %s: %v", spacing, err)
			}
			// Reading for presentation drops malformed choices instead of failing.
			if blocks := PublicBlocks([]byte(spacingDocument(spacing))); len(blocks) != 1 || blocks[0].Spacing != (Spacing{}) {
				t.Fatalf("public blocks: %+v", blocks)
			}
		})
	}
	var many strings.Builder
	many.WriteString("{")
	for i := range maxSpacingEntries + 1 {
		if i > 0 {
			many.WriteString(",")
		}
		many.WriteString(`"019ac000-0000-7000-8000-` + strings.Repeat("0", 12-len(itoa(i+1))) + itoa(i+1) + `":{"top":"s"}`)
	}
	many.WriteString("}")
	if _, _, err := ParseBlocks([]byte(spacingDocument(many.String()))); err == nil {
		t.Fatal("accepted more spacing entries than the limit")
	}
}

func itoa(n int) string {
	digits := ""
	for ; n > 0; n /= 10 {
		digits = string(rune('0'+n%10)) + digits
	}
	return digits
}
