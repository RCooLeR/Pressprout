package rendering

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/uuid"
	article "github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/pkg/extension/publicview"
)

func TestPublicAggregateBaselineAndRenderBlocksEscapeTypedRows(t *testing.T) {
	record, row := uuid.New(), uuid.New()
	value := &article.PublicAggregatePresentation{BlockType: "example.offer", Status: "available", RecordID: &record, View: &publicview.View{ApprovedRevision: "7", SourceAggregateVersion: "9007199254740993", Text: "<script>kind</script>", Rows: []publicview.Row{{ID: row, Text: "SKU & <tag>", Money: &publicview.Money{AmountMinor: "9007199254740993", Currency: "UAH", Exponent: 2}}}}}
	for _, custom := range []bool{false, true} {
		renderer, err := Load("")
		if custom {
			renderer, err = LoadEntries(map[string]string{"single.html": `{{renderBlocks .Content.Blocks}}`}, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := renderer.Render(&out, Page{Locale: "ar", PreparedBlocks: []article.Block{{ID: uuid.NewString(), Type: "example.offer", PublicAggregate: value}}}); err != nil {
			t.Fatal(err)
		}
		html := out.String()
		for _, want := range []string{"&lt;script&gt;kind&lt;/script&gt;", "SKU &amp; &lt;tag&gt;", "90071992547409.93 UAH", `data-approved-revision="7"`, `data-source-aggregate-version="9007199254740993"`} {
			if !strings.Contains(html, want) {
				t.Fatalf("missing typed escaped output %q", want)
			}
		}
		if strings.Contains(html, "<script>") || strings.Contains(html, "991337") {
			t.Fatal("unsafe/private output reached the template")
		}
	}
	renderer, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := renderer.Render(&out, Page{Locale: "ar", PreparedBlocks: []article.Block{{Type: "example.offer", PublicAggregate: &article.PublicAggregatePresentation{BlockType: "example.offer", Status: "unavailable"}}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "المحتوى غير متاح") || strings.Contains(out.String(), "data-record-id") {
		t.Fatal("unavailable fallback exposed identity or lost reader localization")
	}
}
