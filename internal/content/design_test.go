package content

import (
	"fmt"
	"strings"
	"testing"
)

func designDocument(design string) string {
	return `{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"019ac000-0000-7000-8000-000000000051","type":"core.paragraph","version":1,"attrs":{"text":"One"}}],"design":` + design + `}`
}

func TestBlockDesignSettings(t *testing.T) {
	blocks, native, err := ParseBlocks([]byte(designDocument(`{"019AC000-0000-7000-8000-000000000051":{
		"background":{"color":"forest"},"text":{"color":"mint","size":"xl","weight":700},
		"padding":{"top":"l","left":"s"},"margin":{"bottom":"none"},"width":"wide","align":{"text":"center"},"anchor":"pricing",
		"mobile":{"padding":{"top":"s"},"text":{"size":"l"},"align":{"text":"start"}}},
		"019ac000-0000-7000-8000-000000000099":{"elements":{"title":{"color":"ink"}}}}`)))
	if err != nil || !native || len(blocks) != 1 {
		t.Fatalf("parse: %v %v %d", err, native, len(blocks))
	}
	got := blocks[0].Settings
	if got.Background.Color != "forest" || got.Text.Weight != 700 || got.Padding.Left != "s" || got.Margin.Bottom != "none" ||
		got.Width != "wide" || got.Anchor != "pricing" || got.Mobile.Text.Size != "l" {
		t.Fatalf("block settings: %+v", got)
	}
	// A row's settings are read by ID from the same map; it is not a block here.
	design := ReadDesign([]byte(designDocument(`{"019ac000-0000-7000-8000-000000000099":{"elements":{"title":{"color":"ink"}}}}`)))
	if design["019ac000-0000-7000-8000-000000000099"].Elements["title"].Color != "ink" {
		t.Fatalf("row settings: %+v", design)
	}
	view := NewDesignView("pp-bg-forest", "pricing", map[string]string{"title": "pp-color-ink"})
	if view.Class() != "pp-bg-forest" || view.Anchor() != "pricing" || view.Element("title") != "pp-color-ink" || view.Element("x") != "" || view.IsZero() {
		t.Fatal("design view")
	}
	if !(DesignView{}).IsZero() {
		t.Fatal("zero view")
	}
}

func TestBlockDesignValidation(t *testing.T) {
	entry := func(settings string) string { return `{"019ac000-0000-7000-8000-000000000051":` + settings + `}` }
	cases := map[string]string{
		"array":              `[]`,
		"not an ID":          `{"first":{"width":"wide"}}`,
		"empty settings":     entry(`{}`),
		"unknown member":     entry(`{"opacity":"half"}`),
		"css colour":         entry(`{"background":{"color":"#ff0000"}}`),
		"empty background":   entry(`{"background":{}}`),
		"unknown size":       entry(`{"text":{"size":"huge"}}`),
		"odd weight":         entry(`{"text":{"weight":650}}`),
		"unknown step":       entry(`{"padding":{"top":"xxl"}}`),
		"side margin":        entry(`{"margin":{"left":"s"}}`),
		"empty padding":      entry(`{"padding":{}}`),
		"unknown width":      entry(`{"width":"huge"}`),
		"unknown align":      entry(`{"align":{"text":"justify"}}`),
		"uuid anchor":        entry(`{"anchor":"a1b2c3d4-0000-4000-8000-000000000001"}`),
		"anchor with space":  entry(`{"anchor":"our prices"}`),
		"anchor uppercase":   entry(`{"anchor":"Pricing"}`),
		"mobile colour":      entry(`{"mobile":{"text":{"color":"ink"}}}`),
		"mobile vertical":    entry(`{"mobile":{"align":{"vertical":"center"}}}`),
		"empty mobile":       entry(`{"mobile":{}}`),
		"bad element key":    entry(`{"elements":{"Title":{"color":"ink"}}}`),
		"repeated anchor":    `{"019ac000-0000-7000-8000-000000000051":{"anchor":"a"},"019ac000-0000-7000-8000-000000000052":{"anchor":"a"}}`,
		"repeated ID":        `{"019ac000-0000-7000-8000-000000000051":{"width":"wide"},"019ac000-0000-7000-8000-000000000051":{"width":"full"}}`,
		"same ID other case": `{"019ac000-0000-7000-8000-000000000051":{"width":"wide"},"019AC000-0000-7000-8000-000000000051":{"width":"full"}}`,
	}
	for name, design := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := ParseBlocks([]byte(designDocument(design))); err == nil || !strings.Contains(err.Error(), "design") {
				t.Fatalf("accepted %s: %v", design, err)
			}
			// Reading for presentation drops malformed settings instead of failing.
			if blocks := PublicBlocks([]byte(designDocument(design))); len(blocks) != 1 || blocks[0].Settings.Width != "" {
				t.Fatalf("public blocks: %+v", blocks)
			}
		})
	}
	var many strings.Builder
	many.WriteString("{")
	for i := range maxDesignEntries + 1 {
		if i > 0 {
			many.WriteString(",")
		}
		fmt.Fprintf(&many, `"019ac000-0000-7000-8000-%012d":{"width":"wide"}`, i+1)
	}
	many.WriteString("}")
	if _, _, err := ParseBlocks([]byte(designDocument(many.String()))); err == nil {
		t.Fatal("accepted more design entries than the limit")
	}
}
