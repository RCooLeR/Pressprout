package rendering

import (
	"bytes"
	"strings"
	"testing"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

func TestThemeFieldsAreEscapedAndOptional(t *testing.T) {
	theme, err := LoadEntries(map[string]string{"single.html": `{{with index .Content.Fields "subtitle"}}<p>{{.Value}}</p>{{end}}{{with index .Content.Fields "price"}}<span>{{.Value.Amount}} {{.Value.Currency}}</span>{{end}}{{with index .Content.Fields "none"}}{{.State}}{{end}}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var html bytes.Buffer
	err = theme.Render(&html, Page{Fields: article.ThemeFields{
		"subtitle": {Kind: "text", State: "scalar", Value: "<script>alert(1)</script>"},
		"price":    {Kind: "price", State: "scalar", Value: article.ThemePrice{Amount: "2.001", Currency: "UAH"}},
		"none":     {Kind: "text", State: "null"},
	}})
	if got := strings.TrimSpace(html.String()); err != nil || got != "<p>&lt;script&gt;alert(1)&lt;/script&gt;</p><span>2.001 UAH</span>null" {
		t.Fatalf("theme output %q, %v", got, err)
	}
}
