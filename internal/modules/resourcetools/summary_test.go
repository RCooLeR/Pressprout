package resourcetools

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestResourceSummaryUsesOnlyAuthorizedTarget(t *testing.T) {
	builder := extension.NewBuilder()
	if err := Register(builder); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	owner, spec, ok := registry.Block(Summary, 1)
	if !ok || owner != "library.resource-tools" || spec.TargetType != "resource" || registry.Packages()[1].Version != "1.3.0" {
		t.Fatalf("unexpected summary release: %q %+v %t", owner, spec, ok)
	}
	target := &extension.BlockTarget{ID: uuid.New(), Title: "Published Resource"}
	input := extension.BlockInput{ID: uuid.New(), Locale: "en", Target: target}
	fields := `"content_id":"` + target.ID.String() + `"`
	for _, test := range []struct {
		fields string
		text   string
	}{
		{fields, target.Title},
		{fields + `,"label":" Read <resource> "`, " Read <resource> "},
	} {
		input.Attributes = json.RawMessage("{" + test.fields + "}")
		out, err := registry.RenderBlock(t.Context(), Summary, 1, input)
		if err != nil || !out.Link || out.Text != test.text {
			t.Fatalf("wrong summary output: %+v, %v", out, err)
		}
	}
	for _, attrs := range []string{
		`{}`, `{"content_id":"invalid"}`, `{"content_id":"` + uuid.Nil.String() + `"}`,
		`{"content_id":"` + uuid.NewString() + `"}`,
		"{" + fields + `,"label":null}`, "{" + fields + `,"label":1}`, "{" + fields + `,"label":"  "}`,
		"{" + fields + `,"label":"two\nlines"}`, "{" + fields + `,"label":"` + strings.Repeat("x", extension.MaxBlockTextBytes+1) + `"}`,
		"{" + fields + `,"label":"first","label":"second"}`, "{" + fields + "," + fields + "}",
		"{" + fields + `,"href":"https://example.test"}`,
	} {
		input.Attributes = json.RawMessage(attrs)
		if _, err := registry.RenderBlock(t.Context(), Summary, 1, input); !errors.Is(err, extension.ErrBlockRenderFailed) {
			t.Errorf("invalid attributes accepted: %.80s (%v)", attrs, err)
		}
	}
	input.Attributes = json.RawMessage("{" + fields + "}")
	input.Target = nil
	if _, err := registry.RenderBlock(t.Context(), Summary, 1, input); !errors.Is(err, extension.ErrInvalidBlockInput) {
		t.Fatalf("summary accepted without authorization: %v", err)
	}
}
