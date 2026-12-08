package rendering_test

import (
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestNativeListRenderingAndFeedText(t *testing.T) {
	const id = "019ab080-0000-7000-8000-000000000001"
	const item = "019ab080-0000-7000-8000-000000000002"
	const nested = "019ab080-0000-7000-8000-000000000003"
	body := []byte(`{"format":"pressprout.blocks","version":1,"list_blocks":["` + id + `"],"blocks":[
		{"id":"` + id + `","type":"core.list","version":1,"attrs":{"ordered":true,"start":0,"reversed":true,"type":"I","items":[
			{"id":"` + item + `","content":[{"type":"text","text":"<first>","marks":[{"type":"bold"}]}],
			 "list":{"ordered":false,"items":[{"id":"` + nested + `","content":[{"type":"text","text":"nested"}]}]}}]}}]}`)
	custom, err := rendering.LoadEntries(map[string]string{"single.html": "{{renderBlocks .Content.Blocks}}"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	builtIn, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	for name, renderer := range map[string]*rendering.Renderer{"default": builtIn, "custom": custom} {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			if err := renderer.Render(&out, rendering.Page{Body: body}); err != nil {
				t.Fatal(err)
			}
			want := `<ol id="` + id + `" start="0" reversed type="I"><li id="` + item + `"><strong>&lt;first&gt;</strong><ul><li id="` + nested + `">nested</li></ul></li></ol>`
			if !strings.Contains(out.String(), want) {
				t.Fatalf("expected %s, got %s", want, out.String())
			}
		})
	}
	if got := rendering.ArticleText(body); got != "<first>\nnested" {
		t.Fatalf("feed text = %q", got)
	}
}

func TestNativeBaselineMarkRendering(t *testing.T) {
	const list = "019ab080-0000-7000-8000-000000000001"
	const item = "019ab080-0000-7000-8000-000000000002"
	const rich = "019ab080-0000-7000-8000-000000000003"
	body := []byte(`{"format":"pressprout.blocks","version":1,"list_blocks":["` + list + `"],"blocks":[
		{"id":"` + list + `","type":"core.list","version":1,"attrs":{"ordered":false,"items":[
			{"id":"` + item + `","content":[{"type":"text","text":"H"},{"type":"text","text":"2","marks":[{"type":"subscript"}]},{"type":"text","text":"O"}]}
		]}},
		{"id":"` + rich + `","type":"core.rich-text","version":1,"attrs":{"document":{"type":"doc","content":[
			{"type":"paragraph","content":[{"type":"text","text":"x"},{"type":"text","text":"<2>","marks":[
				{"type":"superscript"},{"type":"italic"},{"type":"link","attrs":{"href":"/guide","target":"_blank","rel":"me"}}
			]}]}
		]}}}
	]}`)
	custom, err := rendering.LoadEntries(map[string]string{"single.html": "{{renderBlocks .Content.Blocks}}"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	builtIn, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	for name, renderer := range map[string]*rendering.Renderer{"default": builtIn, "custom": custom} {
		t.Run(name, func(t *testing.T) {
			var html strings.Builder
			if err := renderer.Render(&html, rendering.Page{Body: body}); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{
				`<ul id="` + list + `"><li id="` + item + `">H<sub>2</sub>O</li></ul>`,
				`x<a href="/guide" target="_blank" rel="me noopener"><em><sup>&lt;2&gt;</sup></em></a>`,
			} {
				if !strings.Contains(html.String(), want) {
					t.Fatalf("expected %s, got %s", want, html.String())
				}
			}
		})
	}
	if got := rendering.ArticleText(body); got != "H2O\nx<2>" {
		t.Fatalf("feed text = %q", got)
	}
}
