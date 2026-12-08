package rendering_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

func TestRenderBlocksInLocalAndInstalledThemes(t *testing.T) {
	source := t.TempDir()
	for _, dir := range []string{"templates", "partials"} {
		if err := os.Mkdir(filepath.Join(source, dir), 0750); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{
		"theme.json":            `{"id":"studio.blocks","version":"1.0.0","theme_api":"1.0.0"}`,
		"templates/single.html": `<article>{{template "partials/blocks.html" .}}</article>`,
		"partials/blocks.html":  `{{renderBlocks .Content.Blocks}}`,
	} {
		if err := os.WriteFile(filepath.Join(source, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	local, err := rendering.Load(source)
	if err != nil {
		t.Fatal(err)
	}
	repository, err := themes.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	release, err := repository.Install(source)
	if err != nil {
		t.Fatal(err)
	}
	validated, err := repository.Validate(release.Reference)
	if err != nil || release.Reference != validated.Reference || release.Digest == "" {
		t.Fatalf("installed release identity did not validate, got %v, %v", validated.Reference, err)
	}
	installed, err := repository.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	approvedImage, missingImage := uuid.New(), uuid.New()
	for name, r := range map[string]*rendering.Renderer{"local": local, "installed": installed} {
		t.Run(name, func(t *testing.T) {
			var output strings.Builder
			err := r.Render(&output, rendering.Page{
				Body: []byte(`{"private":"raw-body-marker"}`),
				PreparedBlocks: []content.Block{
					{ID: "p", Type: "paragraph", Text: "<script>alert(1)</script>"},
					{ID: "h", Type: "heading", Level: 3, Text: "Heading"},
					{ID: "m", Type: "library.resource-summary", URL: "/en/caf%C3%A9?a=1&b=2", Text: "Resource <tag>"},
					{ID: "rich", Type: "rich-text", Paragraphs: []content.Paragraph{{Runs: []content.Run{
						{Href: "javascript:alert(1)", Bold: true, Text: "<link>"},
						{Break: true}, {Code: true, Text: "code()"},
					}}}},
					{ID: "approved", Type: "image", ImageVersionID: approvedImage, Alt: `" onload="alert(1)`, Caption: "<caption>"},
					{ID: "missing", Type: "image", ImageVersionID: missingImage},
				},
				InlineImages: map[uuid.UUID]content.BlockImage{approvedImage: {URL: "/approved.jpeg", Width: 640, Height: 480}},
			})
			if err != nil {
				t.Fatal(err)
			}
			html := output.String()
			for _, want := range []string{
				`<p id="p">&lt;script&gt;alert(1)&lt;/script&gt;</p>`,
				`<h3 id="h">Heading</h3>`,
				`<a href="/en/caf%C3%A9?a=1&amp;b=2">Resource &lt;tag&gt;</a>`,
				`<a href="#ZgotmplZ"><strong>&lt;link&gt;</strong></a><br><code>code()</code>`,
				`src="/approved.jpeg" alt="&#34; onload=&#34;alert(1)" width="640" height="480"`,
				`<figcaption>&lt;caption&gt;</figcaption>`,
			} {
				if !strings.Contains(html, want) {
					t.Errorf("missing %q in %s", want, html)
				}
			}
			for _, hidden := range []string{"raw-body-marker", `id="missing"`, "<script>", "javascript:"} {
				if strings.Contains(html, hidden) {
					t.Errorf("unexpected %q in %s", hidden, html)
				}
			}
			output.Reset()
			body := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[
				{"id":"019ab080-0000-7000-8000-000000000005","type":"core.heading","version":2,
				  "attrs":{"level":5,"document":{"type":"doc","content":[{"type":"paragraph","content":[
					{"type":"text","text":"Read","marks":[{"type":"bold"},{"type":"link","attrs":{"href":"/guide","rel":"me"}}]},
					{"type":"text","text":"2","marks":[{"type":"superscript"},{"type":"link","attrs":{"href":"/guide","rel":"me"}}]}
				  ]}]}}}
			]}`)
			if err := r.Render(&output, rendering.Page{Body: body}); err != nil {
				t.Fatal(err)
			}
			const heading = `<h5 id="019ab080-0000-7000-8000-000000000005"><a href="/guide" rel="me"><strong>Read</strong><sup>2</sup></a></h5>`
			if !strings.Contains(output.String(), heading) {
				t.Errorf("missing %q in %s", heading, &output)
			}
		})
	}
}

func TestRenderBlocksCannotReadRawBody(t *testing.T) {
	_, err := rendering.LoadEntries(map[string]string{"single.html": "{{renderBlocks .Content.Body}}"}, nil)
	if err == nil || !strings.Contains(err.Error(), "can't evaluate field Body") {
		t.Fatalf("expected validation to reject the private revision body, got %v", err)
	}
}
