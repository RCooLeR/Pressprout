package rendering

import (
	"bytes"
	"strings"
	"testing"

	article "github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/pkg/extension/publicview"
	"github.com/google/uuid"
)

func TestPublicAggregateBaselineAndRenderBlocksEscapeTypedRows(t *testing.T) {
	// Keep generated identifiers from accidentally matching the private-cost marker below.
	record := uuid.MustParse("c681a02a-f7cd-486c-9df8-fa3c44649a20")
	row := uuid.MustParse("28be4250-8609-463f-aed2-d92df1663de1")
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
		if err := renderer.Render(&out, Page{Locale: "ar", PreparedBlocks: []article.Block{{ID: "dfdd6297-3721-4e6c-85fc-a27ac6e4799d", Type: "example.offer", PublicAggregate: value}}}); err != nil {
			t.Fatal(err)
		}
		html := out.String()
		for _, want := range []string{"&lt;script&gt;kind&lt;/script&gt;", "SKU &amp; &lt;tag&gt;", "90071992547409.93 UAH", `data-approved-revision="7"`, `data-source-aggregate-version="9007199254740993"`} {
			if !strings.Contains(html, want) {
				t.Fatalf("missing typed escaped output %q", want)
			}
		}
		for _, forbidden := range []string{"<script>", "991337"} {
			if strings.Contains(html, forbidden) {
				t.Fatalf("unexpected %q in rendered aggregate (custom=%t)", forbidden, custom)
			}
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
